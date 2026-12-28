// OPENFRAME(windows-lock)
package service

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	activity_api "github.com/fleetdm/fleet/v4/server/activity/api"
	"github.com/fleetdm/fleet/v4/server/authz"
	"github.com/fleetdm/fleet/v4/server/config"
	"github.com/fleetdm/fleet/v4/server/contexts/ctxdb"
	"github.com/fleetdm/fleet/v4/server/contexts/viewer"
	"github.com/fleetdm/fleet/v4/server/fleet"
	microsoft_mdm "github.com/fleetdm/fleet/v4/server/mdm/microsoft"
	"github.com/fleetdm/fleet/v4/server/mock"
	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
)

const openframeTestRecoveryKey = "111111-222222-333333-444444-555555-666666-777777-888888"

type openframeWindowsLockFixture struct {
	svc      fleet.Service
	impl     *Service
	ctx      context.Context
	baseCtx  context.Context
	ds       *mock.Store
	host     *fleet.Host
	status   *fleet.HostLockWipeStatus
	key      *fleet.HostDiskEncryptionKey
	keyErr   error
	request  *fleet.HostScriptRequestPayload
	refs     fleet.OpenframeHostMDMActionRefs
	expected fleet.OpenframeHostMDMActionRefs
	lockErr  error

	statusOnPrimary bool
	activities      []activity_api.ActivityDetails
	replacedKeys    []uint
	replaceErr      error
}

func newOpenframeWindowsLockFixture(t *testing.T) *openframeWindowsLockFixture {
	cfg := config.TestConfig()
	cfg.MDM.WindowsWSTEPIdentityCert = "testdata/server.pem"
	cfg.MDM.WindowsWSTEPIdentityKey = "testdata/server.key"
	cert, err := tls.LoadX509KeyPair(cfg.MDM.WindowsWSTEPIdentityCert, cfg.MDM.WindowsWSTEPIdentityKey)
	require.NoError(t, err)
	encrypted, err := microsoft_mdm.Encrypt(openframeTestRecoveryKey+"\n", cert.Leaf)
	require.NoError(t, err)

	f := &openframeWindowsLockFixture{
		ds: new(mock.Store),
		host: &fleet.Host{
			ID: 1, UUID: "uuid-1", Hostname: "pc-1", Platform: "windows", TeamID: new(uint(7)),
			OrbitNodeKey: new("orbit-key"), ScriptsEnabled: new(true),
		},
		status: &fleet.HostLockWipeStatus{HostFleetPlatform: "windows"},
		key:    &fleet.HostDiskEncryptionKey{HostID: 1, Base64Encrypted: encrypted},
	}
	opts := &TestServerOpts{}
	f.svc, f.ctx = newTestServiceWithConfig(t, f.ds, cfg, nil, nil, opts)
	f.impl = f.svc.(validationMiddleware).Service.(*Service)
	f.baseCtx = f.ctx
	opts.ActivityMock.NewActivityFunc = func(_ context.Context, _ *activity_api.User, details activity_api.ActivityDetails) error {
		f.activities = append(f.activities, details)
		return nil
	}
	f.ctx = fleet.NewOpenframeModeContext(viewer.NewContext(f.ctx, viewer.Viewer{User: &fleet.User{ID: 3, GlobalRole: new(fleet.RoleAdmin)}}))

	f.ds.HostFunc = func(_ context.Context, id uint) (*fleet.Host, error) {
		if id != f.host.ID {
			return nil, newNotFoundError()
		}
		return f.host, nil
	}
	f.ds.GetHostLockWipeStatusFunc = func(ctx context.Context, _ *fleet.Host) (*fleet.HostLockWipeStatus, error) {
		f.statusOnPrimary = ctxdb.IsPrimaryRequired(ctx)
		return f.status, nil
	}
	f.ds.GetHostDiskEncryptionKeyFunc = func(_ context.Context, hostID uint) (*fleet.HostDiskEncryptionKey, error) {
		require.Equal(t, f.host.ID, hostID)
		return f.key, f.keyErr
	}
	f.ds.OpenframeHostMDMActionRefsFunc = func(_ context.Context, hostID uint) (fleet.OpenframeHostMDMActionRefs, error) {
		require.Equal(t, f.host.ID, hostID)
		return f.refs, nil
	}
	f.ds.OpenframeReplaceWindowsRecoveryKeyFunc = func(_ context.Context, hostID uint) error {
		f.replacedKeys = append(f.replacedKeys, hostID)
		return f.replaceErr
	}
	f.ds.OpenframeLockWindowsHostViaScriptFunc = func(_ context.Context, request *fleet.HostScriptRequestPayload, expected fleet.OpenframeHostMDMActionRefs) error {
		f.request, f.expected = request, expected
		return f.lockErr
	}
	return f
}

