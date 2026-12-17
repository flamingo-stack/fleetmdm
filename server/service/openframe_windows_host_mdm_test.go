// OPENFRAME(windows-host-mdm)
package service

import (
	"context"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/xml"
	"testing"

	hostctx "github.com/fleetdm/fleet/v4/server/contexts/host"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mock"
	"github.com/stretchr/testify/require"
)

func TestOpenframeRecordWindowsMDMEnrollError(t *testing.T) {
	ds := new(mock.Store)
	svc, ctx := newTestService(t, ds, nil, nil)
	var gotHostID uint
	var gotError string
	ds.OpenframeRecordWindowsMDMEnrollErrorFunc = func(ctx context.Context, hostID uint, enrollError string) error {
		gotHostID, gotError = hostID, enrollError
		return nil
	}
	windowsMDM := false
	ds.AppConfigFunc = func(context.Context) (*fleet.AppConfig, error) {
		appConfig := &fleet.AppConfig{}
		appConfig.MDM.WindowsEnabledAndConfigured = windowsMDM
		return appConfig, nil
	}

	require.Error(t, svc.OpenframeRecordWindowsMDMEnrollError(ctx, "0x80180014"), "no host in the request")
	require.False(t, ds.OpenframeRecordWindowsMDMEnrollErrorFuncInvoked)

	windows := hostctx.NewContext(ctx, &fleet.Host{ID: 5, Platform: "windows"})
	require.NoError(t, svc.OpenframeRecordWindowsMDMEnrollError(windows, "0x80180014"))
	require.False(t, ds.OpenframeRecordWindowsMDMEnrollErrorFuncInvoked, "Windows MDM off: nothing recorded")

	windowsMDM = true
	require.NoError(t, svc.OpenframeRecordWindowsMDMEnrollError(windows, "0x80180014"))
	require.EqualValues(t, 5, gotHostID)
	require.Equal(t, "0x80180014", gotError)

	ds.OpenframeRecordWindowsMDMEnrollErrorFuncInvoked = false
	require.NoError(t, svc.OpenframeRecordWindowsMDMEnrollError(windows, ""))
	require.NoError(t, svc.OpenframeRecordWindowsMDMEnrollError(hostctx.NewContext(ctx, &fleet.Host{ID: 6, Platform: "darwin"}), "error"))
	require.False(t, ds.OpenframeRecordWindowsMDMEnrollErrorFuncInvoked, "an empty error and other platforms are ignored")
}

func TestOpenframeWindowsMDMCheckInPinnedToDeviceTenant(t *testing.T) {
	ds := new(mock.Store)
	svc, ctx := newTestService(t, ds, nil, nil)
	ctx = context.WithValue(ctx, openframeSharedModeCtxKey{}, true)
	teamID := openframeTestTeamA
	device := &fleet.MDMWindowsEnrolledDevice{ID: 123, MDMDeviceID: "device", HostUUID: "host-uuid-123"}
	ds.MDMWindowsGetEnrolledDeviceWithDeviceIDFunc = func(_ context.Context, mdmDeviceID string) (*fleet.MDMWindowsEnrolledDevice, error) {
		require.Equal(t, "device", mdmDeviceID)
		return device, nil
	}
	ds.OpenframeMDMWindowsEnrollmentTeamIDFunc = func(_ context.Context, enrollmentID uint) (*uint, error) {
		require.EqualValues(t, 123, enrollmentID)
		return &teamID, nil
	}
	var gotTeam uint
	var gotPinned bool
	var gotUUID string
	ds.OpenframeRecordWindowsMDMCheckInFunc = func(ctx context.Context, hostUUID string) error {
		gotTeam, gotPinned = fleet.OpenframeTeamID(ctx)
		gotUUID = hostUUID
		return nil
	}
	ds.AppConfigFunc = func(context.Context) (*fleet.AppConfig, error) {
		appConfig := &fleet.AppConfig{ServerSettings: fleet.ServerSettings{ServerURL: "https://fleet.example.com"}}
		appConfig.MDM.WindowsEnabledAndConfigured = true
		return appConfig, nil
	}
	ds.MDMWindowsUpdateEnrolledDeviceCredentialsFunc = func(context.Context, string, []byte) error { return nil }
	ds.MDMWindowsGetPendingCommandsFunc = func(ctx context.Context, enrollmentID uint) (_ []*fleet.MDMWindowsCommand, _ error) { return }
	ds.GetWindowsMDMCommandsForResendingFunc = func(ctx context.Context, deviceID string, failedCommandIds []string) (_ []*fleet.MDMWindowsCommand, _ error) {
		return
	}

	var req *fleet.SyncML
	require.NoError(t, xml.Unmarshal([]byte(`<SyncML xmlns="SYNCML:SYNCML1.2">
  <SyncHdr>
    <VerDTD>1.2</VerDTD>
    <VerProto>DM/1.2</VerProto>
    <SessionID>1</SessionID>
    <MsgID>1</MsgID>
    <Target><LocURI>https://fleet.example.com/api/mdm/microsoft/management</LocURI></Target>
    <Source><LocURI>device</LocURI></Source>
  </SyncHdr>
  <SyncBody>
    <Final />
  </SyncBody>
</SyncML>`), &req))
	deviceCert := []*x509.Certificate{{Subject: pkix.Name{CommonName: "device"}}}

	_, err := svc.GetMDMWindowsManagementResponse(ctx, req, nil)
	require.NoError(t, err)
	require.False(t, ds.OpenframeRecordWindowsMDMCheckInFuncInvoked, "a session without the device certificate records no check-in")

	_, err = svc.GetMDMWindowsManagementResponse(ctx, req, deviceCert)
	require.NoError(t, err)
	require.True(t, ds.OpenframeRecordWindowsMDMCheckInFuncInvoked)
	require.True(t, gotPinned, "the check-in is pinned to the tenant of the enrollment")
	require.Equal(t, teamID, gotTeam)
	require.Equal(t, "host-uuid-123", gotUUID)
}
