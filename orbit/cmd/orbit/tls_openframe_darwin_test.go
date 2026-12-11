// OPENFRAME(agent-verify-server-tls): System keychain output is parsed into candidate roots for the osquery CA bundle, kept by the admin trust settings — openframe/docs/agent-verify-server-tls.md
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // the trust settings are keyed by the SHA-1 of the certificate
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"howett.net/plist"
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

func trustSettingsExport(t *testing.T, entries map[string]map[string]any) []byte {
	t.Helper()
	data, err := plist.Marshal(map[string]any{"trustList": entries, "trustVersion": 1}, plist.XMLFormat)
	require.NoError(t, err)
	return data
}

func trustListKey(cert *x509.Certificate) string {
	sum := sha1.Sum(cert.Raw) //nolint:gosec // lookup key only
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

func TestTrustedByTrustSettings(t *testing.T) {
	sslPolicy := map[string]any{"kSecTrustSettingsPolicy": sslPolicyOID, "kSecTrustSettingsPolicyName": "sslServer"}
	with := func(base map[string]any, extra map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range base {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	smimePolicy := map[string]any{"kSecTrustSettingsPolicy": []byte{0x2a, 0x86, 0x48, 0x86, 0xf7, 0x63, 0x64, 0x01, 0x08}, "kSecTrustSettingsPolicyName": "SMIME"}

	for _, tc := range []struct {
		name     string
		settings []any
		missing  bool
		broken   bool
		want     bool
	}{
		{name: "an empty list trusts the root for everything", settings: []any{}, want: true},
		{name: "an entry with no policy and no result trusts it as a root", settings: []any{map[string]any{}}, want: true},
		{name: "SSL trusted as a root", settings: []any{with(sslPolicy, map[string]any{"kSecTrustSettingsResult": 1})}, want: true},
		{name: "SSL trusted as a root with no result key", settings: []any{sslPolicy}, want: true},
		{name: "SSL denied", settings: []any{with(sslPolicy, map[string]any{"kSecTrustSettingsResult": 3})}, want: false},
		{name: "SSL unspecified", settings: []any{with(sslPolicy, map[string]any{"kSecTrustSettingsResult": 4})}, want: false},
		{name: "trusted for S/MIME only", settings: []any{with(smimePolicy, map[string]any{"kSecTrustSettingsResult": 1})}, want: false},
		{name: "S/MIME trusted, then SSL denied", settings: []any{with(smimePolicy, map[string]any{"kSecTrustSettingsResult": 1}), with(sslPolicy, map[string]any{"kSecTrustSettingsResult": 3})}, want: false},
		{name: "unspecified first, then SSL trusted", settings: []any{map[string]any{"kSecTrustSettingsResult": 4}, with(sslPolicy, map[string]any{"kSecTrustSettingsResult": 1})}, want: true},
		{name: "SSL trusted for one host name only", settings: []any{with(sslPolicy, map[string]any{"kSecTrustSettingsPolicyString": "intranet.example.com", "kSecTrustSettingsResult": 1})}, want: false},
		{name: "SSL trusted for one application only", settings: []any{with(sslPolicy, map[string]any{"kSecTrustSettingsApplication": []byte("app"), "kSecTrustSettingsResult": 1})}, want: false},
		{name: "an entry without a trustSettings key, as security add-trusted-cert -d writes it, trusts the root", missing: true, want: true},
		{name: "a trustSettings value that is not a list", settings: nil, broken: true, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := newSelfSignedCA(t, "MDM-installed proxy root")
			entry := map[string]any{"issuerName": root.RawIssuer, "serialNumber": root.SerialNumber.Bytes()}
			switch {
			case tc.broken:
				entry["trustSettings"] = "not a list"
			case !tc.missing:
				entry["trustSettings"] = tc.settings
			}
			trustList, err := parseTrustSettings(trustSettingsExport(t, map[string]map[string]any{trustListKey(root): entry}))
			require.NoError(t, err)

			got := trustedByTrustSettings([]*x509.Certificate{root}, trustList, time.Now())

			if tc.want {
				require.Len(t, got, 1)
				require.Equal(t, root.Raw, got[0].Raw)
			} else {
				require.Empty(t, got)
			}
		})
	}

	t.Run("a root without trust settings is left out", func(t *testing.T) {
		trusted := newSelfSignedCA(t, "trusted root")
		other := newSelfSignedCA(t, "root only in the keychain")
		trustList, err := parseTrustSettings(trustSettingsExport(t, map[string]map[string]any{trustListKey(trusted): {"trustSettings": []any{}}}))
		require.NoError(t, err)

		got := trustedByTrustSettings([]*x509.Certificate{other, trusted}, trustList, time.Now())

		require.Len(t, got, 1)
		require.Equal(t, trusted.Raw, got[0].Raw)
	})

	t.Run("an expired or not yet valid root is left out", func(t *testing.T) {
		root := newSelfSignedCA(t, "short-lived root")
		trustList, err := parseTrustSettings(trustSettingsExport(t, map[string]map[string]any{trustListKey(root): {"trustSettings": []any{}}}))
		require.NoError(t, err)

		require.Empty(t, trustedByTrustSettings([]*x509.Certificate{root}, trustList, root.NotAfter.Add(time.Second)))
		require.Empty(t, trustedByTrustSettings([]*x509.Certificate{root}, trustList, root.NotBefore.Add(-time.Second)))
	})

	t.Run("a real company root: 20 years, no usage entry, issued today", func(t *testing.T) {
		root := newLongLivedRoot(t)
		trustList, err := parseTrustSettings(trustSettingsExport(t, map[string]map[string]any{trustListKey(root): {"trustSettings": []any{}}}))
		require.NoError(t, err)

		require.Len(t, trustedByTrustSettings([]*x509.Certificate{root}, trustList, time.Now()), 1, "the Security framework's server-certificate rules must not apply to a root")
	})
}

func newLongLivedRoot(t *testing.T) *x509.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(7),
		Subject:               pkix.Name{CommonName: "company root"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().AddDate(20, 0, 0),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return cert
}

func TestParseTrustSettings(t *testing.T) {
	t.Run("no export means no trust settings", func(t *testing.T) {
		trustList, err := parseTrustSettings(nil)
		require.NoError(t, err)
		require.Empty(t, trustList)
	})

	t.Run("a broken export is an error", func(t *testing.T) {
		_, err := parseTrustSettings([]byte("not a property list"))
		require.ErrorContains(t, err, "parse the admin trust settings")
	})

	t.Run("an empty trust list", func(t *testing.T) {
		trustList, err := parseTrustSettings(trustSettingsExport(t, map[string]map[string]any{}))
		require.NoError(t, err)
		require.Empty(t, trustList)
	})
}

func TestExportAdminTrustSettingsOnThisMac(t *testing.T) {
	export, err := exportAdminTrustSettings()
	require.NoError(t, err)
	_, err = parseTrustSettings(export)
	require.NoError(t, err)
}
