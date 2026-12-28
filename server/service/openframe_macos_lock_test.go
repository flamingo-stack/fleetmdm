// OPENFRAME(macos-lock)
package service

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	activity_api "github.com/fleetdm/fleet/v4/server/activity/api"
	"github.com/fleetdm/fleet/v4/server/config"
	"github.com/fleetdm/fleet/v4/server/contexts/ctxdb"
	"github.com/fleetdm/fleet/v4/server/contexts/viewer"
	"github.com/fleetdm/fleet/v4/server/fleet"
	apple_mdm "github.com/fleetdm/fleet/v4/server/mdm/apple"
	"github.com/fleetdm/fleet/v4/server/mdm/nanomdm/mdm"
	nanomdm_pushsvc "github.com/fleetdm/fleet/v4/server/mdm/nanomdm/push/service"
	"github.com/fleetdm/fleet/v4/server/mock"
	mdmmock "github.com/fleetdm/fleet/v4/server/mock/mdm"
	"github.com/micromdm/plist"
	"github.com/stretchr/testify/require"
)

type openframeTestConflict struct{ error }

func (openframeTestConflict) IsConflict() bool { return true }

type openframeMacOSLockFixture struct {
	svc     fleet.Service
	ctx     context.Context
	baseCtx context.Context
	ds      *mock.Store
	storage *mdmmock.MDMAppleStore
	host    *fleet.Host
	status  *fleet.HostLockWipeStatus

	appleMDM, connected, reaches bool
	enqueueErr, activityErr      error

	pin        string
	command    []byte
	activities []activity_api.ActivityDetails
}

func newOpenframeMacOSLockFixture(t *testing.T) *openframeMacOSLockFixture {
	f := &openframeMacOSLockFixture{
		ds:      new(mock.Store),
		storage: &mdmmock.MDMAppleStore{},
		host: &fleet.Host{
			ID: 1, UUID: "uuid-1", Hostname: "mac-1", Platform: "darwin", TeamID: new(uint(7)), CPUType: "arm64e", OSVersion: "macOS 15.2",
		},
		status:   &fleet.HostLockWipeStatus{HostFleetPlatform: "darwin"},
		appleMDM: true, connected: true, reaches: true,
	}
	pushFactory, _ := newMockAPNSPushProviderFactory()
	opts := &TestServerOpts{
		MDMStorage: f.storage,
		MDMPusher:  nanomdm_pushsvc.New(f.storage, f.storage, pushFactory, NewNanoMDMLogger(slog.New(slog.DiscardHandler))),
	}
	f.svc, f.baseCtx = newTestServiceWithConfig(t, f.ds, config.TestConfig(), nil, nil, opts)
	f.ctx = fleet.NewOpenframeModeContext(viewer.NewContext(f.baseCtx, viewer.Viewer{User: &fleet.User{ID: 3, GlobalRole: new(fleet.RoleAdmin)}}))
	opts.ActivityMock.NewActivityFunc = func(_ context.Context, _ *activity_api.User, details activity_api.ActivityDetails) error {
		if f.activityErr != nil {
			return f.activityErr
		}
		f.activities = append(f.activities, details)
		return nil
	}

	f.ds.HostFunc = func(_ context.Context, id uint) (*fleet.Host, error) {
		if id != f.host.ID {
			return nil, newNotFoundError()
		}
		return f.host, nil
	}
	f.ds.AppConfigFunc = func(context.Context) (*fleet.AppConfig, error) {
		return &fleet.AppConfig{MDM: fleet.MDM{EnabledAndConfigured: f.appleMDM}}, nil
	}
	f.ds.IsHostConnectedToFleetMDMFunc = func(context.Context, *fleet.Host) (bool, error) { return f.connected, nil }
	f.ds.OpenframeMacOSLockReachesHostFunc = func(_ context.Context, hostID uint) (bool, error) {
		require.Equal(t, f.host.ID, hostID)
		return f.reaches, nil
	}
	f.ds.GetHostLockWipeStatusFunc = func(ctx context.Context, _ *fleet.Host) (*fleet.HostLockWipeStatus, error) {
		require.True(t, ctxdb.IsPrimaryRequired(ctx))
		return f.status, nil
	}
	f.storage.EnqueueDeviceLockCommandFunc = func(_ context.Context, host *fleet.Host, cmd *mdm.Command, pin string) error {
		require.Equal(t, f.host.ID, host.ID)
		if f.enqueueErr != nil {
			return f.enqueueErr
		}
		f.pin, f.command = pin, cmd.Raw
		return nil
	}
	f.storage.RetrievePushInfoFunc = func(_ context.Context, ids []string) (map[string]*mdm.Push, error) {
		require.Equal(t, []string{f.host.UUID}, ids)
		return map[string]*mdm.Push{f.host.UUID: {Token: []byte(f.host.UUID)}}, nil
	}
	f.storage.RetrievePushCertFunc = func(context.Context, string) (*tls.Certificate, string, error) {
		cert, err := tls.LoadX509KeyPair("testdata/server.pem", "testdata/server.key")
		return &cert, "", err
	}
	f.storage.IsPushCertStaleFunc = func(context.Context, string, string) (bool, error) { return false, nil }
	return f
}