func (f *openframeWindowsLockFixture) lock(message string) (bool, error) {
	return f.svc.OpenframeLockWindowsHost(f.ctx, f.host.ID, message)
}

func openframeTestKeyHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func TestOpenframeLockWindowsHostQueuesScript(t *testing.T) {
	f := newOpenframeWindowsLockFixture(t)
	message := "Property of Example Ltd. Call +1 555 0100 — ünïcödé"

	locked, err := f.lock(message)
	require.NoError(t, err)
	require.True(t, locked)

	require.Equal(t, f.host.ID, f.request.HostID)
	require.True(t, f.statusOnPrimary, "the status is read where the references are")
	require.Equal(t, new(uint(3)), f.request.UserID)
	script := f.request.ScriptContents
	require.Contains(t, script, "$keyHash = '"+openframeTestKeyHash(openframeTestRecoveryKey)+"'", "the key is trimmed before hashing")
	require.Contains(t, script, "FromBase64String('"+base64.StdEncoding.EncodeToString([]byte(message))+"')")
	require.NotContains(t, script, openframeTestRecoveryKey, "the script never carries the key")
	require.NotContains(t, script, "Example Ltd", "the message is only in base64")
	require.Contains(t, script, "& manage-bde.exe -forcerecovery $drive 2>&1")
	require.Less(t, strings.Index(script, "$ErrorActionPreference = 'Continue'"), strings.Index(script, "-forcerecovery"),
		"manage-bde's error output doesn't end the script before the cleanup")
	require.Regexp(t, `\$lockId = '[0-9a-f-]{36}'`, script)
	require.Less(t, strings.Index(script, "BitLockerLastLockId -eq $lockId"), strings.Index(script, "Get-BitLockerVolume"),
		"a lock that ran already does nothing")
	require.Less(t, strings.Index(script, "Register-ScheduledTask"), strings.Index(script, "-forcerecovery"),
		"the startup task that restores the TPM protector is there before the TPM protector is gone")
	require.Contains(t, script, "[Microsoft.Win32.RegistryOptions]::Volatile")
	require.Contains(t, script, "$unlockCommand = '"+openframePowerShellEncodedCommand(openframeWindowsUnlockScript)+"'")
	require.Contains(t, script, "shutdown.exe /r /f /t 30")
	require.Less(t, strings.Index(script, "$keyOnDrive"), strings.Index(script, "-forcerecovery"), "the key is checked on the PC first")

	require.Equal(t, []activity_api.ActivityDetails{
		fleet.ActivityTypeLockedHost{HostID: f.host.ID, HostDisplayName: "pc-1"},
	}, f.activities)
}

func TestOpenframeLockWindowsHostMessageLength(t *testing.T) {
	f := newOpenframeWindowsLockFixture(t)
	_, err := f.lock(strings.Repeat("é", fleet.OpenframeWindowsLockMessageMaxLength))
	require.NoError(t, err, "the limit counts characters, not bytes")

	f = newOpenframeWindowsLockFixture(t)
	locked, err := f.lock("")
	require.NoError(t, err)
	require.True(t, locked)
	require.Contains(t, f.request.ScriptContents, "FromBase64String('')")
}

func TestOpenframeLockWindowsHostMessageLineBreaks(t *testing.T) {
	f := newOpenframeWindowsLockFixture(t)
	locked, err := f.lock("This laptop belongs to Northwind Logistics.\r\nIf you found it, please call +1 555 0142.")
	require.NoError(t, err)
	require.True(t, locked)
	sent := base64.StdEncoding.EncodeToString([]byte("This laptop belongs to Northwind Logistics.\nIf you found it, please call +1 555 0142."))
	require.Contains(t, f.request.ScriptContents, "FromBase64String('"+sent+"')) -split", "a Windows line break is sent as one")
	require.Contains(t, f.request.ScriptContents, `-split "\r?\n") -join [Environment]::NewLine`,
		"the policy gets the lines joined with Windows line breaks")

	f = newOpenframeWindowsLockFixture(t)
	_, err = f.lock(strings.Repeat("a\n", fleet.OpenframeWindowsLockMessageMaxLength/2))
	require.NoError(t, err, "a line break counts as one character")

	f = newOpenframeWindowsLockFixture(t)
	_, err = f.lock(strings.Repeat("a\r\n", fleet.OpenframeWindowsLockMessageMaxLength/2))
	require.NoError(t, err, "a Windows line break counts as one character")
}

