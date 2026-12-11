// OPENFRAME(agent-verify-server-tls): candidate roots for the osquery CA bundle from the Windows ROOT store, kept when CryptoAPI trusts them for TLS servers — openframe/docs/agent-verify-server-tls.md
package main

import (
	"crypto/x509"
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

const cryptENotFound = syscall.Errno(0x80092004)

func osTrustStoreCandidates() ([]*x509.Certificate, error) {
	storeName, err := syscall.UTF16PtrFromString("ROOT")
	if err != nil {
		return nil, err
	}
	store, err := syscall.CertOpenSystemStore(0, storeName)
	if err != nil {
		return nil, fmt.Errorf("open the ROOT store: %w", err)
	}
	defer syscall.CertCloseStore(store, 0) //nolint:errcheck

	var certs []*x509.Certificate
	var ctx *syscall.CertContext
	for {
		ctx, err = syscall.CertEnumCertificatesInStore(store, ctx)
		if ctx == nil {
			if errors.Is(err, cryptENotFound) {
				return certs, nil
			}
			return nil, fmt.Errorf("read the ROOT store: %w", err)
		}
		der := unsafe.Slice(ctx.EncodedCert, ctx.Length)
		if cert, err := x509.ParseCertificate(append([]byte(nil), der...)); err == nil {
			certs = append(certs, cert)
		}
	}
}

func osTrustedForTLSServers(roots []*x509.Certificate) ([]*x509.Certificate, error) {
	return trustedForTLSServers(roots), nil
}
