// OPENFRAME(windows-disk-encryption)
package service

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fleetdm/fleet/v4/server/authz"
	"github.com/fleetdm/fleet/v4/server/config"
	hostctx "github.com/fleetdm/fleet/v4/server/contexts/host"
	"github.com/fleetdm/fleet/v4/server/contexts/license"
	"github.com/fleetdm/fleet/v4/server/contexts/viewer"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mock"
	"github.com/fleetdm/fleet/v4/server/test"
	"github.com/stretchr/testify/require"
)

func TestOpenframeSetHostsDiskEncryption(t *testing.T) {
	ds := new(mock.Store)
	svc, ctx := newTestService(t, ds, nil, nil)
	as := func(role string) context.Context {
		return viewer.NewContext(ctx, viewer.Viewer{User: &fleet.User{ID: 1, GlobalRole: &role}})
	}
	ds.OpenframeSetHostsDiskEncryptionFunc = func(_ context.Context, hostIDs []uint, required bool) (uint, error) {
		require.Equal(t, []uint{1, 2}, hostIDs)
		require.True(t, required)
		return 2, nil
	}

	_, err := svc.OpenframeSetHostsDiskEncryption(as(fleet.RoleAdmin), []uint{1, 2}, true)
	var badRequest *fleet.BadRequestError
	require.ErrorAs(t, err, &badRequest)
	_, err = svc.OpenframeSetHostsDiskEncryption(fleet.NewOpenframeModeContext(as(fleet.RoleObserver)), []uint{1, 2}, true)
	var forbidden *authz.Forbidden
	require.ErrorAs(t, err, &forbidden)
	require.False(t, ds.OpenframeSetHostsDiskEncryptionFuncInvoked)

	n, err := svc.OpenframeSetHostsDiskEncryption(fleet.NewOpenframeModeContext(as(fleet.RoleAdmin)), []uint{1, 2}, true)
	require.NoError(t, err)
	require.EqualValues(t, 2, n)

	teamAdmin := func(teamID uint) context.Context {
		user := &fleet.User{ID: 1, Teams: []fleet.UserTeam{{Team: fleet.Team{ID: 7}, Role: fleet.RoleAdmin}}}
		return fleet.NewOpenframeTeamContext(fleet.NewOpenframeModeContext(viewer.NewContext(ctx, viewer.Viewer{User: user})), teamID)
	}
	_, err = svc.OpenframeSetHostsDiskEncryption(teamAdmin(7), []uint{1, 2}, true)
	require.NoError(t, err)
	_, err = svc.OpenframeSetHostsDiskEncryption(teamAdmin(8), []uint{1, 2}, true)
	require.ErrorAs(t, err, &forbidden)
}

func TestOpenframeDiskEncryptionEndpoints(t *testing.T) {
	ds := new(mock.Store)
	svc, ctx := newTestService(t, ds, nil, nil)
	ctx = fleet.NewOpenframeModeContext(test.UserContext(ctx, test.UserAdmin))
	var calls []bool
	ds.OpenframeSetHostsDiskEncryptionFunc = func(_ context.Context, hostIDs []uint, required bool) (uint, error) {
		require.Equal(t, []uint{5}, hostIDs)
		calls = append(calls, required)
		return 1, nil
	}
	req := &openframeHostsDiskEncryptionRequest{HostIDs: []uint{5}}

	resp, err := openframeRequireHostsDiskEncryptionEndpoint(ctx, req, svc)
	require.NoError(t, err)
	require.Equal(t, openframeHostsDiskEncryptionResponse{Hosts: 1}, resp)
	resp, err = openframeLiftHostsDiskEncryptionEndpoint(ctx, req, svc)
	require.NoError(t, err)
	require.Equal(t, openframeHostsDiskEncryptionResponse{Hosts: 1}, resp)
	require.Equal(t, []bool{true, false}, calls)
}