func TestOpenframeLockWindowsHostKeyReplacedAgain(t *testing.T) {
	f := newOpenframeWindowsLockFixture(t)
	f.key.Decryptable = new(true)
	locked, err := f.lock("")
	require.NoError(t, err)
	require.True(t, locked, "the new key fleetd sent after the unlock locks the PC again")
}

func TestOpenframeLockWindowsHostRefused(t *testing.T) {
	cases := []struct {
		name    string
		message string
		setup   func(f *openframeWindowsLockFixture)
		status  int
		msg     string
	}{
		{"message too long", strings.Repeat("a", fleet.OpenframeWindowsLockMessageMaxLength+1), nil, http.StatusUnprocessableEntity, "up to 240 characters"},
		{"message with a tab", "call\tme", nil, http.StatusUnprocessableEntity, "other than line breaks"},
		{"message with a lone carriage return", "call\rme", nil, http.StatusUnprocessableEntity, "other than line breaks"},
		{"message too long with its line breaks", strings.Repeat("a\n", fleet.OpenframeWindowsLockMessageMaxLength/2) + "a", nil, http.StatusUnprocessableEntity, "up to 240 characters"},
		{"message not UTF-8", "\xff", nil, http.StatusUnprocessableEntity, "up to 240 characters"},
		{"scripts off in fleetd", "", func(f *openframeWindowsLockFixture) { f.host.ScriptsEnabled = new(false) }, http.StatusUnprocessableEntity, "doesn't run scripts"},
		{"scripts unknown", "", func(f *openframeWindowsLockFixture) { f.host.ScriptsEnabled = nil }, http.StatusUnprocessableEntity, "doesn't run scripts"},
		{"no fleetd", "", func(f *openframeWindowsLockFixture) { f.host.OrbitNodeKey = nil }, http.StatusUnprocessableEntity, "doesn't run scripts"},
		{"pending lock", "", func(f *openframeWindowsLockFixture) {
			f.status.LockScript = &fleet.HostScriptResult{}
		}, http.StatusUnprocessableEntity, "pending lock"},
		{"locked", "", func(f *openframeWindowsLockFixture) {
			f.status.LockScript = &fleet.HostScriptResult{ExitCode: new(int64(0))}
		}, http.StatusUnprocessableEntity, "already locked"},
		{"pending unlock", "", func(f *openframeWindowsLockFixture) {
			f.status.UnlockScript = &fleet.HostScriptResult{}
		}, http.StatusUnprocessableEntity, "pending unlock"},
		{"pending wipe", "", func(f *openframeWindowsLockFixture) {
			f.status.WipeMDMCommand = &fleet.MDMCommand{}
		}, http.StatusUnprocessableEntity, "pending wipe"},
		{"wiped", "", func(f *openframeWindowsLockFixture) {
			f.status.WipeMDMCommand = &fleet.MDMCommand{}
			f.status.WipeMDMCommandResult = &fleet.MDMCommandResult{Status: "200"}
		}, http.StatusConflict, "already wiped"},
		{"no key", "", func(f *openframeWindowsLockFixture) { f.key, f.keyErr = nil, newNotFoundError() }, http.StatusUnprocessableEntity, "Lock needs BitLocker"},
		{"key with a client error only", "", func(f *openframeWindowsLockFixture) {
			f.key = &fleet.HostDiskEncryptionKey{HostID: 1, ClientError: "no TPM"}
		}, http.StatusUnprocessableEntity, "Lock needs BitLocker"},
		{"key read out to unlock and not replaced yet", "", func(f *openframeWindowsLockFixture) {
			f.key.Decryptable = new(false)
		}, http.StatusUnprocessableEntity, "being replaced"},
		{"key not decryptable", "", func(f *openframeWindowsLockFixture) {
			f.key = &fleet.HostDiskEncryptionKey{HostID: 1, Base64Encrypted: base64.StdEncoding.EncodeToString([]byte("not cms"))}
		}, http.StatusUnprocessableEntity, "Lock needs BitLocker"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newOpenframeWindowsLockFixture(t)
			if tc.setup != nil {
				tc.setup(f)
			}
			locked, err := f.lock(tc.message)
			require.False(t, locked)
			require.ErrorContains(t, err, tc.msg)
			status := http.StatusUnprocessableEntity
			var withStatus interface{ Status() int }
			if errors.As(err, &withStatus) {
				status = withStatus.Status()
			} else {
				var invalid *fleet.InvalidArgumentError
				require.ErrorAs(t, err, &invalid)
			}
			require.Equal(t, tc.status, status)
			require.False(t, f.ds.OpenframeLockWindowsHostViaScriptFuncInvoked)
			require.Empty(t, f.activities)
		})
	}
}