func (f *openframeMacOSLockFixture) lock(message string) (bool, error) {
	return f.svc.OpenframeLockMacOSHost(f.ctx, f.host.ID, message)
}

func (f *openframeMacOSLockFixture) locked(answer string) {
	f.status.UnlockPIN = "123456"
	f.status.LockMDMCommand = &fleet.MDMCommand{CommandUUID: "lock-1"}
	if answer != "" {
		f.status.LockMDMCommandResult = &fleet.MDMCommandResult{Status: answer}
	}
}

func TestOpenframeLockMacOSHostQueuesCommand(t *testing.T) {
	f := newOpenframeMacOSLockFixture(t)
	message := "Property of <Example> & Co.\r\nCall +1 555 0100 — ünïcödé"

	resp, err := lockHostEndpoint(f.ctx, &fleet.LockHostRequest{HostID: f.host.ID, ViewPin: true, OpenframeMessage: message}, f.svc)
	require.NoError(t, err)
	require.Equal(t, &fleet.LockHostResponse{DeviceStatus: fleet.DeviceStatusUnlocked, PendingAction: fleet.PendingActionLock}, resp,
		"the lock never answers with the PIN")

	var sent struct {
		Command struct{ RequestType, PIN, Message string }
	}
	require.NoError(t, plist.Unmarshal(f.command, &sent))
	require.Equal(t, "DeviceLock", sent.Command.RequestType)
	require.Equal(t, f.pin, sent.Command.PIN)
	require.Regexp(t, `^\d{6}$`, f.pin)
	require.Equal(t, strings.ReplaceAll(message, "\r\n", "\n"), sent.Command.Message)
	require.True(t, f.storage.RetrievePushInfoFuncInvoked, "the Mac is told to check in")
	require.Equal(t, []activity_api.ActivityDetails{fleet.ActivityTypeLockedHost{HostID: 1, HostDisplayName: "mac-1"}}, f.activities)
}

func TestOpenframeLockMacOSHostNoMessage(t *testing.T) {
	f := newOpenframeMacOSLockFixture(t)
	locked, err := f.lock("")
	require.NoError(t, err)
	require.True(t, locked)
	require.NotContains(t, string(f.command), "<key>Message</key>")
}

func TestOpenframeLockMacOSHostPushFails(t *testing.T) {
	f := newOpenframeMacOSLockFixture(t)
	f.storage.RetrievePushInfoFunc = func(context.Context, []string) (map[string]*mdm.Push, error) { return nil, errors.New("no push") }
	locked, err := f.lock("")
	require.NoError(t, err, "the lock is queued: Fleet pushes again")
	require.True(t, locked)
	require.Len(t, f.activities, 1)
}