func TestOpenframeReplaceHostsDiskEncryption(t *testing.T) {
	ds := new(mock.Store)
	svc, ctx := newTestService(t, ds, nil, nil)
	as := func(role string) context.Context {
		return viewer.NewContext(ctx, viewer.Viewer{User: &fleet.User{ID: 1, GlobalRole: &role}})
	}
	maxLift := new(uint(3))
	ds.OpenframeReplaceHostsDiskEncryptionFunc = func(_ context.Context, hostIDs []uint, generation int64, gotMaxLift *uint) (fleet.OpenframeDiskEncryptionReplaced, error) {
		require.Equal(t, maxLift, gotMaxLift)
		return fleet.OpenframeDiskEncryptionReplaced{Hosts: uint(len(hostIDs)), Lifted: 1}, nil
	}

	_, err := svc.OpenframeReplaceHostsDiskEncryption(as(fleet.RoleAdmin), []uint{1}, 1, maxLift)
	var badRequest *fleet.BadRequestError
	require.ErrorAs(t, err, &badRequest)
	_, err = svc.OpenframeReplaceHostsDiskEncryption(fleet.NewOpenframeModeContext(as(fleet.RoleObserver)), []uint{1}, 1, maxLift)
	var forbidden *authz.Forbidden
	require.ErrorAs(t, err, &forbidden)

	admin := fleet.NewOpenframeModeContext(as(fleet.RoleAdmin))
	_, err = svc.OpenframeReplaceHostsDiskEncryption(admin, nil, -1, maxLift)
	var invalid *fleet.InvalidArgumentError
	require.ErrorAs(t, err, &invalid)
	require.Len(t, invalid.Errors, 2, "a missing host_ids and a negative generation are both reported")
	require.False(t, ds.OpenframeReplaceHostsDiskEncryptionFuncInvoked)

	replaced, err := svc.OpenframeReplaceHostsDiskEncryption(admin, []uint{}, 0, maxLift)
	require.NoError(t, err, "an empty list lifts every host")
	require.Equal(t, fleet.OpenframeDiskEncryptionReplaced{Lifted: 1}, replaced)

	teamAdmin := func(teamID uint) context.Context {
		user := &fleet.User{ID: 1, Teams: []fleet.UserTeam{{Team: fleet.Team{ID: 7}, Role: fleet.RoleAdmin}}}
		return fleet.NewOpenframeTeamContext(fleet.NewOpenframeModeContext(viewer.NewContext(ctx, viewer.Viewer{User: user})), teamID)
	}
	replaced, err = svc.OpenframeReplaceHostsDiskEncryption(teamAdmin(7), []uint{1, 2}, 4, maxLift)
	require.NoError(t, err)
	require.Equal(t, fleet.OpenframeDiskEncryptionReplaced{Hosts: 2, Lifted: 1}, replaced)
	_, err = svc.OpenframeReplaceHostsDiskEncryption(teamAdmin(8), []uint{1, 2}, 4, maxLift)
	require.ErrorAs(t, err, &forbidden)
}

func TestOpenframeReplaceHostsDiskEncryptionEndpoint(t *testing.T) {
	ds := new(mock.Store)
	svc, ctx := newTestService(t, ds, nil, nil)
	ctx = fleet.NewOpenframeModeContext(test.UserContext(ctx, test.UserAdmin))
	ds.OpenframeReplaceHostsDiskEncryptionFunc = func(_ context.Context, hostIDs []uint, generation int64, maxLift *uint) (fleet.OpenframeDiskEncryptionReplaced, error) {
		require.Equal(t, []uint{5, 6}, hostIDs)
		require.EqualValues(t, 9, generation)
		require.Nil(t, maxLift)
		return fleet.OpenframeDiskEncryptionReplaced{Hosts: 2, Added: 1, Lifted: 3}, nil
	}

	resp, err := openframeReplaceHostsDiskEncryptionEndpoint(ctx, &openframeReplaceHostsDiskEncryptionRequest{HostIDs: []uint{5, 6}, Generation: 9}, svc)
	require.NoError(t, err)
	require.Equal(t, openframeReplaceHostsDiskEncryptionResponse{
		OpenframeDiskEncryptionReplaced: fleet.OpenframeDiskEncryptionReplaced{Hosts: 2, Added: 1, Lifted: 3},
	}, resp)

	ds.OpenframeReplaceHostsDiskEncryptionFunc = func(context.Context, []uint, int64, *uint) (fleet.OpenframeDiskEncryptionReplaced, error) {
		return fleet.OpenframeDiskEncryptionReplaced{}, &fleet.ConflictError{Message: "stale"}
	}
	resp, err = openframeReplaceHostsDiskEncryptionEndpoint(ctx, &openframeReplaceHostsDiskEncryptionRequest{HostIDs: []uint{5, 6}, Generation: 9}, svc)
	require.NoError(t, err)
	var conflict *fleet.ConflictError
	require.ErrorAs(t, resp.Error(), &conflict)
}

