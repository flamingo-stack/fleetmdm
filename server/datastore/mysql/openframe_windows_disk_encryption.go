// >>> OPENFRAME(windows-disk-encryption): BitLocker required per host on Fleet Free — openframe/docs/windows-disk-encryption.md

package mysql

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/jmoiron/sqlx"
)

const openframeDiskEncryptionBatchSize = 1000

func openframeWindowsDiskEncryptionEnabled(ctx context.Context) bool {
	return fleet.OpenframeWindowsDiskEncryptionEnabled(ctx) || openframeSharedMode(ctx)
}

// OpenframeSetHostsDiskEncryption requires the Windows hosts among hostIDs to encrypt, or lifts that, and returns how
// many hosts it applied to. Hosts of another tenant and of other platforms are dropped. Lifting keeps the row of a host
// that has one and adds none. A call that failed midway can be repeated.
func (ds *Datastore) OpenframeSetHostsDiskEncryption(ctx context.Context, hostIDs []uint, required bool) (uint, error) {
	teamID, pinned := fleet.OpenframeTeamID(ctx)
	if openframeSharedMode(ctx) && !pinned {
		return 0, ctxerr.New(ctx, "disk encryption requirement without a tenant in shared mode")
	}
	selectHosts := `SELECT id, team_id FROM hosts WHERE id IN (?) AND platform = 'windows'`
	if pinned {
		selectHosts += ` AND team_id = ?`
	}

	unique := slices.Compact(slices.Sorted(slices.Values(hostIDs)))

	var applied uint
	for batch := range slices.Chunk(unique, openframeDiskEncryptionBatchSize) {
		args := []any{batch}
		if pinned {
			args = append(args, teamID)
		}
		stmt, args, err := sqlx.In(selectHosts, args...)
		if err != nil {
			return 0, ctxerr.Wrap(ctx, err, "build the Windows hosts query")
		}
		var hosts []openframeDiskEncryptionHost
		if err := sqlx.SelectContext(ctx, ds.writer(ctx), &hosts, stmt, args...); err != nil {
			return 0, ctxerr.Wrap(ctx, err, "select the Windows hosts")
		}
		if len(hosts) == 0 {
			continue
		}
		write := ds.openframeLiftDiskEncryption
		if required {
			write = ds.openframeRequireDiskEncryption
		}
		if err := write(ctx, hosts); err != nil {
			return 0, err
		}
		applied += uint(len(hosts))
	}
	return applied, nil
}

type openframeDiskEncryptionHost struct {
	ID     uint  `db:"id"`
	TeamID *uint `db:"team_id"`
}

func (ds *Datastore) openframeRequireDiskEncryption(ctx context.Context, hosts []openframeDiskEncryptionHost) error {
	args := make([]any, 0, len(hosts)*2)
	for _, host := range hosts {
		args = append(args, host.ID, host.TeamID)
	}
	values := strings.TrimSuffix(strings.Repeat(`(?, ?, 1),`, len(hosts)), ",")
	_, err := ds.writer(ctx).ExecContext(ctx, `
		INSERT INTO openframe_host_disk_encryption (host_id, team_id, required) VALUES `+values+`
		ON DUPLICATE KEY UPDATE
			client_error = IF(team_id <=> VALUES(team_id), client_error, ''),
			key_stored_at = IF(team_id <=> VALUES(team_id), key_stored_at, NULL),
			key_protector_id = IF(team_id <=> VALUES(team_id), key_protector_id, ''),
			encrypted_key_sha256 = IF(team_id <=> VALUES(team_id), encrypted_key_sha256, ''),
			team_id = VALUES(team_id),
			required = VALUES(required)`, args...)
	return ctxerr.Wrap(ctx, err, "require the hosts to encrypt")
}

func (ds *Datastore) openframeLiftDiskEncryption(ctx context.Context, hosts []openframeDiskEncryptionHost) error {
	ids := make([]uint, 0, len(hosts))
	for _, host := range hosts {
		ids = append(ids, host.ID)
	}
	stmt, args, err := sqlx.In(`UPDATE openframe_host_disk_encryption SET required = 0 WHERE host_id IN (?)`, ids)
	if err != nil {
		return ctxerr.Wrap(ctx, err, "build the lifted disk encryption requirement")
	}
	_, err = ds.writer(ctx).ExecContext(ctx, stmt, args...)
	return ctxerr.Wrap(ctx, err, "lift the disk encryption requirement")
}

// OpenframeHostDiskEncryption returns what OpenFrame asked of the host in the tenant it is in now.
func (ds *Datastore) OpenframeHostDiskEncryption(ctx context.Context, host *fleet.Host) (fleet.OpenframeDiskEncryption, error) {
	var asked fleet.OpenframeDiskEncryption
	err := sqlx.GetContext(ctx, ds.reader(ctx), &asked, `
		SELECT required, TRUE AS ever_required,
			EXISTS (SELECT 1 FROM host_disk_encryption_keys
				WHERE host_id = ? AND base64_encrypted != '' AND decryptable = 0) AS key_replaced
		FROM openframe_host_disk_encryption
		WHERE host_id = ? AND team_id <=> ?`, host.ID, host.ID, host.TeamID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fleet.OpenframeDiskEncryption{}, ctxerr.Wrap(ctx, err, "read the host's disk encryption requirement")
	}
	return asked, nil
}