func TestOpenframeLockWindowsHostAccess(t *testing.T) {
	t.Run("another tenant's host", func(t *testing.T) {
		f := newOpenframeWindowsLockFixture(t)
		_, err := f.svc.OpenframeLockWindowsHost(f.ctx, 2, "")
		require.True(t, fleet.IsNotFound(err))
		require.False(t, f.ds.GetHostDiskEncryptionKeyFuncInvoked)
	})
	t.Run("observer", func(t *testing.T) {
		f := newOpenframeWindowsLockFixture(t)
		ctx := fleet.NewOpenframeModeContext(viewer.NewContext(f.baseCtx, viewer.Viewer{User: &fleet.User{ID: 4, GlobalRole: new(fleet.RoleObserver)}}))
		_, err := f.svc.OpenframeLockWindowsHost(ctx, f.host.ID, "")
		var forbidden *authz.Forbidden
		require.ErrorAs(t, err, &forbidden)
		require.False(t, f.ds.OpenframeLockWindowsHostViaScriptFuncInvoked)
	})
	t.Run("another platform", func(t *testing.T) {
		f := newOpenframeWindowsLockFixture(t)
		f.host.Platform = "darwin"
		locked, err := f.lock("")
		require.NoError(t, err)
		require.False(t, locked, "left to upstream")
		require.False(t, f.ds.GetHostLockWipeStatusFuncInvoked)
	})
}

func TestOpenframeLockEndpoint(t *testing.T) {
	call := func(f *openframeWindowsLockFixture, ctx context.Context) fleet.LockHostResponse {
		t.Helper()
		resp, err := lockHostEndpoint(ctx, &fleet.LockHostRequest{HostID: f.host.ID, OpenframeMessage: "call IT"}, f.svc)
		require.NoError(t, err)
		switch r := resp.(type) {
		case *fleet.LockHostResponse:
			return *r
		case fleet.LockHostResponse:
			return r
		}
		t.Fatalf("unexpected response %T", resp)
		return fleet.LockHostResponse{}
	}

	f := newOpenframeWindowsLockFixture(t)
	resp := call(f, f.ctx)
	require.NoError(t, resp.Err)
	require.Equal(t, fleet.PendingActionLock, resp.PendingAction)
	require.Equal(t, fleet.DeviceStatusUnlocked, resp.DeviceStatus)
	require.Contains(t, f.request.ScriptContents, base64.StdEncoding.EncodeToString([]byte("call IT")))

	f = newOpenframeWindowsLockFixture(t)
	f.host.Platform = "darwin"
	require.ErrorIs(t, call(f, f.ctx).Err, fleet.ErrMissingLicense, "another platform goes to upstream")

	f = newOpenframeWindowsLockFixture(t)
	outside := viewer.NewContext(f.baseCtx, viewer.Viewer{User: &fleet.User{ID: 3, GlobalRole: new(fleet.RoleAdmin)}})
	require.ErrorIs(t, call(f, outside).Err, fleet.ErrMissingLicense, "upstream outside OpenFrame mode")
	require.False(t, f.ds.OpenframeLockWindowsHostViaScriptFuncInvoked)
}

