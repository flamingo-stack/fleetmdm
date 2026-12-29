// OPENFRAME(windows-wstep)
package mysql

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/test"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

const openframeTestTenantKeyTemplate = "projects/p/locations/l/keyRings/tenant-secrets/cryptoKeys/{tenantId}"

func openframeTestTenantKey(tenantUUID string) string {
	return strings.Replace(openframeTestTenantKeyTemplate, "{tenantId}", tenantUUID, 1)
}

// openframeTestServer is another Fleet server on the same database: no pair in memory yet.
func openframeTestServer(ds *Datastore, wrapper OpenframeKeyWrapper, serverPrivateKey string) *Datastore {
	server := &Datastore{
		primary: ds.primary, replica: ds.replica, logger: ds.logger, clock: ds.clock,
		stmtCache: make(map[string]*sqlx.Stmt), serverPrivateKey: serverPrivateKey,
	}
	if wrapper != nil {
		server.WithOpenframeTenantKeys(wrapper, openframeTestTenantKeyTemplate)
	}
	return server
}

type openframeCorruptingKeyWrapper struct{ openframeFakeKeyWrapper }

func (w *openframeCorruptingKeyWrapper) Decrypt(ctx context.Context, keyName string, ciphertext, aad []byte) ([]byte, error) {
	plain, err := w.openframeFakeKeyWrapper.Decrypt(ctx, keyName, ciphertext, aad)
	return append(plain, '!'), err
}

func openframeFakeWSTEPPair(calls *atomic.Int32) func() ([]byte, []byte, error) {
	return func() ([]byte, []byte, error) {
		n := calls.Add(1)
		return fmt.Appendf(nil, "cert-%d", n), fmt.Appendf(nil, "key-%d", n), nil
	}
}