func TestOpenframeLockMacOSHostRefused(t *testing.T) {
	for name, c := range map[string]struct {
		set     func(f *openframeMacOSLockFixture)
		message string
		want    string
		status  int
	}{
		"Apple MDM off": {set: func(f *openframeMacOSLockFixture) { f.appleMDM = false }, want: "macOS MDM isn't turned on", status: http.StatusBadRequest},
		"not enrolled":  {set: func(f *openframeMacOSLockFixture) { f.connected = false }, want: "doesn't have MDM turned on"},
		"personal": {set: func(f *openframeMacOSLockFixture) {
			f.host.MDM.EnrollmentStatus = new(fleet.MDMEnrollmentStatusPersonal)
		}, want: "personal Mac"},
		"old macOS":         {set: func(f *openframeMacOSLockFixture) { f.host.OSVersion = "macOS 11.4" }, want: "macOS 11.5 or later"},
		"shared UUID":       {set: func(f *openframeMacOSLockFixture) { f.reaches = false }, want: "doesn't identify one Mac"},
		"pending lock":      {set: func(f *openframeMacOSLockFixture) { f.locked("") }, want: "pending lock request"},
		"locked":            {set: func(f *openframeMacOSLockFixture) { f.locked(fleet.MDMAppleStatusAcknowledged) }, want: "already locked"},
		"concurrent lock":   {set: func(f *openframeMacOSLockFixture) { f.enqueueErr = openframeTestConflict{errors.New("raced")} }, want: "pending lock request"},
		"long message":      {message: strings.Repeat("a", fleet.OpenframeWindowsLockMessageMaxLength+1), want: "up to 240 characters"},
		"control character": {message: "a\x00b", want: "control characters"},
		"wiped": {set: func(f *openframeMacOSLockFixture) {
			f.status.WipeMDMCommand = &fleet.MDMCommand{}
			f.status.WipeMDMCommandResult = &fleet.MDMCommandResult{Status: fleet.MDMAppleStatusAcknowledged}
		}, want: "already wiped", status: http.StatusConflict},
	} {
		t.Run(name, func(t *testing.T) {
			f := newOpenframeMacOSLockFixture(t)
			if c.set != nil {
				c.set(f)
			}
			locked, err := f.lock(c.message)
			require.False(t, locked)
			require.ErrorContains(t, err, c.want)
			if c.status != 0 {
				var withStatus interface{ Status() int }
				require.ErrorAs(t, err, &withStatus)
				require.Equal(t, c.status, withStatus.Status())
			}
			require.Empty(t, f.command)
			require.Empty(t, f.activities)
		})
	}
}

func TestOpenframeMacOSLockAccess(t *testing.T) {
	t.Run("another tenant's host", func(t *testing.T) {
		f := newOpenframeMacOSLockFixture(t)
		_, err := f.svc.OpenframeLockMacOSHost(f.ctx, 2, "")
		require.True(t, fleet.IsNotFound(err))
		_, err = f.svc.OpenframeReadMacOSUnlockPIN(f.ctx, 2)
		require.True(t, fleet.IsNotFound(err))
	})
	t.Run("observer", func(t *testing.T) {
		f := newOpenframeMacOSLockFixture(t)
		f.locked(fleet.MDMAppleStatusAcknowledged)
		ctx := viewer.NewContext(f.ctx, viewer.Viewer{User: &fleet.User{ID: 4, GlobalRole: new(fleet.RoleObserver)}})
		_, err := f.svc.OpenframeLockMacOSHost(ctx, f.host.ID, "")
		require.ErrorContains(t, err, "forbidden")
		status, err := f.svc.OpenframeReadMacOSUnlockPIN(ctx, f.host.ID)
		require.ErrorContains(t, err, "forbidden")
		require.Nil(t, status)
		require.Empty(t, f.activities)
	})
	t.Run("another platform", func(t *testing.T) {
		f := newOpenframeMacOSLockFixture(t)
		f.host.Platform = "ubuntu"
		resp, err := lockHostEndpoint(f.ctx, &fleet.LockHostRequest{HostID: f.host.ID}, f.svc)
		require.NoError(t, err)
		require.ErrorIs(t, resp.Error(), fleet.ErrMissingLicense)
		resp, err = unlockHostEndpoint(f.ctx, &fleet.UnlockHostRequest{HostID: f.host.ID}, f.svc)
		require.NoError(t, err)
		require.ErrorIs(t, resp.Error(), fleet.ErrMissingLicense)
	})
	t.Run("outside OpenFrame mode", func(t *testing.T) {
		f := newOpenframeMacOSLockFixture(t)
		ctx := viewer.NewContext(f.baseCtx, viewer.Viewer{User: &fleet.User{ID: 3, GlobalRole: new(fleet.RoleAdmin)}})
		resp, err := lockHostEndpoint(ctx, &fleet.LockHostRequest{HostID: f.host.ID}, f.svc)
		require.NoError(t, err)
		require.ErrorIs(t, resp.Error(), fleet.ErrMissingLicense)
		resp, err = unlockHostEndpoint(ctx, &fleet.UnlockHostRequest{HostID: f.host.ID}, f.svc)
		require.NoError(t, err)
		require.ErrorIs(t, resp.Error(), fleet.ErrMissingLicense)
		require.False(t, f.ds.HostFuncInvoked)
	})
}