func TestOpenframeReplaceHostsDiskEncryptionDecode(t *testing.T) {
	decoder := makeDecoder(openframeReplaceHostsDiskEncryptionRequest{}, fleet.MaxMDMCommandSize)
	decode := func(body string) *openframeReplaceHostsDiskEncryptionRequest {
		decoded, err := decoder(t.Context(), httptest.NewRequest(http.MethodPut, "/target", strings.NewReader(body)))
		require.NoError(t, err)
		return decoded.(*openframeReplaceHostsDiskEncryptionRequest)
	}

	req := decode(`{"generation": 2}`)
	require.Nil(t, req.HostIDs, "missing host_ids stays nil, so that the service refuses it")
	require.Nil(t, req.MaxLift)

	req = decode(`{"host_ids": [], "generation": 2, "max_lift": 0}`)
	require.NotNil(t, req.HostIDs)
	require.Empty(t, req.HostIDs)
	require.EqualValues(t, 2, req.Generation)
	require.Equal(t, new(uint(0)), req.MaxLift)
}

func TestOpenframeDiskEncryptionNotification(t *testing.T) {
	ds := new(mock.Store)
	svc := &Service{ds: ds, logger: slog.New(slog.DiscardHandler)}
	var asked fleet.OpenframeDiskEncryption
	var askedErr error
	ds.OpenframeHostDiskEncryptionFunc = func(context.Context, *fleet.Host) (fleet.OpenframeDiskEncryption, error) {
		return asked, askedErr
	}
	ds.GetHostDiskEncryptionKeyFunc = func(context.Context, uint) (*fleet.HostDiskEncryptionKey, error) {
		return nil, newNotFoundError()
	}
	appConfig := &fleet.AppConfig{MDM: fleet.MDM{WindowsEnabledAndConfigured: true}}
	notify := func(ctx context.Context, teamConfigured, connected bool) (bool, error) {
		host := &fleet.Host{ID: 1, Platform: "windows", OsqueryHostID: new("osq"), DiskEncryptionEnabled: new(false)}
		notifs := &fleet.OrbitConfigNotifications{}
		err := svc.setDiskEncryptionNotifications(ctx, notifs, host, appConfig, teamConfigured, connected, &fleet.HostMDM{Enrolled: true})
		return notifs.EnforceBitLockerEncryption, err
	}
	openframe := fleet.NewOpenframeModeContext(t.Context())

	for _, c := range []struct {
		name            string
		ctx             context.Context
		asked           fleet.OpenframeDiskEncryption
		team, connected bool
		want            bool
	}{
		{"required", openframe, fleet.OpenframeDiskEncryption{Required: true, EverRequired: true}, false, true, true},
		{"not required", openframe, fleet.OpenframeDiskEncryption{}, false, true, false},
		{"lifted", openframe, fleet.OpenframeDiskEncryption{EverRequired: true}, false, true, false},
		{"lifted, key read out to unlock", openframe, fleet.OpenframeDiskEncryption{EverRequired: true, KeyReplaced: true}, false, true, true},
		{"the team's setting does not count", openframe, fleet.OpenframeDiskEncryption{}, true, true, false},
		{"required but not in MDM", openframe, fleet.OpenframeDiskEncryption{Required: true, EverRequired: true}, false, false, false},
		{"upstream", t.Context(), fleet.OpenframeDiskEncryption{}, true, true, true},
		{"upstream off", t.Context(), fleet.OpenframeDiskEncryption{Required: true, EverRequired: true}, false, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			asked = c.asked
			got, err := notify(c.ctx, c.team, c.connected)
			require.NoError(t, err)
			require.Equal(t, c.want, got)
		})
	}

	ds.OpenframeHostDiskEncryptionFuncInvoked = false
	_, err := notify(openframe, true, false)
	require.NoError(t, err)
	require.False(t, ds.OpenframeHostDiskEncryptionFuncInvoked, "not read for a host outside MDM")

	askedErr = errors.New("database is down")
	_, err = notify(openframe, true, true)
	require.ErrorIs(t, err, askedErr)
}

