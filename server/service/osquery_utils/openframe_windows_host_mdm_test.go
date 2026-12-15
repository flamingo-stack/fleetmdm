// OPENFRAME(windows-host-mdm)
package osquery_utils

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"testing"

	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mock"
	"github.com/stretchr/testify/require"
)

func TestOpenframeMDMWindowsQueryReadsEdition(t *testing.T) {
	query := extraDetailQueries["mdm_windows"].Query
	require.Contains(t, query, `Windows NT\CurrentVersion\EditionID`)
	require.Contains(t, query, "AS edition_id")
}

func TestOpenframeDirectIngestMDMWindows(t *testing.T) {
	ds := new(mock.Store)
	ds.SetOrUpdateMDMDataFunc = func(ctx context.Context, hostID uint, isServer, enrolled bool, serverURL string, installedFromDep bool, name string, fleetEnrollmentRef string, isPersonalEnrollment bool) error {
		return nil
	}
	ds.MDMWindowsGetEnrolledDeviceWithHostUUIDFunc = func(ctx context.Context, hostUUID string) (*fleet.MDMWindowsEnrolledDevice, error) {
		return nil, nil
	}
	var got *fleet.OpenframeHostWindowsMDM
	ds.OpenframeSetHostWindowsMDMFunc = func(ctx context.Context, hostID uint, mdm fleet.OpenframeHostWindowsMDM) error {
		require.EqualValues(t, 7, hostID)
		got = &mdm
		return nil
	}
	host := &fleet.Host{ID: 7}

	require.NoError(t, directIngestMDMWindows(t.Context(), slog.New(slog.DiscardHandler), host, ds, []map[string]string{{
		"discovery_service_url": "https://fleet.example.com",
		"provider_id":           fleet.WellKnownMDMFleet,
		"installation_type":     "Client",
		"edition_id":            "Core",
	}}))
	require.Equal(t, &fleet.OpenframeHostWindowsMDM{
		Enrolled: true, MDMName: fleet.WellKnownMDMFleet, IsServer: new(false), EditionID: new("Core"),
	}, got)

	require.NoError(t, directIngestMDMWindows(t.Context(), slog.New(slog.DiscardHandler), host, ds, []map[string]string{{
		"discovery_service_url": "https://manage.microsoft.com",
		"provider_id":           "MS DM Server",
		"installation_type":     "Server",
		"edition_id":            "ServerStandard",
	}}))
	require.True(t, got.Enrolled)
	require.Equal(t, new(true), got.IsServer)
	require.NotEqual(t, fleet.WellKnownMDMFleet, got.MDMName)

	require.NoError(t, directIngestMDMWindows(t.Context(), slog.New(slog.DiscardHandler), host, ds, nil))
	require.Equal(t, &fleet.OpenframeHostWindowsMDM{}, got, "no registry data: not enrolled, server and edition unknown")

	ds.SetOrUpdateMDMDataFunc = func(ctx context.Context, hostID uint, isServer, enrolled bool, serverURL string, installedFromDep bool, name string, fleetEnrollmentRef string, isPersonalEnrollment bool) error {
		return errors.New("host_mdm write failed")
	}
	ds.OpenframeSetHostWindowsMDMFuncInvoked = false
	require.Error(t, directIngestMDMWindows(t.Context(), slog.New(slog.DiscardHandler), host, ds, nil))
	require.False(t, ds.OpenframeSetHostWindowsMDMFuncInvoked, "after the upstream write")
}

func TestOpenframeDirectIngestDiskEncryptionWindows(t *testing.T) {
	ds := new(mock.Store)
	ds.SetOrUpdateHostDisksEncryptionFunc = func(ctx context.Context, id uint, encrypted bool, bitlockerProtectionStatus *int) error {
		return nil
	}
	var got *fleet.OpenframeHostBitLocker
	ds.OpenframeSetHostBitLockerFunc = func(ctx context.Context, hostID uint, bitLocker fleet.OpenframeHostBitLocker) error {
		got = &bitLocker
		return nil
	}
	host := &fleet.Host{ID: 1}
	const encryptionInProgress = 2

	require.NoError(t, directIngestDiskEncryptionWindows(t.Context(), slog.New(slog.DiscardHandler), host, ds, []map[string]string{
		{"conversion_status": strconv.Itoa(encryptionInProgress), "protection_status": strconv.Itoa(fleet.BitLockerProtectionStatusOff)},
	}))
	require.Equal(t, &fleet.OpenframeHostBitLocker{
		ConversionStatus: new(encryptionInProgress), ProtectionStatus: new(fleet.BitLockerProtectionStatusOff),
	}, got, "encrypting is kept apart from not encrypted")

	require.NoError(t, directIngestDiskEncryptionWindows(t.Context(), slog.New(slog.DiscardHandler), host, ds, []map[string]string{
		{"conversion_status": strconv.Itoa(fleet.BitLockerConversionStatusFullyEncrypted), "protection_status": strconv.Itoa(fleet.BitLockerProtectionStatusUnknown)},
	}))
	require.Equal(t, new(fleet.BitLockerConversionStatusFullyEncrypted), got.ConversionStatus)
	require.Nil(t, got.ProtectionStatus, "unknown protection is not stored")

	require.NoError(t, directIngestDiskEncryptionWindows(t.Context(), slog.New(slog.DiscardHandler), host, ds, nil))
	require.Equal(t, &fleet.OpenframeHostBitLocker{}, got, "BitLocker not available")

	err := directIngestDiskEncryptionWindows(t.Context(), slog.New(slog.DiscardHandler), host, ds, []map[string]string{
		{"conversion_status": "bad", "protection_status": "1"},
	})
	require.True(t, err != nil && strings.Contains(err.Error(), "conversion_status"))
}
