// >>> OPENFRAME(macos-enrollment): MDM facts of every Mac and the tenants of Apple enrollments — openframe/docs/macos-enrollment.md

package mysql

import (
	"context"
	"strings"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/jmoiron/sqlx"
)

const openframeMacOSMDMCheckInMinutes = 15

func (ds *Datastore) OpenframeRecordMacOSHostMDM(ctx context.Context, hostID uint) error {
	return openframeRecordMacOSHostsMDM(ctx, ds.writer(ctx), "", hostID)
}

// openframeRecordMacOSHostsMDM copies the MDM enrollment of the Macs among the hosts from host_mdm, with their team.
// enrolledIn names the MDM of enrolled ones when the caller knows it: upstream's enrollment leaves the one host_mdm had.
func openframeRecordMacOSHostsMDM(ctx context.Context, q sqlx.ExtContext, enrolledIn string, hostIDs ...uint) error {
	if !openframeSharedMode(ctx) || len(hostIDs) == 0 {
		return nil
	}
	stmt, args, err := sqlx.In(`
		INSERT INTO openframe_host_mdm (host_id, team_id, mdm_enrolled, mdm_name)
		SELECT h.id, h.team_id, hm.enrolled, IF(hm.enrolled, COALESCE(NULLIF(?, ''), mdms.name, ''), '')
		FROM hosts h
		JOIN host_mdm hm ON hm.host_id = h.id
		LEFT JOIN mobile_device_management_solutions mdms ON mdms.id = hm.mdm_id
		WHERE h.id IN (?) AND h.platform = 'darwin'
		ON DUPLICATE KEY UPDATE
			team_id = VALUES(team_id),
			mdm_enrolled = VALUES(mdm_enrolled),
			mdm_name = VALUES(mdm_name)`, enrolledIn, hostIDs)
	if err != nil {
		return ctxerr.Wrap(ctx, err, "build the Macs' MDM enrollment")
	}
	_, err = q.ExecContext(ctx, stmt, args...)
	return ctxerr.Wrap(ctx, err, "record the Macs' MDM enrollment")
}

func (ds *Datastore) OpenframeRecordMacOSMDMCheckIn(ctx context.Context, hostUUID string) error {
	if !openframeSharedMode(ctx) || hostUUID == "" {
		return nil
	}
	_, err := ds.writer(ctx).ExecContext(ctx, `
		INSERT INTO openframe_host_mdm (host_id, team_id, last_mdm_checkin_at)
		SELECT h.id, h.team_id, CURRENT_TIMESTAMP(6)
		FROM hosts h
		JOIN nano_enrollments ne ON ne.id = h.uuid
		JOIN nano_devices nd ON nd.id = ne.device_id AND nd.enroll_team_id = h.team_id
		WHERE h.uuid = ? AND h.platform = 'darwin'
		ON DUPLICATE KEY UPDATE
			team_id = VALUES(team_id),
			last_mdm_checkin_at = IF(
				last_mdm_checkin_at IS NULL OR last_mdm_checkin_at <= VALUES(last_mdm_checkin_at) - INTERVAL ? MINUTE,
				VALUES(last_mdm_checkin_at), last_mdm_checkin_at)`,
		hostUUID, openframeMacOSMDMCheckInMinutes)
	return ctxerr.Wrap(ctx, err, "record the Mac's MDM check-in")
}

func (ds *Datastore) OpenframeAppleEnrollmentTeams(ctx context.Context, hostUUIDs []string) (map[string]uint, error) {
	teams := make(map[string]uint, len(hostUUIDs))
	if len(hostUUIDs) == 0 {
		return teams, nil
	}
	stmt, args, err := sqlx.In(`
		SELECT ne.id, nd.enroll_team_id
		FROM nano_enrollments ne
		JOIN nano_devices nd ON nd.id = ne.device_id
		WHERE ne.id IN (?) AND nd.enroll_team_id IS NOT NULL`, hostUUIDs)
	if err != nil {
		return nil, ctxerr.Wrap(ctx, err, "build the Apple enrollments' tenants")
	}
	var rows []struct {
		ID     string `db:"id"`
		TeamID uint   `db:"enroll_team_id"`
	}
	if err := sqlx.SelectContext(ctx, ds.reader(ctx), &rows, stmt, args...); err != nil {
		return nil, ctxerr.Wrap(ctx, err, "load the Apple enrollments' tenants")
	}
	for _, row := range rows {
		teams[row.ID] = row.TeamID
	}
	return teams, nil
}

const (
	openframeAppleReconcileDeviceJoin = `ON nd.id = ne.device_id`
	// openframeAppleDeviceOfOneHost holds for a host h and its device nd when what is sent to the device reaches that host only.
	openframeAppleDeviceOfOneHost = `nd.enroll_team_id = h.team_id
			AND NOT EXISTS (SELECT 1 FROM hosts oh WHERE oh.uuid = h.uuid AND oh.id <> h.id)`
)

// openframeAppleReconcileHostsStmt keeps the Apple profile and declaration reconcilers, in shared mode, on hosts whose
// device enrolled into their own tenant and whose uuid no other host has: commands and profile statuses are keyed by
// the uuid alone.
func openframeAppleReconcileHostsStmt(ctx context.Context, stmt string) (string, error) {
	if !openframeSharedMode(ctx) {
		return stmt, nil
	}
	if strings.Count(stmt, openframeAppleReconcileDeviceJoin) != 1 {
		return "", ctxerr.New(ctx, "the Apple reconcile host query changed: re-apply the tenant fence")
	}
	return strings.Replace(stmt, openframeAppleReconcileDeviceJoin, openframeAppleReconcileDeviceJoin+`
			AND `+openframeAppleDeviceOfOneHost, 1), nil
}

// <<< OPENFRAME(macos-enrollment)
