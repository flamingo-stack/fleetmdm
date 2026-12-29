// OPENFRAME(windows-wstep)
package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/WatchBeam/clock"
	"github.com/fleetdm/fleet/v4/server"
	"github.com/fleetdm/fleet/v4/server/config"
	"github.com/fleetdm/fleet/v4/server/datastore/mysql"
	"github.com/fleetdm/fleet/v4/server/datastore/mysql/mysqltest"
	"github.com/fleetdm/fleet/v4/server/mdm"
	microsoft_mdm "github.com/fleetdm/fleet/v4/server/mdm/microsoft"
	"github.com/fleetdm/fleet/v4/server/platform/mysql/testing_utils"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

const openframeTestTenantKMSKey = "projects/p/locations/l/keyRings/tenant-secrets/cryptoKeys/{tenantId}"

func TestOpenframeNewWSTEPPair(t *testing.T) {
	certPEM, keyPEM, err := microsoft_mdm.OpenframeNewWSTEPPair()
	require.NoError(t, err)

	cfg := config.MDMConfig{
		WindowsWSTEPIdentityCertBytes: string(certPEM),
		WindowsWSTEPIdentityKeyBytes:  string(keyPEM),
	}
	require.True(t, cfg.IsMicrosoftWSTEPSet())
	_, _, _, err = cfg.MicrosoftWSTEP()
	require.NoError(t, err, "Fleet accepts the generated pair")

	key, err := server.DecodePrivateKeyPEM(keyPEM)
	require.NoError(t, err, "the WSTEP signer reads the key as PKCS#1")
	require.Equal(t, microsoft_mdm.OpenframeWSTEPKeyBits, key.N.BitLen())

	block, _ := pem.Decode(certPEM)
	require.NotNil(t, block)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	require.True(t, cert.IsCA)
	require.NotZero(t, cert.KeyUsage&x509.KeyUsageCertSign)
	require.True(t, cert.NotAfter.After(time.Now().Add(9*365*24*time.Hour)))

	otherCert, _, err := microsoft_mdm.OpenframeNewWSTEPPair()
	require.NoError(t, err)
	require.NotEqual(t, certPEM, otherCert)
}

func TestOpenframeCheckWindowsWSTEP(t *testing.T) {
	certPEM, keyPEM, err := microsoft_mdm.OpenframeNewWSTEPPair()
	require.NoError(t, err)

	cfg := config.FleetConfig{}
	cfg.Openframe.TenantKMSKey = openframeTestTenantKMSKey
	require.NoError(t, openframeCheckWindowsWSTEP(&cfg), "the server private key is not needed")

	cfg.MDM.WindowsWSTEPIdentityCertBytes = string(certPEM)
	cfg.MDM.WindowsWSTEPIdentityKeyBytes = string(keyPEM)
	require.ErrorContains(t, openframeCheckWindowsWSTEP(&cfg), "unset the configured WSTEP certificate and key")

	cfg = config.FleetConfig{}
	cfg.Server.PrivateKey = "a-server-private-key-of-32-bytes"
	require.ErrorContains(t, openframeCheckWindowsWSTEP(&cfg), "needs FLEET_OPENFRAME_TENANT_KMS_KEY")
}

func TestOpenframeUseTenantKMSKeys(t *testing.T) {
	const dbName = "openframe_tenant_kms_keys_boot"
	ds := mysqltest.CreateNamedMySQLDS(t, dbName)
	ctx := t.Context()
	require.NoError(t, ds.MigrateOpenframe(ctx))
	logger := slog.New(slog.DiscardHandler)
	uuidA, uuidB := uuid.NewString(), uuid.NewString()
	teamA, err := ds.EnsureOpenframeTeamID(ctx, uuidA)
	require.NoError(t, err)
	teamB, err := ds.EnsureOpenframeTeamID(ctx, uuidB)
	require.NoError(t, err)
	keyOf := func(tenantUUID string) string {
		return strings.Replace(openframeTestTenantKMSKey, "{tenantId}", tenantUUID, 1)
	}
	server := func(t *testing.T, fake *openframeFakeKMSServer) *mysql.Datastore {
		cfg := config.FleetConfig{Mysql: config.MysqlConfig{
			Address: testing_utils.TestAddress, Username: testing_utils.TestUsername, Password: testing_utils.TestPassword, Database: dbName,
		}}
		cfg.Openframe.TenantKMSKey = openframeTestTenantKMSKey
		ds, err := mysql.New(cfg.Mysql, clock.C, mysql.WithFleetConfig(&cfg))
		require.NoError(t, err)
		t.Cleanup(func() { _ = ds.Close() })
		require.NoError(t, openframeUseTenantKMSKeys(ctx, &cfg, ds, logger, openframeFakeKMSOptions(t, fake)...))
		return ds
	}

	first := server(t, &openframeFakeKMSServer{})
	certA, keyA, err := first.OpenframeLoadWindowsWSTEP(ctx, teamA, microsoft_mdm.OpenframeNewWSTEPPair)
	require.NoError(t, err)
	certB, keyB, err := first.OpenframeLoadWindowsWSTEP(ctx, teamB, microsoft_mdm.OpenframeNewWSTEPPair)
	require.NoError(t, err)

	var kmsKeyNames []string
	mysqltest.ExecAdhocSQL(t, ds, func(q sqlx.ExtContext) error {
		return sqlx.SelectContext(ctx, q, &kmsKeyNames, `SELECT kms_key_name FROM openframe_windows_wstep`)
	})
	require.ElementsMatch(t, []string{keyOf(uuidA), keyOf(uuidB)}, kmsKeyNames)

	second := server(t, &openframeFakeKMSServer{denied: map[string]bool{keyOf(uuidB): true}})
	gotCert, gotKey, err := second.OpenframeGetWindowsWSTEP(ctx, teamA)
	require.NoError(t, err)
	require.Equal(t, certA, gotCert)
	require.Equal(t, keyA, gotKey)
	_, _, err = second.OpenframeGetWindowsWSTEP(ctx, teamB)
	require.Error(t, err)

	certificate, err := tls.X509KeyPair(gotCert, gotKey)
	require.NoError(t, err)
	escrowed, err := microsoft_mdm.Encrypt("recovery-key", certificate.Leaf)
	require.NoError(t, err)
	plain, err := mdm.DecryptBase64CMS(escrowed, certificate.Leaf, certificate.PrivateKey)
	require.NoError(t, err)
	require.Equal(t, "recovery-key", string(plain))
	require.NotEqual(t, certA, certB)
	require.NotEqual(t, keyA, keyB)
}