func TestOpenframeDiskEncryptionNotificationReplacesUnlockKey(t *testing.T) {
	ds := new(mock.Store)
	svc := &Service{ds: ds, logger: slog.New(slog.DiscardHandler)}
	ds.OpenframeHostDiskEncryptionFunc = func(context.Context, *fleet.Host) (fleet.OpenframeDiskEncryption, error) {
		return fleet.OpenframeDiskEncryption{Required: true, EverRequired: true, KeyReplaced: true}, nil
	}
	var key *fleet.HostDiskEncryptionKey
	ds.GetHostDiskEncryptionKeyFunc = func(context.Context, uint) (*fleet.HostDiskEncryptionKey, error) {
		return key, nil
	}
	appConfig := &fleet.AppConfig{MDM: fleet.MDM{WindowsEnabledAndConfigured: true}}
	notify := func() bool {
		host := &fleet.Host{ID: 1, Platform: "windows", OsqueryHostID: new("osq"), DiskEncryptionEnabled: new(true)}
		notifs := &fleet.OrbitConfigNotifications{}
		err := svc.setDiskEncryptionNotifications(fleet.NewOpenframeModeContext(t.Context()), notifs, host, appConfig, false, true,
			&fleet.HostMDM{Enrolled: true})
		require.NoError(t, err)
		return notifs.EnforceBitLockerEncryption
	}

	key = &fleet.HostDiskEncryptionKey{HostID: 1, Base64Encrypted: "old", Decryptable: new(false)}
	require.True(t, notify(), "fleetd of an encrypted PC is told to rotate the key that was read out")

	key = &fleet.HostDiskEncryptionKey{HostID: 1, Base64Encrypted: "new", Decryptable: new(true)}
	require.False(t, notify(), "the new key ends it")
}

