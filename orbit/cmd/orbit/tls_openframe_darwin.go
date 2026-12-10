// OPENFRAME(agent-verify-server-tls): candidate roots for the osquery CA bundle from the System keychain, where admin and MDM roots live — openframe/docs/agent-verify-server-tls.md
package main

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os/exec"
)

func osTrustStoreCandidates() ([]*x509.Certificate, error) {
	out, err := exec.Command("/usr/bin/security", "find-certificate", "-a", "-p", "/Library/Keychains/System.keychain").Output()
	if err != nil {
		return nil, fmt.Errorf("read the System keychain: %w", err)
	}
	return parsePEMCertificates(out), nil
}

func parsePEMCertificates(data []byte) []*x509.Certificate {
	var certs []*x509.Certificate
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			return certs
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		if cert, err := x509.ParseCertificate(block.Bytes); err == nil {
			certs = append(certs, cert)
		}
	}
}
