// >>> OPENFRAME(windows-profile-hosts): tenant-scoped recipients and status for Windows profiles.
package mysql

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxdb"
	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/fleet"
	common_mysql "github.com/fleetdm/fleet/v4/server/platform/mysql"
	"github.com/jmoiron/sqlx"
)

const openframeWindowsProfileBatchSize = 1000
const staleWindowsProfileAssignmentGeneration = "Windows profile assignment generation is stale"

// Restrict the Free path to profiles without Premium targeting, variables or OS update settings.
const openframeDirectWindowsProfileFilter = `
	AND NOT EXISTS (SELECT 1 FROM mdm_configuration_profile_labels l WHERE l.windows_profile_uuid = p.profile_uuid)
	AND NOT EXISTS (SELECT 1 FROM mdm_configuration_profile_variables v WHERE v.windows_profile_uuid = p.profile_uuid)
	AND NOT EXISTS (SELECT 1 FROM mdm_configuration_profile_update_settings u WHERE u.windows_profile_uuid = p.profile_uuid)`

const openframeWindowsProfileEnrollmentJoin = `
	JOIN host_mdm m ON m.host_id = h.id AND m.enrolled = 1 AND m.is_server = 0`

const openframeWindowsProfileHostEligibility = `
	AND h.platform = 'windows'
	AND EXISTS (SELECT 1 FROM mdm_windows_enrollments e WHERE e.host_uuid = h.uuid AND e.team_id = h.team_id)
	AND NOT EXISTS (SELECT 1 FROM hosts other WHERE other.uuid = h.uuid AND other.id <> h.id)`

func openframeWindowsProfileTeam(ctx context.Context) (uint, error) {
	teamID, ok := fleet.OpenframeTeamID(ctx)
	if !ok || teamID == 0 {
		return 0, fleet.NewAuthRequiredError("missing tenant")
	}
	return teamID, nil
}

func (ds *Datastore) OpenframeCreateWindowsProfile(ctx context.Context, profile fleet.MDMWindowsConfigProfile, hostIDs []uint) (*fleet.MDMWindowsConfigProfile, error) {
	teamID, err := openframeWindowsProfileTeam(ctx)
	if err != nil {
		return nil, err
	}
	profile.TeamID = &teamID
	return ds.newMDMWindowsConfigProfileWithAssignments(ctx, profile, nil, &hostIDs)
}

func claimOpenframeWindowsProfileIdentity(ctx context.Context, tx sqlx.ExtContext, profileUUID string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO openframe_windows_profile_identities (profile_uuid) VALUES (?)`, profileUUID)
	if IsDuplicate(err) {
		return alreadyExists("MDMWindowsConfigProfile", "")
	}
	return ctxerr.Wrap(ctx, err, "claiming Windows profile UUID")
}

func retainOpenframeWindowsProfileIdentity(ctx context.Context, tx sqlx.ExtContext, profileUUID string) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO openframe_windows_profile_identities (profile_uuid) VALUES (?)
		ON DUPLICATE KEY UPDATE profile_uuid = openframe_windows_profile_identities.profile_uuid`, profileUUID)
	return ctxerr.Wrap(ctx, err, "retaining deleted Windows profile UUID")
}

func (ds *Datastore) OpenframeListWindowsProfiles(ctx context.Context) ([]fleet.MDMWindowsConfigProfile, error) {
	teamID, err := openframeWindowsProfileTeam(ctx)
	if err != nil {
		return nil, err
	}
	profiles := []fleet.MDMWindowsConfigProfile{}
	err = sqlx.SelectContext(ctx, ds.writer(ctx), &profiles, `
		SELECT p.profile_uuid, p.name FROM mdm_windows_configuration_profiles p
		WHERE p.team_id = ?`+openframeDirectWindowsProfileFilter+` ORDER BY p.name, p.profile_uuid`, teamID)
	return profiles, ctxerr.Wrap(ctx, err)
}