func TestOpenframeWindowsLockResultActivities(t *testing.T) {
	host := &fleet.Host{ID: 1, Hostname: "pc-1", Platform: "windows"}
	exit := func(code int64) *fleet.HostScriptResult { return &fleet.HostScriptResult{ExitCode: &code} }
	cases := []struct {
		name     string
		host     *fleet.Host
		action   string
		result   *fleet.HostScriptResult
		outside  bool
		expected []activity_api.ActivityDetails
	}{
		{"lock done", host, "lock_ref", exit(0), false, []activity_api.ActivityDetails{
			fleet.ActivityTypeOpenframeLockCompletedHost{HostID: 1, HostDisplayName: "pc-1", HostPlatform: "windows"},
		}},
		{"lock failed", host, "lock_ref", exit(3), false, []activity_api.ActivityDetails{
			fleet.ActivityTypeOpenframeLockFailedHost{HostID: 1, HostDisplayName: "pc-1", HostPlatform: "windows", ExitCode: 3},
		}},
		{"unlocked", host, "unlock_ref", exit(0), false, []activity_api.ActivityDetails{
			fleet.ActivityTypeUnlockedHost{HostID: 1, HostDisplayName: "pc-1", HostPlatform: "windows"},
		}},
		{"not restarted yet", host, "unlock_ref", exit(10), false, nil},
		{"unlock failed", host, "unlock_ref", exit(1), false, []activity_api.ActivityDetails{
			fleet.ActivityTypeOpenframeUnlockFailedHost{HostID: 1, HostDisplayName: "pc-1", HostPlatform: "windows", ExitCode: 1},
		}},
		{"another script", host, "", exit(0), false, nil},
		{"wipe", host, "wipe_ref", exit(0), false, nil},
		{"duplicate result", host, "lock_ref", nil, false, nil},
		{"canceled", host, "lock_ref", &fleet.HostScriptResult{Canceled: true, ExitCode: new(int64(0))}, false, nil},
		{"no exit code", host, "lock_ref", &fleet.HostScriptResult{}, false, nil},
		{"linux", &fleet.Host{ID: 2, Platform: "ubuntu"}, "lock_ref", exit(0), false, nil},
		{"outside OpenFrame mode", host, "lock_ref", exit(0), true, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newOpenframeWindowsLockFixture(t)
			ctx := f.ctx
			if tc.outside {
				ctx = f.baseCtx
			}
			f.impl.openframeRecordWindowsLockResult(ctx, tc.host, tc.action, tc.result)
			require.Equal(t, tc.expected, f.activities)
			if tc.name == "unlocked" {
				require.Equal(t, []uint{1}, f.replacedKeys, "the key read out to unlock the PC is replaced")
			} else {
				require.Empty(t, f.replacedKeys)
			}
		})
	}

	t.Run("key not marked", func(t *testing.T) {
		f := newOpenframeWindowsLockFixture(t)
		f.replaceErr = errors.New("database is down")
		f.impl.openframeRecordWindowsLockResult(f.ctx, host, "unlock_ref", exit(0))
		require.Equal(t, []activity_api.ActivityDetails{
			fleet.ActivityTypeUnlockedHost{HostID: 1, HostDisplayName: "pc-1", HostPlatform: "windows"},
		}, f.activities, "the unlock is recorded all the same")
	})
}

func TestOpenframeLockActivities(t *testing.T) {
	completed := fleet.ActivityTypeOpenframeLockCompletedHost{HostID: 42, HostDisplayName: "pc-1", HostPlatform: "windows"}
	require.Equal(t, "completed_lock", completed.ActivityName())
	require.Equal(t, []uint{42}, completed.HostIDs())
	require.True(t, completed.WasFromAutomation())
	details, err := json.Marshal(completed)
	require.NoError(t, err)
	require.JSONEq(t, `{"host_id": 42, "host_display_name": "pc-1", "host_platform": "windows"}`, string(details))

	failed := fleet.ActivityTypeOpenframeLockFailedHost{HostID: 42, HostDisplayName: "pc-1", HostPlatform: "windows", ExitCode: 3}
	require.Equal(t, "failed_lock", failed.ActivityName())
	require.Equal(t, []uint{42}, failed.HostIDs())
	require.True(t, failed.WasFromAutomation())
	details, err = json.Marshal(failed)
	require.NoError(t, err)
	require.JSONEq(t, `{"host_id": 42, "host_display_name": "pc-1", "host_platform": "windows", "exit_code": 3}`, string(details))

	unlockFailed := fleet.ActivityTypeOpenframeUnlockFailedHost{HostID: 42, HostDisplayName: "pc-1", HostPlatform: "windows", ExitCode: 1}
	require.Equal(t, "failed_unlock", unlockFailed.ActivityName())
	require.Equal(t, []uint{42}, unlockFailed.HostIDs())
	require.True(t, unlockFailed.WasFromAutomation())
	details, err = json.Marshal(unlockFailed)
	require.NoError(t, err)
	require.JSONEq(t, `{"host_id": 42, "host_display_name": "pc-1", "host_platform": "windows", "exit_code": 1}`, string(details))
}

