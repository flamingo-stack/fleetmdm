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
	"strings"
	"testing"
	"time"

	activity_api "github.com/fleetdm/fleet/v4/server/activity/api"
	"github.com/fleetdm/fleet/v4/server/authz"
	"github.com/fleetdm/fleet/v4/server/config"
	"github.com/fleetdm/fleet/v4/server/contexts/viewer"
	"github.com/fleetdm/fleet/v4/server/fleet"
	microsoft_mdm "github.com/fleetdm/fleet/v4/server/mdm/microsoft"
	"github.com/fleetdm/fleet/v4/server/mock"
	"github.com/stretchr/testify/require"
)

const openframeTestRecoveryKey = "111111-222222-333333-444444-555555-666666-777777-888888"

type openframeWindowsLockFixture struct {
	svc        fleet.Service
	impl       *Service
	ctx        context.Context
	baseCtx    context.Context
	ds         *mock.Store
	host       *fleet.Host
	status     *fleet.HostLockWipeStatus
	key        *fleet.HostDiskEncryptionKey
	keyErr     error
	request    *fleet.HostScriptRequestPayload
	platform   string
	activities []activity_api.ActivityDetails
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
	f.ds.GetHostLockWipeStatusFunc = func(context.Context, *fleet.Host) (*fleet.HostLockWipeStatus, error) { return f.status, nil }
	f.ds.GetHostDiskEncryptionKeyFunc = func(_ context.Context, hostID uint) (*fleet.HostDiskEncryptionKey, error) {
		require.Equal(t, f.host.ID, hostID)
		return f.key, f.keyErr
	}
	f.ds.LockHostViaScriptFunc = func(_ context.Context, request *fleet.HostScriptRequestPayload, platform string) error {
		f.request, f.platform = request, platform
		return nil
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

	require.Equal(t, "windows", f.platform)
	require.Equal(t, f.host.ID, f.request.HostID)
	require.Equal(t, new(uint(3)), f.request.UserID)
	script := f.request.ScriptContents
	require.Contains(t, script, "$keyHash = '"+openframeTestKeyHash(openframeTestRecoveryKey)+"'", "the key is trimmed before hashing")
	require.Contains(t, script, "FromBase64String('"+base64.StdEncoding.EncodeToString([]byte(message))+"')")
	require.NotContains(t, script, openframeTestRecoveryKey, "the script never carries the key")
	require.NotContains(t, script, "Example Ltd", "the message is only in base64")
	require.Contains(t, script, "manage-bde.exe -forcerecovery $drive")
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

func TestOpenframeLockWindowsHostRefused(t *testing.T) {
	cases := []struct {
		name    string
		message string
		setup   func(f *openframeWindowsLockFixture)
		status  int
		msg     string
	}{
		{"message too long", strings.Repeat("a", fleet.OpenframeWindowsLockMessageMaxLength+1), nil, http.StatusUnprocessableEntity, "up to 240 characters"},
		{"message with a line break", "call\nme", nil, http.StatusUnprocessableEntity, "line breaks"},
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
			require.False(t, f.ds.LockHostViaScriptFuncInvoked)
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
		require.False(t, f.ds.LockHostViaScriptFuncInvoked)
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
	require.False(t, f.ds.LockHostViaScriptFuncInvoked)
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
		})
	}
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
			f.ds.OpenframeQueueWindowsUnlockFunc = func(_ context.Context, hostID uint, script string, delay time.Duration) (bool, error) {
				require.Equal(t, tc.host.ID, hostID)
				require.Equal(t, openframeWindowsUnlockScript, script)
				require.Equal(t, fleet.OpenframeWindowsUnlockDelay, delay)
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
	f.ds.OpenframeQueueWindowsUnlockFunc = func(context.Context, uint, string, time.Duration) (bool, error) {
		return false, errors.New("database is down")
	}
	f.impl.openframeQueueWindowsUnlock(f.ctx, &fleet.Host{ID: 1, Platform: "windows"})
	require.True(t, f.ds.OpenframeQueueWindowsUnlockFuncInvoked, "an error doesn't fail the check-in")
}

func TestOpenframeWindowsUnlockScript(t *testing.T) {
	script := openframeWindowsUnlockScript
	require.Contains(t, script, "LastBootUpTime")
	require.Contains(t, script, "exit 10")
	require.Contains(t, script, "Add-BitLockerKeyProtector -MountPoint $drive -TpmProtector")
	require.Less(t, strings.Index(script, "exit 10"), strings.Index(script, "Add-BitLockerKeyProtector"), "nothing changes before the PC restarted")
	require.Contains(t, script, "Restore-RecoveryMessage $state")
}
