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

	cfg = config.FleetConfig{}
	cfg.Server.PrivateKeyKMSKey = openframeTestKMSKeyName
	require.NoError(t, openframeCheckWindowsWSTEP(&cfg), "the server key's Cloud KMS key is enough")

	cfg.MDM.WindowsWSTEPIdentityCertBytes = string(certPEM)
	cfg.MDM.WindowsWSTEPIdentityKeyBytes = string(keyPEM)
	require.ErrorContains(t, openframeCheckWindowsWSTEP(&cfg), "unset the configured WSTEP certificate and key")

	cfg = config.FleetConfig{}
	cfg.Server.PrivateKey = "a-server-private-key-of-32-bytes"
	require.ErrorContains(t, openframeCheckWindowsWSTEP(&cfg), "needs FLEET_SERVER_PRIVATE_KEY_KMS_KEY or FLEET_OPENFRAME_TENANT_KMS_KEY")
}

func TestOpenframeWindowsWSTEPKMSKey(t *testing.T) {
	cfg := config.FleetConfig{}
	require.Empty(t, openframeWindowsWSTEPKMSKey(&cfg))
	cfg.Server.PrivateKeyKMSKey = openframeTestKMSKeyName
	require.Equal(t, openframeTestKMSKeyName, openframeWindowsWSTEPKMSKey(&cfg))
	cfg.Openframe.TenantKMSKey = openframeTestTenantKMSKey
	require.Equal(t, openframeTestTenantKMSKey, openframeWindowsWSTEPKMSKey(&cfg), "the setting wins over the server key's Cloud KMS key")
}

func TestOpenframeStartWithOwnKMSKey(t *testing.T) {
	const dbName = "openframe_own_kms_key_boot"
	ds := mysqltest.CreateNamedMySQLDS(t, dbName)
	ctx := t.Context()
	require.NoError(t, ds.MigrateOpenframe(ctx))
	teamA, err := ds.EnsureOpenframeTeamID(ctx, uuid.NewString())
	require.NoError(t, err)
	teamB, err := ds.EnsureOpenframeTeamID(ctx, uuid.NewString())
	require.NoError(t, err)

	start := func(t *testing.T, kmsKey string, denied ...string) (*mysql.Datastore, string, []error) {
		fake := &openframeFakeKMSServer{denied: map[string]bool{}}
		for _, name := range denied {
			fake.denied[name] = true
		}
		kmsOpts := openframeFakeKMSOptions(t, fake)
		cfg := config.FleetConfig{Mysql: config.MysqlConfig{
			Address: testing_utils.TestAddress, Username: testing_utils.TestUsername, Password: testing_utils.TestPassword, Database: dbName,
		}}
		cfg.Server.PrivateKeyKMSKey = kmsKey
		logger := slog.New(slog.DiscardHandler)
		var fatal []error
		cfg.Server.PrivateKey = openframeServerPrivateKeyFromKMS(ctx, cfg, logger, func(err error, _ string) { fatal = append(fatal, err) }, kmsOpts...)
		if len(fatal) > 0 {
			return nil, "", fatal
		}
		cfg.Server.ValidatePrivateKeyLength(func(err error, _ string) { fatal = append(fatal, err) })
		require.NoError(t, openframeCheckWindowsWSTEP(&cfg))
		server, err := mysql.New(cfg.Mysql, clock.C, mysql.WithFleetConfig(&cfg))
		require.NoError(t, err)
		t.Cleanup(func() { _ = server.Close() })
		require.NoError(t, openframeUseTenantKMSKeys(ctx, &cfg, server, logger, kmsOpts...))
		return server, cfg.Server.PrivateKey, fatal
	}

	first, serverKey, fatal := start(t, openframeTestKMSKeyName)
	require.Empty(t, fatal)
	require.NotEmpty(t, serverKey)
	_, keyA, err := first.OpenframeLoadWindowsWSTEP(ctx, teamA, microsoft_mdm.OpenframeNewWSTEPPair)
	require.NoError(t, err)

	second, serverKey, fatal := start(t, openframeTestOtherKMSKeyName, openframeTestKMSKeyName)
	require.Empty(t, fatal, "a server that can open no stored wrap starts")
	require.Empty(t, serverKey)
	_, keyB, err := second.OpenframeLoadWindowsWSTEP(ctx, teamB, microsoft_mdm.OpenframeNewWSTEPPair)
	require.NoError(t, err, "and serves a new tenant")
	_, _, err = second.OpenframeGetWindowsWSTEP(ctx, teamA)
	require.Error(t, err)

	var kmsKeyNames []string
	mysqltest.ExecAdhocSQL(t, ds, func(q sqlx.ExtContext) error {
		return sqlx.SelectContext(ctx, q, &kmsKeyNames, `SELECT kms_key_name FROM openframe_windows_wstep ORDER BY team_id`)
	})
	require.Equal(t, []string{openframeTestKMSKeyName, openframeTestOtherKMSKeyName}, kmsKeyNames)

	again, _, fatal := start(t, openframeTestKMSKeyName, openframeTestOtherKMSKeyName)
	require.Empty(t, fatal)
	_, got, err := again.OpenframeGetWindowsWSTEP(ctx, teamA)
	require.NoError(t, err)
	require.Equal(t, keyA, got)
	_, _, err = again.OpenframeGetWindowsWSTEP(ctx, teamB)
	require.Error(t, err)
	again, _, fatal = start(t, openframeTestOtherKMSKeyName, openframeTestKMSKeyName)
	require.Empty(t, fatal)
	_, got, err = again.OpenframeGetWindowsWSTEP(ctx, teamB)
	require.NoError(t, err)
	require.Equal(t, keyB, got)

	_, _, fatal = start(t, openframeTestKMSKeyName, openframeTestKMSKeyName)
	require.Len(t, fatal, 1, "a server that can't unwrap its own wrap refuses to start")
	require.ErrorContains(t, fatal[0], "unwrapping server private key with "+openframeTestKMSKeyName)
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
