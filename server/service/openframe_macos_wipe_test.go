// OPENFRAME(macos-wipe)
package service

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"testing"

	activity_api "github.com/fleetdm/fleet/v4/server/activity/api"
	"github.com/fleetdm/fleet/v4/server/contexts/viewer"
	"github.com/fleetdm/fleet/v4/server/fleet"
	apple_mdm "github.com/fleetdm/fleet/v4/server/mdm/apple"
	"github.com/fleetdm/fleet/v4/server/mdm/nanomdm/mdm"
	"github.com/fleetdm/fleet/v4/server/mock"
	mdmmock "github.com/fleetdm/fleet/v4/server/mock/mdm"
	"github.com/micromdm/plist"
	"github.com/stretchr/testify/require"
)

func newOpenframeMacOSWipeFixture(t *testing.T) *openframeMacOSLockFixture {
	f := newOpenframeMacOSLockFixture(t)
	f.storage.EnqueueDeviceWipeCommandFunc = func(_ context.Context, host *fleet.Host, cmd *mdm.Command) error {
		require.Equal(t, f.host.ID, host.ID)
		if f.enqueueErr != nil {
			return f.enqueueErr
		}
		f.command = cmd.Raw
		return nil
	}
	f.ds.GetHostLockWipeStatusFunc = func(context.Context, *fleet.Host) (*fleet.HostLockWipeStatus, error) { return f.status, nil }
	return f
}

func TestOpenframeWipeMacOSHostQueuesCommand(t *testing.T) {
	for name, pushErr := range map[string]error{"pushed": nil, "push fails": errors.New("no push")} {
		t.Run(name, func(t *testing.T) {
			f := newOpenframeMacOSWipeFixture(t)
			f.host.OSVersion = "macOS 10.15"
			if pushErr != nil {
				f.storage.RetrievePushInfoFunc = func(context.Context, []string) (map[string]*mdm.Push, error) { return nil, pushErr }
			}
			resp, err := wipeHostEndpoint(f.ctx, &fleet.WipeHostRequest{HostID: f.host.ID}, f.svc)
			require.NoError(t, err)
			require.Equal(t, fleet.WipeHostResponse{DeviceStatus: fleet.DeviceStatusUnlocked, PendingAction: fleet.PendingActionWipe}, resp)

			var sent struct {
				Command struct{ RequestType string }
			}
			require.NoError(t, plist.Unmarshal(f.command, &sent))
			require.Equal(t, "EraseDevice", sent.Command.RequestType)
			require.True(t, f.storage.RetrievePushInfoFuncInvoked)
			require.Equal(t, []activity_api.ActivityDetails{
				fleet.ActivityTypeWipedHost{HostID: 1, HostDisplayName: "mac-1", HostPlatform: "darwin"},
			}, f.activities)
		})
	}
}

