// OPENFRAME(agent-verify-server-tls): System keychain output is parsed into candidate roots for the osquery CA bundle — openframe/docs/agent-verify-server-tls.md
package main

import (
	"encoding/pem"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParsePEMCertificates(t *testing.T) {
	first := newSelfSignedCA(t, "first admin root")
	second := newSelfSignedCA(t, "second admin root")
	var out []byte
	out = append(out, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: first.Raw})...)
	out = append(out, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte("not a certificate")})...)
	out = append(out, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("garbage")})...)
	out = append(out, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: second.Raw})...)

	certs := parsePEMCertificates(out)

	require.Len(t, certs, 2)
	require.Equal(t, first.Raw, certs[0].Raw)
	require.Equal(t, second.Raw, certs[1].Raw)
}
