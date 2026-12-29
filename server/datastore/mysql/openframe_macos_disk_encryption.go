// >>> OPENFRAME(macos-disk-encryption): FileVault required per host on Fleet Free — openframe/docs/macos-disk-encryption.md

package mysql

import (
	"context"
	"slices"
	"time"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mdm/apple/mobileconfig"
	common_mysql "github.com/fleetdm/fleet/v4/server/platform/mysql"
	"github.com/jmoiron/sqlx"
)

// openframeFileVaultLabelID stands for "the hosts required to turn FileVault on" where profiles are matched to hosts by
// label. It is above the range of labels.id, an INT UNSIGNED.
const openframeFileVaultLabelID uint = 1 << 32

const (
	openframeFileVaultKeyMissing = "FileVault was on before it was required, and the recovery key is not stored. " +
		"Create a new recovery key on the Mac: sudo fdesetup changerecovery -personal"
	openframeFileVaultKeyUnreadable = "The recovery key the Mac sent can't be decrypted. " +
		"Create a new recovery key on the Mac: sudo fdesetup changerecovery -personal"
	openframeFileVaultProfileFailed = "FileVault can't be turned on: "
	openframeFileVaultNotOneMac     = openframeFileVaultProfileFailed + "the hardware UUID doesn't identify one Mac. " +
		"Delete a duplicate host, e.g. one left from a reinstall, or turn MDM off and on again on the Mac."
)

const openframeFileVaultResultsBatchSize = 1000

// OpenframeTeamsRequiringFileVault returns the teams that have a Mac required to encrypt, nil for the hosts without one.
func (ds *Datastore) OpenframeTeamsRequiringFileVault(ctx context.Context) ([]*uint, error) {
	var teamIDs []*uint
	err := sqlx.SelectContext(ctx, ds.reader(ctx), &teamIDs, `
		SELECT DISTINCT ohde.team_id
		FROM openframe_host_disk_encryption ohde
		JOIN hosts h ON h.id = ohde.host_id AND h.team_id <=> ohde.team_id
		WHERE ohde.required = 1 AND h.platform = 'darwin'`)
	return teamIDs, ctxerr.Wrap(ctx, err, "list the teams with a Mac required to encrypt")
}

// openframeLimitFileVaultToRequiredHosts makes the FileVault profile reach only the hosts required to encrypt instead of
// its whole team.
func openframeLimitFileVaultToRequiredHosts(ctx context.Context, profiles []*fleet.AppleProfileForReconcile) {
	if !openframeWindowsDiskEncryptionEnabled(ctx) {
		return
	}
	for _, profile := range profiles {
		if profile.ProfileIdentifier != mobileconfig.FleetFileVaultPayloadIdentifier {
			continue
		}
		labelID := openframeFileVaultLabelID
		profile.IncludeMode = fleet.AppleProfileIncludeAny
		profile.IncludeLabels = []fleet.AppleProfileLabelRef{{LabelID: &labelID}}
		profile.ExcludeLabels = nil
	}
}

// openframeAddFileVaultMembers adds to members the hosts required to encrypt, when labelIDs asks for them, and returns
// the other labels.
func openframeAddFileVaultMembers(ctx context.Context, tx common_mysql.DBReadTx, hostIDs, labelIDs []uint, members map[uint]map[uint]struct{}) ([]uint, error) {
	if !slices.Contains(labelIDs, openframeFileVaultLabelID) {
		return labelIDs, nil
	}
	for batch := range slices.Chunk(hostIDs, openframeDiskEncryptionBatchSize) {
		stmt, args, err := sqlx.In(`
			SELECT h.id
			FROM hosts h
			JOIN openframe_host_disk_encryption ohde ON ohde.host_id = h.id AND ohde.team_id <=> h.team_id
			WHERE h.id IN (?) AND h.platform = 'darwin' AND ohde.required = 1`, batch)
		if err != nil {
			return nil, ctxerr.Wrap(ctx, err, "build the Macs required to encrypt")
		}
		var required []uint
		if err := sqlx.SelectContext(ctx, tx, &required, stmt, args...); err != nil {
			return nil, ctxerr.Wrap(ctx, err, "select the Macs required to encrypt")
		}
		for _, hostID := range required {
			if members[hostID] == nil {
				members[hostID] = make(map[uint]struct{})
			}
			members[hostID][openframeFileVaultLabelID] = struct{}{}
		}
	}
	return slices.DeleteFunc(slices.Clone(labelIDs), func(id uint) bool { return id == openframeFileVaultLabelID }), nil
}

