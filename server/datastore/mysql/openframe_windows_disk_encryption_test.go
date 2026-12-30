// OPENFRAME(windows-disk-encryption)
package mysql

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func openframeDiskEncryptionCtx(ctx context.Context, teamID uint) context.Context {
	return fleet.NewOpenframeModeContext(openframePinnedSharedCtx(ctx, teamID))
}

func (f *openframeWindowsMDMFixture) exec(t *testing.T, stmt string, args ...any) {
	ExecAdhocSQL(t, f.ds, func(q sqlx.ExtContext) error {
		_, err := q.ExecContext(t.Context(), stmt, args...)
		return err
	})
}

func (f *openframeWindowsMDMFixture) requireAsked(t *testing.T, h *fleet.Host, required, ever bool) {
	asked, err := f.ds.OpenframeHostDiskEncryption(t.Context(), h)
	require.NoError(t, err)
	require.Equal(t, fleet.OpenframeDiskEncryption{Required: required, EverRequired: ever}, asked)
}

func TestOpenframeDiskEncryptionTwoTenants(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	a1, a2 := f.host(t, "de-a1", "uuid-de-a1", f.teamA.ID), f.host(t, "de-a2", "uuid-de-a2", f.teamA.ID)
	b1 := f.host(t, "de-b1", "uuid-de-b1", f.teamB.ID)
	linux := f.host(t, "de-linux", "uuid-de-linux", f.teamA.ID)
	f.exec(t, `UPDATE hosts SET platform = 'ubuntu' WHERE id = ?`, linux.ID)
	ctxA, ctxB := openframeDiskEncryptionCtx(t.Context(), f.teamA.ID), openframeDiskEncryptionCtx(t.Context(), f.teamB.ID)
	const missing = 999999

	n, err := f.ds.OpenframeSetHostsDiskEncryption(ctxA, []uint{a1.ID, b1.ID, linux.ID, missing}, true)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	f.requireAsked(t, a1, true, true)
	f.requireAsked(t, a2, false, false)
	f.requireAsked(t, b1, false, false)
	f.requireAsked(t, linux, false, false)
	require.Equal(t, 1, f.count(t, `SELECT COUNT(*) FROM openframe_host_disk_encryption`))

	n, err = f.ds.OpenframeSetHostsDiskEncryption(ctxA, []uint{a1.ID}, true)
	require.NoError(t, err)
	require.EqualValues(t, 1, n, "a repeated call applies again")

	n, err = f.ds.OpenframeSetHostsDiskEncryption(ctxB, []uint{a1.ID}, false)
	require.NoError(t, err)
	require.Zero(t, n)
	f.requireAsked(t, a1, true, true)

	n, err = f.ds.OpenframeSetHostsDiskEncryption(ctxA, []uint{a1.ID, a2.ID}, false)
	require.NoError(t, err)
	require.EqualValues(t, 2, n)
	f.requireAsked(t, a1, false, true)
	f.requireAsked(t, a2, false, false)

	n, err = f.ds.OpenframeSetHostsDiskEncryption(ctxA, nil, true)
	require.NoError(t, err)
	require.Zero(t, n)
}

func TestOpenframeDiskEncryptionWithoutTenant(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	a, b := f.host(t, "de-a", "uuid-de-a", f.teamA.ID), f.host(t, "de-b", "uuid-de-b", f.teamB.ID)
	noTeam := f.host(t, "de-n", "uuid-de-n", f.teamA.ID)
	f.exec(t, `UPDATE hosts SET team_id = NULL WHERE id = ?`, noTeam.ID)
	noTeam.TeamID = nil

	_, err := f.ds.OpenframeSetHostsDiskEncryption(openframeSharedCtx(t.Context()), []uint{a.ID}, true)
	require.Error(t, err, "shared mode needs a tenant")
	f.requireAsked(t, a, false, false)

	n, err := f.ds.OpenframeSetHostsDiskEncryption(fleet.NewOpenframeModeContext(t.Context()), []uint{a.ID, b.ID, noTeam.ID}, true)
	require.NoError(t, err)
	require.EqualValues(t, 3, n)
	f.requireAsked(t, a, true, true)
	f.requireAsked(t, b, true, true)
	f.requireAsked(t, noTeam, true, true)
}

