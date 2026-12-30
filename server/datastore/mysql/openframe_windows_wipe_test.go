// OPENFRAME(windows-wipe)
package mysql

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

const openframeTestWipeLocURI = "./Device/Vendor/MSFT/RemoteWipe/doWipeProtected"

func openframeWipeCtx(ctx context.Context, teamID uint) context.Context {
	return fleet.NewOpenframeModeContext(openframePinnedSharedCtx(ctx, teamID))
}

func (f *openframeWindowsMDMFixture) wipe(ctx context.Context, h *fleet.Host) (string, error) {
	cmd := &fleet.MDMWindowsCommand{CommandUUID: uuid.NewString(), RawCommand: []byte("<Exec></Exec>"), TargetLocURI: openframeTestWipeLocURI}
	return cmd.CommandUUID, f.ds.WipeHostViaWindowsMDM(ctx, h, cmd)
}

func (f *openframeWindowsMDMFixture) deviceAnswers(t *testing.T, deviceID, cmdUUID, status string) *fleet.MDMWindowsSaveResponseResult {
	ctx := fleet.NewOpenframeModeContext(openframeSharedCtx(t.Context()))
	enrolled, err := f.ds.MDMWindowsGetEnrolledDeviceWithDeviceID(ctx, deviceID)
	require.NoError(t, err)
	resp := createResponseAsEnrichedSyncML(t, enrolled, nil)
	resp.CmdRefUUIDs = append(resp.CmdRefUUIDs, cmdUUID)
	resp.CmdRefUUIDToStatus[cmdUUID] = fleet.SyncMLCmd{Data: &status}
	result, err := f.ds.MDMWindowsSaveResponse(ctx, enrolled, resp, nil)
	require.NoError(t, err)
	return result
}

func (f *openframeWindowsMDMFixture) requireWipe(t *testing.T, ctx context.Context, h *fleet.Host, device fleet.DeviceStatus, pending fleet.PendingDeviceAction) {
	status, err := f.ds.GetHostLockWipeStatus(ctx, h)
	require.NoError(t, err)
	require.Equal(t, device, status.DeviceStatus())
	require.Equal(t, pending, status.PendingAction())
}

func TestOpenframeWindowsWipeLifecycle(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	hostA := f.host(t, "wipe-a", "uuid-wipe-a", f.teamA.ID)
	hostB := f.host(t, "wipe-b", "uuid-wipe-b", f.teamB.ID)
	f.enroll(t, "hw-a", "dev-a", hostA.UUID, &f.teamA.ID)
	f.enroll(t, "hw-b", "dev-b", hostB.UUID, &f.teamB.ID)
	ctxA, ctxB := openframeWipeCtx(t.Context(), f.teamA.ID), openframeWipeCtx(t.Context(), f.teamB.ID)

	cmdUUID, err := f.wipe(ctxA, hostA)
	require.NoError(t, err)
	f.requireWipe(t, ctxA, hostA, fleet.DeviceStatusUnlocked, fleet.PendingActionWipe)
	f.requireWipe(t, ctxB, hostB, fleet.DeviceStatusUnlocked, fleet.PendingActionNone)
	require.Equal(t, 1, f.count(t, `SELECT COUNT(*) FROM windows_mdm_command_queue WHERE command_uuid = ? AND enrollment_id = ?`,
		cmdUUID, f.enrollmentID(t, "hw-a")))
	require.Equal(t, 1, f.count(t, `SELECT COUNT(*) FROM windows_mdm_command_queue WHERE command_uuid = ?`, cmdUUID))

	result := f.deviceAnswers(t, "dev-a", cmdUUID, "500")
	require.NotNil(t, result)
	require.NotNil(t, result.WipeFailed)
	require.Equal(t, hostA.ID, result.WipeFailed.OpenframeWipe.HostID)
	require.Equal(t, &f.teamA.ID, result.WipeFailed.OpenframeWipe.TeamID)
	f.requireWipe(t, ctxA, hostA, fleet.DeviceStatusUnlocked, fleet.PendingActionNone)

	cmdUUID, err = f.wipe(ctxA, hostA)
	require.NoError(t, err)
	result = f.deviceAnswers(t, "dev-a", cmdUUID, "200")
	require.NotNil(t, result)
	require.NotNil(t, result.WipeSucceeded)
	require.Equal(t, hostA.UUID, result.WipeSucceeded.HostUUID)
	require.Equal(t, hostA.ID, result.WipeSucceeded.OpenframeWipe.HostID)
	require.NotNil(t, f.deviceAnswers(t, "dev-a", cmdUUID, "200").WipeSucceeded, "a repeated answer is reported again")
	f.requireWipe(t, ctxA, hostA, fleet.DeviceStatusWiped, fleet.PendingActionNone)

	_, err = f.wipe(ctxA, hostA)
	var conflict interface{ Status() int }
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, http.StatusConflict, conflict.Status(), "a wiped host isn't wiped again")

	cmdB, err := f.wipe(ctxB, hostB)
	require.NoError(t, err)
	require.NotEqual(t, cmdUUID, cmdB)

	require.NoError(t, f.ds.OpenframeMDMWindowsPrepareEnrollment(openframeSharedCtx(t.Context()), hostA.ID, hostA.UUID, "hw-a", "dev-a2", f.teamA.ID))
	f.enroll(t, "hw-a", "dev-a2", hostA.UUID, &f.teamA.ID)
	f.requireWipe(t, ctxA, hostA, fleet.DeviceStatusUnlocked, fleet.PendingActionNone)
	f.requireWipe(t, ctxB, hostB, fleet.DeviceStatusUnlocked, fleet.PendingActionWipe)
	require.Zero(t, f.count(t, `SELECT COUNT(*) FROM windows_mdm_command_queue WHERE enrollment_id = ?`, f.enrollmentID(t, "hw-a")),
		"the old wipe isn't sent to the re-enrolled device")
}