func TestOpenframeWipeMacOSHostRefused(t *testing.T) {
	for name, c := range map[string]struct {
		set    func(f *openframeMacOSLockFixture)
		want   string
		status int
	}{
		"Apple MDM off": {set: func(f *openframeMacOSLockFixture) { f.appleMDM = false }, want: "macOS MDM isn't turned on", status: http.StatusBadRequest},
		"not enrolled":  {set: func(f *openframeMacOSLockFixture) { f.connected = false }, want: "doesn't have MDM turned on"},
		"personal": {set: func(f *openframeMacOSLockFixture) {
			f.host.MDM.EnrollmentStatus = new(fleet.MDMEnrollmentStatusPersonal)
		}, want: "personal Mac"},
		"shared UUID":     {set: func(f *openframeMacOSLockFixture) { f.reaches = false }, want: "doesn't identify one Mac"},
		"pending lock":    {set: func(f *openframeMacOSLockFixture) { f.locked("") }, want: "pending lock request"},
		"locked":          {set: func(f *openframeMacOSLockFixture) { f.locked(fleet.MDMAppleStatusAcknowledged) }, want: "Host is locked"},
		"pending wipe":    {set: func(f *openframeMacOSLockFixture) { f.status.WipeMDMCommand = &fleet.MDMCommand{} }, want: "pending wipe request"},
		"concurrent wipe": {set: func(f *openframeMacOSLockFixture) { f.enqueueErr = openframeTestConflict{errors.New("raced")} }, want: "pending lock or wipe request"},
		"wiped": {set: func(f *openframeMacOSLockFixture) {
			f.status.WipeMDMCommand = &fleet.MDMCommand{}
			f.status.WipeMDMCommandResult = &fleet.MDMCommandResult{Status: fleet.MDMAppleStatusAcknowledged}
		}, want: "already wiped", status: http.StatusConflict},
		"observer": {set: func(f *openframeMacOSLockFixture) {
			f.ctx = viewer.NewContext(f.ctx, viewer.Viewer{User: &fleet.User{ID: 4, GlobalRole: new(fleet.RoleObserver)}})
		}, want: "forbidden"},
		"outside OpenFrame mode": {set: func(f *openframeMacOSLockFixture) {
			f.ctx = viewer.NewContext(f.baseCtx, viewer.Viewer{User: &fleet.User{ID: 3, GlobalRole: new(fleet.RoleAdmin)}})
		}, want: "Requires Fleet Premium license"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newOpenframeMacOSWipeFixture(t)
			c.set(f)
			err := f.svc.WipeHost(f.ctx, f.host.ID, nil)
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

func newOpenframeMacOSWipeCheckin(t *testing.T) (*MDMAppleCheckinAndCommandService, *mock.Store, *[]fleet.ActivityDetails) {
	ds, activities := new(mock.Store), new([]fleet.ActivityDetails)
	svc := &MDMAppleCheckinAndCommandService{ds: ds, logger: slog.New(slog.DiscardHandler),
		newActivityFn: func(_ context.Context, user *fleet.User, activity fleet.ActivityDetails) error {
			require.Nil(t, user)
			*activities = append(*activities, activity)
			return nil
		}}
	return svc, ds, activities
}

func TestOpenframeMacOSWipeResults(t *testing.T) {
	host := &fleet.Host{ID: 1, UUID: "uuid-1", Hostname: "mac-1", Platform: "darwin", TeamID: new(uint(7))}
	chain := []mdm.ErrorChain{{ErrorCode: 12002, ErrorDomain: "MCMDMErrorDomain", USEnglishDescription: "Can't erase"}}
	failed := []fleet.ActivityDetails{fleet.ActivityTypeOpenframeMacOSWipeFailedHost{
		HostID: 1, HostDisplayName: "mac-1", HostPlatform: "darwin", Detail: apple_mdm.FmtErrorChain(chain),
	}}
	for name, c := range map[string]struct {
		status   string
		hosts    []*fleet.Host
		want     []fleet.ActivityDetails
		updated  bool
		canceled bool
	}{
		"wiped": {status: "Acknowledged", hosts: []*fleet.Host{host}, updated: true, canceled: true, want: []fleet.ActivityDetails{
			fleet.ActivityTypeOpenframeWipeCompletedHost{HostID: 1, HostDisplayName: "mac-1", HostPlatform: "darwin"},
		}},
		"failed":                    {status: "Error", hosts: []*fleet.Host{host}, updated: true, want: failed},
		"malformed":                 {status: "CommandFormatError", hosts: []*fleet.Host{host}, updated: true, want: failed},
		"not now":                   {status: "NotNow", hosts: []*fleet.Host{host}},
		"a wipe no host has queued": {status: "Acknowledged", updated: true},
	} {
		t.Run(name, func(t *testing.T) {
			svc, ds, activities := newOpenframeMacOSWipeCheckin(t)
			ds.GetMDMAppleCommandRequestTypeFunc = func(context.Context, string) (string, error) { return "EraseDevice", nil }
			ds.OpenframeMacOSHostsPendingWipeFunc = func(_ context.Context, hostUUID, commandUUID string) ([]*fleet.Host, error) {
				require.Equal(t, "uuid-1", hostUUID)
				require.Equal(t, "wipe-1", commandUUID)
				require.False(t, ds.UpdateHostLockWipeStatusFromAppleMDMResultFuncInvoked, "read before a failure clears the wipe")
				return c.hosts, nil
			}
			ds.UpdateHostLockWipeStatusFromAppleMDMResultFunc = func(_ context.Context, _, _, requestType string, succeeded bool) error {
				require.Equal(t, "EraseDevice", requestType)
				require.Equal(t, c.status == "Acknowledged", succeeded)
				return nil
			}
			ds.BatchCancelAllHostUpcomingActivitiesFunc = func(_ context.Context, hostID uint) ([]fleet.ActivityDetails, error) {
				require.Equal(t, host.ID, hostID)
				return nil, nil
			}
			_, err := svc.CommandAndReportResults(
				&mdm.Request{Context: fleet.NewOpenframeModeContext(t.Context()), EnrollID: &mdm.EnrollID{Type: mdm.Device, ID: "uuid-1"}},
				&mdm.CommandResults{Enrollment: mdm.Enrollment{UDID: "uuid-1"}, CommandUUID: "wipe-1", Status: c.status, ErrorChain: chain})
			require.NoError(t, err)
			require.Equal(t, c.want, *activities)
			require.Equal(t, c.updated, ds.UpdateHostLockWipeStatusFromAppleMDMResultFuncInvoked)
			require.Equal(t, c.canceled, ds.BatchCancelAllHostUpcomingActivitiesFuncInvoked)
			require.False(t, ds.HostByIdentifierFuncInvoked, "the uuid can be another tenant's host, too")
		})
	}
}

func TestOpenframeMacOSWipeDelivery(t *testing.T) {
	host := &fleet.Host{ID: 1, UUID: "uuid-1", Hostname: "mac-1", Platform: "darwin"}
	for name, c := range map[string]struct {
		requestType string
		upstream    bool
		send        bool
		canceled    []*fleet.Host
		checkErr    error
		sent        bool
		want        []fleet.ActivityDetails
	}{
		"sendable": {requestType: "EraseDevice", send: true, sent: true},
		"cancelled": {requestType: "EraseDevice", canceled: []*fleet.Host{host}, want: []fleet.ActivityDetails{
			fleet.ActivityTypeOpenframeMacOSWipeFailedHost{HostID: 1, HostDisplayName: "mac-1", HostPlatform: "darwin", Detail: openframeMacOSWipeNotOneDevice},
		}},
		"host deleted":           {requestType: "EraseDevice"},
		"check fails":            {requestType: "EraseDevice", send: true, checkErr: errors.New("no database")},
		"another command":        {requestType: "InstallProfile", sent: true},
		"outside OpenFrame mode": {requestType: "EraseDevice", upstream: true, sent: true},
	} {
		t.Run(name, func(t *testing.T) {
			svc, ds, activities := newOpenframeMacOSWipeCheckin(t)
			ds.OpenframeCheckMacOSWipeDeliveryFunc = func(_ context.Context, hostUUID, commandUUID string) (bool, []*fleet.Host, error) {
				require.Equal(t, "uuid-1", hostUUID)
				require.Equal(t, "command-1", commandUUID)
				return c.send, c.canceled, c.checkErr
			}
			next := &mdm.CommandWithSubtype{Command: mdm.Command{CommandUUID: "command-1"}}
			next.Command.Command.RequestType = c.requestType
			store := &mdmmock.MDMAppleStore{}
			store.RetrieveNextCommandFunc = func(*mdm.Request, bool) (*mdm.CommandWithSubtype, error) { return next, nil }
			ctx := t.Context()
			if !c.upstream {
				ctx = fleet.NewOpenframeModeContext(ctx)
			}
			got, err := openframeCheckMacOSWipes(store, svc).RetrieveNextCommand(&mdm.Request{Context: ctx, EnrollID: &mdm.EnrollID{ID: "uuid-1"}}, false)
			require.ErrorIs(t, err, c.checkErr)
			if c.sent {
				require.Equal(t, next, got)
			} else {
				require.Nil(t, got)
			}
			require.Equal(t, c.want, *activities)
		})
	}
}

func TestOpenframeMacOSWipeCanceledSendsNextCommand(t *testing.T) {
	command := func(uuid, requestType string) *mdm.CommandWithSubtype {
		cmd := &mdm.CommandWithSubtype{Command: mdm.Command{CommandUUID: uuid}}
		cmd.Command.Command.RequestType = requestType
		return cmd
	}
	profile := command("command-2", "InstallProfile")
	for name, c := range map[string]struct {
		queue []*mdm.CommandWithSubtype
		want  *mdm.CommandWithSubtype
	}{
		"next command is sent":        {queue: []*mdm.CommandWithSubtype{command("command-1", "EraseDevice"), profile}, want: profile},
		"queue is empty":              {queue: []*mdm.CommandWithSubtype{command("command-1", "EraseDevice"), nil}},
		"canceled wipe is read again": {queue: []*mdm.CommandWithSubtype{command("command-1", "EraseDevice"), command("command-1", "EraseDevice")}},
	} {
		t.Run(name, func(t *testing.T) {
			svc, ds, _ := newOpenframeMacOSWipeCheckin(t)
			checks := 0
			ds.OpenframeCheckMacOSWipeDeliveryFunc = func(context.Context, string, string) (bool, []*fleet.Host, error) {
				checks++
				return false, nil, nil
			}
			reads := 0
			store := &mdmmock.MDMAppleStore{}
			store.RetrieveNextCommandFunc = func(*mdm.Request, bool) (*mdm.CommandWithSubtype, error) {
				reads++
				return c.queue[reads-1], nil
			}
			ctx := fleet.NewOpenframeModeContext(t.Context())
			got, err := openframeCheckMacOSWipes(store, svc).RetrieveNextCommand(&mdm.Request{Context: ctx, EnrollID: &mdm.EnrollID{ID: "uuid-1"}}, false)
			require.NoError(t, err)
			require.Equal(t, c.want, got)
			require.Equal(t, 1, checks)
			require.Equal(t, 2, reads)
		})
	}
}

func TestOpenframeMacOSCommandsLostWithEnrollment(t *testing.T) {
	stop := errors.New("nothing else runs in this test")
	host := &fleet.Host{ID: 1, UUID: "uuid-1", Hostname: "mac-1", Platform: "darwin"}
	request := func(ctx context.Context) *mdm.Request {
		return &mdm.Request{Context: ctx, EnrollID: &mdm.EnrollID{Type: mdm.Device, ID: "uuid-1"}}
	}
	for name, c := range map[string]struct {
		call   func(svc *MDMAppleCheckinAndCommandService, r *mdm.Request) error
		detail string
	}{
		"enrolled again": {func(svc *MDMAppleCheckinAndCommandService, r *mdm.Request) error {
			return svc.Authenticate(r, &mdm.Authenticate{})
		}, openframeMacOSLostByEnrollment},
		"unenrolled": {func(svc *MDMAppleCheckinAndCommandService, r *mdm.Request) error {
			return svc.CheckOut(r, &mdm.CheckOut{})
		}, openframeMacOSLostByUnenrollment},
	} {
		t.Run(name, func(t *testing.T) {
			svc, ds, activities := newOpenframeMacOSWipeCheckin(t)
			ds.GetHostMDMCheckinInfoFunc = func(context.Context, string) (*fleet.HostMDMCheckinInfo, error) { return nil, stop }
			lost := []fleet.OpenframeMacOSLostCommands{{Host: host, Lock: true}, {Host: host, Wipe: true}}
			ds.OpenframeCancelLostMacOSCommandsFunc = func(_ context.Context, hostUUID string) ([]fleet.OpenframeMacOSLostCommands, error) {
				require.Equal(t, "uuid-1", hostUUID)
				return lost, nil
			}

			require.ErrorIs(t, c.call(svc, request(t.Context())), stop)
			require.False(t, ds.OpenframeCancelLostMacOSCommandsFuncInvoked, "outside OpenFrame mode")

			require.ErrorIs(t, c.call(svc, request(fleet.NewOpenframeModeContext(t.Context()))), stop)
			require.Equal(t, []fleet.ActivityDetails{
				fleet.ActivityTypeOpenframeMacOSLockFailedHost{HostID: 1, HostDisplayName: "mac-1", HostPlatform: "darwin", Detail: c.detail},
				fleet.ActivityTypeOpenframeMacOSWipeFailedHost{HostID: 1, HostDisplayName: "mac-1", HostPlatform: "darwin", Detail: c.detail},
			}, *activities)
		})
	}
}
