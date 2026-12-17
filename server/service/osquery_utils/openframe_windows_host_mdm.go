// >>> OPENFRAME(windows-host-mdm): MDM and BitLocker facts of every Windows host, only where Windows MDM is on — openframe/docs/windows-host-mdm.md

package osquery_utils

import (
	"context"
	"log/slog"
	"strings"

	"github.com/fleetdm/fleet/v4/server/fleet"
)

const openframeMDMWindowsInstallationType = "i.installation_type\n"

const openframeMDMWindowsEditionID = "i.installation_type,\n" +
	"\t\t\t\t\t\t(SELECT data FROM registry WHERE path = 'HKEY_LOCAL_MACHINE\\SOFTWARE\\Microsoft\\Windows NT\\CurrentVersion\\EditionID' LIMIT 1) AS edition_id\n"

// openframeWithHostWindowsMDM makes the Windows MDM and BitLocker queries keep OpenFrame's facts of the host, and the
// MDM query read the Windows edition, when Windows MDM is on. Otherwise both stay as upstream.
func openframeWithHostWindowsMDM(queries map[string]DetailQuery, appConfig *fleet.AppConfig) {
	if appConfig == nil || !appConfig.MDM.WindowsEnabledAndConfigured {
		return
	}
	if mdm, ok := queries["mdm_windows"]; ok {
		mdm.Query = strings.Replace(mdm.Query, openframeMDMWindowsInstallationType, openframeMDMWindowsEditionID, 1)
		queries["mdm_windows"] = mdm
	}
	for _, name := range []string{"mdm_windows", "disk_encryption_windows"} {
		query, ok := queries[name]
		if !ok || query.DirectIngestFunc == nil {
			continue
		}
		ingest := query.DirectIngestFunc
		query.DirectIngestFunc = func(ctx context.Context, logger *slog.Logger, host *fleet.Host, ds fleet.Datastore, rows []map[string]string) error {
			return ingest(fleet.NewOpenframeHostWindowsMDMContext(ctx), logger, host, ds, rows)
		}
		queries[name] = query
	}
}

// <<< OPENFRAME(windows-host-mdm)
