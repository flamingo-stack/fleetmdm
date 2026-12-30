// >>> OPENFRAME(macos-enrollment): the MDM enrollment every Mac reports, only where Apple MDM is on — openframe/docs/macos-enrollment.md

package osquery_utils

import (
	"context"
	"log/slog"

	"github.com/fleetdm/fleet/v4/server/fleet"
)

const openframeMDMMacOSQuery = "mdm"

// openframeWithMacOSHostMDM makes the Mac MDM query keep OpenFrame's facts of the host when Apple MDM is on.
func openframeWithMacOSHostMDM(queries map[string]DetailQuery, appConfig *fleet.AppConfig) {
	if appConfig == nil || !appConfig.MDM.EnabledAndConfigured {
		return
	}
	query, ok := queries[openframeMDMMacOSQuery]
	if !ok || query.DirectIngestFunc == nil {
		return
	}
	ingest := query.DirectIngestFunc
	query.DirectIngestFunc = func(ctx context.Context, logger *slog.Logger, host *fleet.Host, ds fleet.Datastore, rows []map[string]string) error {
		if err := ingest(ctx, logger, host, ds, rows); err != nil {
			return err
		}
		return ds.OpenframeRecordMacOSHostMDM(ctx, host.ID)
	}
	queries[openframeMDMMacOSQuery] = query
}

// <<< OPENFRAME(macos-enrollment)