func TestOpenframeDiskEncryptionKeyAccepted(t *testing.T) {
	ds := new(mock.Store)
	svc, ctx := newTestService(t, ds, nil, nil)
	host := &fleet.Host{ID: 1, Platform: "windows", TeamID: new(uint(7))}
	var asked fleet.OpenframeDiskEncryption
	var askedErr error
	ds.IsHostConnectedToFleetMDMFunc = func(context.Context, *fleet.Host) (bool, error) { return true, nil }
	ds.OpenframeHostDiskEncryptionFunc = func(context.Context, *fleet.Host) (fleet.OpenframeDiskEncryption, error) {
		return asked, askedErr
	}
	ds.TeamMDMConfigFunc = func(context.Context, uint) (*fleet.TeamMDM, error) {
		return &fleet.TeamMDM{}, nil
	}
	ds.SetOrUpdateHostDiskEncryptionKeyFunc = func(_ context.Context, h *fleet.Host, _, clientError string, _ *bool) (bool, error) {
		require.Equal(t, host.ID, h.ID)
		require.Equal(t, "no TPM found", clientError)
		return false, nil
	}
	ds.OpenframeRecordDiskEncryptionResultFunc = func(_ context.Context, h *fleet.Host, clientError string, keyStored bool, _ fleet.OpenframeDiskEncryptionKeyID) error {
		require.Equal(t, host.ID, h.ID)
		require.Equal(t, "no TPM found", clientError)
		require.False(t, keyStored)
		return nil
	}
	stored := func(ctx context.Context, h *fleet.Host) bool {
		t.Helper()
		ds.SetOrUpdateHostDiskEncryptionKeyFuncInvoked = false
		ds.OpenframeRecordDiskEncryptionResultFuncInvoked = false
		require.NoError(t, svc.SetOrUpdateDiskEncryptionKey(hostctx.NewContext(ctx, h), "", "no TPM found"))
		require.Equal(t, ds.SetOrUpdateHostDiskEncryptionKeyFuncInvoked, ds.OpenframeRecordDiskEncryptionResultFuncInvoked)
		return ds.SetOrUpdateHostDiskEncryptionKeyFuncInvoked
	}
	openframe := fleet.NewOpenframeModeContext(ctx)

	require.False(t, stored(openframe, host), "never required")
	asked = fleet.OpenframeDiskEncryption{Required: true, EverRequired: true}
	require.True(t, stored(openframe, host))
	require.False(t, stored(ctx, host), "outside OpenFrame mode the team's setting counts")
	asked = fleet.OpenframeDiskEncryption{EverRequired: true}
	require.True(t, stored(openframe, host), "lifted while the key was on its way")

	askedErr = errors.New("database is down")
	err := svc.SetOrUpdateDiskEncryptionKey(hostctx.NewContext(openframe, host), "", "no TPM found")
	require.ErrorIs(t, err, askedErr)
}

func TestOpenframeDiskEncryptionKeyResult(t *testing.T) {
	ds := new(mock.Store)
	cfg := config.TestConfig()
	cfg.MDM.WindowsWSTEPIdentityCert = "testdata/server.pem"
	cfg.MDM.WindowsWSTEPIdentityKey = "testdata/server.key"
	svc, ctx := newTestServiceWithConfig(t, ds, cfg, nil, nil)
	host := &fleet.Host{ID: 1, Platform: "windows", TeamID: new(uint(7))}
	ds.IsHostConnectedToFleetMDMFunc = func(context.Context, *fleet.Host) (bool, error) { return true, nil }
	ds.OpenframeHostDiskEncryptionFunc = func(context.Context, *fleet.Host) (fleet.OpenframeDiskEncryption, error) {
		return fleet.OpenframeDiskEncryption{Required: true, EverRequired: true}, nil
	}
	ds.TeamMDMConfigFunc = func(context.Context, uint) (*fleet.TeamMDM, error) {
		return &fleet.TeamMDM{EnableDiskEncryption: true}, nil
	}
	var keyErr, recordErr error
	ds.SetOrUpdateHostDiskEncryptionKeyFunc = func(_ context.Context, _ *fleet.Host, key, clientError string, _ *bool) (bool, error) {
		require.NotEmpty(t, key)
		require.Empty(t, clientError)
		return false, keyErr
	}
	ds.OpenframeRecordDiskEncryptionResultFunc = func(_ context.Context, _ *fleet.Host, clientError string, keyStored bool, _ fleet.OpenframeDiskEncryptionKeyID) error {
		require.Empty(t, clientError)
		require.True(t, keyStored)
		return recordErr
	}
	send := func(ctx context.Context) error {
		ds.OpenframeRecordDiskEncryptionResultFuncInvoked = false
		return svc.SetOrUpdateDiskEncryptionKey(hostctx.NewContext(ctx, host), "123456-123456", "")
	}
	openframe := fleet.NewOpenframeModeContext(ctx)

	require.NoError(t, send(openframe))
	require.True(t, ds.OpenframeRecordDiskEncryptionResultFuncInvoked)
	require.NoError(t, send(ctx))
	require.False(t, ds.OpenframeRecordDiskEncryptionResultFuncInvoked, "upstream outside OpenFrame mode")

	recordErr = errors.New("record failed")
	require.ErrorIs(t, send(openframe), recordErr)
	keyErr = errors.New("key not stored")
	require.ErrorIs(t, send(openframe), keyErr)
	require.False(t, ds.OpenframeRecordDiskEncryptionResultFuncInvoked)
}