func (ds *Datastore) OpenframeReplaceWindowsProfileHosts(ctx context.Context, profileUUID string, hostIDs []uint, assignmentGeneration int64) error {
	teamID, err := openframeWindowsProfileTeam(ctx)
	if err != nil {
		return err
	}
	return ds.withRetryTxx(ctx, func(tx sqlx.ExtContext) error {
		currentGeneration, err := lockOpenframeWindowsProfile(ctx, tx, teamID, profileUUID)
		if err != nil {
			return err
		}
		if assignmentGeneration < currentGeneration {
			return &fleet.ConflictError{Message: staleWindowsProfileAssignmentGeneration}
		}
		if assignmentGeneration > 0 && assignmentGeneration == currentGeneration {
			return nil
		}
		var previous []uint
		if err := sqlx.SelectContext(ctx, tx, &previous, `
			SELECT host_id FROM openframe_windows_profile_hosts
			WHERE profile_uuid = ? ORDER BY host_id FOR UPDATE`, profileUUID); err != nil {
			return ctxerr.Wrap(ctx, err, "loading existing Windows profile recipients")
		}
		recipients, err := lockEligibleOpenframeWindowsProfileHostIDs(ctx, tx, teamID, hostIDs)
		if err != nil {
			return err
		}
		if !slices.Equal(previous, recipients) {
			if err := replaceOpenframeWindowsProfileRecipients(ctx, tx, teamID, profileUUID, previous, recipients); err != nil {
				return err
			}
		}
		if err := cancelStaleOpenframeWindowsProfileCommands(ctx, tx, teamID, profileUUID); err != nil {
			return err
		}
		// A recently re-added host can still have a pending install whose queue entry
		// was dropped when it was removed. Reset that request so reconcile resends it.
		_, err = tx.ExecContext(ctx, `
			UPDATE host_mdm_windows_profiles s
			JOIN openframe_windows_profile_hosts a ON a.profile_uuid = s.profile_uuid AND a.host_id = s.host_id
			SET s.status = NULL
			WHERE s.team_id = ? AND s.profile_uuid = ? AND s.operation_type = 'install' AND s.status = 'pending'
				AND NOT EXISTS (
					SELECT 1 FROM mdm_windows_enrollments e
					JOIN windows_mdm_command_queue q ON q.enrollment_id = e.id AND q.command_uuid = s.command_uuid
					WHERE e.host_uuid = s.host_uuid AND e.team_id = s.team_id)`, teamID, profileUUID)
		if err != nil {
			return ctxerr.Wrap(ctx, err, "resetting cancelled Windows profile installations")
		}
		if assignmentGeneration > currentGeneration {
			return updateOpenframeWindowsProfileAssignmentGeneration(ctx, tx, teamID, profileUUID, assignmentGeneration)
		}
		return nil
	})
}

func updateOpenframeWindowsProfileAssignmentGeneration(ctx context.Context, tx sqlx.ExtContext, teamID uint, profileUUID string, assignmentGeneration int64) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE mdm_windows_configuration_profiles SET assignment_generation = ?
		WHERE team_id = ? AND profile_uuid = ?`, assignmentGeneration, teamID, profileUUID)
	return ctxerr.Wrap(ctx, err, "advancing Windows profile assignment generation")
}

func lockOpenframeWindowsProfile(ctx context.Context, tx sqlx.ExtContext, teamID uint, profileUUID string) (int64, error) {
	var assignmentGeneration int64
	err := sqlx.GetContext(ctx, tx, &assignmentGeneration, `
		SELECT p.assignment_generation FROM mdm_windows_configuration_profiles p
		WHERE p.team_id = ? AND p.profile_uuid = ?`+openframeDirectWindowsProfileFilter+` FOR UPDATE`, teamID, profileUUID)
	if err == sql.ErrNoRows {
		return 0, ctxerr.Wrap(ctx, notFound("MDMWindowsProfile").WithName(profileUUID))
	}
	return assignmentGeneration, ctxerr.Wrap(ctx, err)
}

func lockEligibleOpenframeWindowsProfileHostIDs(ctx context.Context, tx sqlx.ExtContext, teamID uint, hostIDs []uint) ([]uint, error) {

	sortedIDs := slices.Clone(hostIDs)
	slices.Sort(sortedIDs)
	var recipients []uint
	err := common_mysql.BatchProcessSimple(slices.Compact(sortedIDs), openframeWindowsProfileBatchSize, func(batch []uint) error {
		stmt, args, err := sqlx.In(`
			SELECT id FROM hosts WHERE team_id = ? AND platform = 'windows' AND id IN (?)
			ORDER BY id FOR UPDATE`, teamID, batch)
		if err != nil {
			return err
		}
		var ids []uint
		if err := sqlx.SelectContext(ctx, tx, &ids, stmt, args...); err != nil {
			return ctxerr.Wrap(ctx, err, "loading eligible Windows profile recipients")
		}
		recipients = append(recipients, ids...)
		return nil
	})
	return recipients, err
}

func replaceOpenframeWindowsProfileRecipients(ctx context.Context, tx sqlx.ExtContext, teamID uint, profileUUID string, previous, recipients []uint) error {
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM openframe_windows_profile_hosts WHERE profile_uuid = ?`, profileUUID); err != nil {
		return ctxerr.Wrap(ctx, err, "clearing Windows profile recipients")
	}
	if err := insertOpenframeWindowsProfileHosts(ctx, tx, teamID, profileUUID, recipients); err != nil {
		return err
	}
	added := make([]uint, 0)
	for _, id := range recipients {
		if _, hadAssignment := slices.BinarySearch(previous, id); !hadAssignment {
			added = append(added, id)
		}
	}
	return resetOpenframeWindowsProfileRemovals(ctx, tx, teamID, profileUUID, added)
}

