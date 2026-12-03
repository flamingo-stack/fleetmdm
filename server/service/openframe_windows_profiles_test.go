// OPENFRAME(windows-profile-hosts)
package service

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fleetdm/fleet/v4/server/config"
	"github.com/fleetdm/fleet/v4/server/contexts/viewer"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mock"
	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
	"github.com/throttled/throttled/v2/store/memstore"
)

const openframeTestWindowsProfileXML = `<Replace><Item><Target><LocURI>./Device/Vendor/MSFT/Policy/Config/Camera/AllowCamera</LocURI></Target><Data>0</Data></Item></Replace>`

func TestOpenframeWindowsProfileEnrolledHostCountRoute(t *testing.T) {
	if !fleet.IsOpenframeSharedMode() {
		t.Skip("requires shared Fleet mode")
	}
	svc, _ := newTestService(t, new(mock.Store), nil, nil)
	limitStore, err := memstore.New(0)
	require.NoError(t, err)
	router := MakeHandler(svc, config.TestConfig(), slog.New(slog.DiscardHandler), limitStore, nil, nil, nil).(*mux.Router)

	var match mux.RouteMatch
	request := httptest.NewRequest(http.MethodPost, "/api/v1/fleet/openframe/windows_profiles/enrolled_host_count", nil)
	require.True(t, router.Match(request, &match), "the shared Fleet API must register the count route")
	path, err := match.Route.GetPathTemplate()
	require.NoError(t, err)
	require.Contains(t, path, "/openframe/windows_profiles/enrolled_host_count")
}

func TestOpenframeWindowsProfileEnrolledHostCountWithPinnedTechnician(t *testing.T) {
	ds := new(mock.Store)
	svc, ctx := newTestService(t, ds, nil, nil)
	ctx = viewer.NewContext(ctx, viewer.Viewer{User: &fleet.User{ID: 1, GlobalRole: new(fleet.RoleTechnician)}})
	args := &openframeEnrolledWindowsProfileHostCountRequest{HostIDs: []uint{9, 10}}

	response, err := openframeCountEnrolledWindowsProfileHostsEndpoint(ctx, args, svc)
	require.NoError(t, err)
	require.ErrorContains(t, response.Error(), "Authentication required")
	require.False(t, ds.OpenframeCountEnrolledWindowsProfileHostsFuncInvoked)

	ds.OpenframeCountEnrolledWindowsProfileHostsFunc = func(ctx context.Context, ids []uint, includeHostIDs bool) (fleet.OpenframeWindowsProfileEnrollment, error) {
		team, pinned := fleet.OpenframeTeamID(ctx)
		require.True(t, pinned)
		require.Equal(t, uint(42), team)
		require.Equal(t, args.HostIDs, ids)
		require.Equal(t, args.IncludeHostIDs, includeHostIDs)
		return fleet.OpenframeWindowsProfileEnrollment{Count: 1, HostIDs: []uint{9}}, nil
	}
	response, err = openframeCountEnrolledWindowsProfileHostsEndpoint(fleet.NewOpenframeTeamContext(ctx, 42), args, svc)
	require.NoError(t, err)
	require.NoError(t, response.Error())
	payload, err := json.Marshal(response)
	require.NoError(t, err)
	require.JSONEq(t, `{"count":1}`, string(payload))

	require.NoError(t, json.Unmarshal([]byte(`{"host_ids":[9,10],"include_host_ids":true}`), args))
	response, err = openframeCountEnrolledWindowsProfileHostsEndpoint(fleet.NewOpenframeTeamContext(ctx, 42), args, svc)
	require.NoError(t, err)
	require.NoError(t, response.Error())
	payload, err = json.Marshal(response)
	require.NoError(t, err)
	require.JSONEq(t, `{"count":1,"host_ids":[9]}`, string(payload))
}

func TestOpenframeWindowsProfileCreateWithPinnedFreeViewer(t *testing.T) {
	ds := new(mock.Store)
	svc, ctx := newTestService(t, ds, nil, nil, &TestServerOpts{})
	ctx = viewer.NewContext(ctx, viewer.Viewer{User: &fleet.User{ID: 1, GlobalRole: new(fleet.RoleAdmin)}})
	ds.AppConfigFunc = func(_ context.Context) (*fleet.AppConfig, error) {
		return &fleet.AppConfig{MDM: fleet.MDM{WindowsEnabledAndConfigured: true}}, nil
	}
	ds.TeamLiteFunc = func(_ context.Context, teamID uint) (*fleet.TeamLite, error) {
		require.Equal(t, uint(42), teamID)
		return &fleet.TeamLite{ID: teamID, Name: "Fleet team"}, nil
	}
	id := uuid.NewString()
	ds.OpenframeCreateWindowsProfileFunc = func(ctx context.Context, profile fleet.MDMWindowsConfigProfile, ids []uint) (*fleet.MDMWindowsConfigProfile, error) {
		team, pinned := fleet.OpenframeTeamID(ctx)
		require.True(t, pinned)
		require.Equal(t, uint(42), team)
		require.Equal(t, "w"+id, profile.ProfileUUID)
		require.Equal(t, "customer/device.profile", profile.Name)
		require.Equal(t, openframeTestWindowsProfileXML, string(profile.SyncML))
		require.Equal(t, []uint{9, 10}, ids)
		return &profile, nil
	}
	profile := fleet.MDMWindowsConfigProfile{ProfileUUID: id, Name: "customer/device.profile", SyncML: []byte(openframeTestWindowsProfileXML)}
	_, err := svc.OpenframeCreateWindowsProfile(ctx, profile, []uint{9, 10})
	require.ErrorContains(t, err, "Authentication required")
	require.False(t, ds.OpenframeCreateWindowsProfileFuncInvoked)
	created, err := svc.OpenframeCreateWindowsProfile(fleet.NewOpenframeTeamContext(ctx, 42), profile, []uint{9, 10})
	require.NoError(t, err)
	require.Equal(t, "w"+id, created.ProfileUUID)
}