func TestOpenframeWindowsWipeNeedsOneDevice(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctxA, ctxB := openframeWipeCtx(t.Context(), f.teamA.ID), openframeWipeCtx(t.Context(), f.teamB.ID)
	host := f.host(t, "one-a", "uuid-one", f.teamA.ID)
	f.enroll(t, "hw-one", "dev-one", host.UUID, &f.teamA.ID)

	requireRefused := func(ctx context.Context, h *fleet.Host, msg string) {
		t.Helper()
		cmdUUID, err := f.wipe(ctx, h)
		var invalid *fleet.InvalidArgumentError
		require.ErrorAs(t, err, &invalid)
		require.ErrorContains(t, err, msg)
		require.Zero(t, f.count(t, `SELECT COUNT(*) FROM windows_mdm_commands WHERE command_uuid = ?`, cmdUUID))
		require.Zero(t, f.count(t, `SELECT COUNT(*) FROM host_mdm_actions WHERE host_id = ?`, h.ID))
	}

	foreign := f.host(t, "one-b", host.UUID, f.teamB.ID)
	requireRefused(ctxB, foreign, "doesn't have MDM turned on")
	requireRefused(ctxA, host, "doesn't identify one device")
	f.setUUID(t, foreign, "uuid-foreign")

	clone := f.host(t, "one-clone", host.UUID, f.teamA.ID)
	requireRefused(ctxA, clone, "doesn't identify one device")
	requireRefused(ctxA, host, "doesn't identify one device")
	f.setUUID(t, clone, "uuid-clone")

	_, err := f.wipe(ctxA, host)
	require.NoError(t, err)

	twice := f.host(t, "one-twice", "uuid-twice", f.teamA.ID)
	f.enroll(t, "hw-twice-1", "dev-twice-1", twice.UUID, &f.teamA.ID)
	f.seed(t, "hw-twice-2", "dev-twice-2", twice.UUID, &f.teamA.ID)
	requireRefused(ctxA, twice, "doesn't identify one device")
	f.seed(t, "hw-foreign", "dev-foreign", "uuid-enrolled-b", &f.teamB.ID)
	requireRefused(ctxA, f.host(t, "one-foreign-enrollment", "uuid-enrolled-b", f.teamA.ID), "doesn't have MDM turned on")

	requireRefused(ctxA, f.host(t, "one-empty", "", f.teamA.ID), "doesn't identify one device")
	requireRefused(ctxA, f.host(t, "one-off", "uuid-off", f.teamA.ID), "doesn't have MDM turned on")
}

func TestOpenframeWindowsWipeOutsideOpenframeModeAsUpstream(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	host := f.host(t, "up-a", "uuid-up", f.teamA.ID)
	f.host(t, "up-b", "uuid-up", f.teamA.ID)
	f.enroll(t, "hw-up", "dev-up", host.UUID, nil)

	cmdUUID, err := f.wipe(t.Context(), host)
	require.NoError(t, err)
	require.Equal(t, 1, f.count(t, `SELECT COUNT(*) FROM windows_mdm_command_queue WHERE command_uuid = ?`, cmdUUID))
}

func (f *openframeWindowsMDMFixture) setUUID(t *testing.T, h *fleet.Host, hostUUID string) {
	ExecAdhocSQL(t, f.ds, func(q sqlx.ExtContext) error {
		_, err := q.ExecContext(t.Context(), `UPDATE hosts SET uuid = ? WHERE id = ?`, hostUUID, h.ID)
		return err
	})
}

func (f *openframeWindowsMDMFixture) queued(t *testing.T, cmdUUID string) int {
	return f.count(t, `SELECT COUNT(*) FROM windows_mdm_command_queue WHERE command_uuid = ? AND acked_at IS NULL`, cmdUUID)
}