func TestOpenframeDiskEncryptionMoreHostsThanABatch(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	a, b := f.host(t, "de-a", "uuid-de-a", f.teamA.ID), f.host(t, "de-b", "uuid-de-b", f.teamA.ID)
	const inSecondBatch = 2000000
	f.exec(t, `UPDATE hosts SET id = ? WHERE id = ?`, inSecondBatch, b.ID)
	b.ID = inSecondBatch
	ids := []uint{a.ID}
	for i := range uint(openframeDiskEncryptionBatchSize) {
		ids = append(ids, 900000+i)
	}
	ids = append(ids, b.ID, a.ID)
	ctx := openframeDiskEncryptionCtx(t.Context(), f.teamA.ID)

	n, err := f.ds.OpenframeSetHostsDiskEncryption(ctx, ids, true)
	require.NoError(t, err)
	require.EqualValues(t, 2, n)
	f.requireAsked(t, a, true, true)
	f.requireAsked(t, b, true, true)

	n, err = f.ds.OpenframeSetHostsDiskEncryption(ctx, ids, false)
	require.NoError(t, err)
	require.EqualValues(t, 2, n)
	f.requireAsked(t, a, false, true)
	f.requireAsked(t, b, false, true)
}

func TestOpenframeDiskEncryptionFollowsNoHostToAnotherTenant(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	h := f.host(t, "de-a", "uuid-de-a", f.teamA.ID)
	ctxA, ctxB := openframeDiskEncryptionCtx(t.Context(), f.teamA.ID), openframeDiskEncryptionCtx(t.Context(), f.teamB.ID)
	_, err := f.ds.OpenframeSetHostsDiskEncryption(ctxA, []uint{h.ID}, true)
	require.NoError(t, err)

	f.exec(t, `UPDATE hosts SET team_id = ? WHERE id = ?`, f.teamB.ID, h.ID)
	h.TeamID = &f.teamB.ID
	f.requireAsked(t, h, false, false)

	_, err = f.ds.OpenframeSetHostsDiskEncryption(ctxB, []uint{h.ID}, false)
	require.NoError(t, err)
	_, err = f.ds.OpenframeSetHostsDiskEncryption(ctxB, []uint{h.ID}, true)
	require.NoError(t, err)
	f.requireAsked(t, h, true, true)

	_, err = f.ds.OpenframeSetHostsDiskEncryption(ctxA, []uint{h.ID}, false)
	require.NoError(t, err)
	f.requireAsked(t, h, true, true)
}

func TestOpenframeDiskEncryptionLiftKeepsAnotherTenantsRow(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	h := f.host(t, "de-a", "uuid-de-a", f.teamA.ID)
	ctxA, ctxB := openframeDiskEncryptionCtx(t.Context(), f.teamA.ID), openframeDiskEncryptionCtx(t.Context(), f.teamB.ID)
	_, err := f.ds.OpenframeSetHostsDiskEncryption(ctxA, []uint{h.ID}, true)
	require.NoError(t, err)
	f.exec(t, `UPDATE hosts SET team_id = ? WHERE id = ?`, f.teamB.ID, h.ID)

	_, err = f.ds.OpenframeSetHostsDiskEncryption(ctxB, []uint{h.ID}, false)
	require.NoError(t, err)

	row := f.diskEncryptionRow(t, h)
	require.Equal(t, &f.teamA.ID, row.TeamID)
	require.True(t, row.Required, "a lift in another tenant leaves the row as it is")
}

func TestOpenframeDiskEncryptionLiftedOnTeamChange(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	moved, stays := f.host(t, "de-a", "uuid-de-a", f.teamA.ID), f.host(t, "de-b", "uuid-de-b", f.teamA.ID)
	ctxA := openframeDiskEncryptionCtx(t.Context(), f.teamA.ID)
	_, err := f.ds.OpenframeSetHostsDiskEncryption(ctxA, []uint{moved.ID, stays.ID}, true)
	require.NoError(t, err)
	for _, h := range []*fleet.Host{moved, stays} {
		require.NoError(t, f.ds.OpenframeRecordDiskEncryptionResult(ctxA, h, "", true, fleet.OpenframeDiskEncryptionKeyID{}))
		require.NoError(t, f.ds.OpenframeRecordDiskEncryptionResult(ctxA, h, "no TPM found", false, fleet.OpenframeDiskEncryptionKeyID{}))
	}
	failed := f.diskEncryptionRow(t, moved)
	moveTo := func(ctx context.Context, teamID uint, h *fleet.Host) {
		require.NoError(t, f.ds.AddHostsToTeam(ctx, fleet.NewAddHostsToTeamParams(&teamID, []uint{h.ID})))
	}

	moveTo(t.Context(), f.teamB.ID, moved)
	moveTo(t.Context(), f.teamA.ID, moved)
	require.Equal(t, failed, f.diskEncryptionRow(t, moved), "upstream outside OpenFrame mode")

	ctx := fleet.NewOpenframeModeContext(t.Context())
	moveTo(ctx, f.teamA.ID, stays)
	f.requireAsked(t, stays, true, true)

	moveTo(ctx, f.teamB.ID, moved)
	row := f.diskEncryptionRow(t, moved)
	require.Equal(t, &f.teamA.ID, row.TeamID, "the row stays the old tenant's")
	require.False(t, row.Required)
	require.Empty(t, row.ClientError)
	require.Nil(t, row.KeyStoredAt)
	moved.TeamID = &f.teamB.ID
	f.requireAsked(t, moved, false, false)
	f.requireAsked(t, stays, true, true)
}