func TestOpenframeLoadWindowsWSTEP(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := t.Context()
	require.NoError(t, ds.MigrateOpenframe(ctx))
	uuidA, uuidB := uuid.NewString(), uuid.NewString()
	teamA, err := ds.EnsureOpenframeTeamID(ctx, uuidA)
	require.NoError(t, err)
	teamB, err := ds.EnsureOpenframeTeamID(ctx, uuidB)
	require.NoError(t, err)

	windowsHost := func(t *testing.T, teamID uint, name string) *fleet.Host {
		h := test.NewHost(t, ds, name, "", name+"-key", name+"-uuid", time.Now())
		ExecAdhocSQL(t, ds, func(q sqlx.ExtContext) error {
			_, err := q.ExecContext(ctx, `UPDATE hosts SET platform = 'windows', team_id = ? WHERE id = ?`, teamID, h.ID)
			return err
		})
		h.TeamID = &teamID
		return h
	}
	enroll := func(t *testing.T, h *fleet.Host) {
		ExecAdhocSQL(t, ds, func(q sqlx.ExtContext) error {
			_, err := q.ExecContext(ctx, `
				INSERT INTO mdm_windows_enrollments (mdm_device_id, mdm_hardware_id, device_state, device_type, device_name,
					enroll_type, enroll_user_id, enroll_proto_version, enroll_client_version, host_uuid, team_id)
				VALUES (?, ?, 'enrolled', 'CIMClient_Windows', 'pc', 'ProgrammaticEnrollment', '', '5.0', '10.0', ?, ?)`,
				h.UUID+"-dev", h.UUID+"-hw", h.UUID, h.TeamID)
			return err
		})
	}
	reset := func(t *testing.T) (*Datastore, *openframeFakeKeyWrapper) {
		TruncateTables(t, ds, "openframe_windows_wstep", "mdm_config_assets", "mdm_windows_enrollments", "host_disk_encryption_keys")
		wrapper := &openframeFakeKeyWrapper{denied: map[string]bool{}}
		return openframeTestServer(ds, wrapper, ""), wrapper
	}
	storeWithServerKey := func(t *testing.T, teamID uint, cert, key string) {
		certName, keyName := openframeWindowsWSTEPAssetNames(teamID)
		require.NoError(t, ds.InsertMDMConfigAssets(ctx, []fleet.MDMConfigAsset{
			{Name: certName, Value: []byte(cert)},
			{Name: keyName, Value: []byte(key)},
		}, nil))
	}
	storedRow := func(t *testing.T, teamID uint) openframeWindowsWSTEPRow {
		var row openframeWindowsWSTEPRow
		require.NoError(t, sqlx.GetContext(ctx, ds.writer(ctx), &row,
			`SELECT certificate, kms_key_name, wrapped_key FROM openframe_windows_wstep WHERE team_id = ?`, teamID))
		return row
	}
	count := func(t *testing.T, query string, args ...any) int {
		var n int
		require.NoError(t, sqlx.GetContext(ctx, ds.writer(ctx), &n, query, args...))
		return n
	}
	noNewPair := func() ([]byte, []byte, error) {
		return nil, nil, errors.New("a stored pair must not be generated again")
	}

	t.Run("each tenant generates once, wrapped with the key its uuid names, without a server private key", func(t *testing.T) {
		server, wrapper := reset(t)
		var calls atomic.Int32

		certA, keyA, err := server.OpenframeLoadWindowsWSTEP(ctx, teamA, openframeFakeWSTEPPair(&calls))
		require.NoError(t, err)
		certB, keyB, err := server.OpenframeLoadWindowsWSTEP(ctx, teamB, openframeFakeWSTEPPair(&calls))
		require.NoError(t, err)
		require.NotEqual(t, certA, certB)
		require.NotEqual(t, keyA, keyB)

		require.Equal(t, openframeWindowsWSTEPRow{
			Certificate: certA, KMSKeyName: openframeTestTenantKey(uuidA),
			WrappedKey: append(openframeFakeWrapPrefix(openframeTestTenantKey(uuidA), "openframe/fleet/windows-wstep/v1/"+uuidA), keyA...),
		}, storedRow(t, teamA))
		require.Equal(t, openframeTestTenantKey(uuidB), storedRow(t, teamB).KMSKeyName)
		require.Zero(t, count(t, `SELECT COUNT(*) FROM mdm_config_assets`))

		decrypts := wrapper.decrypts.Load()
		again, keyAgain, err := server.OpenframeLoadWindowsWSTEP(ctx, teamA, noNewPair)
		require.NoError(t, err)
		require.Equal(t, certA, again)
		require.Equal(t, keyA, keyAgain)
		_, _, err = server.OpenframeGetWindowsWSTEP(ctx, teamA)
		require.NoError(t, err)
		require.Equal(t, decrypts, wrapper.decrypts.Load(), "a server unwraps a tenant's key once")
	})

	t.Run("another server reads the same pair with one decrypt", func(t *testing.T) {
		server, _ := reset(t)
		var calls atomic.Int32
		cert, key, err := server.OpenframeLoadWindowsWSTEP(ctx, teamA, openframeFakeWSTEPPair(&calls))
		require.NoError(t, err)

		wrapper := &openframeFakeKeyWrapper{}
		other := openframeTestServer(ds, wrapper, "")
		var wg sync.WaitGroup
		for range 10 {
			wg.Go(func() {
				gotCert, gotKey, err := other.OpenframeGetWindowsWSTEP(ctx, teamA)
				require.NoError(t, err)
				require.Equal(t, cert, gotCert)
				require.Equal(t, key, gotKey)
			})
		}
		wg.Wait()
		require.EqualValues(t, 1, wrapper.decrypts.Load())
	})

	t.Run("a denied key fails only its tenant and never generates", func(t *testing.T) {
		server, _ := reset(t)
		var calls atomic.Int32
		_, _, err := server.OpenframeLoadWindowsWSTEP(ctx, teamA, openframeFakeWSTEPPair(&calls))
		require.NoError(t, err)
		_, keyB, err := server.OpenframeLoadWindowsWSTEP(ctx, teamB, openframeFakeWSTEPPair(&calls))
		require.NoError(t, err)

		wrapper := &openframeFakeKeyWrapper{denied: map[string]bool{openframeTestTenantKey(uuidA): true}}
		other := openframeTestServer(ds, wrapper, "")
		_, _, err = other.OpenframeLoadWindowsWSTEP(ctx, teamA, noNewPair)
		require.ErrorContains(t, err, "permission denied on "+openframeTestTenantKey(uuidA))
		require.False(t, fleet.IsNotFound(err))
		_, gotB, err := other.OpenframeGetWindowsWSTEP(ctx, teamB)
		require.NoError(t, err)
		require.Equal(t, keyB, gotB)

		wrapper.denied = nil
		_, _, err = other.OpenframeGetWindowsWSTEP(ctx, teamA)
		require.NoError(t, err, "the failure is not kept once the grant is there")
	})

	t.Run("servers with their own Cloud KMS keys serve only their own tenants", func(t *testing.T) {
		reset(t)
		const keyA, keyB = "projects/p/locations/l/keyRings/fleet/cryptoKeys/a", "projects/p/locations/l/keyRings/fleet/cryptoKeys/b"
		serverOf := func(own, other string) *Datastore {
			server := openframeTestServer(ds, nil, "")
			server.WithOpenframeTenantKeys(&openframeFakeKeyWrapper{denied: map[string]bool{other: true}}, own)
			return server
		}
		var calls atomic.Int32
		_, pairA, err := serverOf(keyA, keyB).OpenframeLoadWindowsWSTEP(ctx, teamA, openframeFakeWSTEPPair(&calls))
		require.NoError(t, err)
		_, pairB, err := serverOf(keyB, keyA).OpenframeLoadWindowsWSTEP(ctx, teamB, openframeFakeWSTEPPair(&calls))
		require.NoError(t, err)
		require.Equal(t, keyA, storedRow(t, teamA).KMSKeyName)
		require.Equal(t, append(openframeFakeWrapPrefix(keyA, "openframe/fleet/windows-wstep/v1/"+uuidA), pairA...), storedRow(t, teamA).WrappedKey)
		require.Equal(t, keyB, storedRow(t, teamB).KMSKeyName)

		serverA, serverB := serverOf(keyA, keyB), serverOf(keyB, keyA)
		_, _, err = serverA.OpenframeLoadWindowsWSTEP(ctx, teamB, noNewPair)
		require.ErrorContains(t, err, "permission denied on "+keyB)
		_, _, err = serverB.OpenframeLoadWindowsWSTEP(ctx, teamA, noNewPair)
		require.ErrorContains(t, err, "permission denied on "+keyA)

		_, got, err := serverA.OpenframeGetWindowsWSTEP(ctx, teamA)
		require.NoError(t, err)
		require.Equal(t, pairA, got)
		_, got, err = serverB.OpenframeGetWindowsWSTEP(ctx, teamB)
		require.NoError(t, err)
		require.Equal(t, pairB, got)
	})

	t.Run("a new pair is not stored when its key can't be wrapped and read back", func(t *testing.T) {
		server, wrapper := reset(t)
		wrapper.denied[openframeTestTenantKey(uuidA)] = true
		var calls atomic.Int32
		_, _, err := server.OpenframeLoadWindowsWSTEP(ctx, teamA, openframeFakeWSTEPPair(&calls))
		require.ErrorContains(t, err, "permission denied")

		corrupting := openframeTestServer(ds, &openframeCorruptingKeyWrapper{}, "")
		_, _, err = corrupting.OpenframeLoadWindowsWSTEP(ctx, teamA, openframeFakeWSTEPPair(&calls))
		require.ErrorContains(t, err, "reads back different")
		require.Zero(t, count(t, `SELECT COUNT(*) FROM openframe_windows_wstep`))
	})

	t.Run("a tenant's wrapped key is not accepted for another tenant", func(t *testing.T) {
		server, _ := reset(t)
		var calls atomic.Int32
		_, _, err := server.OpenframeLoadWindowsWSTEP(ctx, teamA, openframeFakeWSTEPPair(&calls))
		require.NoError(t, err)
		_, err = ds.writer(ctx).ExecContext(ctx, `UPDATE openframe_windows_wstep SET team_id = ? WHERE team_id = ?`, teamB, teamA)
		require.NoError(t, err)

		_, _, err = openframeTestServer(ds, &openframeFakeKeyWrapper{}, "").OpenframeGetWindowsWSTEP(ctx, teamB)
		require.ErrorContains(t, err, "unwrapping team")
	})

	t.Run("a pair encrypted with the server private key moves on first use", func(t *testing.T) {
		_, wrapper := reset(t)
		storeWithServerKey(t, teamA, "old-cert-a", "old-key-a")
		storeWithServerKey(t, teamB, "old-cert-b", "old-key-b")
		require.NoError(t, ds.DeleteMDMConfigAssetsByName(ctx, []fleet.MDMAssetName{fleet.MDMAssetName(fmt.Sprintf("openframe_windows_wstep_key/%d", teamA))}))
		_, keyName := openframeWindowsWSTEPAssetNames(teamA)
		require.NoError(t, ds.InsertMDMConfigAssets(ctx, []fleet.MDMConfigAsset{{Name: keyName, Value: []byte("old-key-a")}}, nil))
		enroll(t, windowsHost(t, teamA, "openframe-wstep-moved-a"))
		server := openframeTestServer(ds, wrapper, ds.serverPrivateKey)
		remaining, err := server.OpenframeServerKeyWindowsWSTEPCount(ctx)
		require.NoError(t, err)
		require.Equal(t, 2, remaining)

		cert, key, err := server.OpenframeLoadWindowsWSTEP(ctx, teamA, noNewPair)
		require.NoError(t, err)
		require.Equal(t, "old-cert-a", string(cert))
		require.Equal(t, "old-key-a", string(key))

		require.Zero(t, count(t, `SELECT COUNT(*) FROM mdm_config_assets WHERE name LIKE CONCAT('openframe\_windows\_wstep\_%/', ?)`, teamA),
			"no copy stays under the server private key, soft-deleted ones included")
		remaining, err = server.OpenframeServerKeyWindowsWSTEPCount(ctx)
		require.NoError(t, err)
		require.Equal(t, 1, remaining, "tenant B's pair waits for its own first use")

		cert, key, err = openframeTestServer(ds, wrapper, "").OpenframeGetWindowsWSTEP(ctx, teamA)
		require.NoError(t, err)
		require.Equal(t, "old-cert-a", string(cert))
		require.Equal(t, "old-key-a", string(key))
	})

	t.Run("servers moving a pair at once agree on it", func(t *testing.T) {
		_, wrapper := reset(t)
		storeWithServerKey(t, teamA, "old-cert", "old-key")
		enroll(t, windowsHost(t, teamA, "openframe-wstep-moved-at-once"))
		var wg sync.WaitGroup
		for range 7 {
			server := openframeTestServer(ds, wrapper, ds.serverPrivateKey)
			wg.Go(func() {
				cert, key, err := server.OpenframeLoadWindowsWSTEP(ctx, teamA, noNewPair)
				require.NoError(t, err)
				require.Equal(t, "old-cert", string(cert))
				require.Equal(t, "old-key", string(key))
			})
		}
		wg.Wait()
		require.Equal(t, 1, count(t, `SELECT COUNT(*) FROM openframe_windows_wstep`))
	})

	t.Run("a pair that can't move stays where it is", func(t *testing.T) {
		_, wrapper := reset(t)
		storeWithServerKey(t, teamA, "old-cert", "old-key")
		wrapper.denied[openframeTestTenantKey(uuidA)] = true

		_, _, err := openframeTestServer(ds, wrapper, ds.serverPrivateKey).OpenframeLoadWindowsWSTEP(ctx, teamA, noNewPair)
		require.ErrorContains(t, err, "permission denied")
		_, _, err = openframeTestServer(ds, &openframeCorruptingKeyWrapper{}, ds.serverPrivateKey).OpenframeLoadWindowsWSTEP(ctx, teamA, noNewPair)
		require.ErrorContains(t, err, "reads back different")
		_, _, err = openframeTestServer(ds, &openframeFakeKeyWrapper{}, "").OpenframeLoadWindowsWSTEP(ctx, teamA, noNewPair)
		require.ErrorContains(t, err, "still encrypted with the server private key")

		require.Zero(t, count(t, `SELECT COUNT(*) FROM openframe_windows_wstep`))
		_, key, err := ds.OpenframeGetWindowsWSTEP(ctx, teamA)
		require.NoError(t, err, "a server without a Cloud KMS key still reads it")
		require.Equal(t, "old-key", string(key))
	})

	t.Run("a server without a Cloud KMS key never generates", func(t *testing.T) {
		reset(t)
		_, _, err := ds.OpenframeLoadWindowsWSTEP(ctx, teamA, noNewPair)
		require.ErrorContains(t, err, "a Cloud KMS key is required")
	})

	t.Run("a team without a tenant uuid has no key", func(t *testing.T) {
		server, _ := reset(t)
		team, err := ds.NewTeam(ctx, &fleet.Team{Name: "openframe-wstep-no-uuid"})
		require.NoError(t, err)
		var calls atomic.Int32
		_, _, err = server.OpenframeLoadWindowsWSTEP(ctx, team.ID, openframeFakeWSTEPPair(&calls))
		require.ErrorContains(t, err, "no valid tenant uuid")
	})

	t.Run("get never generates", func(t *testing.T) {
		server, _ := reset(t)
		_, _, err := server.OpenframeGetWindowsWSTEP(ctx, teamA)
		require.True(t, fleet.IsNotFound(err))
	})

	t.Run("concurrent first enrollments of a tenant agree on one pair", func(t *testing.T) {
		_, wrapper := reset(t)
		var calls atomic.Int32
		const starts = 7
		certs := make([]string, starts)
		var wg sync.WaitGroup
		for i := range starts {
			server := openframeTestServer(ds, wrapper, "")
			wg.Go(func() {
				cert, _, err := server.OpenframeLoadWindowsWSTEP(ctx, teamA, openframeFakeWSTEPPair(&calls))
				require.NoError(t, err)
				certs[i] = string(cert)
			})
		}
		wg.Wait()
		for _, c := range certs {
			require.Equal(t, certs[0], c)
		}
	})

	t.Run("refuses a new pair over the tenant's enrolled devices, not another tenant's", func(t *testing.T) {
		server, _ := reset(t)
		enroll(t, windowsHost(t, teamA, "openframe-wstep-enrolled-a"))
		var calls atomic.Int32

		_, _, err := server.OpenframeLoadWindowsWSTEP(ctx, teamA, openframeFakeWSTEPPair(&calls))
		require.ErrorContains(t, err, "already enrolled")
		require.Zero(t, calls.Load())
		_, _, err = server.OpenframeGetWindowsWSTEP(ctx, teamA)
		require.True(t, fleet.IsNotFound(err), "nothing is stored")

		_, _, err = server.OpenframeLoadWindowsWSTEP(ctx, teamB, openframeFakeWSTEPPair(&calls))
		require.NoError(t, err, "tenant B's first enrollment is not blocked by tenant A's devices")
	})

	t.Run("refuses a new pair over the tenant's escrowed BitLocker keys", func(t *testing.T) {
		server, _ := reset(t)
		h := windowsHost(t, teamB, "openframe-wstep-key-b")
		ExecAdhocSQL(t, ds, func(q sqlx.ExtContext) error {
			_, err := q.ExecContext(ctx, `INSERT INTO host_disk_encryption_keys (host_id, base64_encrypted) VALUES (?, 'x')`, h.ID)
			return err
		})
		var calls atomic.Int32
		_, _, err := server.OpenframeLoadWindowsWSTEP(ctx, teamB, openframeFakeWSTEPPair(&calls))
		require.ErrorContains(t, err, "escrowed BitLocker keys")
		require.Zero(t, calls.Load())

		_, _, err = server.OpenframeLoadWindowsWSTEP(ctx, teamA, openframeFakeWSTEPPair(&calls))
		require.NoError(t, err)
	})

	t.Run("refuses half a pair", func(t *testing.T) {
		_, wrapper := reset(t)
		server := openframeTestServer(ds, wrapper, ds.serverPrivateKey)
		require.NoError(t, ds.InsertMDMConfigAssets(ctx, []fleet.MDMConfigAsset{
			{Name: fleet.MDMAssetName(fmt.Sprintf("openframe_windows_wstep_cert/%d", teamA)), Value: []byte("cert-only")},
		}, nil))
		var calls atomic.Int32
		_, _, err := server.OpenframeLoadWindowsWSTEP(ctx, teamA, openframeFakeWSTEPPair(&calls))
		require.ErrorContains(t, err, "only one half")
		require.Zero(t, calls.Load())
	})

	t.Run("refuses no team", func(t *testing.T) {
		server, _ := reset(t)
		var calls atomic.Int32
		_, _, err := server.OpenframeLoadWindowsWSTEP(ctx, 0, openframeFakeWSTEPPair(&calls))
		require.Error(t, err)
		require.Zero(t, calls.Load())
	})
}