func TestOpenframeWindowsWipeDelivery(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := openframeWipeCtx(t.Context(), f.teamA.ID)
	device := fleet.NewOpenframeModeContext(openframeSharedCtx(t.Context()))

	cases := []struct {
		name    string
		change  func(t *testing.T, h *fleet.Host, id string)
		send    bool
		hostCut bool
	}{
		{name: "unchanged", send: true, change: func(*testing.T, *fleet.Host, string) {}},
		{name: "agent re-enrolled", send: true, change: func(t *testing.T, h *fleet.Host, id string) {
			got, err := f.ds.Host(ctx, h.ID)
			require.NoError(t, err)
			_, err = f.ds.EnrollOrbit(ctx, fleet.WithEnrollOrbitNodeKey(uuid.NewString()), fleet.WithEnrollOrbitTeamID(&f.teamA.ID),
				fleet.WithEnrollOrbitHostInfo(fleet.OrbitHostInfo{HardwareUUID: h.UUID, Platform: "windows", OsqueryIdentifier: *got.OsqueryHostID}))
			require.NoError(t, err)
		}},
		{name: "moved to another tenant", change: func(t *testing.T, h *fleet.Host, id string) { f.host(t, "b-"+id, h.UUID, f.teamB.ID) }},
		{name: "another host of the tenant has the uuid", change: func(t *testing.T, h *fleet.Host, id string) { f.host(t, "c-"+id, h.UUID, f.teamA.ID) }},
		{name: "second enrollment", change: func(t *testing.T, h *fleet.Host, id string) {
			f.seed(t, "hw2-"+id, "dev2-"+id, h.UUID, &f.teamA.ID)
		}},
		{name: "enrollment linked to another host", change: func(t *testing.T, h *fleet.Host, id string) {
			other := f.host(t, "o-"+id, "uuid-other-"+id, f.teamA.ID)
			ExecAdhocSQL(t, f.ds, func(q sqlx.ExtContext) error {
				_, err := q.ExecContext(t.Context(), `UPDATE mdm_windows_enrollments SET host_uuid = ? WHERE mdm_hardware_id = ?`, other.UUID, "hw-"+id)
				return err
			})
		}},
		{name: "host transferred", change: func(t *testing.T, h *fleet.Host, id string) {
			ExecAdhocSQL(t, f.ds, func(q sqlx.ExtContext) error {
				_, err := q.ExecContext(t.Context(), `UPDATE hosts SET team_id = ? WHERE id = ?`, f.teamB.ID, h.ID)
				return err
			})
		}},
		{name: "host deleted", hostCut: true, change: func(t *testing.T, h *fleet.Host, id string) {
			require.NoError(t, f.ds.DeleteHost(ctx, h.ID))
		}},
		{name: "host deleted and enrolled again", hostCut: true, change: func(t *testing.T, h *fleet.Host, id string) {
			require.NoError(t, f.ds.DeleteHost(ctx, h.ID))
			f.host(t, "again-"+id, h.UUID, f.teamA.ID)
		}},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := fmt.Sprint(i)
			h := f.host(t, "d-"+id, "uuid-d-"+id, f.teamA.ID)
			f.enroll(t, "hw-"+id, "dev-"+id, h.UUID, &f.teamA.ID)
			enrollmentID := f.enrollmentID(t, "hw-"+id)
			cmdUUID, err := f.wipe(ctx, h)
			require.NoError(t, err)
			tc.change(t, h, id)

			send, canceled, err := f.ds.OpenframeCheckWindowsWipeDelivery(device, enrollmentID, cmdUUID)
			require.NoError(t, err)
			require.Equal(t, tc.send, send)
			if tc.send {
				require.Nil(t, canceled)
				require.Equal(t, 1, f.queued(t, cmdUUID))
				return
			}
			require.NotNil(t, canceled)
			require.Equal(t, &f.teamA.ID, canceled.TeamID, "the tenant that asked for the wipe")
			if tc.hostCut {
				require.Zero(t, canceled.HostID)
			} else {
				require.Equal(t, h.ID, canceled.HostID)
				require.Equal(t, "d-"+id, canceled.Host().DisplayName())
			}
			require.Zero(t, f.queued(t, cmdUUID))
			require.Zero(t, f.count(t, `SELECT COUNT(*) FROM host_mdm_actions WHERE wipe_ref = ?`, cmdUUID))
			require.Zero(t, f.count(t, `SELECT has_pending_commands FROM mdm_windows_enrollments WHERE id = ?`, enrollmentID),
				"the device isn't asked to sync for a canceled wipe")

			send, canceled, err = f.ds.OpenframeCheckWindowsWipeDelivery(device, enrollmentID, cmdUUID)
			require.NoError(t, err)
			require.False(t, send)
			require.Nil(t, canceled, "canceled once")
		})
	}

	t.Run("moved device is not wiped when the other tenant's host goes", func(t *testing.T) {
		h := f.host(t, "gone", "uuid-gone", f.teamA.ID)
		f.enroll(t, "hw-gone", "dev-gone", h.UUID, &f.teamA.ID)
		cmdUUID, err := f.wipe(ctx, h)
		require.NoError(t, err)
		foreign := f.host(t, "gone-b", h.UUID, f.teamB.ID)
		_, _, err = f.ds.OpenframeCheckWindowsWipeDelivery(device, f.enrollmentID(t, "hw-gone"), cmdUUID)
		require.NoError(t, err)
		require.NoError(t, f.ds.DeleteHost(openframeWipeCtx(t.Context(), f.teamB.ID), foreign.ID))
		cmds, err := f.ds.MDMWindowsGetPendingCommands(device, f.enrollmentID(t, "hw-gone"))
		require.NoError(t, err)
		require.Empty(t, cmds)
		f.requireWipe(t, ctx, h, fleet.DeviceStatusUnlocked, fleet.PendingActionNone)
	})

	t.Run("answered wipe is not sent again", func(t *testing.T) {
		h := f.host(t, "ans", "uuid-ans", f.teamA.ID)
		f.enroll(t, "hw-ans", "dev-ans", h.UUID, &f.teamA.ID)
		cmdUUID, err := f.wipe(ctx, h)
		require.NoError(t, err)
		f.deviceAnswers(t, "dev-ans", cmdUUID, "500")
		send, canceled, err := f.ds.OpenframeCheckWindowsWipeDelivery(device, f.enrollmentID(t, "hw-ans"), cmdUUID)
		require.NoError(t, err)
		require.False(t, send)
		require.Nil(t, canceled, "a replica that still shows it queued doesn't send it, and it has its result")
	})

	t.Run("enrollment gone", func(t *testing.T) {
		send, canceled, err := f.ds.OpenframeCheckWindowsWipeDelivery(device, 999999, uuid.NewString())
		require.NoError(t, err)
		require.False(t, send)
		require.Nil(t, canceled)
	})
}

