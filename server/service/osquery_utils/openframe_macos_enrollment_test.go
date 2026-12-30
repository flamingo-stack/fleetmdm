// OPENFRAME(macos-enrollment)
package osquery_utils

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/fleetdm/fleet/v4/server/config"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mock"
	"github.com/stretchr/testify/require"
)

func TestOpenframeMacOSHostMDMIngestOnlyWithAppleMDM(t *testing.T) {
	var saveErr, recordErr error
	var recorded []uint
	ds := new(mock.Store)
	ds.SetOrUpdateMDMDataFunc = func(context.Context, uint, bool, bool, string, bool, string, string, bool) error { return saveErr }
	ds.OpenframeRecordMacOSHostMDMFunc = func(_ context.Context, hostID uint) error {
		recorded = append(recorded, hostID)
		return recordErr
	}
	ingest := func(appConfig *fleet.AppConfig) error {
		query := GetDetailQueries(t.Context(), config.FleetConfig{}, appConfig, nil, Integrations{}, nil)["mdm"]
		return query.DirectIngestFunc(t.Context(), slog.New(slog.DiscardHandler), &fleet.Host{ID: 4, Platform: "darwin"}, ds,
			[]map[string]string{{"enrolled": "false", "installed_from_dep": "false", "server_url": ""}})
	}

	require.NoError(t, ingest(&fleet.AppConfig{}))
	require.NoError(t, ingest(nil))
	require.Empty(t, recorded, "Apple MDM off")

	on := &fleet.AppConfig{}
	on.MDM.EnabledAndConfigured = true
	require.NoError(t, ingest(on))
	require.Equal(t, []uint{4}, recorded)

	recordErr = errors.New("record")
	require.ErrorIs(t, ingest(on), recordErr)

	saveErr = errors.New("save")
	require.ErrorIs(t, ingest(on), saveErr)
	require.Len(t, recorded, 2, "nothing is recorded when the upstream ingestion fails")
}
