// OPENFRAME(macos-lock)
package mysql

import (
	"context"
	"testing"

	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mdm/nanomdm/mdm"
	"github.com/stretchr/testify/require"
)

func (f *openframeWindowsMDMFixture) mac(t *testing.T, name, hostUUID string, teamID uint) *fleet.Host {
	h := f.host(t, name, hostUUID, teamID)
	f.exec(t, `UPDATE hosts SET platform = 'darwin' WHERE id = ?`, h.ID)
	h.Platform = "darwin"
	return h
}

func (f *openframeWindowsMDMFixture) queueMacLock(t *testing.T, h *fleet.Host, commandUUID string) {
	storage, err := f.ds.NewMDMAppleMDMStorage()
	require.NoError(t, err)
	cmd := &mdm.Command{CommandUUID: commandUUID, Raw: []byte("<?xml")}
	cmd.Command.RequestType = "DeviceLock"
	require.NoError(t, storage.EnqueueDeviceLockCommand(t.Context(), h, cmd, "123456"))
}

func (f *openframeWindowsMDMFixture) answerMacLock(t *testing.T, h *fleet.Host, commandUUID, status string) {
	storage, err := f.ds.NewMDMAppleMDMStorage()
	require.NoError(t, err)
	require.NoError(t, storage.StoreCommandReport(&mdm.Request{EnrollID: &mdm.EnrollID{ID: h.UUID}, Context: t.Context()},
		&mdm.CommandResults{CommandUUID: commandUUID, Status: status, Raw: []byte("<?xml")}))
	require.NoError(t, f.ds.UpdateHostLockWipeStatusFromAppleMDMResult(t.Context(), h.UUID, commandUUID, "DeviceLock", status == "Acknowledged"))
}

func (f *openframeWindowsMDMFixture) pendingMacLocks(t *testing.T, h *fleet.Host, commandUUID string) []*fleet.Host {
	hosts, err := f.ds.OpenframeMacOSHostsPendingLock(t.Context(), h.UUID, commandUUID)
	require.NoError(t, err)
	return hosts
}

func (f *openframeWindowsMDMFixture) unlockMacs(t *testing.T, h *fleet.Host) []*fleet.Host {
	hosts, err := f.ds.OpenframeUnlockMacOSHosts(t.Context(), h.UUID)
	require.NoError(t, err)
	return hosts
}

func TestOpenframeMacOSLockReachesHost(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	reaches := func(ctx context.Context, h *fleet.Host) bool {
		ok, err := f.ds.OpenframeMacOSLockReachesHost(ctx, h.ID)
		require.NoError(t, err)
		return ok
	}
	ctxA, ctxB := openframePinnedSharedCtx(t.Context(), f.teamA.ID), openframePinnedSharedCtx(t.Context(), f.teamB.ID)

	a := f.mac(t, "mac-a", "uuid-mac-a", f.teamA.ID)
	require.False(t, reaches(ctxA, a), "no enrollment")
	nanoEnroll(t, f.ds, a, false)
	require.True(t, reaches(ctxA, a))

	forged := f.mac(t, "mac-forged", a.UUID, f.teamB.ID)
	require.False(t, reaches(ctxB, forged), "another tenant's host with the uuid of this Mac")
	require.False(t, reaches(ctxA, a))
	f.exec(t, `DELETE FROM hosts WHERE id = ?`, a.ID)
	require.False(t, reaches(ctxB, forged), "the Mac enrolled in the other tenant")
	require.True(t, reaches(t.Context(), forged), "outside shared mode the enrollment has no tenant to check")

	untold := f.mac(t, "mac-untold", "uuid-mac-untold", f.teamA.ID)
	nanoEnroll(t, f.ds, untold, false)
	f.exec(t, `UPDATE nano_devices SET enroll_team_id = NULL WHERE id = ?`, untold.UUID)
	require.False(t, reaches(ctxA, untold), "an enrollment with no tenant recorded")

	noUUID := f.mac(t, "mac-no-uuid", "", f.teamA.ID)
	require.False(t, reaches(t.Context(), noUUID))
}

func TestOpenframeMacOSLockAndUnlock(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	a, b := f.mac(t, "mac-a", "uuid-mac-a", f.teamA.ID), f.mac(t, "mac-b", "uuid-mac-b", f.teamB.ID)
	for _, h := range []*fleet.Host{a, b} {
		nanoEnroll(t, f.ds, h, false)
		f.queueMacLock(t, h, "lock-"+h.UUID)
	}

	require.Empty(t, f.unlockMacs(t, a), "a check-in before the Mac got the lock keeps the PIN")
	status := f.lockStatus(t, t.Context(), a)
	require.True(t, status.IsPendingLock())
	require.Equal(t, "123456", status.UnlockPIN)

	require.Empty(t, f.pendingMacLocks(t, a, "lock-"+b.UUID), "another host's lock")
	hosts := f.pendingMacLocks(t, a, "lock-"+a.UUID)
	require.Len(t, hosts, 1)
	require.Equal(t, a.ID, hosts[0].ID)
	require.Equal(t, a.Hostname, hosts[0].DisplayName())
	require.Equal(t, &f.teamA.ID, hosts[0].TeamID)

	f.answerMacLock(t, a, "lock-"+a.UUID, "Acknowledged")
	f.answerMacLock(t, b, "lock-"+b.UUID, "Acknowledged")
	require.Empty(t, f.pendingMacLocks(t, a, "lock-"+a.UUID), "a repeated answer")
	require.Empty(t, f.unlockMacs(t, a), "the check-in right after the answer")
	require.True(t, f.lockStatus(t, t.Context(), a).IsLocked())

	f.exec(t, `UPDATE host_mdm_actions SET unlock_ref = DATE_FORMAT(UTC_TIMESTAMP() - INTERVAL ? MINUTE, '%Y-%m-%d %H:%i:%s')`, MDMLockCleanupMinutes+1)
	hosts = f.unlockMacs(t, a)
	require.Len(t, hosts, 1)
	require.Equal(t, a.ID, hosts[0].ID)
	status = f.lockStatus(t, t.Context(), a)
	require.True(t, status.IsUnlocked())
	require.Empty(t, status.UnlockPIN)
	require.Empty(t, f.unlockMacs(t, a), "unlocked once")
	require.True(t, f.lockStatus(t, t.Context(), b).IsLocked(), "the other tenant's Mac stays locked")

	f.queueMacLock(t, a, "lock-again")
	require.Len(t, f.pendingMacLocks(t, a, "lock-again"), 1)
	f.answerMacLock(t, a, "lock-again", "Error")
	require.Empty(t, f.pendingMacLocks(t, a, "lock-again"))
	require.Empty(t, f.unlockMacs(t, a), "a lock that failed isn't an unlock")
	status = f.lockStatus(t, t.Context(), a)
	require.False(t, status.IsPendingLock() || status.IsLocked())
}