func TestOpenframeDiskEncryptionKeyOutsideMDM(t *testing.T) {
	ds := new(mock.Store)
	cfg := config.TestConfig()
	cfg.MDM.WindowsWSTEPIdentityCert = "testdata/server.pem"
	cfg.MDM.WindowsWSTEPIdentityKey = "testdata/server.key"
	svc, ctx := newTestServiceWithConfig(t, ds, cfg, nil, nil)
	openframe := fleet.NewOpenframeModeContext(ctx)
	var asked fleet.OpenframeDiskEncryption
	var askedErr error
	ds.IsHostConnectedToFleetMDMFunc = func(context.Context, *fleet.Host) (bool, error) { return false, nil }
	ds.OpenframeHostDiskEncryptionFunc = func(context.Context, *fleet.Host) (fleet.OpenframeDiskEncryption, error) {
		return asked, askedErr
	}
	ds.TeamMDMConfigFunc = func(context.Context, uint) (*fleet.TeamMDM, error) {
		return &fleet.TeamMDM{EnableDiskEncryption: true}, nil
	}
	ds.SetOrUpdateHostDiskEncryptionKeyFunc = func(_ context.Context, _ *fleet.Host, key, clientError string, decryptable *bool) (bool, error) {
		require.NotEmpty(t, key)
		require.Empty(t, clientError)
		require.Equal(t, new(true), decryptable)
		return false, nil
	}
	ds.OpenframeRecordDiskEncryptionResultFunc = func(_ context.Context, _ *fleet.Host, clientError string, keyStored bool, _ fleet.OpenframeDiskEncryptionKeyID) error {
		require.Empty(t, clientError)
		require.True(t, keyStored)
		return nil
	}
	required := fleet.OpenframeDiskEncryption{Required: true, EverRequired: true}

	for _, c := range []struct {
		name             string
		ctx              context.Context
		platform         string
		asked            fleet.OpenframeDiskEncryption
		key, clientError string
		stored           bool
	}{
		{"required", openframe, "windows", required, "123456", "", true},
		{"lifted", openframe, "windows", fleet.OpenframeDiskEncryption{EverRequired: true}, "123456", "", true},
		{"never required", openframe, "windows", fleet.OpenframeDiskEncryption{}, "123456", "", false},
		{"error", openframe, "windows", required, "", "no TPM found", false},
		{"key with an error", openframe, "windows", required, "123456", "no TPM found", false},
		{"neither", openframe, "windows", required, "", "", false},
		{"another platform", openframe, "darwin", required, "123456", "", false},
		{"upstream", ctx, "windows", required, "123456", "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			asked = c.asked
			ds.SetOrUpdateHostDiskEncryptionKeyFuncInvoked = false
			ds.OpenframeRecordDiskEncryptionResultFuncInvoked = false
			host := &fleet.Host{ID: 1, Platform: c.platform, TeamID: new(uint(7))}

			err := svc.SetOrUpdateDiskEncryptionKey(hostctx.NewContext(c.ctx, host), c.key, c.clientError)

			if c.stored {
				require.NoError(t, err)
			} else {
				var badRequest *fleet.BadRequestError
				require.ErrorAs(t, err, &badRequest)
			}
			require.Equal(t, c.stored, ds.SetOrUpdateHostDiskEncryptionKeyFuncInvoked)
			require.Equal(t, c.stored, ds.OpenframeRecordDiskEncryptionResultFuncInvoked)
		})
	}

	askedErr = errors.New("database is down")
	host := &fleet.Host{ID: 1, Platform: "windows", TeamID: new(uint(7))}
	require.ErrorIs(t, svc.SetOrUpdateDiskEncryptionKey(hostctx.NewContext(openframe, host), "123456", ""), askedErr)
}