func TestOpenframeWindowsProfileRejectsNegativeAssignmentGeneration(t *testing.T) {
	ds := new(mock.Store)
	svc, ctx := newTestService(t, ds, nil, nil)
	ctx = viewer.NewContext(ctx, viewer.Viewer{User: &fleet.User{ID: 1, GlobalRole: new(fleet.RoleAdmin)}})
	ctx = fleet.NewOpenframeTeamContext(ctx, 42)
	req := &openframeReplaceWindowsProfileHostsRequest{ProfileUUID: uuid.NewString()}
	require.NoError(t, json.Unmarshal([]byte(`{"host_ids":[9],"assignment_generation":-1}`), req))
	ds.OpenframeReplaceWindowsProfileHostsFunc = func(_ context.Context, _ string, _ []uint, _ int64) error {
		return nil
	}

	response, err := openframeReplaceWindowsProfileHostsEndpoint(ctx, req, svc)

	require.NoError(t, err)
	require.ErrorContains(t, response.Error(), "assignment_generation")
	require.False(t, ds.OpenframeReplaceWindowsProfileHostsFuncInvoked)
}

func TestOpenframeWindowsProfileAssignmentGenerationReachesDatastore(t *testing.T) {
	ds := new(mock.Store)
	svc, ctx := newTestService(t, ds, nil, nil)
	ctx = viewer.NewContext(ctx, viewer.Viewer{User: &fleet.User{ID: 1, GlobalRole: new(fleet.RoleAdmin)}})
	ctx = fleet.NewOpenframeTeamContext(ctx, 42)
	profileUUID := "w" + uuid.NewString()
	var generations []int64
	ds.OpenframeReplaceWindowsProfileHostsFunc = func(ctx context.Context, receivedUUID string, hostIDs []uint, generation int64) error {
		team, pinned := fleet.OpenframeTeamID(ctx)
		require.True(t, pinned)
		require.Equal(t, uint(42), team)
		require.Equal(t, profileUUID, receivedUUID)
		require.Equal(t, []uint{9}, hostIDs)
		generations = append(generations, generation)
		return nil
	}

	for _, payload := range []string{`{"host_ids":[9]}`, `{"host_ids":[9],"assignment_generation":7}`} {
		req := &openframeReplaceWindowsProfileHostsRequest{ProfileUUID: profileUUID}
		require.NoError(t, json.Unmarshal([]byte(payload), req))
		response, err := openframeReplaceWindowsProfileHostsEndpoint(ctx, req, svc)
		require.NoError(t, err)
		require.NoError(t, response.Error())
	}

	require.Equal(t, []int64{0, 7}, generations)
}

func TestOpenframeWindowsProfileSupportedOperations(t *testing.T) {
	p := func(payload string) fleet.MDMWindowsConfigProfile {
		return fleet.MDMWindowsConfigProfile{Name: "Profile", SyncML: []byte(payload)}
	}
	require.NoError(t, validateOpenframeWindowsProfile(p(openframeTestWindowsProfileXML)))
	require.NoError(t, validateOpenframeWindowsProfile(p("<Atomic>"+openframeTestWindowsProfileXML+"</Atomic>")))
	for _, payload := range []string{
		"<Add/>",
		"<Replace><Item><Target><LocURI>./Example</LocURI></Target></Item></Replace>",
		"<Exec><Item><Target><LocURI>./Example</LocURI></Target><Data>0</Data></Item></Exec>",
		"<Replace><Item><Target><LocURI>./Device/Vendor/MSFT/BitLocker/RequireDeviceEncryption</LocURI></Target><Data>1</Data></Item></Replace>",
		"<Replace><Item><Target><LocURI>./Device/Vendor/MSFT/Policy/Config/Update/AllowAutoUpdate</LocURI></Target><Data>1</Data></Item></Replace>",
	} {
		require.Error(t, validateOpenframeWindowsProfile(p(payload)))
	}
}