func TestOpenframeWindowsUnlockQueuedOnCheckIn(t *testing.T) {
	cases := []struct {
		name    string
		host    *fleet.Host
		outside bool
		queued  bool
	}{
		{"Windows host", &fleet.Host{ID: 1, Platform: "windows"}, false, true},
		{"Linux host", &fleet.Host{ID: 1, Platform: "ubuntu"}, false, false},
		{"outside OpenFrame mode", &fleet.Host{ID: 1, Platform: "windows"}, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newOpenframeWindowsLockFixture(t)
			f.ds.OpenframeQueueWindowsUnlockFunc = func(_ context.Context, hostID uint, script string) (bool, error) {
				require.Equal(t, tc.host.ID, hostID)
				require.Equal(t, openframeWindowsUnlockScript, script)
				return true, nil
			}
			ctx := f.ctx
			if tc.outside {
				ctx = f.baseCtx
			}
			f.impl.openframeQueueWindowsUnlock(ctx, tc.host)
			require.Equal(t, tc.queued, f.ds.OpenframeQueueWindowsUnlockFuncInvoked)
		})
	}

	f := newOpenframeWindowsLockFixture(t)
	f.ds.OpenframeQueueWindowsUnlockFunc = func(context.Context, uint, string) (bool, error) {
		return false, errors.New("database is down")
	}
	f.impl.openframeQueueWindowsUnlock(f.ctx, &fleet.Host{ID: 1, Platform: "windows"})
	require.True(t, f.ds.OpenframeQueueWindowsUnlockFuncInvoked, "an error doesn't fail the check-in")
}

func TestOpenframeWindowsUnlockScript(t *testing.T) {
	script := openframeWindowsUnlockScript
	require.Contains(t, script, `if (Test-Path "HKLM:\$bootKeyPath")`)
	require.NotContains(t, script, "LastBootUpTime", "the restart isn't told by the clock")
	require.Contains(t, script, "exit "+strconv.Itoa(fleet.OpenframeWindowsUnlockNotRestarted))
	require.Contains(t, script, "Add-BitLockerKeyProtector -MountPoint $drive -TpmProtector")
	require.Less(t, strings.Index(script, "exit 10"), strings.Index(script, "Add-BitLockerKeyProtector"), "nothing changes before the PC restarted")
	require.Contains(t, script, "Restore-RecoveryMessage $state")
	require.Contains(t, script, "Unregister-ScheduledTask")
	_, restore, found := strings.Cut(script, "if ($state.HadTpm -eq 1 -and ")
	require.True(t, found)
	restore, _, found = strings.Cut(restore, "} catch {")
	require.True(t, found)
	require.Contains(t, restore, "\n    }\n    if ($volume.ProtectionStatus -ne 'On') {", "a PC without a TPM gets its protection back too")
	require.Less(t, strings.Index(restore, "Add-BitLockerKeyProtector"), strings.Index(restore, "Resume-BitLocker"),
		"protection that a failed lock left suspended comes back with the TPM protector, and a failure is tried again")
}

func TestOpenframeWindowsUnlockScriptWithoutTPM(t *testing.T) {
	script := openframeWindowsUnlockScript
	require.NotContains(t, script, "exit 11", "a PC that started with its key is unlocked, with or without its TPM")

	_, failure, found := strings.Cut(script, "if ($null -ne $tpmError) {")
	require.True(t, found)
	failure, unlocked, found := strings.Cut(failure, "exit 0\n}")
	require.True(t, found, "the missing protector doesn't fail the unlock")
	require.Contains(t, failure, "Set-TpmProtectorPending")
	require.NotContains(t, failure, "Remove-LockState", "the record and the startup task stay to add the protector later")
	require.Contains(t, unlocked, "Remove-LockState")
	require.Less(t, strings.Index(script, "Restore-RecoveryMessage $state\n"), strings.Index(script, "if ($null -ne $tpmError) {"),
		"the recovery message is restored either way")

	lock := openframeWindowsLockScript(uuid.NewString(), strings.Repeat("a", 64), "")
	_, fresh, found := strings.Cut(lock, "if ($null -eq $state -or $state.Unlocked -eq 1) {")
	require.True(t, found, "a new lock records the message policy again")
	require.Contains(t, lock, "if ($tpmPending) { Set-TpmProtectorPending } else { Remove-LockState }",
		"a new lock that fails keeps trying to add the protector")
	require.Less(t, strings.Index(fresh, "-Name Unlocked"), strings.Index(fresh, "-Name RecoveryKeyMessage -Value $message"))
}

