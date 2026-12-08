// OPENFRAME(windows-lock)
package mysql

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/stretchr/testify/require"
)

const openframeTestUnlockScript = "Write-Output 'unlock'"

func openframeLockCtx(ctx context.Context, teamID uint) context.Context {
	return fleet.NewOpenframeModeContext(openframePinnedSharedCtx(ctx, teamID))
}

func (f *openframeWindowsMDMFixture) lock(t *testing.T, ctx context.Context, h *fleet.Host, exitCode int) string {
	refs, err := f.ds.OpenframeHostMDMActionRefs(ctx, h.ID)
	require.NoError(t, err)
	require.NoError(t, f.ds.OpenframeLockWindowsHostViaScript(ctx, &fleet.HostScriptRequestPayload{HostID: h.ID, ScriptContents: "Write-Output 'lock " + h.UUID + "'"}, refs))
	status, err := f.ds.GetHostLockWipeStatus(ctx, h)
	require.NoError(t, err)
	require.True(t, status.IsPendingLock())
	f.result(t, ctx, h, status.LockScript.ExecutionID, exitCode)
	return status.LockScript.ExecutionID
}

func (f *openframeWindowsMDMFixture) result(t *testing.T, ctx context.Context, h *fleet.Host, executionID string, exitCode int) {
	_, _, err := f.ds.SetHostScriptExecutionResult(ctx, &fleet.HostScriptResultPayload{HostID: h.ID, ExecutionID: executionID, ExitCode: exitCode}, nil)
	require.NoError(t, err)
}

func (f *openframeWindowsMDMFixture) age(t *testing.T, h *fleet.Host, by time.Duration) {
	f.exec(t, `UPDATE host_script_results SET created_at = created_at - INTERVAL ? SECOND, updated_at = updated_at - INTERVAL ? SECOND
		WHERE host_id = ?`, int(by.Seconds()), int(by.Seconds()), h.ID)
}

func (f *openframeWindowsMDMFixture) lockStatus(t *testing.T, ctx context.Context, h *fleet.Host) *fleet.HostLockWipeStatus {
	status, err := f.ds.GetHostLockWipeStatus(ctx, h)
	require.NoError(t, err)
	return status
}

func (f *openframeWindowsMDMFixture) queueUnlock(t *testing.T, ctx context.Context, h *fleet.Host) bool {
	queued, err := f.ds.OpenframeQueueWindowsUnlock(ctx, h.ID, openframeTestUnlockScript)
	require.NoError(t, err)
	return queued
}

func TestOpenframeWindowsLockOnlyInternalScripts(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	a := f.host(t, "lock-scripts-a", "uuid-lock-scripts-a", f.teamA.ID)
	ctxA := openframeLockCtx(t.Context(), f.teamA.ID)
	request := func() *fleet.HostScriptRequestPayload {
		return &fleet.HostScriptRequestPayload{HostID: a.ID, ScriptContents: "Write-Output 'user'"}
	}

	_, err := f.ds.NewHostScriptExecutionRequest(ctxA, request())
	require.ErrorIs(t, err, errOpenframeOnlyInternalScripts)
	_, err = f.ds.NewHostScriptExecutionRequest(openframeSharedCtx(t.Context()), request())
	require.ErrorIs(t, err, errOpenframeOnlyInternalScripts, "shared mode is OpenFrame mode")
	require.Zero(t, f.count(t, `SELECT COUNT(*) FROM upcoming_activities WHERE host_id = ?`, a.ID))

	_, err = f.ds.NewInternalHostScriptExecutionRequest(ctxA, request())
	require.NoError(t, err)
	_, err = f.ds.NewHostScriptExecutionRequest(t.Context(), request())
	require.NoError(t, err, "outside OpenFrame mode any script runs")
}

