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
	"github.com/fleetdm/fleet/v4/server/contexts/license"
	"github.com/fleetdm/fleet/v4/server/contexts/viewer"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mdm/microsoft/syncml"
	"github.com/fleetdm/fleet/v4/server/mock"
	"github.com/fleetdm/fleet/v4/server/test"
	"github.com/stretchr/testify/require"
)

type openframeWindowsWipeFixture struct {
	svc        fleet.Service
	ctx        context.Context
	baseCtx    context.Context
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
	f.baseCtx = f.ctx
	opts.ActivityMock.NewActivityFunc = func(_ context.Context, _ *activity_api.User, details activity_api.ActivityDetails) error {
		f.activities = append(f.activities, details)
		return nil
	}
	f.ctx = fleet.NewOpenframeModeContext(viewer.NewContext(f.ctx, viewer.Viewer{User: &fleet.User{ID: 1, GlobalRole: new(fleet.RoleAdmin)}}))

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
	t.Run("outside OpenFrame mode Windows needs Premium as upstream", func(t *testing.T) {
		f := newOpenframeWindowsWipeFixture(t)
		user, _ := viewer.FromContext(f.ctx)
		f.ctx = viewer.NewContext(f.baseCtx, user)
		require.ErrorIs(t, f.wipe(nil), fleet.ErrMissingLicense)
		require.Nil(t, f.cmd)
	})
	for _, platform := range []string{"ubuntu", "ios", "chrome"} {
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
	wipe := fleet.OpenframeWindowsWipe{CommandUUID: "cmd-1", EnrollmentID: 3, TeamID: &teamID, HostID: 42, HostUUID: hostUUID, ComputerName: "pc-1", Platform: "windows"}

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
		// the host comes with the result, no lookup can fail; the request is cancelled while it is recorded
		wantNoLookup bool
		dropped      bool
		wantCancel   bool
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
			name: "completed, the host the wipe was requested for", openframe: true, shared: true, wantCancel: true, wantNoLookup: true, dropped: true,
			result: &fleet.MDMWindowsSaveResponseResult{WipeSucceeded: &fleet.MDMWindowsWipeResult{HostUUID: hostUUID, OpenframeWipe: &wipe}},
			want:   []recorded{{fleet.ActivityTypeOpenframeWipeCompletedHost{HostID: 42, HostDisplayName: "pc-1", HostPlatform: "windows"}, teamID, true}},
		},
		{
			name: "failed, the host the wipe was requested for", openframe: true, shared: true, wantNoLookup: true, dropped: true,
			result: &fleet.MDMWindowsSaveResponseResult{WipeFailed: &fleet.MDMWindowsWipeResult{HostUUID: hostUUID, OpenframeWipe: &wipe}},
			want:   []recorded{{fleet.ActivityTypeWipeFailedHost{HostID: 42, HostDisplayName: "pc-1", HostPlatform: "windows"}, teamID, true}},
		},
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
			ctx, drop := context.WithCancel(ctx)
			defer drop()

			ds.MDMWindowsSaveResponseFunc = func(ctx context.Context, _ *fleet.MDMWindowsEnrolledDevice, _ fleet.EnrichedSyncML, _ []string) (*fleet.MDMWindowsSaveResponseResult, error) {
				if tc.dropped {
					drop()
				}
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
				if tc.openframe {
					require.NoError(t, ctx.Err(), "a device that drops the request doesn't answer again")
				}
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
			require.Equal(t, !tc.wantNoLookup, ds.HostByIdentifierFuncInvoked)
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

func TestOpenframeWindowsWipesSent(t *testing.T) {
	teamID := uint(7)
	ds := new(mock.Store)
	opts := &TestServerOpts{}
	svc, ctx := newTestService(t, ds, nil, nil, opts)
	svcImpl := svc.(validationMiddleware).Service.(*Service)
	device := fleet.NewOpenframeModeContext(openframeWithWindowsMDMTeam(ctx, teamID))

	wipeCmd := func(id string) *fleet.MDMWindowsCommand {
		return &fleet.MDMWindowsCommand{CommandUUID: id, TargetLocURI: "./Device/Vendor/MSFT/RemoteWipe/doWipeProtected",
			RawCommand: []byte(`<Exec><CmdID>` + id + `</CmdID><Item><Target><LocURI>./Device/Vendor/MSFT/RemoteWipe/doWipeProtected</LocURI></Target></Item></Exec>`)}
	}
	other := &fleet.MDMWindowsCommand{CommandUUID: "other", TargetLocURI: "./test/uri",
		RawCommand: []byte(`<Get><CmdID>other</CmdID><Item><Target><LocURI>./test/uri</LocURI></Target></Item></Get>`)}
	canceledWipe := fleet.OpenframeWindowsWipe{CommandUUID: "wipe", TeamID: &teamID, HostID: 42, ComputerName: "pc-1", Platform: "windows"}
	hostless := fleet.OpenframeWindowsWipe{CommandUUID: "wipe", TeamID: &teamID}
	boom := errors.New("boom")

	cases := []struct {
		name         string
		ctx          context.Context
		pending      []*fleet.MDMWindowsCommand
		send         bool
		canceled     *fleet.OpenframeWindowsWipe
		err          error
		want         []string
		wantOnlyPoll bool
		wantFailed   bool
		wantChecked  bool
	}{
		{name: "sent", ctx: device, pending: []*fleet.MDMWindowsCommand{other, wipeCmd("wipe")}, send: true, want: []string{"other", "wipe"}, wantChecked: true},
		{name: "canceled", ctx: device, pending: []*fleet.MDMWindowsCommand{other, wipeCmd("wipe")}, canceled: &canceledWipe, want: []string{"other"}, wantFailed: true, wantChecked: true},
		{name: "canceled alone lets the pending flag clear", ctx: device, pending: []*fleet.MDMWindowsCommand{wipeCmd("wipe")}, canceled: &canceledWipe, wantOnlyPoll: true, wantFailed: true, wantChecked: true},
		{name: "host deleted, nothing to record", ctx: device, pending: []*fleet.MDMWindowsCommand{wipeCmd("wipe")}, canceled: &hostless, wantOnlyPoll: true, wantChecked: true},
		{name: "answered already", ctx: device, pending: []*fleet.MDMWindowsCommand{wipeCmd("wipe")}, wantOnlyPoll: true, wantChecked: true},
		{name: "check fails, nothing is sent", ctx: device, pending: []*fleet.MDMWindowsCommand{other, wipeCmd("wipe")}, err: boom, wantChecked: true},
		{name: "no wipe, no check", ctx: device, pending: []*fleet.MDMWindowsCommand{other}, want: []string{"other"}},
		{name: "outside OpenFrame mode as upstream", ctx: ctx, pending: []*fleet.MDMWindowsCommand{other, wipeCmd("wipe")}, want: []string{"other", "wipe"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ds.OpenframeCheckWindowsWipeDeliveryFuncInvoked = false
			ds.MDMWindowsGetPendingCommandsFunc = func(ctx context.Context, enrollmentID uint) ([]*fleet.MDMWindowsCommand, error) {
				return tc.pending, nil
			}
			ds.ExpandEmbeddedSecretsFunc = func(ctx context.Context, document string) (string, error) { return document, nil }
			ds.OpenframeCheckWindowsWipeDeliveryFunc = func(ctx context.Context, enrollmentID uint, commandUUID string) (bool, *fleet.OpenframeWindowsWipe, error) {
				require.Equal(t, uint(3), enrollmentID)
				require.Equal(t, "wipe", commandUUID)
				return tc.send, tc.canceled, tc.err
			}
			var failed []activity_api.ActivityDetails
			opts.ActivityMock.NewActivityFunc = func(ctx context.Context, user *activity_api.User, details activity_api.ActivityDetails) error {
				team, pinned := fleet.OpenframeTeamID(ctx)
				require.True(t, pinned)
				require.Equal(t, teamID, team)
				failed = append(failed, details)
				return nil
			}

			cmds, onlyPoll, err := svcImpl.getPendingMDMCmds(tc.ctx, 3)
			require.ErrorIs(t, err, tc.err)
			var sent []string
			for _, cmd := range cmds {
				sent = append(sent, cmd.CmdID.Value)
			}
			require.Equal(t, tc.want, sent)
			require.Equal(t, tc.wantOnlyPoll, onlyPoll)
			require.Equal(t, tc.wantChecked, ds.OpenframeCheckWindowsWipeDeliveryFuncInvoked)
			if tc.wantFailed {
				require.Equal(t, []activity_api.ActivityDetails{
					fleet.ActivityTypeWipeFailedHost{HostID: 42, HostDisplayName: "pc-1", HostPlatform: "windows"},
				}, failed)
			} else {
				require.Empty(t, failed)
			}
		})
	}
}

func TestOpenframeWindowsWipesLostWithEnrollment(t *testing.T) {
	teamID := openframeTestTeamB
	lost := fleet.OpenframeWindowsWipe{CommandUUID: "wipe", TeamID: &teamID, HostID: 42, ComputerName: "pc-1", Platform: "windows"}
	msg := &fleet.RequestSecurityToken{AdditionalContext: fleet.AdditionalContext{ContextItems: []fleet.ContextItem{
		{Name: syncml.ReqSecTokenContextItemDeviceID, Value: "dev-1"},
	}}}
	boom := errors.New("boom")

	cases := []struct {
		name       string
		openframe  bool
		shared     bool
		unenroll   bool
		removeErr  error
		listErr    error
		answered   bool
		cancelErr  error
		wantFilter *fleet.OpenframeWindowsWipeFilter
		wantErr    error
		wantFailed bool
	}{
		{name: "re-enrollment, shared mode", openframe: true, shared: true, wantFailed: true,
			wantFilter: &fleet.OpenframeWindowsWipeFilter{MDMHardwareID: "hw-1"}},
		{name: "re-enrollment, single tenant", openframe: true, wantFailed: true,
			wantFilter: &fleet.OpenframeWindowsWipeFilter{MDMHardwareID: "hw-1"}},
		{name: "unenrollment", openframe: true, shared: true, unenroll: true, wantFailed: true,
			wantFilter: &fleet.OpenframeWindowsWipeFilter{MDMDeviceID: "dev-1"}},
		{name: "refused re-enrollment ends no wipe", openframe: true, shared: true, removeErr: boom, wantErr: boom,
			wantFilter: &fleet.OpenframeWindowsWipeFilter{MDMHardwareID: "hw-1"}},
		{name: "wipes can't be listed", openframe: true, shared: true, listErr: boom, wantErr: boom,
			wantFilter: &fleet.OpenframeWindowsWipeFilter{MDMHardwareID: "hw-1"}},
		{name: "answered meanwhile", openframe: true, shared: true, answered: true,
			wantFilter: &fleet.OpenframeWindowsWipeFilter{MDMHardwareID: "hw-1"}},
		{name: "a failed cancel doesn't fail the enrollment", openframe: true, shared: true, cancelErr: boom,
			wantFilter: &fleet.OpenframeWindowsWipeFilter{MDMHardwareID: "hw-1"}},
		{name: "outside OpenFrame mode as upstream"},
		{name: "unenrollment outside OpenFrame mode as upstream", unenroll: true},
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
				ctx = context.WithValue(openframeWithWindowsMDMTeam(ctx, teamID), openframeWindowsMDMEnrollHostCtxKey{}, openframeEnrollingHost{id: 2, uuid: "uuid-b"})
			} else {
				var err error
				ctx, err = svcImpl.openframeWindowsMDMEnrollContext(ctx, "node", fleet.WindowsMDMEnrollTypeProgrammatic, false)
				require.NoError(t, err)
			}

			var removed bool
			remove := func() error {
				removed = tc.removeErr == nil
				return tc.removeErr
			}
			ds.OpenframeMDMWindowsPrepareEnrollmentFunc = func(context.Context, uint, string, string, string, uint) error { return remove() }
			ds.MDMWindowsDeleteEnrolledDeviceOnReenrollmentFunc = func(context.Context, string) error { return remove() }
			ds.MDMWindowsDeleteEnrolledDeviceWithDeviceIDFunc = func(context.Context, string) error { return remove() }
			var filter *fleet.OpenframeWindowsWipeFilter
			ds.OpenframePendingWindowsWipesFunc = func(ctx context.Context, got fleet.OpenframeWindowsWipeFilter) ([]fleet.OpenframeWindowsWipe, error) {
				require.False(t, removed, "listed before the enrollment goes")
				filter = &got
				return []fleet.OpenframeWindowsWipe{lost}, tc.listErr
			}
			ds.OpenframeCancelWindowsWipeFunc = func(ctx context.Context, wipe fleet.OpenframeWindowsWipe) (bool, error) {
				require.True(t, removed)
				require.Equal(t, lost, wipe)
				return !tc.answered, tc.cancelErr
			}
			var failed []activity_api.ActivityDetails
			opts.ActivityMock.NewActivityFunc = func(ctx context.Context, user *activity_api.User, details activity_api.ActivityDetails) error {
				_, pinned := fleet.OpenframeTeamID(ctx)
				require.Equal(t, tc.shared, pinned)
				failed = append(failed, details)
				return nil
			}

			var err error
			if tc.unenroll {
				content := syncml.AlertUserUnenrollmentRequest
				err = svcImpl.processGenericAlert(ctx, "1", "dev-1", fleet.ProtoCmdOperation{Cmd: fleet.SyncMLCmd{Items: []fleet.CmdItem{
					{Meta: &fleet.Meta{Type: &fleet.MetaAttr{Content: &content}}},
				}}})
			} else {
				err = svcImpl.openframeDeleteWindowsDeviceOnReenrollment(ctx, msg, "hw-1")
			}
			require.ErrorIs(t, err, tc.wantErr)
			require.Equal(t, tc.wantFilter, filter)
			require.Equal(t, tc.wantErr == nil, removed)
			if tc.wantFailed {
				require.Equal(t, []activity_api.ActivityDetails{
					fleet.ActivityTypeWipeFailedHost{HostID: 42, HostDisplayName: "pc-1", HostPlatform: "windows"},
				}, failed)
			} else {
				require.Empty(t, failed)
			}
		})
	}
}