func TestOpenframeReadMacOSUnlockPIN(t *testing.T) {
	for name, c := range map[string]struct {
		answer  string
		status  fleet.DeviceStatus
		pending fleet.PendingDeviceAction
	}{
		"locked":       {fleet.MDMAppleStatusAcknowledged, fleet.DeviceStatusLocked, fleet.PendingActionNone},
		"pending lock": {"", fleet.DeviceStatusUnlocked, fleet.PendingActionLock},
	} {
		t.Run(name, func(t *testing.T) {
			f := newOpenframeMacOSLockFixture(t)
			f.locked(c.answer)
			for range 2 {
				resp, err := unlockHostEndpoint(f.ctx, &fleet.UnlockHostRequest{HostID: f.host.ID}, f.svc)
				require.NoError(t, err)
				require.Equal(t, fleet.UnlockHostResponse{
					HostID: &f.host.ID, UnlockPIN: "123456", DeviceStatus: c.status, PendingAction: c.pending,
				}, resp)
			}
			read := fleet.ActivityTypeOpenframeReadHostUnlockPIN{HostID: 1, HostDisplayName: "mac-1"}
			require.Equal(t, []activity_api.ActivityDetails{read, read}, f.activities, "every read is recorded")
			require.False(t, f.ds.UnlockHostManuallyFuncInvoked, "a stored unlock request would clear the PIN of a pending lock")
		})
	}

	t.Run("not locked", func(t *testing.T) {
		f := newOpenframeMacOSLockFixture(t)
		f.status.UnlockPIN = "123456"
		_, err := f.svc.OpenframeReadMacOSUnlockPIN(f.ctx, f.host.ID)
		require.ErrorContains(t, err, "not locked")
		require.Empty(t, f.activities)
	})
	t.Run("not recorded", func(t *testing.T) {
		f := newOpenframeMacOSLockFixture(t)
		f.locked(fleet.MDMAppleStatusAcknowledged)
		f.activityErr = errors.New("no activity")
		status, err := f.svc.OpenframeReadMacOSUnlockPIN(f.ctx, f.host.ID)
		require.ErrorIs(t, err, f.activityErr)
		require.Nil(t, status, "no PIN without a record of who read it")
	})
}

func TestOpenframeHideLockPIN(t *testing.T) {
	results := func() []*fleet.MDMCommandResult {
		return []*fleet.MDMCommandResult{
			{RequestType: "DeviceLock", Payload: []byte("pin"), Result: []byte("ok")},
			{RequestType: "InstallProfile", Payload: []byte("profile")},
		}
	}
	hidden := results()
	openframeHideLockPIN(fleet.NewOpenframeModeContext(t.Context()), hidden)
	require.Empty(t, hidden[0].Payload)
	require.Equal(t, []byte("ok"), hidden[0].Result)
	require.Equal(t, []byte("profile"), hidden[1].Payload)

	upstream := results()
	openframeHideLockPIN(t.Context(), upstream)
	require.Equal(t, results(), upstream)
}