func TestOpenframeWindowsWipeLostWithEnrollment(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx, shared := openframeWipeCtx(t.Context(), f.teamA.ID), openframeSharedCtx(t.Context())
	hostA := f.host(t, "lost-a", "uuid-lost-a", f.teamA.ID)
	hostB := f.host(t, "lost-b", "uuid-lost-b", f.teamB.ID)
	f.enroll(t, "hw-lost-a", "dev-lost-a", hostA.UUID, &f.teamA.ID)
	f.enroll(t, "hw-lost-b", "dev-lost-b", hostB.UUID, &f.teamB.ID)
	cmdUUID, err := f.wipe(ctx, hostA)
	require.NoError(t, err)
	cmdB, err := f.wipe(openframeWipeCtx(t.Context(), f.teamB.ID), hostB)
	require.NoError(t, err)

	pending := func(filter fleet.OpenframeWindowsWipeFilter) []string {
		wipes, err := f.ds.OpenframePendingWindowsWipes(shared, filter)
		require.NoError(t, err)
		ids := make([]string, 0, len(wipes))
		for _, w := range wipes {
			ids = append(ids, w.CommandUUID)
		}
		return ids
	}
	require.Empty(t, pending(fleet.OpenframeWindowsWipeFilter{}))
	require.Empty(t, pending(fleet.OpenframeWindowsWipeFilter{HostUUID: hostA.UUID}), "a host uuid counts only with its tenant")
	require.Empty(t, pending(fleet.OpenframeWindowsWipeFilter{HostUUID: hostA.UUID, TeamID: &f.teamB.ID}))
	require.Equal(t, []string{cmdUUID}, pending(fleet.OpenframeWindowsWipeFilter{HostUUID: hostA.UUID, TeamID: &f.teamA.ID}))
	require.Equal(t, []string{cmdUUID}, pending(fleet.OpenframeWindowsWipeFilter{MDMHardwareID: "hw-lost-a"}))
	require.Equal(t, []string{cmdB}, pending(fleet.OpenframeWindowsWipeFilter{MDMDeviceID: "dev-lost-b"}))

	t.Run("a new hardware id leaves no stuck wipe", func(t *testing.T) {
		require.Empty(t, pending(fleet.OpenframeWindowsWipeFilter{MDMHardwareID: "hw-lost-new"}))
		require.NoError(t, f.ds.OpenframeMDMWindowsPrepareEnrollment(shared, hostA.ID, hostA.UUID, "hw-lost-new", "dev-lost-new", f.teamA.ID))
		f.requireWipe(t, ctx, hostA, fleet.DeviceStatusUnlocked, fleet.PendingActionWipe)
		require.Equal(t, 1, f.queued(t, cmdUUID), "kept until the new enrollment is stored")

		f.enroll(t, "hw-lost-new", "dev-lost-new", hostA.UUID, &f.teamA.ID)
		require.Empty(t, pending(fleet.OpenframeWindowsWipeFilter{HostUUID: hostA.UUID, TeamID: &f.teamA.ID, ExceptMDMHardwareID: "hw-lost-a"}),
			"a wipe queued for the excepted enrollment is not another one's")
		wipes, err := f.ds.OpenframePendingWindowsWipes(shared, fleet.OpenframeWindowsWipeFilter{
			HostUUID: hostA.UUID, TeamID: &f.teamA.ID, ExceptMDMHardwareID: "hw-lost-new",
		})
		require.NoError(t, err)
		require.Len(t, wipes, 1)
		canceled, err := f.ds.OpenframeCancelWindowsWipe(shared, wipes[0])
		require.NoError(t, err)
		require.True(t, canceled)
		require.Equal(t, hostA.ID, wipes[0].HostID)
		f.requireWipe(t, ctx, hostA, fleet.DeviceStatusUnlocked, fleet.PendingActionNone)
		require.Zero(t, f.queued(t, cmdUUID))
	})

	t.Run("the enrollment is deleted", func(t *testing.T) {
		wipes, err := f.ds.OpenframePendingWindowsWipes(shared, fleet.OpenframeWindowsWipeFilter{MDMDeviceID: "dev-lost-b"})
		require.NoError(t, err)
		require.Len(t, wipes, 1)
		require.NoError(t, f.ds.MDMWindowsDeleteEnrolledDeviceWithDeviceID(shared, "dev-lost-b"))
		canceled, err := f.ds.OpenframeCancelWindowsWipe(shared, wipes[0])
		require.NoError(t, err)
		require.True(t, canceled)
		require.Zero(t, f.count(t, `SELECT COUNT(*) FROM host_mdm_actions WHERE wipe_ref IS NOT NULL`))
	})

	t.Run("answered meanwhile", func(t *testing.T) {
		h := f.host(t, "lost-c", "uuid-lost-c", f.teamA.ID)
		f.enroll(t, "hw-lost-c", "dev-lost-c", h.UUID, &f.teamA.ID)
		cmd, err := f.wipe(ctx, h)
		require.NoError(t, err)
		wipes, err := f.ds.OpenframePendingWindowsWipes(shared, fleet.OpenframeWindowsWipeFilter{MDMDeviceID: "dev-lost-c"})
		require.NoError(t, err)
		f.deviceAnswers(t, "dev-lost-c", cmd, "200")
		canceled, err := f.ds.OpenframeCancelWindowsWipe(shared, wipes[0])
		require.NoError(t, err)
		require.False(t, canceled)
		f.requireWipe(t, ctx, h, fleet.DeviceStatusWiped, fleet.PendingActionNone)
	})
}