func insertOpenframeWindowsProfileHosts(ctx context.Context, tx sqlx.ExtContext, teamID uint, profileUUID string, hostIDs []uint) error {

	sortedIDs := slices.Clone(hostIDs)
	slices.Sort(sortedIDs)
	return common_mysql.BatchProcessSimple(slices.Compact(sortedIDs), openframeWindowsProfileBatchSize, func(batch []uint) error {
		stmt, args, err := sqlx.In(`
			INSERT INTO openframe_windows_profile_hosts (profile_uuid, host_id)
			SELECT ?, id FROM hosts WHERE team_id = ? AND platform = 'windows' AND id IN (?)
			ORDER BY id FOR UPDATE`, profileUUID, teamID, batch)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, stmt, args...)
		return ctxerr.Wrap(ctx, err, "inserting Windows profile recipients")
	})
}

// resetOpenframeWindowsProfileRemovals invalidates queued deletes built before a new assignment
// could protect their settings. The next reconcile uses the new set of applicable profiles.
func resetOpenframeWindowsProfileRemovals(ctx context.Context, tx sqlx.ExtContext, teamID uint, profileUUID string, added []uint) error {

	return common_mysql.BatchProcessSimple(added, openframeWindowsProfileBatchSize, func(hostIDs []uint) error {
		const joins = `
			JOIN mdm_windows_enrollments e ON e.id = q.enrollment_id AND e.team_id = ?
			JOIN host_mdm_windows_profiles s ON s.command_uuid = q.command_uuid
				AND s.host_uuid = e.host_uuid AND s.team_id = e.team_id
			JOIN openframe_windows_profile_hosts a ON a.host_id = s.host_id AND a.profile_uuid = ?`
		const where = ` WHERE q.acked_at IS NULL AND s.operation_type = 'remove' AND a.host_id IN (?)`
		for _, statement := range []string{
			`UPDATE windows_mdm_command_queue q` + joins + ` SET s.status = NULL` + where,
			`DELETE q FROM windows_mdm_command_queue q` + joins + where,
		} {
			stmt, args, err := sqlx.In(statement, teamID, profileUUID, hostIDs)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, stmt, args...); err != nil {
				return ctxerr.Wrap(ctx, err, "invalidating outdated Windows profile removals")
			}
		}
		return nil
	})
}

func cleanupOpenframeWindowsProfileHostsOnTeamChange(ctx context.Context, tx sqlx.ExtContext, hostIDs []uint) error {
	stmt, args, err := sqlx.In(`
		DELETE a FROM openframe_windows_profile_hosts a
		JOIN hosts h ON h.id = a.host_id
		JOIN mdm_windows_configuration_profiles p ON p.profile_uuid = a.profile_uuid
		WHERE a.host_id IN (?) AND NOT (h.team_id <=> p.team_id)`, hostIDs)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, stmt, args...); err != nil {
		return ctxerr.Wrap(ctx, err, "clearing Windows profile assignments after host transfer")
	}
	return cleanupOpenframeWindowsProfileHostDelivery(ctx, tx, hostIDs, true)
}

