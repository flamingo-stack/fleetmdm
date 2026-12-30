// >>> OPENFRAME(windows-host-mdm): MDM and BitLocker facts of every Windows host — openframe/docs/windows-host-mdm.md

package mysql

import (
	"context"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/jmoiron/sqlx"
)

const openframeWindowsMDMCheckInMinutes = 15

func (ds *Datastore) OpenframeSetHostWindowsMDM(ctx context.Context, hostID uint, mdm fleet.OpenframeHostWindowsMDM) error {
	if !openframeSharedMode(ctx) || !fleet.OpenframeHostWindowsMDMFromContext(ctx) {
		return nil
	}
	if !mdm.Enrolled {
		mdm.MDMName = ""
	}
	enrolledHere := mdm.Enrolled && mdm.MDMName == fleet.WellKnownMDMFleet
	_, err := ds.writer(ctx).ExecContext(ctx, `
		INSERT INTO openframe_host_mdm (host_id, team_id, mdm_enrolled, mdm_name, is_server, windows_edition_id)
		SELECT id, team_id, ?, ?, ?, COALESCE(?, '') FROM hosts WHERE id = ? AND platform = 'windows'
		ON DUPLICATE KEY UPDATE
			team_id = VALUES(team_id),
			mdm_enrolled = VALUES(mdm_enrolled),
			mdm_name = VALUES(mdm_name),
			is_server = COALESCE(?, is_server),
			windows_edition_id = COALESCE(?, windows_edition_id),
			enroll_error_at = IF(?, NULL, enroll_error_at),
			enroll_error = IF(?, '', enroll_error)`,
		mdm.Enrolled, mdm.MDMName, mdm.IsServer, mdm.EditionID, hostID,
		mdm.IsServer, mdm.EditionID, enrolledHere, enrolledHere)
	return ctxerr.Wrap(ctx, err, "record the host's Windows MDM enrollment")
}

func (ds *Datastore) OpenframeSetHostBitLocker(ctx context.Context, hostID uint, bitLocker fleet.OpenframeHostBitLocker) error {
	if !openframeSharedMode(ctx) || !fleet.OpenframeHostWindowsMDMFromContext(ctx) {
		return nil
	}
	_, err := ds.writer(ctx).ExecContext(ctx, `
		INSERT INTO openframe_host_mdm (host_id, team_id, bitlocker_conversion_status, bitlocker_protection_status)
		SELECT id, team_id, ?, ? FROM hosts WHERE id = ? AND platform = 'windows'
		ON DUPLICATE KEY UPDATE
			team_id = VALUES(team_id),
			bitlocker_conversion_status = VALUES(bitlocker_conversion_status),
			bitlocker_protection_status = VALUES(bitlocker_protection_status)`,
		bitLocker.ConversionStatus, bitLocker.ProtectionStatus, hostID)
	return ctxerr.Wrap(ctx, err, "record the host's BitLocker state")
}

func (ds *Datastore) OpenframeRecordWindowsMDMEnrollError(ctx context.Context, hostID uint, enrollError string) error {
	if !openframeSharedMode(ctx) {
		return nil
	}
	enrollError = fleet.OpenframeWindowsMDMEnrollError(enrollError)
	keepRefusal := fleet.OpenframeWindowsMDMRefusedByServer(enrollError)
	_, err := ds.writer(ctx).ExecContext(ctx, `
		INSERT INTO openframe_host_mdm (host_id, team_id, enroll_error, enroll_error_at)
		SELECT id, team_id, ?, CURRENT_TIMESTAMP(6) FROM hosts WHERE id = ? AND platform = 'windows'
		ON DUPLICATE KEY UPDATE
			team_id = VALUES(team_id),
			enroll_error_at = IF(enroll_error = VALUES(enroll_error) OR (? AND enroll_error LIKE ?), enroll_error_at, VALUES(enroll_error_at)),
			enroll_error = IF(? AND enroll_error LIKE ?, enroll_error, VALUES(enroll_error))`,
		enrollError, hostID, keepRefusal, fleet.OpenframeWindowsMDMRefusalPrefix+"%", keepRefusal, fleet.OpenframeWindowsMDMRefusalPrefix+"%")
	return ctxerr.Wrap(ctx, err, "record the host's Windows MDM enrollment error")
}

func (ds *Datastore) OpenframeRecordWindowsMDMCheckIn(ctx context.Context, hostUUID string) error {
	if !openframeSharedMode(ctx) || hostUUID == "" {
		return nil
	}
	teamID, pinned := fleet.OpenframeTeamID(ctx)
	if !pinned {
		return nil
	}
	_, err := ds.writer(ctx).ExecContext(ctx, `
		INSERT INTO openframe_host_mdm (host_id, team_id, last_mdm_checkin_at)
		SELECT id, team_id, CURRENT_TIMESTAMP(6) FROM hosts WHERE uuid = ? AND team_id = ? AND platform = 'windows'
		ON DUPLICATE KEY UPDATE
			team_id = VALUES(team_id),
			last_mdm_checkin_at = IF(
				last_mdm_checkin_at IS NULL OR last_mdm_checkin_at <= VALUES(last_mdm_checkin_at) - INTERVAL ? MINUTE,
				VALUES(last_mdm_checkin_at), last_mdm_checkin_at)`,
		hostUUID, teamID, openframeWindowsMDMCheckInMinutes)
	return ctxerr.Wrap(ctx, err, "record the host's Windows MDM check-in")
}

func openframeSetHostsMDMTeam(ctx context.Context, tx sqlx.ExtContext, hostIDs []uint, teamID *uint) error {
	if !openframeSharedMode(ctx) || len(hostIDs) == 0 {
		return nil
	}
	stmt, args, err := sqlx.In(`UPDATE openframe_host_mdm SET team_id = ? WHERE host_id IN (?)`, teamID, hostIDs)
	if err != nil {
		return ctxerr.Wrap(ctx, err, "build the Windows MDM facts' team")
	}
	_, err = tx.ExecContext(ctx, stmt, args...)
	return ctxerr.Wrap(ctx, err, "move the Windows MDM facts to the hosts' team")
}

func openframeDeleteHostMDM(ctx context.Context, tx sqlx.ExtContext, hostID uint) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM openframe_host_mdm WHERE host_id = ?`, hostID)
	return ctxerr.Wrap(ctx, err, "delete the Windows MDM facts of a host that is no longer Windows")
}

// <<< OPENFRAME(windows-host-mdm)