func TestOpenframeDiskEncryptionDeletedWithHost(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	h := f.host(t, "de-a", "uuid-de-a", f.teamA.ID)
	ctx := openframeDiskEncryptionCtx(t.Context(), f.teamA.ID)
	_, err := f.ds.OpenframeSetHostsDiskEncryption(ctx, []uint{h.ID}, true)
	require.NoError(t, err)

	require.NoError(t, f.ds.DeleteHost(ctx, h.ID))
	require.Zero(t, f.count(t, `SELECT COUNT(*) FROM openframe_host_disk_encryption`))
}

func TestOpenframeDiskEncryptionBitLockerStatus(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	h, other := f.host(t, "de-a", "uuid-de-a", f.teamA.ID), f.host(t, "de-b", "uuid-de-b", f.teamA.ID)
	ctx := openframeDiskEncryptionCtx(t.Context(), f.teamA.ID)
	for _, host := range []*fleet.Host{h, other} {
		require.NoError(t, f.ds.SetOrUpdateMDMData(t.Context(), host.ID, false, true, "https://example.com", false, fleet.WellKnownMDMFleet, "", false))
	}
	requireStatus := func(host *fleet.Host, want fleet.DiskEncryptionStatus, detail string) {
		t.Helper()
		got, err := f.ds.GetMDMWindowsBitLockerStatus(ctx, host)
		require.NoError(t, err)
		if want == "" {
			require.Nil(t, got)
			return
		}
		require.NotNil(t, got)
		require.Equal(t, want, *got.Status)
		require.Equal(t, detail, got.Detail)
	}

	requireStatus(h, "", "")
	f.exec(t, `UPDATE teams SET config = JSON_SET(config, '$.mdm.enable_disk_encryption', true) WHERE id = ?`, f.teamA.ID)
	requireStatus(h, "", "")
	upstream, err := f.ds.GetMDMWindowsBitLockerStatus(t.Context(), h)
	require.NoError(t, err)
	require.NotNil(t, upstream, "outside OpenFrame mode the team's setting counts")
	f.exec(t, `UPDATE teams SET config = JSON_SET(config, '$.mdm.enable_disk_encryption', false) WHERE id = ?`, f.teamA.ID)

	_, err = f.ds.OpenframeSetHostsDiskEncryption(ctx, []uint{h.ID}, true)
	require.NoError(t, err)
	requireStatus(h, fleet.DiskEncryptionEnforcing, "")
	requireStatus(other, "", "")

	_, err = f.ds.SetOrUpdateHostDiskEncryptionKey(ctx, h, "", "no TPM found", nil)
	require.NoError(t, err)
	requireStatus(h, fleet.DiskEncryptionFailed, "no TPM found")

	_, err = f.ds.SetOrUpdateHostDiskEncryptionKey(ctx, h, "key", "", new(true))
	require.NoError(t, err)
	require.NoError(t, f.ds.SetOrUpdateHostDisksEncryption(ctx, h.ID, true, new(fleet.BitLockerProtectionStatusOn)))
	requireStatus(h, fleet.DiskEncryptionVerified, "")

	_, err = f.ds.OpenframeSetHostsDiskEncryption(ctx, []uint{h.ID}, false)
	require.NoError(t, err)
	requireStatus(h, "", "")
	key, err := f.ds.GetHostDiskEncryptionKey(ctx, h.ID)
	require.NoError(t, err)
	require.Equal(t, "key", key.Base64Encrypted, "the key stays when the requirement is lifted")
}