func cleanupOpenframeWindowsProfileHostDelivery(ctx context.Context, tx sqlx.ExtContext, hostIDs []uint, onTransfer bool) error {
	fence := `s.host_id IN (?)`
	if onTransfer {
		fence += ` AND NOT (s.team_id <=> h.team_id)`
	}
	stmt, args, err := sqlx.In(`
		DELETE q FROM windows_mdm_command_queue q
		JOIN mdm_windows_enrollments e ON e.id = q.enrollment_id
		JOIN host_mdm_windows_profiles s ON s.host_uuid = e.host_uuid AND s.team_id = e.team_id AND s.command_uuid = q.command_uuid
		JOIN hosts h ON h.id = s.host_id
		WHERE q.acked_at IS NULL AND `+fence, hostIDs)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, stmt, args...); err != nil {
		return ctxerr.Wrap(ctx, err, "clearing Windows profile commands")
	}
	stmt, args, err = sqlx.In(`
		DELETE s FROM host_mdm_windows_profiles s
		JOIN hosts h ON h.id = s.host_id
		WHERE `+fence, hostIDs)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, stmt, args...)
	return ctxerr.Wrap(ctx, err, "clearing Windows profile statuses")
}

// cancelStaleOpenframeWindowsProfileCommands drops only unacknowledged, now-inapplicable commands
// for the profile's own enrollments. Keep its status rows for the normal removal reconcile.
func cancelStaleOpenframeWindowsProfileCommands(ctx context.Context, tx sqlx.ExtContext, teamID uint, profileUUID string) error {
	_, err := tx.ExecContext(ctx, `
		DELETE q FROM windows_mdm_command_queue q
		JOIN mdm_windows_enrollments e ON e.id = q.enrollment_id AND e.team_id = ?
		JOIN host_mdm_windows_profiles s ON s.command_uuid = q.command_uuid
			AND s.host_uuid = e.host_uuid AND s.team_id = e.team_id
		LEFT JOIN openframe_windows_profile_hosts a ON a.profile_uuid = s.profile_uuid AND a.host_id = s.host_id
		WHERE s.profile_uuid = ? AND q.acked_at IS NULL
			AND ((s.operation_type = 'install' AND a.host_id IS NULL) OR
				(s.operation_type = 'remove' AND a.host_id IS NOT NULL))`, teamID, profileUUID)
	return ctxerr.Wrap(ctx, err, "cancelling outdated Windows profile deliveries")
}

func loadOpenframeWindowsProfileHosts(ctx context.Context, tx common_mysql.DBReadTx, profiles []*fleet.WindowsProfileForReconcile, hostIDs []uint) error {
	for _, profile := range profiles {
		profile.RequireTargetHosts = true
	}
	if len(profiles) == 0 || len(hostIDs) == 0 {
		return nil
	}
	stmt, args, err := sqlx.In(`
		SELECT a.profile_uuid, a.host_id
		FROM openframe_windows_profile_hosts a
		JOIN hosts h ON h.id = a.host_id
		JOIN mdm_windows_configuration_profiles p ON p.profile_uuid = a.profile_uuid AND p.team_id = h.team_id
		WHERE a.host_id IN (?)`, hostIDs)
	if err != nil {
		return err
	}
	var rows []struct {
		ProfileUUID string `db:"profile_uuid"`
		HostID      uint   `db:"host_id"`
	}
	if err := sqlx.SelectContext(ctx, tx, &rows, stmt, args...); err != nil {
		return ctxerr.Wrap(ctx, err, "loading Windows profile recipients")
	}
	byUUID := make(map[string]*fleet.WindowsProfileForReconcile, len(profiles))
	for _, profile := range profiles {
		byUUID[profile.ProfileUUID] = profile
	}
	for _, row := range rows {
		if profile := byUUID[row.ProfileUUID]; profile != nil {
			if profile.TargetHostIDs == nil {
				profile.TargetHostIDs = make(map[uint]struct{})
			}
			profile.TargetHostIDs[row.HostID] = struct{}{}
		}
	}
	return nil
}

func (ds *Datastore) OpenframeListWindowsProfileStatus(ctx context.Context, profileUUID string) ([]fleet.OpenframeWindowsProfileHostStatus, error) {
	teamID, err := openframeWindowsProfileTeam(ctx)
	if err != nil {
		return nil, err
	}
	statuses := []fleet.OpenframeWindowsProfileHostStatus{}
	err = ds.withRetryTxx(ctx, func(tx sqlx.ExtContext) error {
		if _, err := lockOpenframeWindowsProfile(ctx, tx, teamID, profileUUID); err != nil {
			return err
		}
		return sqlx.SelectContext(ctx, tx, &statuses, `
			SELECT h.id AS host_id, h.uuid AS host_uuid,
				COALESCE(s.status, 'pending') AS status,
				CASE WHEN s.status = 'failed' THEN COALESCE(s.detail, '') ELSE '' END AS detail
			FROM openframe_windows_profile_hosts a
			JOIN hosts h ON h.id = a.host_id AND h.team_id = ?`+openframeWindowsProfileEnrollmentJoin+`
			LEFT JOIN host_mdm_windows_profiles s ON s.profile_uuid = a.profile_uuid
				AND s.host_uuid = h.uuid AND s.host_id = h.id AND s.team_id = h.team_id
				AND s.operation_type = 'install'
			WHERE a.profile_uuid = ?`+openframeWindowsProfileHostEligibility+` ORDER BY h.id`, teamID, profileUUID)
	})
	return statuses, ctxerr.Wrap(ctx, err)
}