func TestOpenframeWindowsUnlockQueued(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	a := f.host(t, "lock-a", "uuid-lock-a", f.teamA.ID)
	b := f.host(t, "lock-b", "uuid-lock-b", f.teamB.ID)
	ctxA, ctxB := openframeLockCtx(t.Context(), f.teamA.ID), openframeLockCtx(t.Context(), f.teamB.ID)

	f.lock(t, ctxA, a, 0)
	f.lock(t, ctxB, b, 0)
	require.True(t, f.lockStatus(t, ctxA, a).IsLocked())
	require.False(t, f.queueUnlock(t, ctxA, a), "not before the first delay: the PC is about to restart")

	f.age(t, a, fleet.OpenframeWindowsUnlockFirstDelay+time.Minute)
	require.True(t, f.queueUnlock(t, ctxA, a))
	status := f.lockStatus(t, ctxA, a)
	require.True(t, status.IsLocked())
	require.True(t, status.IsPendingUnlock())
	require.False(t, f.queueUnlock(t, ctxA, a), "one unlock at a time")
	require.Nil(t, f.lockStatus(t, ctxB, b).UnlockScript, "the other tenant's locked host is untouched")

	f.result(t, ctxA, a, status.UnlockScript.ExecutionID, fleet.OpenframeWindowsUnlockNotRestarted)
	status = f.lockStatus(t, ctxA, a)
	require.True(t, status.IsLocked(), "a PC that hasn't restarted stays locked")
	require.False(t, status.IsPendingUnlock())
	require.False(t, f.queueUnlock(t, ctxA, a), "not again within the retry delay")

	f.age(t, a, fleet.OpenframeWindowsUnlockRetryDelay)
	require.True(t, f.queueUnlock(t, ctxA, a), "the first retry after the retry delay")
	status = f.lockStatus(t, ctxA, a)
	f.result(t, ctxA, a, status.UnlockScript.ExecutionID, 11)
	f.age(t, a, fleet.OpenframeWindowsUnlockRetryDelay)
	require.False(t, f.queueUnlock(t, ctxA, a), "the second retry waits twice as long")
	f.age(t, a, fleet.OpenframeWindowsUnlockRetryDelay)
	require.True(t, f.queueUnlock(t, ctxA, a))

	status = f.lockStatus(t, ctxA, a)
	f.result(t, ctxA, a, status.UnlockScript.ExecutionID, 0)
	status = f.lockStatus(t, ctxA, a)
	require.True(t, status.IsUnlocked())
	require.Equal(t, fleet.PendingActionNone, status.PendingAction())
	require.False(t, f.queueUnlock(t, ctxA, a), "an unlocked host has nothing to unlock")

	f.lock(t, ctxA, a, 0)
	f.age(t, a, fleet.OpenframeWindowsUnlockFirstDelay+time.Minute)
	require.True(t, f.queueUnlock(t, ctxA, a), "the attempts of an earlier lock don't count for the next one")

	require.True(t, f.lockStatus(t, ctxB, b).IsLocked())
	require.Equal(t, 1, f.count(t, `SELECT COUNT(*) FROM host_script_results WHERE host_id = ?`, b.ID), "only the lock ran on the other tenant's host")
}

func TestOpenframeWindowsLockRaced(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	a := f.host(t, "lock-race-a", "uuid-lock-race-a", f.teamA.ID)
	b := f.host(t, "lock-race-b", "uuid-lock-race-b", f.teamB.ID)
	ctxA := openframeLockCtx(t.Context(), f.teamA.ID)
	request := func(h *fleet.Host) *fleet.HostScriptRequestPayload {
		return &fleet.HostScriptRequestPayload{HostID: h.ID, ScriptContents: "Write-Output 'lock race'"}
	}

	read, err := f.ds.OpenframeHostMDMActionRefs(ctxA, a.ID)
	require.NoError(t, err)
	require.Equal(t, fleet.OpenframeHostMDMActionRefs{}, read, "no row reads as no references")
	require.NoError(t, f.ds.OpenframeLockWindowsHostViaScript(ctxA, request(a), read))
	err = f.ds.OpenframeLockWindowsHostViaScript(ctxA, request(a), read)
	require.ErrorIs(t, err, errOpenframeLockRaced, "a second lock read before the first was queued is refused")
	require.Equal(t, 1, f.count(t, `SELECT COUNT(*) FROM upcoming_activities WHERE host_id = ?`, a.ID))

	status := f.lockStatus(t, ctxA, a)
	f.result(t, ctxA, a, status.LockScript.ExecutionID, 3)
	read, err = f.ds.OpenframeHostMDMActionRefs(ctxA, a.ID)
	require.NoError(t, err)
	require.Equal(t, fleet.OpenframeHostMDMActionRefs{}, read, "a failed lock clears its reference")
	require.NoError(t, f.ds.OpenframeLockWindowsHostViaScript(ctxA, request(a), read), "the host can be locked again")

	f.exec(t, `INSERT INTO host_mdm_actions (host_id, wipe_ref, fleet_platform) VALUES (?, 'a-wipe', 'windows')`, b.ID)
	err = f.ds.OpenframeLockWindowsHostViaScript(ctxA, request(b), fleet.OpenframeHostMDMActionRefs{})
	require.ErrorIs(t, err, errOpenframeLockRaced, "a wipe queued since the read refuses the lock")
	require.Zero(t, f.count(t, `SELECT COUNT(*) FROM upcoming_activities WHERE host_id = ?`, b.ID))

	errs := make(chan error, 2)
	c := f.host(t, "lock-race-c", "uuid-lock-race-c", f.teamA.ID)
	for range 2 {
		go func() {
			errs <- f.ds.OpenframeLockWindowsHostViaScript(ctxA, request(c), fleet.OpenframeHostMDMActionRefs{})
		}()
	}
	var queued, refused int
	for range 2 {
		switch err := <-errs; {
		case err == nil:
			queued++
		case errors.Is(err, errOpenframeLockRaced):
			refused++
		default:
			require.NoError(t, err)
		}
	}
	require.Equal(t, 1, queued, "of two concurrent locks one is queued")
	require.Equal(t, 1, refused)
	require.Equal(t, 1, f.count(t, `SELECT COUNT(*) FROM upcoming_activities WHERE host_id = ?`, c.ID))
}