func TestOpenframeDiskEncryptionStatusOnFree(t *testing.T) {
	ds := new(mock.Store)
	svc := &Service{ds: ds, logger: slog.New(slog.DiscardHandler)}
	ds.AppConfigFunc = func(context.Context) (*fleet.AppConfig, error) {
		return &fleet.AppConfig{MDM: fleet.MDM{WindowsEnabledAndConfigured: true}}, nil
	}
	ds.ListLabelsForHostFunc = func(context.Context, uint) ([]*fleet.Label, error) { return nil, nil }
	ds.ListPacksForHostFunc = func(context.Context, uint) ([]*fleet.Pack, error) { return nil, nil }
	ds.ListPoliciesForHostFunc = func(context.Context, *fleet.Host) ([]*fleet.HostPolicy, error) { return nil, nil }
	ds.ListHostBatteriesFunc = func(context.Context, uint) ([]*fleet.HostBattery, error) { return nil, nil }
	ds.ListUpcomingHostMaintenanceWindowsFunc = func(context.Context, uint) ([]*fleet.HostMaintenanceWindow, error) { return nil, nil }
	ds.GetHostLockWipeStatusFunc = func(context.Context, *fleet.Host) (*fleet.HostLockWipeStatus, error) {
		return &fleet.HostLockWipeStatus{}, nil
	}
	ds.ScimUserByHostIDFunc = func(context.Context, uint) (*fleet.ScimUser, error) { return nil, nil }
	ds.ListHostDeviceMappingFunc = func(context.Context, uint) ([]*fleet.HostDeviceMapping, error) { return nil, nil }
	ds.ConditionalAccessBypassedAtFunc = func(context.Context, uint) (*time.Time, error) { return nil, nil }
	ds.IsHostDiskEncryptionKeyArchivedFunc = func(context.Context, uint) (bool, error) { return false, nil }
	ds.LoadHostSoftwareFunc = func(context.Context, *fleet.Host, bool) error { return nil }
	ds.GetHostMDMFunc = func(context.Context, uint) (*fleet.HostMDM, error) { return &fleet.HostMDM{Enrolled: true}, nil }
	ds.GetHostMDMWindowsProfilesFunc = func(context.Context, string) ([]fleet.HostMDMWindowsProfile, error) { return nil, nil }
	failed := fleet.DiskEncryptionFailed
	ds.GetMDMWindowsBitLockerStatusFunc = func(context.Context, *fleet.Host) (*fleet.HostMDMDiskEncryption, error) {
		return &fleet.HostMDMDiskEncryption{Status: &failed, Detail: "no TPM found"}, nil
	}
	details := func(ctx context.Context) fleet.HostMDMDiskEncryption {
		ctx = license.NewContext(test.UserContext(ctx, test.UserAdmin), &fleet.LicenseInfo{Tier: fleet.TierFree})
		host, err := svc.getHostDetails(ctx, &fleet.Host{ID: 42, Platform: "windows"}, fleet.HostDetailOptions{})
		require.NoError(t, err)
		return host.MDM.OSSettings.DiskEncryption
	}

	require.Nil(t, details(t.Context()).Status)
	got := details(fleet.NewOpenframeModeContext(t.Context()))
	require.NotNil(t, got.Status)
	require.Equal(t, fleet.DiskEncryptionFailed, *got.Status)
	require.Equal(t, "no TPM found", got.Detail)
}

func TestOpenframeEncryptionKeyOfAnotherTenant(t *testing.T) {
	ds := new(mock.Store)
	svc, ctx := newTestService(t, ds, nil, nil)
	ds.HostLiteFunc = func(context.Context, uint) (*fleet.Host, error) { return nil, newNotFoundError() }

	_, err := svc.HostEncryptionKey(fleet.NewOpenframeModeContext(test.UserContext(ctx, test.UserAdmin)), 1)
	var status interface{ StatusCode() int }
	require.True(t, fleet.IsNotFound(err) || (errors.As(err, &status) && status.StatusCode() == http.StatusNotFound))
	require.False(t, ds.GetHostDiskEncryptionKeyFuncInvoked)
	require.False(t, ds.GetHostArchivedDiskEncryptionKeyFuncInvoked)
}