func (ds *Datastore) OpenframeCountEnrolledWindowsProfileHosts(ctx context.Context, hostIDs []uint, includeHostIDs bool) (fleet.OpenframeWindowsProfileEnrollment, error) {
	var enrollment fleet.OpenframeWindowsProfileEnrollment
	selectFields := "COUNT(*)"
	if includeHostIDs {
		selectFields = "h.id"
		enrollment.HostIDs = []uint{}
	}
	teamID, err := openframeWindowsProfileTeam(ctx)
	if err != nil || len(hostIDs) == 0 {
		return enrollment, err
	}
	ids := slices.Clone(hostIDs)
	slices.Sort(ids)
	ids = slices.Compact(ids)

	// Each batch uses the same primary snapshot so a move or enrollment cannot skew the total.
	ctx = ctxdb.RequirePrimary(ctx, true)
	err = ds.withReadTx(ctx, func(tx common_mysql.DBReadTx) error {

		return common_mysql.BatchProcessSimple(ids, openframeWindowsProfileBatchSize, func(batch []uint) error {
			stmt, args, err := sqlx.In("SELECT "+selectFields+` FROM hosts h`+openframeWindowsProfileEnrollmentJoin+
				` WHERE h.team_id = ? AND h.id IN (?)`+openframeWindowsProfileHostEligibility, teamID, batch)
			if err != nil {
				return err
			}
			if includeHostIDs {
				var eligible []uint
				if err := sqlx.SelectContext(ctx, tx, &eligible, stmt, args...); err != nil {
					return ctxerr.Wrap(ctx, err, "listing eligible Windows profile hosts")
				}
				enrollment.HostIDs = append(enrollment.HostIDs, eligible...)
				return nil
			}
			var batchCount uint
			if err := sqlx.GetContext(ctx, tx, &batchCount, stmt, args...); err != nil {
				return ctxerr.Wrap(ctx, err, "counting eligible Windows profile hosts")
			}
			enrollment.Count += batchCount
			return nil
		})
	})
	if err != nil {
		return fleet.OpenframeWindowsProfileEnrollment{}, err
	}
	if includeHostIDs {
		slices.Sort(enrollment.HostIDs)
		enrollment.Count = uint(len(enrollment.HostIDs))
	}
	return enrollment, nil
}

func (ds *Datastore) OpenframeResendWindowsProfile(ctx context.Context, profileUUID string, hostID uint) error {
	teamID, err := openframeWindowsProfileTeam(ctx)
	if err != nil {
		return err
	}
	return ds.withRetryTxx(ctx, func(tx sqlx.ExtContext) error {
		if _, err := lockOpenframeWindowsProfile(ctx, tx, teamID, profileUUID); err != nil {
			return err
		}
		var hostUUID string
		err := sqlx.GetContext(ctx, tx, &hostUUID, `
			SELECT h.uuid FROM hosts h
			JOIN openframe_windows_profile_hosts a ON a.host_id = h.id AND a.profile_uuid = ?
			JOIN host_mdm m ON m.host_id = h.id AND m.enrolled = 1 AND m.is_server = 0
			WHERE h.id = ? AND h.team_id = ? AND h.platform = 'windows'
				AND EXISTS (SELECT 1 FROM mdm_windows_enrollments e WHERE e.host_uuid = h.uuid AND e.team_id = h.team_id)
				AND NOT EXISTS (SELECT 1 FROM hosts other WHERE other.uuid = h.uuid AND other.id <> h.id)
			FOR UPDATE`, profileUUID, hostID, teamID)
		if err == sql.ErrNoRows {
			return ctxerr.Wrap(ctx, notFound("Host").WithID(hostID))
		}
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `
			UPDATE host_mdm_windows_profiles SET status = NULL, detail = '', retries = 0
			WHERE profile_uuid = ? AND host_uuid = ? AND team_id = ? AND host_id = ?
				AND operation_type = 'install' AND status = 'failed'`, profileUUID, hostUUID, teamID, hostID)
		if err != nil {
			return err
		}
		count, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return fleet.NewInvalidArgumentError("status", "only a failed profile can be retried").WithStatus(http.StatusConflict)
		}
		return nil
	})
}

