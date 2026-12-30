// OPENFRAME(macos-enrollment)
package mysql

import (
	"context"
	"testing"
	"time"

	"github.com/fleetdm/fleet/v4/server/fleet"
	apple_mdm "github.com/fleetdm/fleet/v4/server/mdm/apple"
	"github.com/fleetdm/fleet/v4/server/mdm/apple/mobileconfig"
	"github.com/stretchr/testify/require"
)

const openframeTestMDMURL = "https://tenant.example.com/mdm/apple/mdm"

func TestOpenframeMacOSHostMDM(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := openframeSharedCtx(t.Context())
	a, b := f.mac(t, "mac-a", "uuid-mac-a", f.teamA.ID), f.mac(t, "mac-b", "uuid-mac-b", f.teamB.ID)
	pc := f.host(t, "pc", "uuid-pc", f.teamA.ID)
	report := func(h *fleet.Host, enrolled bool, name string) {
		require.NoError(t, f.ds.SetOrUpdateMDMData(ctx, h.ID, false, enrolled, openframeTestMDMURL, false, name, "", false))
	}

	require.NoError(t, f.ds.OpenframeRecordMacOSHostMDM(ctx, a.ID))
	require.Nil(t, f.hostMDMRow(t, a), "nothing reported yet")

	report(a, false, "")
	report(b, true, "Jamf")
	report(pc, true, fleet.WellKnownMDMFleet)
	require.NoError(t, f.ds.OpenframeRecordMacOSHostMDM(t.Context(), a.ID))
	require.Nil(t, f.hostMDMRow(t, a), "nothing outside shared mode")

	for _, h := range []*fleet.Host{a, b, pc} {
		require.NoError(t, f.ds.OpenframeRecordMacOSHostMDM(ctx, h.ID))
	}
	require.Nil(t, f.hostMDMRow(t, pc), "only Macs")
	row := f.hostMDMRow(t, a)
	require.Equal(t, &f.teamA.ID, row.TeamID)
	require.Equal(t, new(false), row.MDMEnrolled)
	require.Empty(t, row.MDMName)
	row = f.hostMDMRow(t, b)
	require.Equal(t, &f.teamB.ID, row.TeamID)
	require.Equal(t, new(true), row.MDMEnrolled)
	require.Equal(t, "Jamf", row.MDMName)

	report(a, true, fleet.WellKnownMDMFleet)
	require.NoError(t, f.ds.OpenframeRecordMacOSHostMDM(ctx, a.ID))
	row = f.hostMDMRow(t, a)
	require.Equal(t, new(true), row.MDMEnrolled)
	require.Equal(t, fleet.WellKnownMDMFleet, row.MDMName)

	f.exec(t, `UPDATE openframe_host_mdm SET updated_at = '2026-01-01 00:00:00' WHERE host_id = ?`, a.ID)
	require.NoError(t, f.ds.OpenframeRecordMacOSHostMDM(ctx, a.ID))
	require.Equal(t, "2026-01-01", f.hostMDMRow(t, a).UpdatedAt.Format(time.DateOnly), "the same report changes nothing")
}

func TestOpenframeMacOSHostMDMFollowsEnrollment(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := openframeSharedCtx(t.Context())
	mac, other := f.mac(t, "mac-a", "uuid-mac-a", f.teamA.ID), f.enrolledMac(t, "mac-b", f.teamB.ID)
	f.exec(t, `UPDATE hosts SET hardware_serial = 'serial-mac-a' WHERE id = ?`, mac.ID)
	require.NoError(t, f.ds.SetOrUpdateMDMData(ctx, mac.ID, false, false, "", false, "", "", false))

	require.NoError(t, f.ds.MDMAppleUpsertHost(ctx, &fleet.Host{
		HardwareSerial: "serial-mac-a", UUID: mac.UUID, HardwareModel: "MacBookPro16,1", Platform: "darwin",
	}, false))
	row := f.hostMDMRow(t, mac)
	require.Equal(t, &f.teamA.ID, row.TeamID)
	require.Equal(t, new(true), row.MDMEnrolled)
	require.Equal(t, fleet.WellKnownMDMFleet, row.MDMName, "known before the Mac reports it")
	require.Nil(t, f.hostMDMRow(t, other))

	_, _, err := f.ds.MDMTurnOff(ctx, mac.UUID)
	require.NoError(t, err)
	row = f.hostMDMRow(t, mac)
	require.Equal(t, new(false), row.MDMEnrolled)
	require.Empty(t, row.MDMName)
}