func TestOpenframeWindowsWipesOfReplacedEnrollments(t *testing.T) {
	teamID := openframeTestTeamB
	var items []fleet.ContextItem
	for name, value := range map[string]string{
		syncml.ReqSecTokenContextItemDeviceID:           "dev-2",
		syncml.ReqSecTokenContextItemHWDevID:            "hw-2",
		syncml.ReqSecTokenContextItemDeviceType:         "CIMClient_Windows",
		syncml.ReqSecTokenContextItemDeviceName:         "pc-1",
		syncml.ReqSecTokenContextItemApplicationVersion: "10.0",
		syncml.ReqSecTokenContextItemEnrollmentType:     "Device",
		syncml.ReqSecTokenContextItemNotInOobe:          "true",
	} {
		items = append(items, fleet.ContextItem{Name: name, Value: value})
	}
	msg := &fleet.RequestSecurityToken{AdditionalContext: fleet.AdditionalContext{ContextItems: items}}
	boom, reset := errors.New("boom"), errors.New("the reset follows")

	cases := []struct {
		name       string
		openframe  bool
		shared     bool
		insertErr  error
		listErr    error
		cancelErr  error
		answered   bool
		wantErr    error
		wantListed bool
		wantFailed bool
	}{
		{name: "shared mode", openframe: true, shared: true, wantErr: reset, wantListed: true, wantFailed: true},
		{name: "single tenant", openframe: true, wantErr: reset, wantListed: true, wantFailed: true},
		{name: "refused enrollment ends no wipe", openframe: true, shared: true, insertErr: boom, wantErr: boom},
		{name: "wipes can't be listed", openframe: true, shared: true, listErr: boom, wantErr: reset, wantListed: true},
		{name: "a wipe can't be canceled", openframe: true, shared: true, cancelErr: boom, wantErr: reset, wantListed: true},
		{name: "answered meanwhile", openframe: true, shared: true, answered: true, wantErr: reset, wantListed: true},
		{name: "outside OpenFrame mode as upstream", wantErr: reset},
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
			wipe := fleet.OpenframeWindowsWipe{CommandUUID: "wipe", HostID: 42, ComputerName: "pc-1", Platform: "windows"}
			want := fleet.OpenframeWindowsWipeFilter{HostUUID: "uuid-b", ExceptMDMHardwareID: "hw-2"}
			if tc.shared {
				ctx = openframeWithWindowsMDMTeam(ctx, teamID)
				wipe.TeamID, want.TeamID = &teamID, &teamID
			}

			var inserted bool
			ds.MDMWindowsInsertEnrolledDeviceFunc = func(context.Context, *fleet.MDMWindowsEnrolledDevice) error {
				inserted = tc.insertErr == nil
				return tc.insertErr
			}
			ds.OpenframePendingWindowsWipesFunc = func(_ context.Context, got fleet.OpenframeWindowsWipeFilter) ([]fleet.OpenframeWindowsWipe, error) {
				require.True(t, inserted)
				require.Equal(t, want, got)
				return []fleet.OpenframeWindowsWipe{wipe}, tc.listErr
			}
			ds.OpenframeCancelWindowsWipeFunc = func(_ context.Context, got fleet.OpenframeWindowsWipe) (bool, error) {
				require.Equal(t, wipe, got)
				return !tc.answered, tc.cancelErr
			}
			ds.MDMResetEnrollmentFunc = func(context.Context, string, bool) error { return reset }
			var failed []activity_api.ActivityDetails
			opts.ActivityMock.NewActivityFunc = func(ctx context.Context, _ *activity_api.User, details activity_api.ActivityDetails) error {
				_, pinned := fleet.OpenframeTeamID(ctx)
				require.Equal(t, tc.shared, pinned)
				failed = append(failed, details)
				return nil
			}

			err := svcImpl.storeWindowsMDMEnrolledDevice(ctx, "node", "uuid-b", fleet.WindowsMDMEnrollTypeProgrammatic, msg, nil)
			require.ErrorIs(t, err, tc.wantErr)
			require.Equal(t, tc.wantListed, ds.OpenframePendingWindowsWipesFuncInvoked)
			if tc.wantFailed {
				require.Equal(t, []activity_api.ActivityDetails{
					fleet.ActivityTypeWipeFailedHost{HostID: 42, HostDisplayName: "pc-1", HostPlatform: "windows"},
				}, failed)
			} else {
				require.Empty(t, failed)
			}
		})
	}

	t.Run("an enrollment linked to no host", func(t *testing.T) {
		ds := new(mock.Store)
		svc, ctx := newTestService(t, ds, nil, nil)
		svc.(validationMiddleware).Service.(*Service).openframeFailReplacedWindowsWipes(
			fleet.NewOpenframeModeContext(ctx), &fleet.MDMWindowsEnrolledDevice{MDMHardwareID: "hw-2"})
		require.False(t, ds.OpenframePendingWindowsWipesFuncInvoked)
	})
}