// resendOpenframeWindowsMDMCommand handles Windows' Add-already-exists fallback using its exact queue entry.
func (ds *Datastore) resendOpenframeWindowsMDMCommand(ctx context.Context, deviceID string, newCmd, oldCmd *fleet.MDMWindowsCommand) error {
	fence, fenceArgs := openframeWindowsEnrollmentFence(ctx)
	args := append([]any{oldCmd.CommandUUID, deviceID}, fenceArgs...)
	return ds.withRetryTxx(ctx, func(tx sqlx.ExtContext) error {
		var enrollmentID uint
		err := sqlx.GetContext(ctx, tx, &enrollmentID, `
			SELECT e.id FROM mdm_windows_enrollments e
			JOIN windows_mdm_command_queue q ON q.enrollment_id = e.id AND q.command_uuid = ? AND q.acked_at IS NULL
			LEFT JOIN host_mdm_windows_profiles s ON s.host_uuid = e.host_uuid AND s.team_id = e.team_id AND s.command_uuid = q.command_uuid
			LEFT JOIN openframe_windows_profile_hosts a ON a.profile_uuid = s.profile_uuid AND a.host_id = s.host_id
			LEFT JOIN hosts h ON h.id = a.host_id AND h.team_id = e.team_id AND h.uuid = e.host_uuid
			WHERE e.mdm_device_id = ?`+fence+`
				AND e.id = (SELECT latest.id FROM mdm_windows_enrollments latest
					WHERE latest.mdm_device_id = e.mdm_device_id AND latest.team_id = e.team_id
					ORDER BY latest.created_at DESC, latest.id DESC LIMIT 1)
				AND (s.profile_uuid IS NULL OR (h.id IS NOT NULL AND s.operation_type = 'install'
					AND NOT EXISTS (SELECT 1 FROM hosts other WHERE other.uuid = h.uuid AND other.id <> h.id)))
			ORDER BY e.created_at DESC, e.id DESC LIMIT 1 FOR UPDATE`, args...)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return ctxerr.Wrap(ctx, err, "locking Windows command for resend")
		}
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM windows_mdm_command_queue WHERE enrollment_id = ? AND command_uuid = ?`,
			enrollmentID, oldCmd.CommandUUID); err != nil {
			return ctxerr.Wrap(ctx, err, "replacing Windows profile command")
		}
		if err := ds.mdmWindowsInsertCommandForEnrollmentIDsDB(ctx, tx, []uint{enrollmentID}, newCmd); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE host_mdm_windows_profiles s
			JOIN mdm_windows_enrollments e ON e.id = ? AND s.host_uuid = e.host_uuid AND s.team_id = e.team_id
			SET s.command_uuid = ?, s.status = 'pending', s.detail = '' WHERE s.command_uuid = ?`,
			enrollmentID, newCmd.CommandUUID, oldCmd.CommandUUID)
		return ctxerr.Wrap(ctx, err, "tracking resent Windows profile command")
	})
}

type openframeWindowsProfileRecipient struct {
	HostID       uint   `db:"host_id"`
	HostUUID     string `db:"host_uuid"`
	TeamID       uint   `db:"team_id"`
	EnrollmentID uint   `db:"enrollment_id"`
}

