// OPENFRAME(agent-verify-server-tls): a stored --insecure must not turn off TLS verification in openframe mode, and osqueryd must get a CA bundle — openframe/docs/agent-verify-server-tls.md
package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v2"
)

func TestDropOpenframeInsecure(t *testing.T) {
	for _, tc := range []struct {
		name         string
		args         []string
		env          map[string]string
		wantInsecure bool
	}{
		{
			name:         "openframe mode drops the --insecure flag",
			args:         []string{"--openframe-mode", "--insecure"},
			wantInsecure: false,
		},
		{
			name:         "openframe mode drops ORBIT_INSECURE",
			args:         []string{"--openframe-mode"},
			env:          map[string]string{"ORBIT_INSECURE": "true"},
			wantInsecure: false,
		},
		{
			name:         "openframe mode keeps --insecure when development allows it",
			args:         []string{"--openframe-mode", "--insecure"},
			env:          map[string]string{openframeAllowInsecureEnvVar: "true"},
			wantInsecure: true,
		},
		{
			name:         "openframe mode drops --insecure when the development variable is false",
			args:         []string{"--openframe-mode", "--insecure"},
			env:          map[string]string{openframeAllowInsecureEnvVar: "false"},
			wantInsecure: false,
		},
		{
			name:         "openframe mode drops --insecure when the development variable is not a boolean",
			args:         []string{"--openframe-mode", "--insecure"},
			env:          map[string]string{openframeAllowInsecureEnvVar: "yes please"},
			wantInsecure: false,
		},
		{
			name:         "upstream mode keeps --insecure",
			args:         []string{"--insecure"},
			wantInsecure: true,
		},
		{
			name:         "openframe mode without --insecure stays verified",
			args:         []string{"--openframe-mode"},
			wantInsecure: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ORBIT_INSECURE", "")
			t.Setenv(openframeAllowInsecureEnvVar, "")
			for k, v := range tc.env {
				t.Setenv(k, v)
			}

			var gotInsecure bool
			app := &cli.App{
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "insecure", EnvVars: []string{"ORBIT_INSECURE"}},
					&cli.BoolFlag{Name: "openframe-mode"},
				},
				Action: func(c *cli.Context) error {
					if err := dropOpenframeInsecure(c); err != nil {
						return err
					}
					gotInsecure = c.Bool("insecure")
					return nil
				},
			}

			require.NoError(t, app.Run(append([]string{"orbit"}, tc.args...)))
			require.Equal(t, tc.wantInsecure, gotInsecure)
		})
	}
}

func stubOSTrustedRoots(t *testing.T, roots []*x509.Certificate, err error) {
	t.Helper()
	orig := openframeOSTrustedRoots
	openframeOSTrustedRoots = func() ([]*x509.Certificate, error) { return roots, err }
	t.Cleanup(func() { openframeOSTrustedRoots = orig })
}

func newSelfSignedCA(t *testing.T, commonName string) *x509.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: commonName},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return cert
}

func pemCertificates(t *testing.T, data []byte) []*x509.Certificate {
	t.Helper()
	var certs []*x509.Certificate
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			return certs
		}
		if block.Type == "CERTIFICATE" {
			cert, err := x509.ParseCertificate(block.Bytes)
			require.NoError(t, err)
			certs = append(certs, cert)
		}
	}
}

