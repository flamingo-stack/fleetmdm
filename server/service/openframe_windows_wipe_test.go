// OPENFRAME(windows-wipe)
package service

import (
	"context"
	"encoding/json"
	"encoding/xml"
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

func TestOpenframeWindowsWipeResultActivity(t *testing.T) {
	const hostUUID = "uuid-1"
	teamID := uint(7)
	host := &fleet.Host{ID: 42, UUID: hostUUID, ComputerName: "pc-1", Platform: "windows", TeamID: &teamID}
	completed := &fleet.MDMWindowsSaveResponseResult{WipeSucceeded: &fleet.MDMWindowsWipeResult{HostUUID: hostUUID}}
	failed := &fleet.MDMWindowsSaveResponseResult{WipeFailed: &fleet.MDMWindowsWipeResult{HostUUID: hostUUID}}
	boom := errors.New("boom")

	type recorded struct {
		details activity_api.ActivityDetails
		teamID  uint
		pinned  bool
	}
	cases := []struct {
		name        string
		openframe   bool
		shared      bool
		result      *fleet.MDMWindowsSaveResponseResult
		hostErr     error
		activityErr error
		cancelErr   error
		want        []recorded
		wantErr     error
		wantCancel  bool
	}{
		{
			name: "completed, shared mode", openframe: true, shared: true, result: completed, wantCancel: true,
			want: []recorded{{fleet.ActivityTypeOpenframeWipeCompletedHost{HostID: 42, HostDisplayName: "pc-1", HostPlatform: "windows"}, teamID, true}},
		},
		{
			name: "completed, single tenant", openframe: true, result: completed, wantCancel: true,
			want: []recorded{{fleet.ActivityTypeOpenframeWipeCompletedHost{HostID: 42, HostDisplayName: "pc-1", HostPlatform: "windows"}, 0, false}},
		},
		{name: "completed, outside OpenFrame mode as upstream", result: completed, wantCancel: true},
		{
			name: "completed is recorded though the cleanup fails", openframe: true, shared: true, result: completed,
			cancelErr: boom, wantErr: boom, wantCancel: true,
			want: []recorded{{fleet.ActivityTypeOpenframeWipeCompletedHost{HostID: 42, HostDisplayName: "pc-1", HostPlatform: "windows"}, teamID, true}},
		},
		{name: "cleanup runs though the activity isn't recorded", openframe: true, shared: true, result: completed, activityErr: boom, wantCancel: true},
		{name: "completed, unknown host", openframe: true, shared: true, result: completed, hostErr: boom, wantErr: boom},
		{
			name: "failed, shared mode", openframe: true, shared: true, result: failed,
			want: []recorded{{fleet.ActivityTypeWipeFailedHost{HostID: 42, HostDisplayName: "pc-1", HostPlatform: "windows"}, teamID, true}},
		},
		{
			name: "failed, outside OpenFrame mode as upstream", result: failed,
			want: []recorded{{fleet.ActivityTypeWipeFailedHost{HostID: 42, HostDisplayName: "pc-1", HostPlatform: "windows"}, 0, false}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ds := new(mock.Store)
			opts := &TestServerOpts{}
			svc, ctx := newTestService(t, ds, nil, nil, opts)
			svcImpl := svc.(validationMiddleware).Service.(*Service)
			if tc.openframe {
				ctx = fleet.NewOpenframeModeContext(ctx)
			}
			if tc.shared {
				ctx = openframeWithWindowsMDMTeam(ctx, teamID)
			}

			ds.MDMWindowsSaveResponseFunc = func(ctx context.Context, _ *fleet.MDMWindowsEnrolledDevice, _ fleet.EnrichedSyncML, _ []string) (*fleet.MDMWindowsSaveResponseResult, error) {
				return tc.result, nil
			}
			ds.GetWindowsMDMCommandsForResendingFunc = func(ctx context.Context, deviceID string, cmdUUIDs []string) ([]*fleet.MDMWindowsCommand, error) {
				return nil, nil
			}
			ds.HostByIdentifierFunc = func(ctx context.Context, identifier string) (*fleet.Host, error) {
				require.Equal(t, hostUUID, identifier)
				_, pinned := fleet.OpenframeTeamID(ctx)
				require.Equal(t, tc.shared, pinned)
				return host, tc.hostErr
			}
			ds.BatchCancelAllHostUpcomingActivitiesFunc = func(ctx context.Context, hostID uint) ([]fleet.ActivityDetails, error) {
				require.Equal(t, host.ID, hostID)
				return nil, tc.cancelErr
			}
			var got []recorded
			opts.ActivityMock.NewActivityFunc = func(ctx context.Context, user *activity_api.User, details activity_api.ActivityDetails) error {
				require.Nil(t, user)
				if tc.activityErr != nil {
					return tc.activityErr
				}
				team, pinned := fleet.OpenframeTeamID(ctx)
				got = append(got, recorded{details, team, pinned})
				return nil
			}

			raw := `<SyncML xmlns="SYNCML:SYNCML1.2"><SyncHdr><VerDTD>1.2</VerDTD><VerProto>DM/1.2</VerProto><SessionID>1</SessionID>
				<MsgID>1</MsgID><Source><LocURI>dev-1</LocURI></Source></SyncHdr><SyncBody><Status><CmdID>1</CmdID><MsgRef>1</MsgRef>
				<CmdRef>cmd-1</CmdRef><Cmd>Exec</Cmd><Data>200</Data></Status><Final/></SyncBody></SyncML>`
			msg := &fleet.SyncML{}
			require.NoError(t, xml.Unmarshal([]byte(raw), msg))
			msg.Raw = []byte(raw)
			_, err := svcImpl.processIncomingMDMCmds(ctx, &fleet.MDMWindowsEnrolledDevice{MDMDeviceID: "dev-1", HostUUID: hostUUID}, msg, RequestAuthStateTrusted)
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.want, got)
			require.Equal(t, tc.wantCancel, ds.BatchCancelAllHostUpcomingActivitiesFuncInvoked)
		})
	}
}

func TestOpenframeWipeCompletedActivity(t *testing.T) {
	activity := fleet.ActivityTypeOpenframeWipeCompletedHost{HostID: 42, HostDisplayName: "pc-1", HostPlatform: "windows"}
	require.Equal(t, "completed_wipe", activity.ActivityName())
	require.Equal(t, []uint{42}, activity.HostIDs())
	require.True(t, activity.WasFromAutomation())
	details, err := json.Marshal(activity)
	require.NoError(t, err)
	require.JSONEq(t, `{"host_id": 42, "host_display_name": "pc-1", "host_platform": "windows"}`, string(details))
}