func TestOpenframeWindowsLockScriptChecksTheDriveIsLocked(t *testing.T) {
	script := openframeWindowsLockScript(uuid.NewString(), strings.Repeat("a", 64), "")
	_, afterRecovery, found := strings.Cut(script, "-forcerecovery $drive 2>&1")
	require.True(t, found)
	check, restart, found := strings.Cut(afterRecovery, "exit 7\n}")
	require.True(t, found, "a drive that opens without its key fails the lock")

	require.Contains(t, check, "Resume-BitLocker -MountPoint $drive", "protection that Windows suspended is turned on again")
	require.Contains(t, check, `-like 'Tpm*'`, "a TPM protector that is left opens the drive too")
	_, failure, found := strings.Cut(check, "if ($null -ne $notLocked) {")
	require.True(t, found)
	require.Less(t, strings.Index(failure, "Add-BitLockerKeyProtector"), strings.Index(failure, "Undo-Lock"),
		"the TPM protector is back before the record that asks for it is removed")
	require.Less(t, strings.Index(failure, "Add-BitLockerKeyProtector"), strings.Index(failure, "Resume-BitLocker"),
		"a failed lock leaves the protection on, as it was, once the TPM protector is back")
	require.Equal(t, 2, strings.Count(failure, "$tpmPending = $true"), "what couldn't be brought back is left to the startup task")

	require.NotContains(t, check, "shutdown.exe", "a PC that isn't locked isn't restarted")
	require.NotContains(t, check, "BitLockerLastLockId")
	require.Less(t, strings.Index(restart, "BitLockerLastLockId"), strings.Index(restart, "shutdown.exe"))
}

func TestOpenframeWindowsUnlockScriptRecoveryMessage(t *testing.T) {
	_, restore, found := strings.Cut(openframeWindowsUnlockScript, "function Restore-RecoveryMessage($state) {")
	require.True(t, found)
	restore, _, found = strings.Cut(restore, "\nfunction ")
	require.True(t, found)

	_, noPolicy, found := strings.Cut(restore, "if ($null -eq $previous -and $name -eq 'RecoveryKeyMessageSource') {")
	require.True(t, found, "a PC that had no message policy is told apart")
	noPolicy, _, found = strings.Cut(noPolicy, "}")
	require.True(t, found)
	require.Equal(t, "Set-ItemProperty -Path $policyKey -Name $name -Value 1 -Type DWord", strings.TrimSpace(noPolicy),
		"Windows clears the lock's message from the boot data only when the policy asks for the default message")

	const createPolicyKey = "if (-not (Test-Path $policyKey)) { New-Item -Path $policyKey -Force | Out-Null }"
	created := strings.Index(restore, createPolicyKey)
	require.NotEqual(t, -1, created, "a policy key removed since the lock, with its parents or not, doesn't fail the unlock")
	require.Contains(t, openframeWindowsLockScript(uuid.NewString(), strings.Repeat("a", 64), "locked"), "if ($message -ne '') {\n    "+createPolicyKey)
	require.Less(t, created, strings.Index(restore, "Set-ItemProperty -Path $policyKey"))
}

func TestOpenframePowerShellEncodedCommand(t *testing.T) {
	decoded, err := base64.StdEncoding.DecodeString(openframePowerShellEncodedCommand("exit 0 # é"))
	require.NoError(t, err)
	require.Equal(t, []byte{'e', 0, 'x', 0, 'i', 0, 't', 0, ' ', 0, '0', 0, ' ', 0, '#', 0, ' ', 0, 0xe9, 0}, decoded)
	require.Less(t, len(openframeWindowsLockScript(uuid.NewString(), strings.Repeat("a", 64), strings.Repeat("é", 240))), 32000,
		"the startup task's command stays under its length limit")
}

