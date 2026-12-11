// OPENFRAME(agent-verify-server-tls): in openframe mode a stored --insecure no longer turns off TLS verification, and osqueryd gets a CA bundle that also holds the roots the OS trusts — openframe/docs/agent-verify-server-tls.md
package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v2"
)

const openframeAllowInsecureEnvVar = "ORBIT_OPENFRAME_ALLOW_INSECURE"

//go:embed openframe_certs.pem
var openframeOsqueryCerts []byte

var openframeOSTrustedRoots = osTrustedRoots

func dropOpenframeInsecure(c *cli.Context) error {
	if !c.Bool("openframe-mode") || !c.Bool("insecure") {
		return nil
	}
	if allowed, _ := strconv.ParseBool(os.Getenv(openframeAllowInsecureEnvVar)); allowed {
		log.Warn().Msgf("openframe mode: TLS certificate verification is off because %s is set", openframeAllowInsecureEnvVar)
		return nil
	}
	log.Warn().Msg("openframe mode: ignoring --insecure, TLS certificates are verified")
	return c.Set("insecure", "false")
}

func openframeOsqueryCertPath(rootDir, fleetCertificate string) (string, error) {
	if fleetCertificate != "" {
		return fleetCertificate, nil
	}
	certPath := filepath.Join(rootDir, "certs.pem")
	osRoots, err := openframeOSTrustedRoots()
	if err != nil {
		log.Warn().Err(err).Msg("openframe mode: could not read the OS trust store, osqueryd gets the embedded CA bundle only")
	}
	bundle, added := appendMissingRoots(openframeOsqueryCerts, osRoots)
	if added > 0 {
		log.Info().Int("roots", added).Msg("openframe mode: added the roots the OS trusts to the osquery CA bundle")
	}
	if err := os.WriteFile(certPath, bundle, 0o644); err != nil {
		return certPath, fmt.Errorf("write osquery certs: %w", err)
	}
	return certPath, nil
}

func osTrustedRoots() ([]*x509.Certificate, error) {
	candidates, err := osTrustStoreCandidates()
	if err != nil {
		return nil, err
	}
	var roots []*x509.Certificate
	for _, cert := range candidates {
		if isSelfSignedCA(cert) {
			roots = append(roots, cert)
		}
	}
	return osTrustedForTLSServers(roots)
}

// trustedForTLSServers keeps the roots the platform verifier accepts as TLS servers. It
// suits Windows only: on macOS the Security framework applies its server-certificate
// rules (825 days at most, a server-auth usage entry) to the root itself and rejects
// nearly every real root, so macOS reads the trust settings instead.
func trustedForTLSServers(roots []*x509.Certificate) []*x509.Certificate {
	var trusted []*x509.Certificate
	for _, cert := range roots {
		opts := x509.VerifyOptions{KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		if _, err := cert.Verify(opts); err == nil {
			trusted = append(trusted, cert)
		}
	}
	return trusted
}

func isSelfSignedCA(cert *x509.Certificate) bool {
	if !bytes.Equal(cert.RawSubject, cert.RawIssuer) {
		return false
	}
	if len(cert.AuthorityKeyId) > 0 && !bytes.Equal(cert.AuthorityKeyId, cert.SubjectKeyId) {
		return false
	}
	return cert.Version == 1 || (cert.BasicConstraintsValid && cert.IsCA)
}

func appendMissingRoots(bundle []byte, roots []*x509.Certificate) ([]byte, int) {
	seen := make(map[[sha256.Size]byte]bool)
	for rest := bundle; ; {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type == "CERTIFICATE" {
			seen[sha256.Sum256(block.Bytes)] = true
		}
	}
	out := bytes.Clone(bundle)
	added := 0
	for _, root := range roots {
		sum := sha256.Sum256(root.Raw)
		if seen[sum] {
			continue
		}
		seen[sum] = true
		if len(out) > 0 && out[len(out)-1] != '\n' {
			out = append(out, '\n')
		}
		out = append(out, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: root.Raw})...)
		added++
	}
	return out, added
}
