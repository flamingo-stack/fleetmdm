// OPENFRAME(windows-wipe)
package service

import (
	"context"
	"errors"
	"net/http"
	"testing"

	activity_api "github.com/fleetdm/fleet/v4/server/activity/api"
	"github.com/fleetdm/fleet/v4/server/contexts/viewer"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mock"
	"github.com/stretchr/testify/require"
)

type openframeWindowsWipeFixture struct {
	svc        fleet.Service
	ctx        context.Context
	ds         *mock.Store
	host       *fleet.Host
	appConfig  *fleet.AppConfig
	connected  bool
	status     *fleet.HostLockWipeStatus
	cmd        *fleet.MDMWindowsCommand
	wipedHost  *fleet.Host
	activities []activity_api.ActivityDetails
}

func newOpenframeWindowsWipeFixture(t *testing.T) *openframeWindowsWipeFixture {
	f := &openframeWindowsWipeFixture{
		ds:        new(mock.Store),
		host:      &fleet.Host{ID: 1, UUID: "uuid-1", Hostname: "pc-1", Platform: "windows", TeamID: new(uint(7))},
		appConfig: &fleet.AppConfig{MDM: fleet.MDM{WindowsEnabledAndConfigured: true}},
		connected: true,
		status:    &fleet.HostLockWipeStatus{HostFleetPlatform: "windows"},
	}
	opts := &TestServerOpts{}
	f.svc, f.ctx = newTestService(t, f.ds, nil, nil, opts)
	opts.ActivityMock.NewActivityFunc = func(_ context.Context, _ *activity_api.User, details activity_api.ActivityDetails) error {
		f.activities = append(f.activities, details)
		return nil
	}
	f.ctx = viewer.NewContext(f.ctx, viewer.Viewer{User: &fleet.User{ID: 1, GlobalRole: new(fleet.RoleAdmin)}})

	f.ds.HostFunc = func(ctx context.Context, id uint) (*fleet.Host, error) {
		if id != f.host.ID {
			return nil, newNotFoundError()
		}
		return f.host, nil
	}
	f.ds.AppConfigFunc = func(ctx context.Context) (*fleet.AppConfig, error) { return f.appConfig, nil }
	f.ds.IsHostConnectedToFleetMDMFunc = func(ctx context.Context, host *fleet.Host) (bool, error) { return f.connected, nil }
	f.ds.GetHostLockWipeStatusFunc = func(ctx context.Context, host *fleet.Host) (*fleet.HostLockWipeStatus, error) { return f.status, nil }
	f.ds.WipeHostViaWindowsMDMFunc = func(ctx context.Context, host *fleet.Host, cmd *fleet.MDMWindowsCommand) error {
		f.wipedHost, f.cmd = host, cmd
		return nil
	}
	return f
}

func (f *openframeWindowsWipeFixture) wipe(metadata *fleet.MDMWipeMetadata) error {
	return f.svc.WipeHost(f.ctx, f.host.ID, metadata)
}

func TestOpenframeWipeWindowsHostQueuesCommand(t *testing.T) {
	cases := []struct {
		name     string
		metadata *fleet.MDMWipeMetadata
		locURI   string
	}{
		{"no metadata", nil, "./Device/Vendor/MSFT/RemoteWipe/doWipeProtected"},
		{"metadata without windows", &fleet.MDMWipeMetadata{}, "./Device/Vendor/MSFT/RemoteWipe/doWipeProtected"},
		{
			"doWipeProtected",
			&fleet.MDMWipeMetadata{Windows: &fleet.MDMWindowsWipeMetadata{WipeType: fleet.MDMWindowsWipeTypeDoWipeProtected}},
			"./Device/Vendor/MSFT/RemoteWipe/doWipeProtected",
		},
		{
			"doWipe",
			&fleet.MDMWipeMetadata{Windows: &fleet.MDMWindowsWipeMetadata{WipeType: fleet.MDMWindowsWipeTypeDoWipe}},
			"./Device/Vendor/MSFT/RemoteWipe/doWipe",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newOpenframeWindowsWipeFixture(t)
			require.NoError(t, f.wipe(tc.metadata))

			require.Equal(t, f.host, f.wipedHost)
			require.Equal(t, tc.locURI, f.cmd.TargetLocURI)
			parsed, err := fleet.ParseWindowsMDMCommand(f.cmd.RawCommand)
			require.NoError(t, err)
			require.Equal(t, fleet.CmdExec, parsed.XMLName.Local)
			require.Equal(t, tc.locURI, parsed.GetTargetURI())
			require.NotEmpty(t, f.cmd.CommandUUID)
			require.Equal(t, f.cmd.CommandUUID, parsed.CmdID.Value)
			require.Equal(t, []activity_api.ActivityDetails{
				fleet.ActivityTypeWipedHost{HostID: f.host.ID, HostDisplayName: "pc-1", HostPlatform: "windows"},
			}, f.activities)
		})
	}
}

