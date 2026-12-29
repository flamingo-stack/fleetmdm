// >>> OPENFRAME(macos-disk-encryption): FileVault required per host on Fleet Free — openframe/docs/macos-disk-encryption.md

package service

import (
	"bytes"
	"context"
	"encoding/base64"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/fleet"
	mdm_types "github.com/fleetdm/fleet/v4/server/mdm"
	"github.com/fleetdm/fleet/v4/server/mdm/apple/mobileconfig"
)

// openframeEnsureFileVaultProfiles keeps the FileVault profile in every team with a Mac required to encrypt. Which
// hosts of the team get it is decided per host, when the profiles are reconciled.
func openframeEnsureFileVaultProfiles(ctx context.Context, ds fleet.Datastore, caCertDER []byte) error {
	if !fleet.OpenframeWindowsDiskEncryptionEnabled(ctx) {
		return nil
	}
	teamIDs, err := ds.OpenframeTeamsRequiringFileVault(ctx)
	if err != nil {
		return ctxerr.Wrap(ctx, err, "list the teams requiring FileVault")
	}
	if len(teamIDs) == 0 {
		return nil
	}

	var contents bytes.Buffer
	options := mobileconfig.OpenframeFileVaultOptions{
		PayloadIdentifier: mobileconfig.FleetFileVaultPayloadIdentifier,
		PayloadName:       mdm_types.FleetFileVaultProfileName,
		Certificate:       base64.StdEncoding.EncodeToString(caCertDER),
	}
	if err := mobileconfig.OpenframeFileVaultTemplate.Execute(&contents, options); err != nil {
		return ctxerr.Wrap(ctx, err, "execute the FileVault profile template")
	}

	profiles := make([]*fleet.MDMAppleConfigProfile, 0, len(teamIDs))
	for _, teamID := range teamIDs {
		profile, err := fleet.NewMDMAppleConfigProfile(contents.Bytes(), teamID)
		if err != nil {
			return ctxerr.Wrap(ctx, err, "build the FileVault profile")
		}
		profiles = append(profiles, profile)
	}
	return ctxerr.Wrap(ctx, ds.BulkUpsertMDMAppleConfigProfiles(ctx, profiles), "store the FileVault profiles")
}

// <<< OPENFRAME(macos-disk-encryption)