func TestOpenframeWindowsWipeAfterHostDeletion(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := openframeWipeCtx(t.Context(), f.teamA.ID)
	h1 := f.host(t, "del-1", "uuid-del", f.teamA.ID)
	f.enroll(t, "hw-del", "dev-del", h1.UUID, &f.teamA.ID)
	orphan, err := f.wipe(ctx, h1)
	require.NoError(t, err)
	require.NoError(t, f.ds.DeleteHost(ctx, h1.ID))

	h2 := f.host(t, "del-2", h1.UUID, f.teamA.ID)
	cmdUUID, err := f.wipe(ctx, h2)
	require.NoError(t, err, "the deleted host's wipe is not the new host's")
	require.Zero(t, f.queued(t, orphan))
	require.Equal(t, 1, f.queued(t, cmdUUID))
	result := f.deviceAnswers(t, "dev-del", cmdUUID, "200")
	require.NotNil(t, result.WipeSucceeded)
	require.Equal(t, h2.ID, result.WipeSucceeded.OpenframeWipe.HostID)
}

func TestOpenframeWindowsWipeManyHosts(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := openframeWipeCtx(t.Context(), f.teamA.ID)
	const n = 20
	hosts := make([]*fleet.Host, n)
	for i := range n {
		id := fmt.Sprint(i)
		hosts[i] = f.host(t, "many-"+id, "uuid-many-"+id, f.teamA.ID)
		f.enroll(t, "hw-many-"+id, "dev-many-"+id, hosts[i].UUID, &f.teamA.ID)
	}
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i, h := range hosts {
		wg.Go(func() { _, errs[i] = f.wipe(ctx, h) })
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
}

func TestOpenframeWindowsWipeSurvivesReenroll(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := openframeWipeCtx(t.Context(), f.teamA.ID)
	cases := []struct {
		name     string
		platform string
		reenroll func(t *testing.T, ctx context.Context, h *fleet.Host, osqueryID, platform string)
	}{
		{"orbit", "windows", func(t *testing.T, ctx context.Context, h *fleet.Host, osqueryID, platform string) {
			_, err := f.ds.EnrollOrbit(ctx,
				fleet.WithEnrollOrbitHostInfo(fleet.OrbitHostInfo{HardwareUUID: h.UUID, Platform: platform, OsqueryIdentifier: osqueryID}),
				fleet.WithEnrollOrbitNodeKey(uuid.NewString()), fleet.WithEnrollOrbitTeamID(&f.teamA.ID))
			require.NoError(t, err)
		}},
		{"osquery", "windows", func(t *testing.T, ctx context.Context, h *fleet.Host, osqueryID, _ string) {
			_, err := f.ds.EnrollOsquery(ctx, fleet.WithEnrollOsqueryHostID(osqueryID), fleet.WithEnrollOsqueryHardwareUUID(h.UUID),
				fleet.WithEnrollOsqueryNodeKey(uuid.NewString()), fleet.WithEnrollOsqueryTeamID(&f.teamA.ID))
			require.NoError(t, err)
		}},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := string(rune('a' + i))
			h := f.host(t, "re-"+id, "uuid-re-"+id, f.teamA.ID)
			f.enroll(t, "hw-re-"+id, "dev-re-"+id, h.UUID, &f.teamA.ID)
			var osqueryID string
			require.NoError(t, sqlx.GetContext(ctx, f.ds.reader(ctx), &osqueryID, `SELECT osquery_host_id FROM hosts WHERE id = ?`, h.ID))
			reenroll := func(ctx context.Context, platform string) {
				tc.reenroll(t, ctx, h, osqueryID, platform)
				require.Equal(t, 1, f.count(t, `SELECT COUNT(*) FROM hosts WHERE uuid = ?`, h.UUID))
			}

			cmdUUID, err := f.wipe(ctx, h)
			require.NoError(t, err)
			ExecAdhocSQL(t, f.ds, func(q sqlx.ExtContext) error {
				_, err := q.ExecContext(ctx, `UPDATE host_mdm_actions SET lock_ref = 'lock', unlock_ref = 'unlock', unlock_pin = '123456' WHERE host_id = ?`, h.ID)
				return err
			})
			reenroll(ctx, "windows")
			f.requireWipe(t, ctx, h, fleet.DeviceStatusUnlocked, fleet.PendingActionWipe)
			require.Equal(t, 1, f.count(t, `SELECT COUNT(*) FROM host_mdm_actions WHERE host_id = ? AND lock_ref IS NULL AND unlock_ref IS NULL AND unlock_pin IS NULL`, h.ID))

			result := f.deviceAnswers(t, "dev-re-"+id, cmdUUID, "200")
			require.NotNil(t, result)
			require.NotNil(t, result.WipeSucceeded)
			f.requireWipe(t, ctx, h, fleet.DeviceStatusWiped, fleet.PendingActionNone)
			reenroll(ctx, "windows")
			require.Zero(t, f.count(t, `SELECT COUNT(*) FROM host_mdm_actions WHERE host_id = ?`, h.ID), "an answered wipe is cleared")

			_, err = f.wipe(ctx, h)
			require.NoError(t, err)
			reenroll(fleet.NewOpenframeTeamContext(t.Context(), f.teamA.ID), "windows")
			require.Zero(t, f.count(t, `SELECT COUNT(*) FROM host_mdm_actions WHERE host_id = ?`, h.ID), "outside OpenFrame mode as upstream")
		})
	}

	t.Run("reimaged to another OS", func(t *testing.T) {
		h := f.host(t, "re-linux", "uuid-re-linux", f.teamA.ID)
		f.enroll(t, "hw-re-linux", "dev-re-linux", h.UUID, &f.teamA.ID)
		var osqueryID string
		require.NoError(t, sqlx.GetContext(ctx, f.ds.reader(ctx), &osqueryID, `SELECT osquery_host_id FROM hosts WHERE id = ?`, h.ID))
		_, err := f.wipe(ctx, h)
		require.NoError(t, err)
		cases[0].reenroll(t, ctx, h, osqueryID, "ubuntu")
		require.Zero(t, f.count(t, `SELECT COUNT(*) FROM host_mdm_actions WHERE host_id = ?`, h.ID))
	})
}