func TestOpenframeLockPassesTheReferencesRead(t *testing.T) {
	f := newOpenframeWindowsLockFixture(t)
	f.refs = fleet.OpenframeHostMDMActionRefs{LockRef: new("failed-lock"), WipeRef: nil}
	_, err := f.lock("")
	require.NoError(t, err)
	require.Equal(t, f.refs, f.expected)

	f = newOpenframeWindowsLockFixture(t)
	f.lockErr = fleet.NewInvalidArgumentError("host_id", "The host's lock or wipe changed while it was being locked.")
	locked, err := f.lock("")
	require.False(t, locked)
	require.ErrorContains(t, err, "changed while it was being locked")
	require.Empty(t, f.activities, "a refused lock records nothing")
}

func TestOpenframeLockRequestBody(t *testing.T) {
	decoder := makeDecoder(fleet.LockHostRequest{}, 1<<20)
	decode := func(body string, header map[string]string) (*fleet.LockHostRequest, error) {
		var reader *strings.Reader
		if body != "" {
			reader = strings.NewReader(body)
		}
		var req *http.Request
		if reader == nil {
			req = httptest.NewRequest(http.MethodPost, "/api/latest/fleet/hosts/7/lock", nil)
		} else {
			req = httptest.NewRequest(http.MethodPost, "/api/latest/fleet/hosts/7/lock", reader)
		}
		for k, v := range header {
			req.Header.Set(k, v)
		}
		req = mux.SetURLVars(req, map[string]string{"id": "7"})
		decoded, err := decoder(t.Context(), req)
		if err != nil {
			return nil, err
		}
		return decoded.(*fleet.LockHostRequest), nil
	}

	req, err := decode("", nil)
	require.NoError(t, err, "upstream's callers send no body")
	require.Equal(t, uint(7), req.HostID)
	require.Empty(t, req.OpenframeMessage)

	req, err = decode("", map[string]string{"Origin": "https://fleet.example"})
	require.NoError(t, err, "nor does the browser")
	require.Empty(t, req.OpenframeMessage)

	req, err = decode(`{}`, nil)
	require.NoError(t, err)
	require.Empty(t, req.OpenframeMessage)

	req, err = decode(`{"message": "Call IT"}`, map[string]string{"Content-Type": "application/json"})
	require.NoError(t, err)
	require.Equal(t, "Call IT", req.OpenframeMessage)

	_, err = decode(`{"message":`, nil)
	var badRequest *fleet.BadRequestError
	require.ErrorAs(t, err, &badRequest)
}

func TestOpenframeWindowsUnlockDue(t *testing.T) {
	cases := []struct {
		name         string
		sinceLock    time.Duration
		attempts     int
		sinceAttempt time.Duration
		due          bool
	}{
		{"right after the lock", time.Minute, 0, 0, false},
		{"after the first delay", fleet.OpenframeWindowsUnlockFirstDelay, 0, 0, true},
		{"retry too soon", time.Hour, 1, 14 * time.Minute, false},
		{"first retry", time.Hour, 1, 15 * time.Minute, true},
		{"second retry waits twice as long", time.Hour, 2, 29 * time.Minute, false},
		{"second retry", time.Hour, 2, 30 * time.Minute, true},
		{"many retries wait the longest delay", 72 * time.Hour, 20, fleet.OpenframeWindowsUnlockMaxRetryDelay - time.Hour, false},
		{"many retries after the longest delay", 72 * time.Hour, 20, fleet.OpenframeWindowsUnlockMaxRetryDelay, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.due, fleet.OpenframeWindowsUnlockDue(tc.sinceLock, tc.attempts, tc.sinceAttempt))
		})
	}
}

func TestOpenframePolicyScriptsNotQueued(t *testing.T) {
	f := newOpenframeWindowsLockFixture(t)
	f.ds.AppConfigFunc = func(context.Context) (*fleet.AppConfig, error) {
		return &fleet.AppConfig{ServerSettings: fleet.ServerSettings{ScriptsDisabled: true}}, nil
	}
	failing := map[uint]*bool{1: new(false)}
	process := func(ctx context.Context) error {
		return f.impl.processScriptsForNewlyFailingPolicies(ctx, f.host.ID, f.host.TeamID, "windows", new("orbit-key"), new(true),
			failing, map[uint]struct{}{1: {}})
	}

	require.NoError(t, process(f.ctx))
	require.False(t, f.ds.AppConfigFuncInvoked, "OpenFrame mode stops before any policy's script is looked at")

	require.NoError(t, process(f.baseCtx))
	require.True(t, f.ds.AppConfigFuncInvoked, "upstream outside OpenFrame mode")
}
