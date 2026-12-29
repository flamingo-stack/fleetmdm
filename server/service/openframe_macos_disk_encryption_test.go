// OPENFRAME(macos-disk-encryption)
package service

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fleetdm/fleet/v4/server/contexts/capabilities"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mdm/apple/mobileconfig"
	"github.com/fleetdm/fleet/v4/server/mock"
	"github.com/micromdm/plist"
	"github.com/stretchr/testify/require"
)

func TestOpenframeEnsureFileVaultProfiles(t *testing.T) {
	ds := new(mock.Store)
	openframe := fleet.NewOpenframeModeContext(t.Context())
	var teams []*uint
	ds.OpenframeTeamsRequiringFileVaultFunc = func(context.Context) ([]*uint, error) { return teams, nil }
	var stored []*fleet.MDMAppleConfigProfile
	ds.BulkUpsertMDMAppleConfigProfilesFunc = func(_ context.Context, profiles []*fleet.MDMAppleConfigProfile) error {
		stored = profiles
		return nil
	}

	require.NoError(t, openframeEnsureFileVaultProfiles(t.Context(), ds, []byte("ca")))
	require.False(t, ds.OpenframeTeamsRequiringFileVaultFuncInvoked, "upstream's outside OpenFrame mode")
	require.NoError(t, openframeEnsureFileVaultProfiles(openframe, ds, []byte("ca")))
	require.False(t, ds.BulkUpsertMDMAppleConfigProfilesFuncInvoked)

	teams = []*uint{new(uint(7)), nil}
	require.NoError(t, openframeEnsureFileVaultProfiles(openframe, ds, []byte("ca")))
	require.Len(t, stored, 2)
	require.Equal(t, new(uint(7)), stored[0].TeamID)
	require.Nil(t, stored[1].TeamID)
	for _, profile := range stored {
		require.Equal(t, mobileconfig.FleetFileVaultPayloadIdentifier, profile.Identifier)
		require.Equal(t, "Disk encryption", profile.Name)
		require.Equal(t, fleet.PayloadScopeSystem, profile.Scope)
	}

	var content struct {
		PayloadContent []map[string]any
	}
	require.NoError(t, plist.Unmarshal(stored[0].Mobileconfig, &content))
	byType := make(map[string]map[string]any)
	for _, payload := range content.PayloadContent {
		byType[payload["PayloadType"].(string)] = payload
	}
	require.Len(t, byType, 4)
	fileVault := byType["com.apple.MCX.FileVault2"]
	require.Equal(t, "On", fileVault["Enable"])
	require.Equal(t, true, fileVault["Defer"])
	require.Equal(t, false, fileVault["ShowRecoveryKey"], "the key is the technician's, not the user's")
	certificate := byType["com.apple.security.pkcs1"]
	require.Equal(t, []byte("ca"), certificate["PayloadContent"])
	require.Equal(t, certificate["PayloadUUID"], byType["com.apple.security.FDERecoveryKeyEscrow"]["EncryptCertPayloadUUID"])
	require.Equal(t, true, byType["com.apple.MCX"]["dontAllowFDEDisable"])
	require.Contains(t, string(stored[0].Mobileconfig), base64.StdEncoding.EncodeToString([]byte("ca")))

	failure := errors.New("database is down")
	ds.OpenframeTeamsRequiringFileVaultFunc = func(context.Context) ([]*uint, error) { return nil, failure }
	require.ErrorIs(t, openframeEnsureFileVaultProfiles(openframe, ds, []byte("ca")), failure)
}

func TestOpenframeFileVaultRotationNotification(t *testing.T) {
	ds := new(mock.Store)
	svc := &Service{ds: ds, logger: slog.New(slog.DiscardHandler)}
	var asked fleet.OpenframeDiskEncryption
	ds.OpenframeHostDiskEncryptionFunc = func(context.Context, *fleet.Host) (fleet.OpenframeDiskEncryption, error) { return asked, nil }
	ds.GetHostDiskEncryptionKeyFunc = func(context.Context, uint) (*fleet.HostDiskEncryptionKey, error) {
		return &fleet.HostDiskEncryptionKey{Decryptable: new(false)}, nil
	}
	rotates := func(ctx context.Context, teamConfigured bool) bool {
		request := httptest.NewRequest(http.MethodPost, "/", nil)
		request.Header.Set(fleet.CapabilitiesHeader, string(fleet.CapabilityEscrowBuddy))
		ctx = capabilities.NewContext(ctx, request)
		notifs := &fleet.OrbitConfigNotifications{}
		host := &fleet.Host{ID: 1, Platform: "darwin", OsqueryHostID: new("osq")}
		appConfig := &fleet.AppConfig{MDM: fleet.MDM{EnabledAndConfigured: true}}
		require.NoError(t, svc.setDiskEncryptionNotifications(ctx, notifs, host, appConfig, teamConfigured, true, &fleet.HostMDM{Enrolled: true}))
		return notifs.RotateDiskEncryptionKey
	}
	openframe := fleet.NewOpenframeModeContext(t.Context())

	asked = fleet.OpenframeDiskEncryption{Required: true, EverRequired: true, KeyReplaced: true}
	require.True(t, rotates(openframe, false))
	asked = fleet.OpenframeDiskEncryption{EverRequired: true, KeyReplaced: true}
	require.False(t, rotates(openframe, true), "lifted: the user is not asked again")
	require.True(t, rotates(t.Context(), true), "upstream follows the team")
}