func TestOpenframeWindowsWipeQueuedOnce(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := openframeWipeCtx(t.Context(), f.teamA.ID)
	h := f.host(t, "once", "uuid-once", f.teamA.ID)
	f.enroll(t, "hw-once", "dev-once", h.UUID, &f.teamA.ID)

	const requests = 6
	errs := make([]error, requests)
	var wg sync.WaitGroup
	for i := range requests {
		wg.Go(func() { _, errs[i] = f.wipe(ctx, h) })
	}
	wg.Wait()
	var queued int
	for _, err := range errs {
		if err == nil {
			queued++
			continue
		}
		var invalid *fleet.InvalidArgumentError
		require.ErrorAs(t, err, &invalid)
		require.ErrorContains(t, err, "pending wipe")
	}
	require.Equal(t, 1, queued)
	require.Equal(t, 1, f.count(t, `SELECT COUNT(*) FROM windows_mdm_command_queue WHERE enrollment_id = ?`, f.enrollmentID(t, "hw-once")))

	var cmdUUID string
	require.NoError(t, sqlx.GetContext(ctx, f.ds.reader(ctx), &cmdUUID, `SELECT wipe_ref FROM host_mdm_actions WHERE host_id = ?`, h.ID))
	require.NotNil(t, f.deviceAnswers(t, "dev-once", cmdUUID, "500").WipeFailed)
	_, err := f.wipe(ctx, h)
	require.NoError(t, err, "a failed wipe can be requested again")
}