func TestOpenframeWipeWindowsHostRefused(t *testing.T) {
	pendingScript := &fleet.HostScriptResult{}
	cases := []struct {
		name   string
		setup  func(f *openframeWindowsWipeFixture)
		status int
		msg    string
	}{
		{"tenant's Windows MDM off", func(f *openframeWindowsWipeFixture) {
			f.appConfig.MDM.WindowsEnabledAndConfigured = false
		}, http.StatusBadRequest, "Windows MDM isn't turned on"},
		{"host without MDM", func(f *openframeWindowsWipeFixture) { f.connected = false },
			http.StatusUnprocessableEntity, "doesn't have MDM turned on"},
		{"pending lock", func(f *openframeWindowsWipeFixture) { f.status.LockScript = pendingScript },
			http.StatusUnprocessableEntity, "pending lock"},
		{"pending unlock", func(f *openframeWindowsWipeFixture) { f.status.UnlockScript = pendingScript },
			http.StatusUnprocessableEntity, "pending unlock"},
		{"pending wipe", func(f *openframeWindowsWipeFixture) { f.status.WipeMDMCommand = &fleet.MDMCommand{} },
			http.StatusUnprocessableEntity, "pending wipe"},
		{"locked", func(f *openframeWindowsWipeFixture) {
			f.status.LockScript = &fleet.HostScriptResult{ExitCode: new(int64(0))}
		}, http.StatusUnprocessableEntity, "is locked"},
		{"already wiped", func(f *openframeWindowsWipeFixture) {
			f.status.WipeMDMCommand = &fleet.MDMCommand{}
			f.status.WipeMDMCommandResult = &fleet.MDMCommandResult{Status: "200"}
		}, http.StatusConflict, "already wiped"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newOpenframeWindowsWipeFixture(t)
			tc.setup(f)
			err := f.wipe(nil)

			status := http.StatusUnprocessableEntity
			var withStatus interface{ Status() int }
			if errors.As(err, &withStatus) {
				status = withStatus.Status()
			} else {
				var invalid *fleet.InvalidArgumentError
				require.ErrorAs(t, err, &invalid)
			}
			require.Equal(t, tc.status, status)
			require.ErrorContains(t, err, tc.msg)
			require.Nil(t, f.cmd)
			require.Empty(t, f.activities)
		})
	}
}

func TestOpenframeWipeWindowsHostErrors(t *testing.T) {
	boom := errors.New("boom")

	t.Run("another tenant's host is not found", func(t *testing.T) {
		f := newOpenframeWindowsWipeFixture(t)
		err := f.svc.WipeHost(f.ctx, f.host.ID+1, nil)
		require.True(t, fleet.IsNotFound(err))
		require.Nil(t, f.cmd)
	})
	t.Run("a user who can't run MDM commands", func(t *testing.T) {
		f := newOpenframeWindowsWipeFixture(t)
		f.ctx = viewer.NewContext(f.ctx, viewer.Viewer{User: &fleet.User{ID: 2, GlobalRole: new(fleet.RoleObserver)}})
		checkAuthErr(t, true, f.wipe(nil))
		require.Nil(t, f.cmd)
	})
	t.Run("config read fails", func(t *testing.T) {
		f := newOpenframeWindowsWipeFixture(t)
		f.ds.AppConfigFunc = func(ctx context.Context) (*fleet.AppConfig, error) { return nil, boom }
		require.ErrorIs(t, f.wipe(nil), boom)
		require.Nil(t, f.cmd)
	})
	t.Run("a command that isn't queued records no activity", func(t *testing.T) {
		f := newOpenframeWindowsWipeFixture(t)
		f.ds.WipeHostViaWindowsMDMFunc = func(ctx context.Context, host *fleet.Host, cmd *fleet.MDMWindowsCommand) error { return boom }
		require.ErrorIs(t, f.wipe(nil), boom)
		require.Empty(t, f.activities)
	})
	for _, platform := range []string{"darwin", "ubuntu", "ios", "chrome"} {
		t.Run(platform+" still needs Premium", func(t *testing.T) {
			f := newOpenframeWindowsWipeFixture(t)
			f.host.Platform = platform
			require.ErrorIs(t, f.wipe(nil), fleet.ErrMissingLicense)
			require.Nil(t, f.cmd)
		})
	}
}