func TestOpenframeOsqueryCertPath(t *testing.T) {
	t.Run("fleet certificate is passed through and nothing is written", func(t *testing.T) {
		rootDir := t.TempDir()
		orig := openframeOSTrustedRoots
		openframeOSTrustedRoots = func() ([]*x509.Certificate, error) {
			t.Fatal("the OS trust store must not be read when --fleet-certificate is set")
			return nil, nil
		}
		t.Cleanup(func() { openframeOSTrustedRoots = orig })

		certPath, err := openframeOsqueryCertPath(rootDir, "/etc/openframe/local-ca.pem")

		require.NoError(t, err)
		require.Equal(t, "/etc/openframe/local-ca.pem", certPath)
		require.NoFileExists(t, filepath.Join(rootDir, "certs.pem"))
	})

	t.Run("roots the OS trusts are appended to the embedded bundle", func(t *testing.T) {
		rootDir := t.TempDir()
		proxyRoot := newSelfSignedCA(t, "TLS inspection proxy root")
		stubOSTrustedRoots(t, []*x509.Certificate{proxyRoot}, nil)

		certPath, err := openframeOsqueryCertPath(rootDir, "")

		require.NoError(t, err)
		written, err := os.ReadFile(certPath)
		require.NoError(t, err)
		require.True(t, bytes.HasPrefix(written, openframeOsqueryCerts), "the embedded bundle must come first, unchanged")
		certs := pemCertificates(t, written)
		require.Len(t, certs, len(pemCertificates(t, openframeOsqueryCerts))+1)
		require.Equal(t, proxyRoot.Raw, certs[len(certs)-1].Raw)
	})

	t.Run("an unreadable OS trust store still writes the embedded bundle", func(t *testing.T) {
		rootDir := t.TempDir()
		stubOSTrustedRoots(t, nil, errors.New("keychain locked"))

		certPath, err := openframeOsqueryCertPath(rootDir, "")

		require.NoError(t, err)
		written, err := os.ReadFile(certPath)
		require.NoError(t, err)
		require.Equal(t, openframeOsqueryCerts, written)
	})

	t.Run("embedded bundle is written to the root dir", func(t *testing.T) {
		rootDir := t.TempDir()
		stubOSTrustedRoots(t, nil, nil)
		require.NoError(t, os.WriteFile(filepath.Join(rootDir, "certs.pem"), []byte("stale"), 0o644))

		certPath, err := openframeOsqueryCertPath(rootDir, "")

		require.NoError(t, err)
		require.Equal(t, filepath.Join(rootDir, "certs.pem"), certPath)
		written, err := os.ReadFile(certPath)
		require.NoError(t, err)
		require.Equal(t, openframeOsqueryCerts, written)
	})

	t.Run("failed write returns the error and still the bundle path", func(t *testing.T) {
		rootDir := filepath.Join(t.TempDir(), "missing")
		stubOSTrustedRoots(t, nil, nil)

		certPath, err := openframeOsqueryCertPath(rootDir, "")

		require.ErrorContains(t, err, "write osquery certs")
		require.Equal(t, filepath.Join(rootDir, "certs.pem"), certPath)
	})
}

func TestAppendMissingRoots(t *testing.T) {
	bundled := pemCertificates(t, openframeOsqueryCerts)[0]
	proxyRoot := newSelfSignedCA(t, "TLS inspection proxy root")

	t.Run("no roots leaves a copy of the bundle", func(t *testing.T) {
		out, added := appendMissingRoots(openframeOsqueryCerts, nil)

		require.Zero(t, added)
		require.Equal(t, openframeOsqueryCerts, out)
		out[0] ^= 0xff
		require.NotEqual(t, out[0], openframeOsqueryCerts[0], "the embedded bundle must not share memory with the result")
	})

	t.Run("a root the bundle already holds is not added again", func(t *testing.T) {
		out, added := appendMissingRoots(openframeOsqueryCerts, []*x509.Certificate{bundled})

		require.Zero(t, added)
		require.Equal(t, openframeOsqueryCerts, out)
	})

	t.Run("a root listed twice is added once", func(t *testing.T) {
		out, added := appendMissingRoots(openframeOsqueryCerts, []*x509.Certificate{proxyRoot, proxyRoot})

		require.Equal(t, 1, added)
		require.Len(t, pemCertificates(t, out), len(pemCertificates(t, openframeOsqueryCerts))+1)
	})

	t.Run("a bundle without a final newline gets one before the added root", func(t *testing.T) {
		bundle := bytes.TrimRight(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: bundled.Raw}), "\n")

		out, added := appendMissingRoots(bundle, []*x509.Certificate{proxyRoot})

		require.Equal(t, 1, added)
		certs := pemCertificates(t, out)
		require.Len(t, certs, 2)
		require.Equal(t, bundled.Raw, certs[0].Raw)
		require.Equal(t, proxyRoot.Raw, certs[1].Raw)
	})
}

func newCertificate(t *testing.T, template, parent *x509.Certificate, parentKey *ecdsa.PrivateKey) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	if parent == nil {
		parent, parentKey = template, key
	}
	der, err := x509.CreateCertificate(rand.Reader, template, parent, &key.PublicKey, parentKey)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return cert, key
}