func TestOpenframeWindowsWipeResultNamesItsHost(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := openframeWipeCtx(t.Context(), f.teamA.ID)
	clone := f.host(t, "named-clone", "uuid-named-clone", f.teamA.ID)
	h := f.host(t, "named", "uuid-named", f.teamA.ID)
	f.enroll(t, "hw-named", "dev-named", h.UUID, &f.teamA.ID)
	cmdUUID, err := f.wipe(ctx, h)
	require.NoError(t, err)
	ExecAdhocSQL(t, f.ds, func(q sqlx.ExtContext) error {
		_, err := q.ExecContext(ctx, `UPDATE hosts SET uuid = ? WHERE id = ?`, h.UUID, clone.ID)
		return err
	})

	result := f.deviceAnswers(t, "dev-named", cmdUUID, "200")
	require.NotNil(t, result)
	require.NotNil(t, result.WipeSucceeded)
	require.Equal(t, h.ID, result.WipeSucceeded.OpenframeWipe.HostID)
	require.Equal(t, "named", result.WipeSucceeded.OpenframeWipe.Host().DisplayName())
}

func TestOpenframeWindowsWipeRequestedDuringReenroll(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := openframeWipeCtx(t.Context(), f.teamA.ID)
	h := f.host(t, "during", "uuid-during", f.teamA.ID)
	f.enroll(t, "hw-during", "dev-during", h.UUID, &f.teamA.ID)

	var cmdUUID string
	require.NoError(t, f.ds.withTx(ctx, func(tx sqlx.ExtContext) error {
		var n int
		if err := sqlx.GetContext(ctx, tx, &n, `SELECT COUNT(*) FROM host_mdm_actions`); err != nil {
			return err
		}
		var err error
		cmdUUID, err = f.wipe(ctx, h)
		if err != nil {
			return err
		}
		return f.ds.openframeClearHostMDMActionsOnReenroll(ctx, tx, h.ID, "windows")
	}))
	f.requireWipe(t, ctx, h, fleet.DeviceStatusUnlocked, fleet.PendingActionWipe)
	send, canceled, err := f.ds.OpenframeCheckWindowsWipeDelivery(ctx, f.enrollmentID(t, "hw-during"), cmdUUID)
	require.NoError(t, err)
	require.True(t, send)
	require.Nil(t, canceled)
}

func TestOpenframeWindowsWipeCancelAnswered(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx, shared := openframeWipeCtx(t.Context(), f.teamA.ID), openframeSharedCtx(t.Context())
	cases := []struct {
		name     string
		answer   string
		unenroll bool
		canceled bool
	}{
		{name: "unanswered", canceled: true},
		{name: "unanswered, enrollment gone", unenroll: true, canceled: true},
		{name: "done", answer: "200"},
		{name: "failed", answer: "500"},
		{name: "failed, enrollment gone", answer: "500", unenroll: true},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := fmt.Sprint(i)
			h := f.host(t, "ca-"+id, "uuid-ca-"+id, f.teamA.ID)
			f.enroll(t, "hw-ca-"+id, "dev-ca-"+id, h.UUID, &f.teamA.ID)
			cmdUUID, err := f.wipe(ctx, h)
			require.NoError(t, err)
			wipes, err := f.ds.OpenframePendingWindowsWipes(shared, fleet.OpenframeWindowsWipeFilter{MDMDeviceID: "dev-ca-" + id})
			require.NoError(t, err)
			require.Len(t, wipes, 1)
			if tc.answer != "" {
				f.deviceAnswers(t, "dev-ca-"+id, cmdUUID, tc.answer)
			}
			if tc.unenroll {
				require.NoError(t, f.ds.MDMWindowsDeleteEnrolledDeviceWithDeviceID(shared, "dev-ca-"+id))
			}
			canceled, err := f.ds.OpenframeCancelWindowsWipe(shared, wipes[0])
			require.NoError(t, err)
			require.Equal(t, tc.canceled, canceled)
			if tc.answer == "200" {
				f.requireWipe(t, ctx, h, fleet.DeviceStatusWiped, fleet.PendingActionNone)
				require.Equal(t, 1, f.count(t, `SELECT COUNT(*) FROM windows_mdm_command_queue WHERE command_uuid = ?`, cmdUUID), "an answered command stays for its history")
			} else {
				require.Zero(t, f.count(t, `SELECT COUNT(*) FROM host_mdm_actions WHERE wipe_ref = ?`, cmdUUID))
			}
		})
	}
}