// lockOpenframeWindowsProfileRecipients rechecks current assignment and ownership on the writer.
// The profile and host locks serialize with assignment changes and host moves, even when the cron
// or an enrollment session starts from an older snapshot.
func lockOpenframeWindowsProfileRecipients(ctx context.Context, tx sqlx.ExtContext, profileUUID string, hostUUIDs []string, operation fleet.MDMOperationType) ([]openframeWindowsProfileRecipient, error) {
	stmt, args, err := sqlx.In(`
		SELECT h.id AS host_id, h.uuid AS host_uuid, h.team_id, e.id AS enrollment_id
		FROM hosts h
		JOIN mdm_windows_enrollments e ON e.host_uuid = h.uuid AND e.team_id = h.team_id
		JOIN host_mdm m ON m.host_id = h.id AND m.enrolled = 1 AND m.is_server = 0
		LEFT JOIN mdm_windows_configuration_profiles p ON p.profile_uuid = ? AND p.team_id = h.team_id
		LEFT JOIN mdm_windows_configuration_profiles_pending_delete d ON d.profile_uuid = ? AND d.team_id = h.team_id
		LEFT JOIN openframe_windows_profile_hosts a ON a.profile_uuid = p.profile_uuid AND a.host_id = h.id
		LEFT JOIN host_mdm_windows_profiles s ON s.profile_uuid = ? AND s.host_uuid = h.uuid
			AND s.host_id = h.id AND s.team_id = h.team_id
		WHERE h.uuid IN (?) AND h.platform = 'windows'
			AND e.id = (SELECT MAX(latest.id) FROM mdm_windows_enrollments latest
				WHERE latest.host_uuid = h.uuid AND latest.team_id = h.team_id)
			AND NOT EXISTS (SELECT 1 FROM hosts other WHERE other.uuid = h.uuid AND other.id <> h.id)
			AND ((? = 'install' AND p.profile_uuid IS NOT NULL AND a.host_id IS NOT NULL
					AND (s.profile_uuid IS NULL OR NOT (s.checksum <=> p.checksum) OR s.status IS NULL OR
						(s.operation_type = 'remove' AND s.status NOT IN ('verifying', 'verified')) OR
						(s.secrets_updated_at < p.secrets_updated_at))) OR
				(? = 'remove' AND (p.profile_uuid IS NOT NULL OR d.profile_uuid IS NOT NULL)
					AND a.host_id IS NULL AND s.host_id IS NOT NULL
					AND (s.operation_type <> 'remove' OR s.status IS NULL)))
		ORDER BY h.id FOR UPDATE`, profileUUID, profileUUID, profileUUID, hostUUIDs, operation, operation)
	if err != nil {
		return nil, err
	}
	var recipients []openframeWindowsProfileRecipient
	if err := sqlx.SelectContext(ctx, tx, &recipients, stmt, args...); err != nil {
		return nil, ctxerr.Wrap(ctx, err, "locking Windows profile recipients")
	}
	return recipients, nil
}

func sharedWindowsProfileWrites(ctx context.Context, tx sqlx.ExtContext, hostUUIDs []string, byHost map[string]*fleet.MDMWindowsBulkUpsertHostProfilePayload) ([]openframeWindowsProfileRecipient, error) {
	if len(hostUUIDs) == 0 {
		return nil, nil
	}
	first := byHost[hostUUIDs[0]]
	for _, hostUUID := range hostUUIDs[1:] {
		entry := byHost[hostUUID]
		if entry.ProfileUUID != first.ProfileUUID || entry.OperationType != first.OperationType {
			return nil, errors.New("shared Windows profile delivery batch contains different operations")
		}
	}
	recipients, err := lockOpenframeWindowsProfileRecipients(ctx, tx, first.ProfileUUID, hostUUIDs, first.OperationType)
	if err != nil || len(recipients) == 0 || first.OperationType != fleet.MDMOperationTypeRemove {
		return recipients, err
	}

	hostIDs := make([]uint, 0, len(recipients))
	for _, recipient := range recipients {
		hostIDs = append(hostIDs, recipient.HostID)
	}
	stmt, args, err := sqlx.In(`
		SELECT a.host_id, a.profile_uuid FROM openframe_windows_profile_hosts a
		JOIN hosts h ON h.id = a.host_id
		JOIN mdm_windows_configuration_profiles p ON p.profile_uuid = a.profile_uuid AND p.team_id = h.team_id
		WHERE a.host_id IN (?) ORDER BY a.host_id, a.profile_uuid FOR SHARE`, hostIDs)
	if err != nil {
		return nil, err
	}
	var assigned []struct {
		HostID      uint   `db:"host_id"`
		ProfileUUID string `db:"profile_uuid"`
	}
	if err := sqlx.SelectContext(ctx, tx, &assigned, stmt, args...); err != nil {
		return nil, ctxerr.Wrap(ctx, err, "checking current Windows profile assignments before removal")
	}
	currentByHost := make(map[uint][]string, len(recipients))
	for _, profile := range assigned {
		currentByHost[profile.HostID] = append(currentByHost[profile.HostID], profile.ProfileUUID)
	}
	current := recipients[:0]
	for _, recipient := range recipients {
		expected := slices.Clone(byHost[recipient.HostUUID].DesiredProfileUUIDs)
		slices.Sort(expected)
		if slices.Equal(expected, currentByHost[recipient.HostID]) {
			current = append(current, recipient)
		}
	}
	return current, nil
}

