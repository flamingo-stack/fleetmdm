// OPENFRAME(macos-wipe)
package mysql

import (
	"context"
	"sync"
	"testing"

	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mdm/nanomdm/mdm"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func (f *openframeWindowsMDMFixture) enrolledMac(t *testing.T, name string, teamID uint) *fleet.Host {
	h := f.mac(t, name, "uuid-"+name, teamID)
	nanoEnroll(t, f.ds, h, false)
	return h
}

func (f *openframeWindowsMDMFixture) enqueueMacWipe(t *testing.T, ctx context.Context, h *fleet.Host, commandUUID string) error {
	storage, err := f.ds.NewMDMAppleMDMStorage()
	require.NoError(t, err)
	cmd := &mdm.Command{CommandUUID: commandUUID, Raw: []byte("<?xml")}
	cmd.Command.RequestType = "EraseDevice"
	return storage.EnqueueDeviceWipeCommand(ctx, h, cmd)
}

func (f *openframeWindowsMDMFixture) answerMac(t *testing.T, h *fleet.Host, commandUUID, requestType, status string) {
	storage, err := f.ds.NewMDMAppleMDMStorage()
	require.NoError(t, err)
	require.NoError(t, storage.StoreCommandReport(&mdm.Request{EnrollID: &mdm.EnrollID{ID: h.UUID}, Context: t.Context()},
		&mdm.CommandResults{CommandUUID: commandUUID, Status: status, Raw: []byte("<?xml")}))
	if status != "NotNow" {
		require.NoError(t, f.ds.UpdateHostLockWipeStatusFromAppleMDMResult(t.Context(), h.UUID, commandUUID, requestType, status == "Acknowledged"))
	}
}

func (f *openframeWindowsMDMFixture) nextMacCommand(t *testing.T, h *fleet.Host) string {
	storage, err := f.ds.NewMDMAppleMDMStorage()
	require.NoError(t, err)
	cmd, err := storage.RetrieveNextCommand(&mdm.Request{EnrollID: &mdm.EnrollID{ID: h.UUID}, Context: t.Context()}, false)
	require.NoError(t, err)
	if cmd == nil {
		return ""
	}
	return cmd.CommandUUID
}

func requireMac(t *testing.T, want *fleet.Host, got []*fleet.Host) {
	require.Len(t, got, 1)
	require.Equal(t, want.ID, got[0].ID)
	require.Equal(t, want.Hostname, got[0].DisplayName())
	require.Equal(t, want.TeamID, got[0].TeamID)
}

func TestOpenframeMacOSWipeQueuedOnce(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := fleet.NewOpenframeModeContext(t.Context())
	a := f.enrolledMac(t, "mac-a", f.teamA.ID)

	errs := make([]error, 4)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { errs[i] = f.enqueueMacWipe(t, ctx, a, "wipe-"+string(rune('a'+i))) })
	}
	wg.Wait()
	queued := 0
	for _, err := range errs {
		if err == nil {
			queued++
			continue
		}
		var conflict interface{ IsConflict() bool }
		require.ErrorAs(t, err, &conflict)
	}
	require.Equal(t, 1, queued)
	var commands int
	require.NoError(t, sqlx.GetContext(ctx, f.ds.writer(ctx), &commands, `SELECT COUNT(*) FROM nano_enrollment_queue WHERE id = ?`, a.UUID))
	require.Equal(t, 1, commands)

	storage, err := f.ds.NewMDMAppleMDMStorage()
	require.NoError(t, err)
	lock := &mdm.Command{CommandUUID: "lock-a", Raw: []byte("<?xml")}
	lock.Command.RequestType = "DeviceLock"
	require.Error(t, storage.EnqueueDeviceLockCommand(ctx, a, lock, "123456"), "a lock would clear the wipe")
	require.True(t, f.lockStatus(t, ctx, a).IsPendingWipe())

	b := f.enrolledMac(t, "mac-b", f.teamB.ID)
	f.queueMacLock(t, b, "lock-b")
	require.Error(t, f.enqueueMacWipe(t, ctx, b, "wipe-b"))
	require.True(t, f.lockStatus(t, ctx, b).IsPendingLock())
}