func TestOpenframeDiskEncryptionArchivedKeyNotBySerial(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	a, b := f.host(t, "de-a", "uuid-de-a", f.teamA.ID), f.host(t, "de-b", "uuid-de-b", f.teamB.ID)
	a.HardwareSerial, b.HardwareSerial = "SHARED", "SHARED"
	ctxA, ctxB := openframeDiskEncryptionCtx(t.Context(), f.teamA.ID), openframeDiskEncryptionCtx(t.Context(), f.teamB.ID)
	archived, err := f.ds.SetOrUpdateHostDiskEncryptionKey(ctxA, a, "key-a", "", new(true))
	require.NoError(t, err)
	require.True(t, archived)

	key, err := f.ds.GetHostArchivedDiskEncryptionKey(ctxA, a)
	require.NoError(t, err)
	require.Equal(t, "key-a", key.Base64Encrypted)
	require.WithinDuration(t, time.Now(), key.CreatedAt, time.Hour)

	_, err = f.ds.GetHostArchivedDiskEncryptionKey(ctxB, b)
	require.True(t, fleet.IsNotFound(err))

	_, err = f.ds.GetHostArchivedDiskEncryptionKey(fleet.NewOpenframeTeamContext(t.Context(), f.teamB.ID), b)
	require.True(t, fleet.IsNotFound(err), "pinned to a tenant outside OpenFrame mode")

	key, err = f.ds.GetHostArchivedDiskEncryptionKey(t.Context(), b)
	require.NoError(t, err)
	require.Equal(t, "key-a", key.Base64Encrypted, "upstream outside OpenFrame mode")
}

type openframeDiskEncryptionRow struct {
	TeamID      *uint      `db:"team_id"`
	Required    bool       `db:"required"`
	ClientError string     `db:"client_error"`
	KeyStoredAt *time.Time `db:"key_stored_at"`
	UpdatedAt   time.Time  `db:"updated_at"`
}

func (f *openframeWindowsMDMFixture) diskEncryptionRow(t *testing.T, h *fleet.Host) openframeDiskEncryptionRow {
	var row openframeDiskEncryptionRow
	require.NoError(t, sqlx.GetContext(t.Context(), f.ds.reader(t.Context()), &row,
		`SELECT team_id, required, client_error, key_stored_at, updated_at FROM openframe_host_disk_encryption WHERE host_id = ?`, h.ID))
	return row
}

func TestOpenframeDiskEncryptionResult(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	h, other := f.host(t, "de-a", "uuid-de-a", f.teamA.ID), f.host(t, "de-b", "uuid-de-b", f.teamA.ID)
	ctx := openframeDiskEncryptionCtx(t.Context(), f.teamA.ID)

	require.NoError(t, f.ds.OpenframeRecordDiskEncryptionResult(ctx, h, "no TPM found", true, fleet.OpenframeDiskEncryptionKeyID{}))
	require.Zero(t, f.count(t, `SELECT COUNT(*) FROM openframe_host_disk_encryption`), "a host never required gets no row")

	_, err := f.ds.OpenframeSetHostsDiskEncryption(ctx, []uint{h.ID, other.ID}, true)
	require.NoError(t, err)
	row := f.diskEncryptionRow(t, h)
	require.Empty(t, row.ClientError)
	require.Nil(t, row.KeyStoredAt)

	require.NoError(t, f.ds.OpenframeRecordDiskEncryptionResult(ctx, h, "no TPM found", false, fleet.OpenframeDiskEncryptionKeyID{}))
	failed := f.diskEncryptionRow(t, h)
	require.Equal(t, "no TPM found", failed.ClientError)
	require.Nil(t, failed.KeyStoredAt)
	require.Empty(t, f.diskEncryptionRow(t, other).ClientError)

	require.NoError(t, f.ds.OpenframeRecordDiskEncryptionResult(ctx, h, "no TPM found", false, fleet.OpenframeDiskEncryptionKeyID{}))
	require.Equal(t, failed, f.diskEncryptionRow(t, h), "a repeated error changes nothing")

	require.NoError(t, f.ds.OpenframeRecordDiskEncryptionResult(ctx, h, "", true, fleet.OpenframeDiskEncryptionKeyID{}))
	stored := f.diskEncryptionRow(t, h)
	require.Empty(t, stored.ClientError)
	require.NotNil(t, stored.KeyStoredAt)

	require.NoError(t, f.ds.OpenframeRecordDiskEncryptionResult(ctx, h, "rotation failed", false, fleet.OpenframeDiskEncryptionKeyID{}))
	row = f.diskEncryptionRow(t, h)
	require.Equal(t, "rotation failed", row.ClientError)
	require.Equal(t, stored.KeyStoredAt, row.KeyStoredAt, "the archive still has the key")

	_, err = f.ds.OpenframeSetHostsDiskEncryption(ctx, []uint{h.ID}, false)
	require.NoError(t, err)
	_, err = f.ds.OpenframeSetHostsDiskEncryption(ctx, []uint{h.ID}, true)
	require.NoError(t, err)
	row = f.diskEncryptionRow(t, h)
	require.Equal(t, "rotation failed", row.ClientError)
	require.Equal(t, stored.KeyStoredAt, row.KeyStoredAt)

	h.TeamID = &f.teamB.ID
	require.NoError(t, f.ds.OpenframeRecordDiskEncryptionResult(ctx, h, "", true, fleet.OpenframeDiskEncryptionKeyID{}))
	require.Equal(t, row, f.diskEncryptionRow(t, h), "the row is another tenant's")

	f.exec(t, `UPDATE hosts SET team_id = ? WHERE id = ?`, f.teamB.ID, h.ID)
	_, err = f.ds.OpenframeSetHostsDiskEncryption(openframeDiskEncryptionCtx(t.Context(), f.teamB.ID), []uint{h.ID}, true)
	require.NoError(t, err)
	row = f.diskEncryptionRow(t, h)
	require.Empty(t, row.ClientError)
	require.Nil(t, row.KeyStoredAt)
}