func TestOpenframeWindowsUnlockNotQueued(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := openframeLockCtx(t.Context(), f.teamA.ID)

	failed := f.host(t, "lock-failed", "uuid-lock-failed", f.teamA.ID)
	f.lock(t, ctx, failed, 3)
	f.age(t, failed, time.Hour)
	require.False(t, f.lockStatus(t, ctx, failed).IsLocked())
	require.False(t, f.queueUnlock(t, ctx, failed), "a lock that failed left the host unlocked")

	pending := f.host(t, "lock-pending", "uuid-lock-pending", f.teamA.ID)
	require.NoError(t, f.ds.OpenframeLockWindowsHostViaScript(ctx, &fleet.HostScriptRequestPayload{HostID: pending.ID, ScriptContents: "Write-Output 'lock pending'"}, fleet.OpenframeHostMDMActionRefs{}))
	f.age(t, pending, time.Hour)
	require.False(t, f.queueUnlock(t, ctx, pending), "a lock without a result is pending")

	wiping := f.host(t, "lock-wiping", "uuid-lock-wiping", f.teamA.ID)
	f.lock(t, ctx, wiping, 0)
	f.age(t, wiping, time.Hour)
	f.exec(t, `UPDATE host_mdm_actions SET wipe_ref = 'a-wipe' WHERE host_id = ?`, wiping.ID)
	require.False(t, f.queueUnlock(t, ctx, wiping), "a host being wiped is not unlocked")

	linux := f.host(t, "lock-linux", "uuid-lock-linux", f.teamA.ID)
	require.NoError(t, f.ds.LockHostViaScript(ctx, &fleet.HostScriptRequestPayload{HostID: linux.ID, ScriptContents: "echo lock"}, "linux"))
	status := f.lockStatus(t, ctx, linux)
	f.result(t, ctx, linux, status.LockScript.ExecutionID, 0)
	f.age(t, linux, time.Hour)
	require.False(t, f.queueUnlock(t, ctx, linux), "only a Windows lock is unlocked with its recovery key")

	require.Zero(t, f.count(t, `SELECT COUNT(*) FROM host_mdm_actions WHERE unlock_ref IS NOT NULL`))
}

func TestOpenframeReplaceWindowsRecoveryKey(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := t.Context()
	locked, other := f.host(t, "rk-locked", "uuid-rk-locked", f.teamA.ID), f.host(t, "rk-other", "uuid-rk-other", f.teamA.ID)
	failed := f.host(t, "rk-failed", "uuid-rk-failed", f.teamA.ID)
	ctxA := openframeDiskEncryptionCtx(ctx, f.teamA.ID)
	_, err := f.ds.OpenframeSetHostsDiskEncryption(ctxA, []uint{locked.ID, other.ID, failed.ID}, true)
	require.NoError(t, err)
	for _, h := range []*fleet.Host{locked, other} {
		_, err := f.ds.SetOrUpdateHostDiskEncryptionKey(ctx, h, "old-"+h.Hostname, "", new(true))
		require.NoError(t, err)
	}
	_, err = f.ds.SetOrUpdateHostDiskEncryptionKey(ctx, failed, "", "no TPM", nil)
	require.NoError(t, err)

	stored, err := f.ds.GetHostDiskEncryptionKey(ctx, locked.ID)
	require.NoError(t, err)
	time.Sleep(10 * time.Millisecond)
	require.NoError(t, f.ds.OpenframeReplaceWindowsRecoveryKey(ctx, locked.ID))
	key, err := f.ds.GetHostDiskEncryptionKey(ctx, locked.ID)
	require.NoError(t, err)
	require.Equal(t, new(false), key.Decryptable)
	require.Equal(t, stored.UpdatedAt, key.UpdatedAt, "the key keeps the time it was stored")
	require.Equal(t, "old-rk-locked", key.Base64Encrypted, "the key stays readable until fleetd replaces it")
	asked, err := f.ds.OpenframeHostDiskEncryption(ctx, locked)
	require.NoError(t, err)
	require.Equal(t, fleet.OpenframeDiskEncryption{Required: true, EverRequired: true, KeyReplaced: true}, asked)

	otherKey, err := f.ds.GetHostDiskEncryptionKey(ctx, other.ID)
	require.NoError(t, err)
	require.Equal(t, new(true), otherKey.Decryptable, "only the unlocked host's key")
	f.requireAsked(t, other, true, true)

	require.NoError(t, f.ds.OpenframeReplaceWindowsRecoveryKey(ctx, failed.ID))
	f.requireAsked(t, failed, true, true)
	missing := f.host(t, "rk-nokey", "uuid-rk-nokey", f.teamA.ID)
	require.NoError(t, f.ds.OpenframeReplaceWindowsRecoveryKey(ctx, missing.ID), "a host without a key is left alone")

	_, err = f.ds.SetOrUpdateHostDiskEncryptionKey(ctx, locked, "new-rk-locked", "", new(true))
	require.NoError(t, err)
	key, err = f.ds.GetHostDiskEncryptionKey(ctx, locked.ID)
	require.NoError(t, err)
	require.Equal(t, new(true), key.Decryptable, "the key fleetd sends after the unlock ends the replacement")
	f.requireAsked(t, locked, true, true)
}