func TestIsSelfSignedCA(t *testing.T) {
	caTemplate := func(name string) *x509.Certificate {
		return &x509.Certificate{
			SerialNumber:          big.NewInt(1),
			Subject:               pkix.Name{CommonName: name},
			NotBefore:             time.Now().Add(-time.Hour),
			NotAfter:              time.Now().Add(time.Hour),
			IsCA:                  true,
			BasicConstraintsValid: true,
			KeyUsage:              x509.KeyUsageCertSign,
		}
	}
	root, rootKey := newCertificate(t, caTemplate("corporate root"), nil, nil)
	leaf, _ := newCertificate(t, &x509.Certificate{
		SerialNumber:          big.NewInt(2),
		Subject:               pkix.Name{CommonName: "wifi.example.com"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		BasicConstraintsValid: true,
	}, root, rootKey)
	selfSignedLeaf, _ := newCertificate(t, &x509.Certificate{
		SerialNumber:          big.NewInt(3),
		Subject:               pkix.Name{CommonName: "device identity"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		BasicConstraintsValid: true,
	}, nil, nil)
	sameNameTemplate := caTemplate("corporate root")
	sameNameTemplate.AuthorityKeyId = root.SubjectKeyId
	sameNameOtherKey, _ := newCertificate(t, sameNameTemplate, root, rootKey)

	require.True(t, isSelfSignedCA(root))
	require.False(t, isSelfSignedCA(leaf), "a certificate issued by a CA is not a root")
	require.False(t, isSelfSignedCA(selfSignedLeaf), "a self-signed certificate that is not a CA cannot anchor a chain")
	require.False(t, isSelfSignedCA(sameNameOtherKey), "subject equal to issuer is not enough: the authority key must be its own")
	for _, bundled := range pemCertificates(t, openframeOsqueryCerts) {
		require.True(t, isSelfSignedCA(bundled), "every Mozilla root is a self-signed CA, SHA-1 self-signatures included: %s", bundled.Subject)
	}
}

func TestTrustedForTLSServers(t *testing.T) {
	untrusted := newSelfSignedCA(t, "root no trust store holds")

	require.Empty(t, trustedForTLSServers([]*x509.Certificate{untrusted}), "a root the OS does not trust must not reach osqueryd")
}

func TestOSTrustedRoots(t *testing.T) {
	roots, err := osTrustedRoots()
	require.NoError(t, err)

	if runtime.GOOS == "windows" {
		require.NotEmpty(t, roots, "the Windows ROOT store always holds trusted roots")
	}
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		require.Empty(t, roots)
	}
	for _, root := range roots {
		require.True(t, isSelfSignedCA(root), "%s", root.Subject)
		if runtime.GOOS == "windows" {
			require.NotEmpty(t, trustedForTLSServers([]*x509.Certificate{root}), "%s", root.Subject)
		}
	}
}

func TestOrbitActionUsesOpenframeTLSHelpers(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "orbit.go", nil, 0)
	require.NoError(t, err)
	action := findFuncDecl(file, "orbitAction")
	require.NotNil(t, action, "orbitAction not found in orbit.go")

	drop := firstCallPos(action.Body, func(call *ast.CallExpr) bool { return isCallTo(call, "dropOpenframeInsecure") })
	insecureRead := firstCallPos(action.Body, isInsecureRead)
	require.True(t, drop.IsValid(), "orbitAction must call dropOpenframeInsecure")
	require.True(t, insecureRead.IsValid(), "orbitAction no longer reads --insecure")
	require.Less(t, int(drop), int(insecureRead), "dropOpenframeInsecure must run before orbitAction first reads --insecure")

	certBlock := blockAssigningFrom(action.Body, "openframeOsqueryCertPath")
	require.NotNil(t, certBlock, "orbitAction must call openframeOsqueryCertPath")
	require.True(t, containsStringLit(certBlock, `"--tls_server_certs"`), "the openframeOsqueryCertPath result must reach --tls_server_certs")
}

func findFuncDecl(file *ast.File, name string) *ast.FuncDecl {
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == name {
			return fn
		}
	}
	return nil
}

func firstCallPos(root ast.Node, match func(*ast.CallExpr) bool) token.Pos {
	first := token.NoPos
	ast.Inspect(root, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if ok && match(call) && (!first.IsValid() || call.Pos() < first) {
			first = call.Pos()
		}
		return true
	})
	return first
}

func isCallTo(call *ast.CallExpr, name string) bool {
	ident, ok := call.Fun.(*ast.Ident)
	return ok && ident.Name == name
}

func isInsecureRead(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Bool" || len(call.Args) != 1 {
		return false
	}
	lit, ok := call.Args[0].(*ast.BasicLit)
	return ok && lit.Value == `"insecure"`
}

func blockAssigningFrom(root ast.Node, funcName string) *ast.BlockStmt {
	var found *ast.BlockStmt
	ast.Inspect(root, func(n ast.Node) bool {
		block, ok := n.(*ast.BlockStmt)
		if !ok {
			return true
		}
		for _, stmt := range block.List {
			assign, ok := stmt.(*ast.AssignStmt)
			if !ok || len(assign.Rhs) != 1 {
				continue
			}
			if call, ok := assign.Rhs[0].(*ast.CallExpr); ok && isCallTo(call, funcName) {
				found = block
			}
		}
		return true
	})
	return found
}

func containsStringLit(root ast.Node, value string) bool {
	found := false
	ast.Inspect(root, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Value == value {
			found = true
		}
		return !found
	})
	return found
}

func TestOpenframeOsqueryCertsMatchPackaging(t *testing.T) {
	packagingCerts, err := os.ReadFile(filepath.Join("..", "..", "pkg", "packaging", "certs.pem"))
	require.NoError(t, err)

	require.Equal(t, packagingCerts, openframeOsqueryCerts, "copy orbit/pkg/packaging/certs.pem to orbit/cmd/orbit/openframe_certs.pem")
}