type openframeFileVaultResult struct {
	HostID      uint       `db:"host_id"`
	TeamID      *uint      `db:"team_id"`
	KeyStoredAt *time.Time `db:"key_stored_at"`
	ClientError string     `db:"client_error"`
}

// OpenframeRecordFileVaultResults brings the Macs' rows up to what Fleet knows of their FileVault: the time of a key that
// opens the encrypted disk, or why there is none. Rows that are up to date are not written.
func (ds *Datastore) OpenframeRecordFileVaultResults(ctx context.Context) error {
	if !openframeWindowsDiskEncryptionEnabled(ctx) {
		return nil
	}
	var results []openframeFileVaultResult
	err := sqlx.SelectContext(ctx, ds.writer(ctx), &results, `
		SELECT host_id, team_id, key_stored_at, client_error FROM (
			SELECT known.*, CASE
				WHEN required = 0 OR key_stored_at IS NOT NULL THEN ''
				WHEN not_one_mac THEN ?
				WHEN profile_status = 'failed' THEN LEFT(CONCAT(?, profile_detail), 255)
				WHEN profile_status IS NULL OR profile_status NOT IN ('verifying', 'verified') THEN ''
				WHEN encrypted = 0 OR decryptable IS NULL OR decryptable = 1 THEN ''
				WHEN base64_encrypted = '' THEN ?
				ELSE ?
			END AS client_error
			FROM (
				SELECT ohde.host_id, ohde.team_id, ohde.required,
					ohde.key_stored_at AS recorded_key_stored_at, ohde.client_error AS recorded_client_error,
					hdek.base64_encrypted, hdek.decryptable, COALESCE(hd.encrypted, 1) AS encrypted,
					IF(hdek.decryptable = 1 AND hdek.base64_encrypted != '' AND COALESCE(hd.encrypted, 1) = 1,
						hdek.updated_at, NULL) AS key_stored_at,
					? AND ne.id IS NOT NULL AND (`+openframeAppleDeviceOfOneHost+`) IS NOT TRUE AS not_one_mac,
					hmap.status AS profile_status, COALESCE(hmap.detail, '') AS profile_detail
				FROM openframe_host_disk_encryption ohde
				JOIN hosts h ON h.id = ohde.host_id AND h.team_id <=> ohde.team_id
				LEFT JOIN host_disk_encryption_keys hdek ON hdek.host_id = h.id
				LEFT JOIN host_disks hd ON hd.host_id = h.id
				LEFT JOIN host_mdm_apple_profiles hmap ON hmap.host_uuid = h.uuid AND hmap.profile_identifier = ?
					AND hmap.operation_type = 'install'
				LEFT JOIN nano_enrollments ne ON ne.id = h.uuid AND ne.enabled = 1
				LEFT JOIN nano_devices nd ON nd.id = ne.device_id
				WHERE h.platform = 'darwin'
			) known
		) result
		WHERE NOT (key_stored_at <=> recorded_key_stored_at) OR client_error != recorded_client_error
		ORDER BY host_id
		LIMIT ?`,
		openframeFileVaultNotOneMac, openframeFileVaultProfileFailed, openframeFileVaultKeyMissing, openframeFileVaultKeyUnreadable,
		openframeSharedMode(ctx),
		mobileconfig.FleetFileVaultPayloadIdentifier, openframeFileVaultResultsBatchSize)
	if err != nil {
		return ctxerr.Wrap(ctx, err, "select the changed FileVault results")
	}
	for _, result := range results {
		if _, err := ds.writer(ctx).ExecContext(ctx, `
			UPDATE openframe_host_disk_encryption SET key_stored_at = ?, client_error = ?
			WHERE host_id = ? AND team_id <=> ?`,
			result.KeyStoredAt, result.ClientError, result.HostID, result.TeamID); err != nil {
			return ctxerr.Wrap(ctx, err, "record the FileVault result")
		}
	}
	return nil
}

// <<< OPENFRAME(macos-disk-encryption)