func TestOpenframeMacOSMDMCheckIn(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := openframeSharedCtx(t.Context())
	a, b := f.enrolledMac(t, "mac-a", f.teamA.ID), f.enrolledMac(t, "mac-b", f.teamB.ID)
	checkIn := func(h *fleet.Host) { require.NoError(t, f.ds.OpenframeRecordMacOSMDMCheckIn(ctx, h.UUID)) }

	require.NoError(t, f.ds.OpenframeRecordMacOSMDMCheckIn(t.Context(), a.UUID))
	require.Nil(t, f.hostMDMRow(t, a), "nothing outside shared mode")

	checkIn(a)
	row := f.hostMDMRow(t, a)
	require.Equal(t, &f.teamA.ID, row.TeamID)
	require.NotNil(t, row.LastCheckInAt)
	require.Nil(t, row.MDMEnrolled)
	require.Nil(t, f.hostMDMRow(t, b))

	f.exec(t, `UPDATE openframe_host_mdm SET last_mdm_checkin_at = CURRENT_TIMESTAMP(6) - INTERVAL 10 MINUTE WHERE host_id = ?`, a.ID)
	recent := f.hostMDMRow(t, a).LastCheckInAt
	checkIn(a)
	require.Equal(t, recent, f.hostMDMRow(t, a).LastCheckInAt, "at most once every 15 minutes")

	f.exec(t, `UPDATE openframe_host_mdm SET last_mdm_checkin_at = CURRENT_TIMESTAMP(6) - INTERVAL 16 MINUTE WHERE host_id = ?`, a.ID)
	old := f.hostMDMRow(t, a).LastCheckInAt
	checkIn(a)
	require.True(t, f.hostMDMRow(t, a).LastCheckInAt.After(*old))

	f.exec(t, `UPDATE nano_devices SET enroll_team_id = ? WHERE id = ?`, f.teamA.ID, b.UUID)
	checkIn(b)
	require.Nil(t, f.hostMDMRow(t, b), "a device enrolled into another tenant")
}

func TestOpenframeAppleEnrollmentTeams(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	a, b, none := f.enrolledMac(t, "mac-a", f.teamA.ID), f.enrolledMac(t, "mac-b", f.teamB.ID), f.enrolledMac(t, "mac-c", f.teamB.ID)
	f.exec(t, `UPDATE nano_devices SET enroll_team_id = NULL WHERE id = ?`, none.UUID)

	teams, err := f.ds.OpenframeAppleEnrollmentTeams(t.Context(), []string{a.UUID, b.UUID, none.UUID, "unknown"})
	require.NoError(t, err)
	require.Equal(t, map[string]uint{a.UUID: f.teamA.ID, b.UUID: f.teamB.ID}, teams)

	teams, err = f.ds.OpenframeAppleEnrollmentTeams(t.Context(), nil)
	require.NoError(t, err)
	require.Empty(t, teams)
}

func (f *openframeWindowsMDMFixture) fleetdProfiles(t *testing.T) {
	for _, team := range []*fleet.Team{f.teamA, f.teamB} {
		require.NoError(t, f.ds.BulkUpsertMDMAppleConfigProfiles(t.Context(), []*fleet.MDMAppleConfigProfile{{
			TeamID: &team.ID, Identifier: mobileconfig.FleetdConfigPayloadIdentifier, Name: "Fleetd configuration",
			Scope: fleet.PayloadScopeSystem, Mobileconfig: []byte("<?xml " + team.Name),
		}}))
	}
}