func TestOpenframeWindowsWipeSingleTenant(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := fleet.NewOpenframeModeContext(t.Context())
	h := f.host(t, "st", "uuid-st", f.teamA.ID)
	f.enroll(t, "hw-st", "dev-st", h.UUID, nil)
	enrollmentID := f.enrollmentID(t, "hw-st")

	clone := f.host(t, "st-clone", h.UUID, f.teamB.ID)
	_, err := f.wipe(ctx, h)
	require.ErrorContains(t, err, "doesn't identify one device")
	f.setUUID(t, clone, "uuid-st-clone")

	cmdUUID, err := f.wipe(ctx, h)
	require.NoError(t, err)
	_, err = f.wipe(ctx, h)
	require.ErrorContains(t, err, "pending wipe")
	send, canceled, err := f.ds.OpenframeCheckWindowsWipeDelivery(ctx, enrollmentID, cmdUUID)
	require.NoError(t, err)
	require.True(t, send)
	require.Nil(t, canceled)

	require.True(t, fleet.IsNotFound(f.ds.MDMWindowsDeleteEnrolledDeviceOnReenrollment(ctx, "hw-st-new")))
	f.requireWipe(t, ctx, h, fleet.DeviceStatusUnlocked, fleet.PendingActionWipe)
	wipes, err := f.ds.OpenframePendingWindowsWipes(ctx, fleet.OpenframeWindowsWipeFilter{HostUUID: h.UUID, ExceptMDMHardwareID: "hw-st-new"})
	require.NoError(t, err)
	require.Len(t, wipes, 1, "a new hardware id finds the wipe by the host uuid")
	require.Nil(t, wipes[0].TeamID)
	ok, err := f.ds.OpenframeCancelWindowsWipe(ctx, wipes[0])
	require.NoError(t, err)
	require.True(t, ok)
	f.requireWipe(t, ctx, h, fleet.DeviceStatusUnlocked, fleet.PendingActionNone)

	cmdUUID, err = f.wipe(ctx, h)
	require.NoError(t, err)
	f.seed(t, "hw-st-2", "dev-st-2", h.UUID, nil)
	send, canceled, err = f.ds.OpenframeCheckWindowsWipeDelivery(ctx, enrollmentID, cmdUUID)
	require.NoError(t, err)
	require.False(t, send)
	require.Equal(t, h.ID, canceled.HostID)
}

func TestOpenframeWindowsWipeClones(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	for _, tc := range []struct {
		name string
		wipe context.Context
		team *uint
	}{
		{name: "shared", wipe: openframeWipeCtx(t.Context(), f.teamA.ID), team: &f.teamA.ID},
		{name: "single", wipe: fleet.NewOpenframeModeContext(t.Context())},
	} {
		t.Run(tc.name, func(t *testing.T) {
			enroll := func(hwID, deviceID, hostUUID string) {
				if tc.team != nil {
					require.NoError(t, f.ds.OpenframeMDMWindowsPrepareEnrollment(openframeSharedCtx(t.Context()), 0, hostUUID, hwID, deviceID, *tc.team))
				}
				f.enroll(t, hwID, deviceID, hostUUID, tc.team)
			}

			h := f.host(t, "clones-"+tc.name, "uuid-clones-"+tc.name, f.teamA.ID)
			require.NotEqual(t, h.UUID, *h.OsqueryHostID, "the host answers to a machine id")
			enroll("hw-1-"+tc.name, "dev-1-"+tc.name, h.UUID)
			cmdUUID, err := f.wipe(tc.wipe, h)
			require.NoError(t, err)

			enroll("hw-2-"+tc.name, "dev-2-"+tc.name, h.UUID)
			require.Equal(t, 2, f.count(t, `SELECT COUNT(*) FROM mdm_windows_enrollments WHERE host_uuid = ?`, h.UUID))
			send, canceled, err := f.ds.OpenframeCheckWindowsWipeDelivery(tc.wipe, f.enrollmentID(t, "hw-1-"+tc.name), cmdUUID)
			require.NoError(t, err)
			require.False(t, send)
			require.Equal(t, h.ID, canceled.HostID)

			_, err = f.wipe(tc.wipe, h)
			require.ErrorContains(t, err, "doesn't identify one device")
		})
	}
}
