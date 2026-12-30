// OPENFRAME(windows-host-mdm)
package mysql

import (
	"testing"
	"time"

	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

type openframeHostMDMRow struct {
	TeamID           *uint      `db:"team_id"`
	MDMEnrolled      *bool      `db:"mdm_enrolled"`
	MDMName          string     `db:"mdm_name"`
	IsServer         *bool      `db:"is_server"`
	EditionID        string     `db:"windows_edition_id"`
	EnrollError      string     `db:"enroll_error"`
	EnrollErrorAt    *time.Time `db:"enroll_error_at"`
	ConversionStatus *int       `db:"bitlocker_conversion_status"`
	ProtectionStatus *int       `db:"bitlocker_protection_status"`
	LastCheckInAt    *time.Time `db:"last_mdm_checkin_at"`
	UpdatedAt        time.Time  `db:"updated_at"`
}

func (f *openframeWindowsMDMFixture) hostMDMRow(t *testing.T, h *fleet.Host) *openframeHostMDMRow {
	var rows []openframeHostMDMRow
	require.NoError(t, sqlx.SelectContext(t.Context(), f.ds.writer(t.Context()), &rows, `
		SELECT team_id, mdm_enrolled, mdm_name, is_server, windows_edition_id, enroll_error, enroll_error_at,
			bitlocker_conversion_status, bitlocker_protection_status, last_mdm_checkin_at, updated_at
		FROM openframe_host_mdm WHERE host_id = ?`, h.ID))
	if len(rows) == 0 {
		return nil
	}
	return &rows[0]
}

func TestOpenframeHostWindowsMDM(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	h := f.host(t, "hm-a", "uuid-hm-a", f.teamA.ID)
	mac := f.host(t, "hm-mac", "uuid-hm-mac", f.teamA.ID)
	f.exec(t, `UPDATE hosts SET platform = 'darwin' WHERE id = ?`, mac.ID)
	ctx := fleet.NewOpenframeHostWindowsMDMContext(openframeSharedCtx(t.Context()))

	require.NoError(t, f.ds.OpenframeSetHostWindowsMDM(t.Context(), h.ID, fleet.OpenframeHostWindowsMDM{Enrolled: true}))
	require.Nil(t, f.hostMDMRow(t, h), "nothing outside shared mode")

	require.NoError(t, f.ds.OpenframeSetHostWindowsMDM(openframeSharedCtx(t.Context()), h.ID, fleet.OpenframeHostWindowsMDM{Enrolled: true}))
	require.NoError(t, f.ds.OpenframeSetHostBitLocker(openframeSharedCtx(t.Context()), h.ID, fleet.OpenframeHostBitLocker{
		ConversionStatus: new(fleet.BitLockerConversionStatusFullyEncrypted),
	}))
	require.Nil(t, f.hostMDMRow(t, h), "nothing while Windows MDM is off")

	require.NoError(t, f.ds.OpenframeSetHostWindowsMDM(ctx, mac.ID, fleet.OpenframeHostWindowsMDM{Enrolled: true}))
	require.Nil(t, f.hostMDMRow(t, mac), "only Windows hosts")

	other := fleet.OpenframeHostWindowsMDM{Enrolled: true, MDMName: "Intune", IsServer: new(false), EditionID: new("Core")}
	require.NoError(t, f.ds.OpenframeSetHostWindowsMDM(ctx, h.ID, other))
	row := f.hostMDMRow(t, h)
	require.Equal(t, &f.teamA.ID, row.TeamID)
	require.Equal(t, new(true), row.MDMEnrolled)
	require.Equal(t, "Intune", row.MDMName)
	require.Equal(t, new(false), row.IsServer)
	require.Equal(t, "Core", row.EditionID)

	f.exec(t, `UPDATE openframe_host_mdm SET updated_at = '2026-01-01 00:00:00' WHERE host_id = ?`, h.ID)
	require.NoError(t, f.ds.OpenframeSetHostWindowsMDM(ctx, h.ID, other))
	require.Equal(t, "2026-01-01", f.hostMDMRow(t, h).UpdatedAt.Format(time.DateOnly), "the same report changes nothing")

	require.NoError(t, f.ds.OpenframeSetHostWindowsMDM(ctx, h.ID, fleet.OpenframeHostWindowsMDM{MDMName: "Intune"}))
	row = f.hostMDMRow(t, h)
	require.Equal(t, new(false), row.MDMEnrolled)
	require.Empty(t, row.MDMName, "no MDM name when not enrolled")
	require.Equal(t, new(false), row.IsServer, "an unknown edition and server flag keep the stored ones")
	require.Equal(t, "Core", row.EditionID)
}

func TestOpenframeHostWindowsMDMEnrollError(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	h := f.host(t, "hm-a", "uuid-hm-a", f.teamA.ID)
	ctx := fleet.NewOpenframeHostWindowsMDMContext(openframeSharedCtx(t.Context()))

	require.NoError(t, f.ds.OpenframeRecordWindowsMDMEnrollError(ctx, h.ID, "0x80180014"))
	first := f.hostMDMRow(t, h)
	require.Equal(t, "0x80180014", first.EnrollError)
	require.NotNil(t, first.EnrollErrorAt)

	f.exec(t, `UPDATE openframe_host_mdm SET enroll_error_at = '2026-01-01 00:00:00', updated_at = '2026-01-01 00:00:00' WHERE host_id = ?`, h.ID)
	require.NoError(t, f.ds.OpenframeRecordWindowsMDMEnrollError(ctx, h.ID, "0x80180014"))
	row := f.hostMDMRow(t, h)
	require.Equal(t, "2026-01-01", row.EnrollErrorAt.Format(time.DateOnly), "the same error keeps its time")
	require.Equal(t, "2026-01-01", row.UpdatedAt.Format(time.DateOnly), "the same error changes nothing")

	require.NoError(t, f.ds.OpenframeRecordWindowsMDMEnrollError(ctx, h.ID, "0x80180005"))
	row = f.hostMDMRow(t, h)
	require.Equal(t, "0x80180005", row.EnrollError)
	require.NotEqual(t, "2026-01-01", row.EnrollErrorAt.Format(time.DateOnly), "another error has its own time")

	require.NoError(t, f.ds.OpenframeSetHostWindowsMDM(ctx, h.ID, fleet.OpenframeHostWindowsMDM{Enrolled: true, MDMName: "Intune"}))
	require.Equal(t, "0x80180005", f.hostMDMRow(t, h).EnrollError, "another MDM keeps the error")

	require.NoError(t, f.ds.OpenframeSetHostWindowsMDM(ctx, h.ID, fleet.OpenframeHostWindowsMDM{Enrolled: true, MDMName: fleet.WellKnownMDMFleet}))
	row = f.hostMDMRow(t, h)
	require.Empty(t, row.EnrollError, "enrolled here clears the error")
	require.Nil(t, row.EnrollErrorAt)

	long := make([]rune, fleet.OpenframeWindowsMDMEnrollErrorMaxLength+10)
	for i := range long {
		long[i] = 'é'
	}
	require.NoError(t, f.ds.OpenframeRecordWindowsMDMEnrollError(ctx, h.ID, string(long)))
	require.Len(t, []rune(f.hostMDMRow(t, h).EnrollError), fleet.OpenframeWindowsMDMEnrollErrorMaxLength)
}

func TestOpenframeHostWindowsMDMRefusalReasonStays(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	h := f.host(t, "hm-refused", "uuid-hm-refused", f.teamA.ID)
	ctx := openframeSharedCtx(t.Context())
	record := func(enrollError string) string {
		require.NoError(t, f.ds.OpenframeRecordWindowsMDMEnrollError(ctx, h.ID, enrollError))
		return f.hostMDMRow(t, h).EnrollError
	}
	const bareCode = "RegisterDeviceWithManagement failed (0x80180008)"
	refusal := fleet.OpenframeWindowsMDMRefusalPrefix + "another host has the uuid"

	require.Equal(t, bareCode, record(bareCode), "without a reason from Fleet the code is all there is")
	require.Equal(t, refusal, record(refusal))
	refusedAt := f.hostMDMRow(t, h).EnrollErrorAt
	require.Equal(t, refusal, record(bareCode))
	require.Equal(t, refusedAt, f.hostMDMRow(t, h).EnrollErrorAt)
	require.Equal(t, "failed (0x80070525)", record("failed (0x80070525)"), "another error replaces the reason")
}

func TestOpenframeHostBitLocker(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	h := f.host(t, "hm-a", "uuid-hm-a", f.teamA.ID)
	ctx := fleet.NewOpenframeHostWindowsMDMContext(openframeSharedCtx(t.Context()))

	require.NoError(t, f.ds.OpenframeSetHostBitLocker(ctx, h.ID, fleet.OpenframeHostBitLocker{
		ConversionStatus: new(fleet.BitLockerConversionStatusFullyEncrypted),
		ProtectionStatus: new(fleet.BitLockerProtectionStatusOn),
	}))
	row := f.hostMDMRow(t, h)
	require.Equal(t, new(fleet.BitLockerConversionStatusFullyEncrypted), row.ConversionStatus)
	require.Equal(t, new(fleet.BitLockerProtectionStatusOn), row.ProtectionStatus)
	require.Nil(t, row.MDMEnrolled, "MDM not reported yet")

	require.NoError(t, f.ds.OpenframeSetHostBitLocker(ctx, h.ID, fleet.OpenframeHostBitLocker{}))
	row = f.hostMDMRow(t, h)
	require.Nil(t, row.ConversionStatus, "BitLocker not available")
	require.Nil(t, row.ProtectionStatus)
}

func TestOpenframeHostWindowsMDMCheckIn(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	a := f.host(t, "hm-a", "uuid-hm-shared", f.teamA.ID)
	b := f.host(t, "hm-b", "uuid-hm-shared", f.teamB.ID)
	ctxA := openframePinnedSharedCtx(t.Context(), f.teamA.ID)

	require.NoError(t, f.ds.OpenframeRecordWindowsMDMCheckIn(openframeSharedCtx(t.Context()), "uuid-hm-shared"))
	require.Nil(t, f.hostMDMRow(t, a), "no check-in without a tenant")

	require.NoError(t, f.ds.OpenframeRecordWindowsMDMCheckIn(ctxA, "uuid-hm-shared"))
	require.NotNil(t, f.hostMDMRow(t, a).LastCheckInAt)
	require.Nil(t, f.hostMDMRow(t, b), "the same UUID in another tenant is not touched")

	f.exec(t, `UPDATE openframe_host_mdm SET last_mdm_checkin_at = NOW(6) - INTERVAL 14 MINUTE, updated_at = '2026-01-01 00:00:00' WHERE host_id = ?`, a.ID)
	require.NoError(t, f.ds.OpenframeRecordWindowsMDMCheckIn(ctxA, "uuid-hm-shared"))
	require.Equal(t, "2026-01-01", f.hostMDMRow(t, a).UpdatedAt.Format(time.DateOnly), "a check-in within 15 minutes changes nothing")

	f.exec(t, `UPDATE openframe_host_mdm SET last_mdm_checkin_at = NOW(6) - INTERVAL 16 MINUTE WHERE host_id = ?`, a.ID)
	require.NoError(t, f.ds.OpenframeRecordWindowsMDMCheckIn(ctxA, "uuid-hm-shared"))
	require.WithinDuration(t, time.Now(), *f.hostMDMRow(t, a).LastCheckInAt, time.Minute)
}

func TestOpenframeHostWindowsMDMFollowsHost(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	h := f.host(t, "hm-a", "uuid-hm-a", f.teamA.ID)
	ctx := fleet.NewOpenframeHostWindowsMDMContext(openframeSharedCtx(t.Context()))
	require.NoError(t, f.ds.OpenframeSetHostWindowsMDM(ctx, h.ID, fleet.OpenframeHostWindowsMDM{Enrolled: true, MDMName: fleet.WellKnownMDMFleet}))

	require.NoError(t, f.ds.AddHostsToTeam(ctx, fleet.NewAddHostsToTeamParams(&f.teamB.ID, []uint{h.ID})))
	require.Equal(t, &f.teamB.ID, f.hostMDMRow(t, h).TeamID)

	require.NoError(t, f.ds.DeleteHost(ctx, h.ID))
	require.Nil(t, f.hostMDMRow(t, h))
}