func TestOpenframeMacOSWipeAnswer(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := fleet.NewOpenframeModeContext(t.Context())
	a, b := f.enrolledMac(t, "mac-a", f.teamA.ID), f.enrolledMac(t, "mac-b", f.teamB.ID)
	require.NoError(t, f.enqueueMacWipe(t, ctx, a, "wipe-a"))
	require.NoError(t, f.enqueueMacWipe(t, ctx, b, "wipe-b"))
	pending := func(h *fleet.Host, commandUUID string) []*fleet.Host {
		hosts, err := f.ds.OpenframeMacOSHostsPendingWipe(ctx, h.UUID, commandUUID)
		require.NoError(t, err)
		return hosts
	}

	require.Empty(t, pending(a, "wipe-b"), "another host's wipe")
	requireMac(t, a, pending(a, "wipe-a"))
	f.answerMac(t, a, "wipe-a", "EraseDevice", "Acknowledged")
	require.True(t, f.lockStatus(t, ctx, a).IsWiped())
	require.True(t, f.lockStatus(t, ctx, b).IsPendingWipe())

	f.answerMac(t, b, "wipe-b", "EraseDevice", "Error")
	status := f.lockStatus(t, ctx, b)
	require.False(t, status.IsPendingWipe() || status.IsWiped())
	require.Empty(t, pending(b, "wipe-b"))
	require.NoError(t, f.enqueueMacWipe(t, ctx, b, "wipe-b-again"))
}

func TestOpenframeCheckMacOSWipeDelivery(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := context.WithValue(fleet.NewOpenframeModeContext(t.Context()), openframeSharedModeCtxKey{}, true)
	check := func(h *fleet.Host, commandUUID string) (bool, []*fleet.Host) {
		send, canceled, err := f.ds.OpenframeCheckMacOSWipeDelivery(ctx, h.UUID, commandUUID)
		require.NoError(t, err)
		return send, canceled
	}

	a := f.enrolledMac(t, "mac-a", f.teamA.ID)
	require.NoError(t, f.enqueueMacWipe(t, ctx, a, "wipe-a"))
	send, canceled := check(a, "wipe-a")
	require.True(t, send)
	require.Empty(t, canceled)
	require.Equal(t, "wipe-a", f.nextMacCommand(t, a))

	moved := f.mac(t, "mac-moved", a.UUID, f.teamB.ID)
	send, canceled = check(a, "wipe-a")
	require.False(t, send, "the Mac may be the other tenant's by now")
	requireMac(t, a, canceled)
	require.Empty(t, f.nextMacCommand(t, a))
	require.False(t, f.lockStatus(t, ctx, a).IsPendingWipe())
	f.exec(t, `DELETE FROM hosts WHERE id = ?`, moved.ID)
	require.Empty(t, f.nextMacCommand(t, a), "a cancelled wipe doesn't come back")

	b := f.enrolledMac(t, "mac-b", f.teamB.ID)
	require.NoError(t, f.enqueueMacWipe(t, ctx, b, "wipe-b"))
	f.exec(t, `UPDATE nano_devices SET enroll_team_id = ? WHERE id = ?`, f.teamA.ID, b.UUID)
	send, canceled = check(b, "wipe-b")
	require.False(t, send, "the device's MDM enrollment is another tenant's")
	requireMac(t, b, canceled)

	c := f.enrolledMac(t, "mac-c", f.teamA.ID)
	require.NoError(t, f.enqueueMacWipe(t, ctx, c, "wipe-c"))
	require.NoError(t, f.ds.DeleteHost(t.Context(), c.ID))
	send, canceled = check(c, "wipe-c")
	require.False(t, send, "the host was deleted")
	require.Empty(t, canceled)
	require.Empty(t, f.nextMacCommand(t, c))
}

