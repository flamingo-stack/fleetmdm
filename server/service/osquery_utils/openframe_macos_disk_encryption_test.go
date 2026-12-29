// OPENFRAME(macos-disk-encryption)
package osquery_utils

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mock"
	"github.com/stretchr/testify/require"
)

func TestOpenframeFileVaultKeyStoredForRequiredMac(t *testing.T) {
	ds := new(mock.Store)
	var asked fleet.OpenframeDiskEncryption
	var askedErr error
	ds.OpenframeHostDiskEncryptionFunc = func(context.Context, *fleet.Host) (fleet.OpenframeDiskEncryption, error) {
		return asked, askedErr
	}
	teamRequires := false
	ds.TeamMDMConfigFunc = func(context.Context, uint) (*fleet.TeamMDM, error) {
		return &fleet.TeamMDM{EnableDiskEncryption: teamRequires}, nil
	}
	stored := false
	ds.SetOrUpdateHostDiskEncryptionKeyFunc = func(_ context.Context, _ *fleet.Host, key, _ string, _ *bool) (bool, error) {
		require.Equal(t, "S0VZ", key)
		stored = true
		return true, nil
	}
	ingested := func(ctx context.Context, platform string) bool {
		stored = false
		host := &fleet.Host{ID: 1, TeamID: new(uint(7)), Platform: platform}
		logger := slog.New(slog.DiscardHandler)
		file := []map[string]string{{"encrypted": "1", "filevault_key": "S0VZ"}}
		require.NoError(t, directIngestDiskEncryptionKeyFileDarwin(ctx, logger, host, ds, file))
		fromFile := stored
		stored = false
		lines := []map[string]string{{"encrypted": "1", "hex_line": "4B4559"}}
		require.NoError(t, directIngestDiskEncryptionKeyFileLinesDarwin(ctx, logger, host, ds, lines))
		require.Equal(t, fromFile, stored)
		return stored
	}
	openframe := fleet.NewOpenframeModeContext(t.Context())

	require.False(t, ingested(openframe, "darwin"), "never required")
	asked = fleet.OpenframeDiskEncryption{Required: true, EverRequired: true}
	require.True(t, ingested(openframe, "darwin"))
	require.False(t, ingested(t.Context(), "darwin"), "upstream follows the team")
	asked = fleet.OpenframeDiskEncryption{EverRequired: true}
	require.True(t, ingested(openframe, "darwin"), "lifted: FileVault is still on")

	askedErr = errors.New("database is down")
	teamRequires = true
	require.False(t, ingested(openframe, "darwin"))
	require.True(t, ingested(openframe, "ubuntu"), "other platforms follow the team")
}