func TestOpenframeDiskEncryptionResultGoesWithTheKey(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	h, other := f.host(t, "de-a", "uuid-de-a", f.teamA.ID), f.host(t, "de-b", "uuid-de-b", f.teamA.ID)
	ctx := openframeDiskEncryptionCtx(t.Context(), f.teamA.ID)
	_, err := f.ds.OpenframeSetHostsDiskEncryption(ctx, []uint{h.ID, other.ID}, true)
	require.NoError(t, err)
	require.NoError(t, f.ds.OpenframeRecordDiskEncryptionResult(ctx, other, "", true, fleet.OpenframeDiskEncryptionKeyID{}))
	require.NoError(t, f.ds.OpenframeRecordDiskEncryptionResult(ctx, other, "other", false, fleet.OpenframeDiskEncryptionKeyID{}))
	untouched := f.diskEncryptionRow(t, other)

	for _, c := range []struct {
		name  string
		clear func(ctx context.Context) error
	}{
		{"MDM re-enrollment", func(ctx context.Context) error { return f.ds.MDMResetEnrollment(ctx, h.UUID, false) }},
		{"team change", func(ctx context.Context) error {
			return f.ds.CleanupDiskEncryptionKeysOnTeamChange(ctx, []uint{h.ID}, &f.teamB.ID)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			require.NoError(t, f.ds.OpenframeRecordDiskEncryptionResult(ctx, h, "", true, fleet.OpenframeDiskEncryptionKeyID{}))
			require.NoError(t, f.ds.OpenframeRecordDiskEncryptionResult(ctx, h, "no TPM found", false, fleet.OpenframeDiskEncryptionKeyID{}))
			failed := f.diskEncryptionRow(t, h)
			require.NotNil(t, failed.KeyStoredAt)

			require.NoError(t, c.clear(t.Context()))
			require.Equal(t, failed, f.diskEncryptionRow(t, h), "upstream outside OpenFrame mode")

			keyID := fleet.OpenframeDiskEncryptionKeyID{ProtectorID: openframeTestProtectorID, EncryptedKeySHA256: openframeTestKeySHA256("cleared")}
			require.NoError(t, f.ds.OpenframeRecordDiskEncryptionResult(ctx, h, "", true, keyID))
			require.NoError(t, c.clear(ctx))
			row := f.diskEncryptionRow(t, h)
			require.Empty(t, row.ClientError)
			require.Nil(t, row.KeyStoredAt)
			id, err := f.ds.OpenframeDiskEncryptionKeyProtectorID(ctx, h, keyID.EncryptedKeySHA256)
			require.NoError(t, err)
			require.Empty(t, id, "the disk may be another one")
			require.Equal(t, untouched, f.diskEncryptionRow(t, other))
			f.requireAsked(t, h, true, true)
		})
	}
}

