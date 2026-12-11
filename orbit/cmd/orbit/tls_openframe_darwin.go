// OPENFRAME(agent-verify-server-tls): candidate roots for the osquery CA bundle from the System keychain, where admin and MDM roots live, kept when the admin trust settings trust them for TLS — openframe/docs/agent-verify-server-tls.md
package main

import (
	"bytes"
	"crypto/sha1" //nolint:gosec // the trust settings are keyed by the SHA-1 of the certificate
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"howett.net/plist"
)

// Values of kSecTrustSettingsResult (SecTrustSettings.h).
const (
	trustSettingsResultTrustRoot   = 1
	trustSettingsResultTrustAsRoot = 2
	trustSettingsResultDeny        = 3
	trustSettingsResultUnspecified = 4
)

// sslPolicyOID is the kSecTrustSettingsPolicy value of Apple's SSL policy,
// 1.2.840.113635.100.1.3, as the DER content bytes the trust settings store.
var sslPolicyOID = []byte{0x2a, 0x86, 0x48, 0x86, 0xf7, 0x63, 0x64, 0x01, 0x03}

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

func osTrustedForTLSServers(roots []*x509.Certificate) ([]*x509.Certificate, error) {
	export, err := exportAdminTrustSettings()
	if err != nil {
		return nil, err
	}
	trustList, err := parseTrustSettings(export)
	if err != nil {
		return nil, err
	}
	return trustedByTrustSettings(roots, trustList, time.Now()), nil
}

// exportAdminTrustSettings returns the admin trust settings, where the trust that an
// admin or an MDM profile gives a certificate is stored, as a property list.
func exportAdminTrustSettings() ([]byte, error) {
	dir, err := os.MkdirTemp("", "orbit-trust-settings")
	if err != nil {
		return nil, fmt.Errorf("export the admin trust settings: %w", err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "admin.plist")
	out, err := exec.Command("/usr/bin/security", "trust-settings-export", "-d", path).CombinedOutput()
	if err != nil {
		if bytes.Contains(out, []byte("No Trust Settings were found")) {
			return nil, nil
		}
		return nil, fmt.Errorf("export the admin trust settings: %w: %s", err, bytes.TrimSpace(out))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read the admin trust settings: %w", err)
	}
	return data, nil
}

// parseTrustSettings returns the trust settings of each certificate in an export,
// keyed by the upper-case hex SHA-1 of the certificate.
func parseTrustSettings(export []byte) (map[string]map[string]any, error) {
	if len(export) == 0 {
		return nil, nil
	}
	var parsed struct {
		TrustList map[string]map[string]any `plist:"trustList"`
	}
	if _, err := plist.Unmarshal(export, &parsed); err != nil {
		return nil, fmt.Errorf("parse the admin trust settings: %w", err)
	}
	return parsed.TrustList, nil
}

func trustedByTrustSettings(roots []*x509.Certificate, trustList map[string]map[string]any, now time.Time) []*x509.Certificate {
	var trusted []*x509.Certificate
	for _, root := range roots {
		if now.Before(root.NotBefore) || now.After(root.NotAfter) {
			continue
		}
		sum := sha1.Sum(root.Raw) //nolint:gosec // lookup key only
		entry, ok := trustList[strings.ToUpper(hex.EncodeToString(sum[:]))]
		if !ok {
			continue
		}
		// `security add-trusted-cert -d` without a policy stores "always trust" as an entry
		// with no trustSettings key; `dump-trust-settings -d` shows it as 0 settings.
		var settings []any
		if value, present := entry["trustSettings"]; present {
			if settings, ok = value.([]any); !ok {
				continue
			}
		}
		switch sslTrustSettingsResult(settings) {
		case trustSettingsResultTrustRoot, trustSettingsResultTrustAsRoot:
			trusted = append(trusted, root)
		}
	}
	return trusted
}

// sslTrustSettingsResult reads a certificate's trust settings the way the Security
// framework does for a TLS server, as Go's crypto/x509 did before Go 1.18: an empty
// list trusts the certificate as a root for everything; otherwise the first entry that
// applies to SSL and carries a result other than unspecified decides. Entries for
// another policy, one host name or one application do not apply to osqueryd.
func sslTrustSettingsResult(settings []any) int {
	if len(settings) == 0 {
		return trustSettingsResultTrustRoot
	}
	for _, s := range settings {
		setting, ok := s.(map[string]any)
		if !ok {
			continue
		}
		if policy, ok := setting["kSecTrustSettingsPolicy"]; ok {
			if oid, ok := policy.([]byte); !ok || !bytes.Equal(oid, sslPolicyOID) {
				continue
			}
		}
		if _, ok := setting["kSecTrustSettingsPolicyString"]; ok {
			continue
		}
		if _, ok := setting["kSecTrustSettingsApplication"]; ok {
			continue
		}
		result := trustSettingsResultTrustRoot
		if value, ok := setting["kSecTrustSettingsResult"]; ok {
			result = plistInt(value)
		}
		if result != trustSettingsResultUnspecified {
			return result
		}
	}
	return trustSettingsResultUnspecified
}

func plistInt(value any) int {
	switch v := value.(type) {
	case uint64:
		return int(v) //nolint:gosec // small enum
	case int64:
		return int(v)
	default:
		return trustSettingsResultUnspecified
	}
}