func TestOpenframeMacOSLockResults(t *testing.T) {
	host := &fleet.Host{ID: 1, UUID: "uuid-1", Hostname: "mac-1", Platform: "darwin", TeamID: new(uint(7))}
	for name, c := range map[string]struct {
		status      string
		requestType string
		upstream    bool
		want        []fleet.ActivityDetails
		updated     bool
	}{
		"locked": {status: "Acknowledged", requestType: "DeviceLock", updated: true, want: []fleet.ActivityDetails{
			fleet.ActivityTypeOpenframeLockCompletedHost{HostID: 1, HostDisplayName: "mac-1", HostPlatform: "darwin"},
		}},
		"failed": {status: "Error", requestType: "DeviceLock", updated: true, want: []fleet.ActivityDetails{
			fleet.ActivityTypeOpenframeMacOSLockFailedHost{
				HostID: 1, HostDisplayName: "mac-1", HostPlatform: "darwin",
				Detail: apple_mdm.FmtErrorChain([]mdm.ErrorChain{{ErrorCode: 12002, ErrorDomain: "MCMDMErrorDomain", USEnglishDescription: "No recovery partition"}}),
			},
		}},
		"not now":                {status: "NotNow", requestType: "DeviceLock"},
		"outside OpenFrame mode": {status: "Acknowledged", requestType: "DeviceLock", updated: true, upstream: true},
	} {
		t.Run(name, func(t *testing.T) {
			var activities []fleet.ActivityDetails
			ds := new(mock.Store)
			svc := &MDMAppleCheckinAndCommandService{ds: ds, logger: slog.New(slog.DiscardHandler),
				newActivityFn: func(ctx context.Context, user *fleet.User, activity fleet.ActivityDetails) error {
					require.Nil(t, user)
					require.NoError(t, ctx.Err())
					activities = append(activities, activity)
					return nil
				}}
			ds.GetMDMAppleCommandRequestTypeFunc = func(context.Context, string) (string, error) { return c.requestType, nil }
			ds.OpenframeMacOSHostsPendingLockFunc = func(_ context.Context, hostUUID, commandUUID string) ([]*fleet.Host, error) {
				require.Equal(t, "uuid-1", hostUUID)
				require.Equal(t, "lock-1", commandUUID)
				require.False(t, ds.UpdateHostLockWipeStatusFromAppleMDMResultFuncInvoked, "read before a failure clears the lock")
				return []*fleet.Host{host}, nil
			}
			ds.UpdateHostLockWipeStatusFromAppleMDMResultFunc = func(_ context.Context, _, _, _ string, succeeded bool) error {
				require.Equal(t, c.status == "Acknowledged", succeeded)
				return nil
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if !c.upstream {
				ctx = fleet.NewOpenframeModeContext(ctx)
			}
			_, err := svc.CommandAndReportResults(&mdm.Request{Context: ctx, EnrollID: &mdm.EnrollID{Type: mdm.Device, ID: "uuid-1"}}, &mdm.CommandResults{
				Enrollment: mdm.Enrollment{UDID: "uuid-1"}, CommandUUID: "lock-1", Status: c.status,
				ErrorChain: []mdm.ErrorChain{{ErrorCode: 12002, ErrorDomain: "MCMDMErrorDomain", USEnglishDescription: "No recovery partition"}},
			})
			require.NoError(t, err)
			require.Equal(t, c.want, activities)
			require.Equal(t, c.updated, ds.UpdateHostLockWipeStatusFromAppleMDMResultFuncInvoked)
		})
	}
}

func TestOpenframeMacOSUnlockedOnCheckin(t *testing.T) {
	var activities []fleet.ActivityDetails
	ds := new(mock.Store)
	svc := &MDMAppleCheckinAndCommandService{ds: ds, logger: slog.New(slog.DiscardHandler),
		newActivityFn: func(_ context.Context, _ *fleet.User, activity fleet.ActivityDetails) error {
			activities = append(activities, activity)
			return errors.New("not recorded")
		}}
	ds.GetMDMAppleEnrolledDeviceDeletedFromFleetFunc = func(context.Context, string) (*fleet.MDMAppleEnrolledDeviceInfo, error) {
		return nil, newNotFoundError()
	}
	ds.CleanAppleMDMLockFunc = func(context.Context, string) error { return nil }
	ds.OpenframeUnlockMacOSHostsFunc = func(_ context.Context, hostUUID string) ([]*fleet.Host, error) {
		require.Equal(t, "uuid-1", hostUUID)
		require.False(t, ds.CleanAppleMDMLockFuncInvoked)
		return []*fleet.Host{{ID: 1, UUID: hostUUID, Hostname: "mac-1", Platform: "darwin"}}, nil
	}
	idle := func(ctx context.Context) {
		_, err := svc.CommandAndReportResults(&mdm.Request{Context: ctx, EnrollID: &mdm.EnrollID{ID: "uuid-1"}},
			&mdm.CommandResults{Enrollment: mdm.Enrollment{UDID: "uuid-1"}, Status: "Idle"})
		require.NoError(t, err)
	}

	idle(t.Context())
	require.True(t, ds.CleanAppleMDMLockFuncInvoked)
	require.False(t, ds.OpenframeUnlockMacOSHostsFuncInvoked, "outside OpenFrame mode only upstream clears the lock")

	ds.CleanAppleMDMLockFuncInvoked = false
	idle(fleet.NewOpenframeModeContext(t.Context()))
	require.True(t, ds.CleanAppleMDMLockFuncInvoked)
	require.Equal(t, []fleet.ActivityDetails{
		fleet.ActivityTypeUnlockedHost{HostID: 1, HostDisplayName: "mac-1", HostPlatform: "darwin"},
	}, activities)
}

func TestOpenframeMacOSLockActivityContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	shared := openframeMacOSLockActivityContext(ctx, new(uint(7)), true)
	require.NoError(t, shared.Err(), "recorded also when the Mac drops the request")
	teamID, pinned := fleet.OpenframeTeamID(shared)
	require.True(t, pinned)
	require.Equal(t, uint(7), teamID)

	for name, unpinned := range map[string]context.Context{
		"outside shared mode": openframeMacOSLockActivityContext(ctx, new(uint(7)), false),
		"host of no tenant":   openframeMacOSLockActivityContext(ctx, nil, true),
	} {
		_, pinned := fleet.OpenframeTeamID(unpinned)
		require.False(t, pinned, name)
		require.NoError(t, unpinned.Err(), name)
	}
}