func TestOpenframeWindowsWipeCustomCommandRefused(t *testing.T) {
	ds := new(mock.Store)
	svc, ctx := newTestService(t, ds, nil, nil)
	svcImpl := svc.(validationMiddleware).Service.(*Service)
	ds.MDMWindowsInsertCommandForHostsFunc = func(context.Context, []string, *fleet.MDMWindowsCommand) error { return nil }
	command := func(locURI string) []byte {
		return []byte(`<Exec><CmdID>1</CmdID><Item><Target><LocURI>` + locURI + `</LocURI></Target></Item></Exec>`)
	}
	ctx = license.NewContext(test.UserContext(ctx, test.UserAdmin), &fleet.LicenseInfo{Tier: fleet.TierPremium})
	openframe := fleet.NewOpenframeModeContext(ctx)

	_, err := svcImpl.enqueueMicrosoftMDMCommand(openframe, command("./Device/Vendor/MSFT/RemoteWipe/doWipe"), []string{"uuid"})
	var invalid *fleet.InvalidArgumentError
	require.ErrorAs(t, err, &invalid)
	require.ErrorContains(t, err, "wipe action")
	require.False(t, ds.MDMWindowsInsertCommandForHostsFuncInvoked)

	_, err = svcImpl.enqueueMicrosoftMDMCommand(openframe, command("./FooBar"), []string{"uuid"})
	require.NoError(t, err)
	_, err = svcImpl.enqueueMicrosoftMDMCommand(ctx, command("./Device/Vendor/MSFT/RemoteWipe/doWipe"), []string{"uuid"})
	require.NoError(t, err, "outside OpenFrame mode as upstream")
}