// reconcileApple computes what one run of the Apple profile schedule would send, by device uuid and the profile's team.
func (f *openframeWindowsMDMFixture) reconcileApple(t *testing.T, ctx context.Context) (toInstall, toRemove map[string][]uint) {
	hosts, profiles, labels, current, err := f.ds.GetAppleProfileReconcileSnapshot(ctx, "", 100)
	require.NoError(t, err)
	byTeam, teamOf := make(map[uint][]*fleet.AppleProfileForReconcile), make(map[string]uint)
	for _, p := range profiles {
		byTeam[p.TeamID] = append(byTeam[p.TeamID], p)
		teamOf[p.ProfileUUID] = p.TeamID
	}
	install, remove := apple_mdm.ComputeReconcileDeltas(hosts, labels, current, byTeam, nil)
	teams := func(payloads []*fleet.MDMAppleProfilePayload) map[string][]uint {
		got := make(map[string][]uint)
		for _, p := range payloads {
			got[p.HostUUID] = append(got[p.HostUUID], teamOf[p.ProfileUUID])
		}
		return got
	}
	return teams(install), teams(remove)
}

func TestOpenframeAppleProfilesStayInTheTenant(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := openframeSharedCtx(t.Context())
	a, b := f.enrolledMac(t, "mac-a", f.teamA.ID), f.enrolledMac(t, "mac-b", f.teamB.ID)
	f.fleetdProfiles(t)

	installs, removes := f.reconcileApple(t, ctx)
	require.Equal(t, map[string][]uint{a.UUID: {f.teamA.ID}, b.UUID: {f.teamB.ID}}, installs)
	require.Empty(t, removes)

	twin := f.mac(t, "mac-a-twin", a.UUID, f.teamB.ID)
	installs, removes = f.reconcileApple(t, ctx)
	require.Equal(t, map[string][]uint{b.UUID: {f.teamB.ID}}, installs, "nothing for a Mac whose uuid another tenant's host has")
	require.Empty(t, removes)
	host, err := f.ds.GetAppleMDMHostForReconcile(ctx, a.UUID)
	require.NoError(t, err)
	require.Nil(t, host)

	installs, _ = f.reconcileApple(t, t.Context())
	require.ElementsMatch(t, []uint{f.teamA.ID, f.teamB.ID}, installs[a.UUID], "outside shared mode as upstream")

	f.exec(t, `UPDATE hosts SET team_id = ? WHERE id = ?`, f.teamA.ID, twin.ID)
	installs, _ = f.reconcileApple(t, ctx)
	require.NotContains(t, installs, a.UUID, "two hosts of one tenant can't share the device either")

	f.exec(t, `UPDATE hosts SET uuid = 'uuid-other' WHERE id = ?`, twin.ID)
	host, err = f.ds.GetAppleMDMHostForReconcile(ctx, a.UUID)
	require.NoError(t, err)
	require.NotNil(t, host)
	require.Equal(t, a.ID, host.HostID)
}

func TestOpenframeAppleProfilesNeedTheTenantsEnrollment(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := openframeSharedCtx(t.Context())
	mac := f.enrolledMac(t, "mac-a", f.teamA.ID)
	f.fleetdProfiles(t)

	for _, enrolledInto := range []*uint{&f.teamB.ID, nil} {
		f.exec(t, `UPDATE nano_devices SET enroll_team_id = ? WHERE id = ?`, enrolledInto, mac.UUID)
		installs, removes := f.reconcileApple(t, ctx)
		require.Empty(t, installs)
		require.Empty(t, removes)
		host, err := f.ds.GetAppleMDMHostForReconcile(ctx, mac.UUID)
		require.NoError(t, err)
		require.Nil(t, host)
	}
}

func TestOpenframeAppleReconcileHostsStmt(t *testing.T) {
	stmt, err := openframeAppleReconcileHostsStmt(t.Context(), "SELECT 1")
	require.NoError(t, err)
	require.Equal(t, "SELECT 1", stmt)

	_, err = openframeAppleReconcileHostsStmt(openframeSharedCtx(t.Context()), "SELECT 1")
	require.ErrorContains(t, err, "re-apply the tenant fence")
}
