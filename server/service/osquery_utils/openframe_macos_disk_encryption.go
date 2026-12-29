// >>> OPENFRAME(macos-disk-encryption): the FileVault key of a Mac required to encrypt — openframe/docs/macos-disk-encryption.md

package osquery_utils

import (
	"context"
	"log/slog"

	"github.com/fleetdm/fleet/v4/server/fleet"
)

// openframeOwnDiskEncryptionRequirement reports whether the host's own requirement decides if its key is stored, not its
// team's, and what it says. The key of a Mac that was ever required to encrypt is stored: lifting leaves FileVault on.
func openframeOwnDiskEncryptionRequirement(ctx context.Context, logger *slog.Logger, ds fleet.Datastore, host *fleet.Host) (own, stored bool) {
	if !fleet.OpenframeWindowsDiskEncryptionEnabled(ctx) || host.FleetPlatform() != "darwin" {
		return false, false
	}
	asked, err := ds.OpenframeHostDiskEncryption(ctx, host)
	if err != nil {
		logger.WarnContext(ctx, "the host's disk encryption requirement can't be read, not storing its key now",
			"host_id", host.ID, "err", err)
		return true, false
	}
	return true, asked.EverRequired
}

// <<< OPENFRAME(macos-disk-encryption)