// OpenframeRecordDiskEncryptionResult records what fleetd reported for the host: its error, empty when there is none,
// and that its key was stored, with the key's BitLocker Key ID. A repeated error changes nothing.
func (ds *Datastore) OpenframeRecordDiskEncryptionResult(ctx context.Context, host *fleet.Host, clientError string, keyStored bool,
	keyID fleet.OpenframeDiskEncryptionKeyID,
) error {
	return ds.withRetryTxx(ctx, func(tx sqlx.ExtContext) error {
		_, err := tx.ExecContext(ctx, `
			UPDATE openframe_host_disk_encryption
			SET client_error = ?, key_stored_at = IF(?, CURRENT_TIMESTAMP(6), key_stored_at),
				key_protector_id = IF(?, ?, key_protector_id),
				encrypted_key_sha256 = IF(?, ?, encrypted_key_sha256)
			WHERE host_id = ? AND team_id <=> ?`, clientError, keyStored,
			keyStored, keyID.ProtectorID, keyStored, keyID.EncryptedKeySHA256, host.ID, host.TeamID)
		return ctxerr.Wrap(ctx, err, "record the host's disk encryption result")
	})
}

// OpenframeDiskEncryptionKeyProtectorID returns the BitLocker Key ID fleetd sent with the host's key whose encrypted value
// has the SHA-256 encryptedKeySHA256, or "": the key may have been sent without one, or the ID may be of another key.
func (ds *Datastore) OpenframeDiskEncryptionKeyProtectorID(ctx context.Context, host *fleet.Host, encryptedKeySHA256 string) (string, error) {
	var id string
	err := sqlx.GetContext(ctx, ds.reader(ctx), &id, `
		SELECT key_protector_id FROM openframe_host_disk_encryption
		WHERE host_id = ? AND team_id <=> ? AND encrypted_key_sha256 = ? AND encrypted_key_sha256 != ''`,
		host.ID, host.TeamID, encryptedKeySHA256)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, ctxerr.Wrap(ctx, err, "read the BitLocker Key ID of the host's key")
}

// openframeClearDiskEncryptionResults follows upstream where it deletes the hosts' key rows: the disk may be another one
// by then. fleetd of a required host sends a new key.
func openframeClearDiskEncryptionResults(ctx context.Context, tx sqlx.ExtContext, hostIDs []uint) error {
	if !openframeWindowsDiskEncryptionEnabled(ctx) || len(hostIDs) == 0 {
		return nil
	}
	stmt, args, err := sqlx.In(`UPDATE openframe_host_disk_encryption
		SET client_error = '', key_stored_at = NULL, key_protector_id = '', encrypted_key_sha256 = ''
		WHERE host_id IN (?)`, hostIDs)
	if err != nil {
		return ctxerr.Wrap(ctx, err, "build the cleared disk encryption results")
	}
	_, err = tx.ExecContext(ctx, stmt, args...)
	return ctxerr.Wrap(ctx, err, "clear the disk encryption results")
}

// openframeLiftDiskEncryptionOnTeamChange lifts the requirement of the tenant the hosts left, which keeps the row: its
// consumers see the requirement end. The tenant the hosts join has asked nothing yet.
func openframeLiftDiskEncryptionOnTeamChange(ctx context.Context, tx sqlx.ExtContext, hostIDs []uint, teamID *uint) error {
	if !openframeWindowsDiskEncryptionEnabled(ctx) || len(hostIDs) == 0 {
		return nil
	}
	stmt, args, err := sqlx.In(`
		UPDATE openframe_host_disk_encryption
		SET required = 0, client_error = '', key_stored_at = NULL, key_protector_id = '', encrypted_key_sha256 = ''
		WHERE host_id IN (?) AND NOT (team_id <=> ?)`, hostIDs, teamID)
	if err != nil {
		return ctxerr.Wrap(ctx, err, "build the requirement lifted on team change")
	}
	_, err = tx.ExecContext(ctx, stmt, args...)
	return ctxerr.Wrap(ctx, err, "lift the requirement on team change")
}

// openframeArchivedKeyBySerial says whether upstream may look an archived key up by serial: not in OpenFrame mode and
// not for a request pinned to a tenant, where the serial can be another tenant's machine.
func openframeArchivedKeyBySerial(ctx context.Context) bool {
	if openframeWindowsDiskEncryptionEnabled(ctx) {
		return false
	}
	_, pinned := fleet.OpenframeTeamID(ctx)
	return !pinned
}

// openframeDiskEncryptionConfig replaces the team's setting with the host's own requirement in OpenFrame mode. A
// startup PIN is never required there.
func (ds *Datastore) openframeDiskEncryptionConfig(ctx context.Context, host *fleet.Host) (fleet.DiskEncryptionConfig, error) {
	if !openframeWindowsDiskEncryptionEnabled(ctx) {
		return ds.GetConfigEnableDiskEncryption(ctx, host.TeamID)
	}
	asked, err := ds.OpenframeHostDiskEncryption(ctx, host)
	if err != nil {
		return fleet.DiskEncryptionConfig{}, err
	}
	return fleet.DiskEncryptionConfig{Enabled: asked.Required}, nil
}

// <<< OPENFRAME(windows-disk-encryption)
