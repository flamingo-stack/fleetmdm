//go:build !windows && !darwin

// OPENFRAME(agent-verify-server-tls): no OS roots are added to the osquery CA bundle outside Windows and macOS — openframe/docs/agent-verify-server-tls.md
package main

import "crypto/x509"

func osTrustStoreCandidates() ([]*x509.Certificate, error) {
	return nil, nil
}

func osTrustedForTLSServers([]*x509.Certificate) ([]*x509.Certificate, error) {
	return nil, nil
}
