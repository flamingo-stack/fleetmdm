// OPENFRAME(windows-wipe)
package mysql

import (
	"context"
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
	ctx := openframeSharedCtx(t.Context())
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
	f.requireWipe(t, ctxA, hostA, fleet.DeviceStatusUnlocked, fleet.PendingActionNone)

	cmdUUID, err = f.wipe(ctxA, hostA)
	require.NoError(t, err)
	result = f.deviceAnswers(t, "dev-a", cmdUUID, "200")
	require.NotNil(t, result)
	require.NotNil(t, result.WipeSucceeded)
	require.Equal(t, hostA.UUID, result.WipeSucceeded.HostUUID)
	require.NotNil(t, f.deviceAnswers(t, "dev-a", cmdUUID, "200").WipeSucceeded, "a repeated answer is reported again")
	f.requireWipe(t, ctxA, hostA, fleet.DeviceStatusWiped, fleet.PendingActionNone)

	cmdB, err := f.wipe(ctxB, hostB)
	require.NoError(t, err)
	require.NotEqual(t, cmdUUID, cmdB)

	require.NoError(t, f.ds.OpenframeMDMWindowsPrepareEnrollment(openframeSharedCtx(t.Context()), hostA.UUID, "hw-a", "dev-a2", f.teamA.ID))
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

	clone := f.host(t, "one-clone", host.UUID, f.teamA.ID)
	requireRefused(ctxA, clone, "doesn't identify one device")
	requireRefused(ctxA, host, "doesn't identify one device")

	ExecAdhocSQL(t, f.ds, func(q sqlx.ExtContext) error {
		_, err := q.ExecContext(t.Context(), `UPDATE hosts SET uuid = 'uuid-clone' WHERE id = ?`, clone.ID)
		return err
	})
	_, err := f.wipe(ctxA, host)
	require.NoError(t, err, "a host of another tenant with the same uuid doesn't block the wipe")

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