func TestOpenframeCancelLostMacOSCommands(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := fleet.NewOpenframeModeContext(t.Context())
	lost := func(h *fleet.Host) []fleet.OpenframeMacOSLostCommands {
		commands, err := f.ds.OpenframeCancelLostMacOSCommands(ctx, h.UUID)
		require.NoError(t, err)
		return commands
	}

	wiping, locking := f.enrolledMac(t, "mac-wiping", f.teamA.ID), f.enrolledMac(t, "mac-locking", f.teamB.ID)
	require.NoError(t, f.enqueueMacWipe(t, ctx, wiping, "wipe-1"))
	f.answerMac(t, wiping, "wipe-1", "EraseDevice", "NotNow")
	f.queueMacLock(t, locking, "lock-1")

	commands := lost(wiping)
	require.Len(t, commands, 1)
	require.True(t, commands[0].Wipe)
	require.False(t, commands[0].Lock)
	requireMac(t, wiping, []*fleet.Host{commands[0].Host})
	require.Empty(t, f.nextMacCommand(t, wiping))
	require.False(t, f.lockStatus(t, ctx, wiping).IsPendingWipe())
	require.Empty(t, lost(wiping), "reported once")

	require.True(t, f.lockStatus(t, ctx, locking).IsPendingLock(), "the other tenant's Mac keeps its lock")
	commands = lost(locking)
	require.Len(t, commands, 1)
	require.True(t, commands[0].Lock)
	require.False(t, commands[0].Wipe)
	status := f.lockStatus(t, ctx, locking)
	require.False(t, status.IsPendingLock())
	require.Empty(t, status.UnlockPIN)

	wiped := f.enrolledMac(t, "mac-wiped", f.teamA.ID)
	require.NoError(t, f.enqueueMacWipe(t, ctx, wiped, "wipe-2"))
	f.answerMac(t, wiped, "wipe-2", "EraseDevice", "Acknowledged")
	require.Empty(t, lost(wiped), "a Mac that enrolls after its wipe")
	require.True(t, f.lockStatus(t, ctx, wiped).IsWiped())
}

func TestOpenframeMacOSActionsOnAgentReenroll(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := fleet.NewOpenframeModeContext(t.Context())
	reenroll := func(ctx context.Context, h *fleet.Host) *fleet.HostLockWipeStatus {
		require.NoError(t, f.ds.withRetryTxx(ctx, func(tx sqlx.ExtContext) error {
			return f.ds.openframeClearHostMDMActionsOnReenroll(ctx, tx, h.ID, "darwin")
		}))
		return f.lockStatus(t, ctx, h)
	}

	locking := f.enrolledMac(t, "mac-locking", f.teamA.ID)
	f.queueMacLock(t, locking, "lock-1")
	status := reenroll(ctx, locking)
	require.True(t, status.IsPendingLock())
	require.Equal(t, "123456", status.UnlockPIN, "the Mac still gets the lock")

	wiping := f.enrolledMac(t, "mac-wiping", f.teamA.ID)
	require.NoError(t, f.enqueueMacWipe(t, ctx, wiping, "wipe-1"))
	require.True(t, reenroll(ctx, wiping).IsPendingWipe())
	f.answerMac(t, wiping, "wipe-1", "EraseDevice", "Acknowledged")
	require.True(t, f.lockStatus(t, ctx, wiping).IsWiped())
	status = reenroll(ctx, wiping)
	require.False(t, status.IsWiped() || status.IsPendingWipe(), "the agent was installed again after the wipe")

	require.NoError(t, f.enqueueMacWipe(t, ctx, wiping, "wipe-2"))
	require.False(t, reenroll(t.Context(), wiping).IsPendingWipe(), "outside OpenFrame mode as upstream")
	require.False(t, reenroll(ctx, f.enrolledMac(t, "mac-idle", f.teamA.ID)).IsPendingWipe())
}