func upsertOpenframeWindowsProfileStatuses(ctx context.Context, tx sqlx.ExtContext, recipients []openframeWindowsProfileRecipient, byHost map[string]*fleet.MDMWindowsBulkUpsertHostProfilePayload) error {
	if len(recipients) == 0 {
		return nil
	}
	const rowPlaceholders = "(?, ?, ?, ?, ?, ?, ?, ?, ?, ?),"
	args := make([]any, 0, len(recipients)*strings.Count(rowPlaceholders, "?"))
	for _, recipient := range recipients {
		p := byHost[recipient.HostUUID]
		args = append(args, p.ProfileUUID, recipient.HostUUID, recipient.HostID, recipient.TeamID,
			p.Status, p.OperationType, p.Detail, p.CommandUUID, p.ProfileName, p.Checksum)
	}
	values := strings.TrimSuffix(strings.Repeat(rowPlaceholders, len(recipients)), ",")
	_, err := tx.ExecContext(ctx, `
		INSERT INTO host_mdm_windows_profiles
			(profile_uuid, host_uuid, host_id, team_id, status, operation_type, detail, command_uuid, profile_name, checksum)
		VALUES `+values+`
		ON DUPLICATE KEY UPDATE host_id = VALUES(host_id), team_id = VALUES(team_id),
			status = VALUES(status), operation_type = VALUES(operation_type), detail = VALUES(detail),
			command_uuid = VALUES(command_uuid), profile_name = VALUES(profile_name), checksum = VALUES(checksum)`, args...)
	return ctxerr.Wrap(ctx, err, "upserting tenant-attributed Windows profile statuses")
}

func (ds *Datastore) bulkUpsertOpenframeWindowsProfileStatuses(ctx context.Context, payloads []*fleet.MDMWindowsBulkUpsertHostProfilePayload) error {

	type operation struct {
		profileUUID string
		operation   fleet.MDMOperationType
	}
	byOperation := make(map[operation]map[string]*fleet.MDMWindowsBulkUpsertHostProfilePayload)
	for _, p := range payloads {
		key := operation{p.ProfileUUID, p.OperationType}
		if byOperation[key] == nil {
			byOperation[key] = make(map[string]*fleet.MDMWindowsBulkUpsertHostProfilePayload)
		}
		byOperation[key][p.HostUUID] = p
	}
	for _, byHost := range byOperation {
		hostUUIDs := make([]string, 0, len(byHost))
		for hostUUID := range byHost {
			hostUUIDs = append(hostUUIDs, hostUUID)
		}
		err := common_mysql.BatchProcessSimple(hostUUIDs, openframeWindowsProfileBatchSize, func(batch []string) error {
			return ds.withRetryTxx(ctx, func(tx sqlx.ExtContext) error {
				recipients, err := sharedWindowsProfileWrites(ctx, tx, batch, byHost)
				if err != nil {
					return err
				}
				return upsertOpenframeWindowsProfileStatuses(ctx, tx, recipients, byHost)
			})
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func deleteUnassignedOpenframeWindowsProfileStatuses(ctx context.Context, tx sqlx.ExtContext, profiles []*fleet.MDMWindowsProfilePayload) error {

	return common_mysql.BatchProcessSimple(profiles, openframeWindowsProfileBatchSize, func(batch []*fleet.MDMWindowsProfilePayload) error {
		const rowPlaceholders = "(?, ?, ?),"
		args := make([]any, 0, len(batch)*strings.Count(rowPlaceholders, "?"))
		for _, p := range batch {
			args = append(args, p.ProfileUUID, p.HostUUID, p.CommandUUID)
		}
		values := strings.TrimSuffix(strings.Repeat(rowPlaceholders, len(batch)), ",")
		_, err := tx.ExecContext(ctx, `
			DELETE s FROM host_mdm_windows_profiles s
			JOIN hosts h ON h.id = s.host_id AND h.team_id = s.team_id AND h.uuid = s.host_uuid
			LEFT JOIN openframe_windows_profile_hosts a ON a.profile_uuid = s.profile_uuid AND a.host_id = s.host_id
			WHERE a.host_id IS NULL AND (s.profile_uuid, s.host_uuid, s.command_uuid) IN (`+values+`)`, args...)
		return ctxerr.Wrap(ctx, err, "retiring Windows profiles that need no remove command")
	})
}

// <<< OPENFRAME(windows-profile-hosts)