const openframeTestProtectorID = "{3F2A9C1D-7B44-4E1A-9D0C-2B8E61F05A77}"

func openframeTestKeySHA256(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func TestOpenframeDiskEncryptionKeyProtectorID(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	h, other := f.host(t, "de-a", "uuid-de-a", f.teamA.ID), f.host(t, "de-b", "uuid-de-b", f.teamA.ID)
	ctx := openframeDiskEncryptionCtx(t.Context(), f.teamA.ID)
	first := fleet.OpenframeDiskEncryptionKeyID{ProtectorID: openframeTestProtectorID, EncryptedKeySHA256: openframeTestKeySHA256("first")}
	requireID := func(t *testing.T, h *fleet.Host, keySHA256, want string) {
		t.Helper()
		id, err := f.ds.OpenframeDiskEncryptionKeyProtectorID(ctx, h, keySHA256)
		require.NoError(t, err)
		require.Equal(t, want, id)
	}

	requireID(t, h, first.EncryptedKeySHA256, "")
	_, err := f.ds.OpenframeSetHostsDiskEncryption(ctx, []uint{h.ID, other.ID}, true)
	require.NoError(t, err)
	requireID(t, h, "", "")

	require.NoError(t, f.ds.OpenframeRecordDiskEncryptionResult(ctx, h, "", true, first))
	requireID(t, h, first.EncryptedKeySHA256, openframeTestProtectorID)
	requireID(t, h, openframeTestKeySHA256("another key"), "")
	requireID(t, other, first.EncryptedKeySHA256, "")

	require.NoError(t, f.ds.OpenframeRecordDiskEncryptionResult(ctx, h, "rotation failed", false, fleet.OpenframeDiskEncryptionKeyID{}))
	requireID(t, h, first.EncryptedKeySHA256, openframeTestProtectorID)

	withoutID := fleet.OpenframeDiskEncryptionKeyID{EncryptedKeySHA256: openframeTestKeySHA256("from an older fleetd")}
	require.NoError(t, f.ds.OpenframeRecordDiskEncryptionResult(ctx, h, "", true, withoutID))
	requireID(t, h, withoutID.EncryptedKeySHA256, "")
	requireID(t, h, first.EncryptedKeySHA256, "")

	require.NoError(t, f.ds.OpenframeRecordDiskEncryptionResult(ctx, h, "", true, first))
	moved := *h
	moved.TeamID = &f.teamB.ID
	requireID(t, &moved, first.EncryptedKeySHA256, "")
}

func (f *openframeWindowsMDMFixture) diskEncryptionGeneration(t *testing.T, teamID uint) int64 {
	var generation int64
	require.NoError(t, sqlx.GetContext(t.Context(), f.ds.reader(t.Context()), &generation,
		`SELECT generation FROM openframe_team_disk_encryption WHERE team_id = ?`, teamID))
	return generation
}

func TestOpenframeDiskEncryptionReplaceTwoTenants(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	a1, a2, a3 := f.host(t, "de-a1", "uuid-de-a1", f.teamA.ID), f.host(t, "de-a2", "uuid-de-a2", f.teamA.ID), f.host(t, "de-a3", "uuid-de-a3", f.teamA.ID)
	b1 := f.host(t, "de-b1", "uuid-de-b1", f.teamB.ID)
	linux := f.host(t, "de-linux", "uuid-de-linux", f.teamA.ID)
	f.exec(t, `UPDATE hosts SET platform = 'ubuntu' WHERE id = ?`, linux.ID)
	ctxA, ctxB := openframeDiskEncryptionCtx(t.Context(), f.teamA.ID), openframeDiskEncryptionCtx(t.Context(), f.teamB.ID)
	const missing = 999999
	_, err := f.ds.OpenframeSetHostsDiskEncryption(ctxB, []uint{b1.ID}, true)
	require.NoError(t, err)

	replaced, err := f.ds.OpenframeReplaceHostsDiskEncryption(ctxA, []uint{a1.ID, a2.ID, b1.ID, linux.ID, missing, a1.ID}, 1, nil)
	require.NoError(t, err)
	require.Equal(t, fleet.OpenframeDiskEncryptionReplaced{Hosts: 2, Added: 2}, replaced)
	f.requireAsked(t, a1, true, true)
	f.requireAsked(t, a2, true, true)
	f.requireAsked(t, a3, false, false)
	f.requireAsked(t, b1, true, true)
	require.Zero(t, f.count(t, `SELECT COUNT(*) FROM openframe_host_disk_encryption WHERE host_id = ?`, linux.ID))

	require.NoError(t, f.ds.OpenframeRecordDiskEncryptionResult(ctxA, a2, "no TPM found", false, fleet.OpenframeDiskEncryptionKeyID{}))
	replaced, err = f.ds.OpenframeReplaceHostsDiskEncryption(ctxA, []uint{a2.ID, a3.ID}, 2, nil)
	require.NoError(t, err)
	require.Equal(t, fleet.OpenframeDiskEncryptionReplaced{Hosts: 2, Added: 1, Lifted: 1}, replaced)
	f.requireAsked(t, a1, false, true)
	f.requireAsked(t, a2, true, true)
	f.requireAsked(t, a3, true, true)
	f.requireAsked(t, b1, true, true)
	require.Equal(t, "no TPM found", f.diskEncryptionRow(t, a2).ClientError, "a host that stays keeps its result")

	replaced, err = f.ds.OpenframeReplaceHostsDiskEncryption(ctxB, []uint{a1.ID, a2.ID}, 1, nil)
	require.NoError(t, err)
	require.Equal(t, fleet.OpenframeDiskEncryptionReplaced{Lifted: 1}, replaced, "another tenant's hosts are neither required nor lifted")
	f.requireAsked(t, b1, false, true)
	f.requireAsked(t, a2, true, true)
	f.requireAsked(t, a3, true, true)

	replaced, err = f.ds.OpenframeReplaceHostsDiskEncryption(ctxA, []uint{}, 3, nil)
	require.NoError(t, err)
	require.Equal(t, fleet.OpenframeDiskEncryptionReplaced{Lifted: 2}, replaced)
	for _, h := range []*fleet.Host{a1, a2, a3} {
		f.requireAsked(t, h, false, true)
	}
	require.EqualValues(t, 3, f.diskEncryptionGeneration(t, f.teamA.ID))
	require.EqualValues(t, 1, f.diskEncryptionGeneration(t, f.teamB.ID))
}

func TestOpenframeDiskEncryptionReplaceGeneration(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	a1, a2 := f.host(t, "de-a1", "uuid-de-a1", f.teamA.ID), f.host(t, "de-a2", "uuid-de-a2", f.teamA.ID)
	ctx := openframeDiskEncryptionCtx(t.Context(), f.teamA.ID)

	replaced, err := f.ds.OpenframeReplaceHostsDiskEncryption(ctx, []uint{a1.ID}, 0, nil)
	require.NoError(t, err)
	require.Equal(t, fleet.OpenframeDiskEncryptionReplaced{Hosts: 1, Added: 1}, replaced)
	_, err = f.ds.OpenframeReplaceHostsDiskEncryption(ctx, []uint{a1.ID, a2.ID}, 0, nil)
	require.NoError(t, err, "without a generation every call applies")
	f.requireAsked(t, a2, true, true)

	_, err = f.ds.OpenframeReplaceHostsDiskEncryption(ctx, []uint{a1.ID}, 5, nil)
	require.NoError(t, err)
	f.requireAsked(t, a2, false, true)

	replaced, err = f.ds.OpenframeReplaceHostsDiskEncryption(ctx, []uint{a2.ID}, 5, nil)
	require.NoError(t, err)
	require.Equal(t, fleet.OpenframeDiskEncryptionReplaced{Hosts: 1}, replaced, "the last generation again changes nothing")
	f.requireAsked(t, a1, true, true)
	f.requireAsked(t, a2, false, true)

	for _, stale := range []int64{4, 0} {
		_, err = f.ds.OpenframeReplaceHostsDiskEncryption(ctx, []uint{a2.ID}, stale, nil)
		var conflict *fleet.ConflictError
		require.ErrorAs(t, err, &conflict, "generation %d", stale)
		f.requireAsked(t, a1, true, true)
		f.requireAsked(t, a2, false, true)
	}
	require.EqualValues(t, 5, f.diskEncryptionGeneration(t, f.teamA.ID))

	replaced, err = f.ds.OpenframeReplaceHostsDiskEncryption(ctx, []uint{a2.ID}, 6, nil)
	require.NoError(t, err)
	require.Equal(t, fleet.OpenframeDiskEncryptionReplaced{Hosts: 1, Added: 1, Lifted: 1}, replaced)
}

func TestOpenframeDiskEncryptionReplaceMaxLift(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	a1, a2, a3 := f.host(t, "de-a1", "uuid-de-a1", f.teamA.ID), f.host(t, "de-a2", "uuid-de-a2", f.teamA.ID), f.host(t, "de-a3", "uuid-de-a3", f.teamA.ID)
	ctx := openframeDiskEncryptionCtx(t.Context(), f.teamA.ID)
	_, err := f.ds.OpenframeReplaceHostsDiskEncryption(ctx, []uint{a1.ID, a2.ID}, 1, nil)
	require.NoError(t, err)

	_, err = f.ds.OpenframeReplaceHostsDiskEncryption(ctx, []uint{a3.ID}, 2, new(uint(1)))
	var invalid *fleet.InvalidArgumentError
	require.ErrorAs(t, err, &invalid)
	f.requireAsked(t, a1, true, true)
	f.requireAsked(t, a2, true, true)
	f.requireAsked(t, a3, false, false)
	require.EqualValues(t, 1, f.diskEncryptionGeneration(t, f.teamA.ID), "a refused call keeps the generation")

	replaced, err := f.ds.OpenframeReplaceHostsDiskEncryption(ctx, []uint{a3.ID}, 2, new(uint(2)))
	require.NoError(t, err)
	require.Equal(t, fleet.OpenframeDiskEncryptionReplaced{Hosts: 1, Added: 1, Lifted: 2}, replaced)

	replaced, err = f.ds.OpenframeReplaceHostsDiskEncryption(ctx, []uint{a1.ID, a3.ID}, 3, new(uint(0)))
	require.NoError(t, err)
	require.Equal(t, fleet.OpenframeDiskEncryptionReplaced{Hosts: 2, Added: 1}, replaced, "adding hosts is not limited")
}

func TestOpenframeDiskEncryptionReplaceWithoutTenant(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	a, b := f.host(t, "de-a", "uuid-de-a", f.teamA.ID), f.host(t, "de-b", "uuid-de-b", f.teamB.ID)

	_, err := f.ds.OpenframeReplaceHostsDiskEncryption(openframeSharedCtx(t.Context()), []uint{a.ID}, 1, nil)
	require.Error(t, err, "shared mode needs a tenant")
	f.requireAsked(t, a, false, false)

	ctx := fleet.NewOpenframeModeContext(t.Context())
	replaced, err := f.ds.OpenframeReplaceHostsDiskEncryption(ctx, []uint{a.ID, b.ID}, 1, nil)
	require.NoError(t, err)
	require.Equal(t, fleet.OpenframeDiskEncryptionReplaced{Hosts: 2, Added: 2}, replaced)
	replaced, err = f.ds.OpenframeReplaceHostsDiskEncryption(ctx, []uint{b.ID}, 2, nil)
	require.NoError(t, err)
	require.Equal(t, fleet.OpenframeDiskEncryptionReplaced{Hosts: 1, Lifted: 1}, replaced)
	f.requireAsked(t, a, false, true)
	f.requireAsked(t, b, true, true)
	require.EqualValues(t, 2, f.diskEncryptionGeneration(t, 0))
}

func TestOpenframeDiskEncryptionReplaceMoreHostsThanABatch(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	a, b := f.host(t, "de-a", "uuid-de-a", f.teamA.ID), f.host(t, "de-b", "uuid-de-b", f.teamA.ID)
	const inSecondBatch = 2000000
	f.exec(t, `UPDATE hosts SET id = ? WHERE id = ?`, inSecondBatch, b.ID)
	b.ID = inSecondBatch
	ids := []uint{a.ID}
	for i := range uint(openframeDiskEncryptionBatchSize) {
		ids = append(ids, 900000+i)
	}
	ids = append(ids, b.ID)
	ctx := openframeDiskEncryptionCtx(t.Context(), f.teamA.ID)

	replaced, err := f.ds.OpenframeReplaceHostsDiskEncryption(ctx, ids, 1, nil)
	require.NoError(t, err)
	require.Equal(t, fleet.OpenframeDiskEncryptionReplaced{Hosts: 2, Added: 2}, replaced)
	f.requireAsked(t, a, true, true)
	f.requireAsked(t, b, true, true)
}
