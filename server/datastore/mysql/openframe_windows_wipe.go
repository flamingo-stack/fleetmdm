// >>> OPENFRAME(windows-wipe): a wipe reaches one device — openframe/docs/windows-wipe.md

package mysql

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/jmoiron/sqlx"
)

func openframeWindowsWipeEnabled(ctx context.Context) bool {
	return fleet.OpenframeWindowsWipeEnabled(ctx) || openframeSharedMode(ctx)
}

var (
	errOpenframeWipeNotOneDevice = fleet.NewInvalidArgumentError("host_id",
		"Can't wipe the host because its hardware UUID doesn't identify one device. Delete a duplicate host, e.g. one left from a reinstall, or disconnect the other device with this UUID from MDM in its Windows settings.")
	errOpenframeWipeNoMDM = fleet.NewInvalidArgumentError("host_id",
		"Can't wipe the host because it doesn't have MDM turned on.")
	errOpenframeWipePending = fleet.NewInvalidArgumentError("host_id",
		"Host has pending wipe request. The host will be wiped when it comes online.")
)

// openframeWindowsWipeEnrollment returns the enrollment a wipe of the host would be queued for, read before the wipe's
// transaction so that its first read there is the locking one. Zero outside OpenFrame mode.
func (ds *Datastore) openframeWindowsWipeEnrollment(ctx context.Context, host *fleet.Host) (uint, error) {
	if !openframeWindowsWipeEnabled(ctx) {
		return 0, nil
	}
	if host.UUID == "" {
		return 0, ctxerr.Wrap(ctx, errOpenframeWipeNotOneDevice)
	}
	ids, err := ds.getEnrollmentIDsByHostUUIDDB(ctx, ds.writer(ctx), []string{host.UUID})
	if err != nil {
		return 0, ctxerr.Wrap(ctx, err, "find the Windows MDM enrollment to wipe")
	}
	if len(ids) == 0 {
		return 0, ctxerr.Wrap(ctx, errOpenframeWipeNoMDM)
	}
	return slices.Max(ids), nil
}

// openframeCheckWindowsWipeTarget refuses, in OpenFrame mode, a wipe that could reach another machine, no machine, or
// the same one twice. The command is queued by hardware uuid: several hosts can share it, also of another tenant the
// machine has moved to, and so can several enrollments. Of two wipes answered in one message only one gets its result
// recorded. The enrollment is locked first, so the checks see what a concurrent wipe has queued.
func (ds *Datastore) openframeCheckWindowsWipeTarget(ctx context.Context, tx sqlx.ExtContext, host *fleet.Host, enrollmentID uint) error {
	if enrollmentID == 0 {
		return nil
	}
	var locked uint
	switch err := sqlx.GetContext(ctx, tx, &locked,
		`SELECT id FROM mdm_windows_enrollments WHERE id = ? AND host_uuid = ? FOR UPDATE`, enrollmentID, host.UUID); {
	case errors.Is(err, sql.ErrNoRows):
		return ctxerr.Wrap(ctx, errOpenframeWipeNoMDM)
	case err != nil:
		return ctxerr.Wrap(ctx, err, "lock the Windows MDM enrollment to wipe")
	}

	single, err := openframeWindowsWipeSingleDevice(ctx, tx, enrollmentID, host.ID)
	if err != nil {
		return err
	}
	if !single {
		return ctxerr.Wrap(ctx, errOpenframeWipeNotOneDevice)
	}

	var wipeRef string
	if err := sqlx.GetContext(ctx, tx, &wipeRef,
		`SELECT COALESCE(wipe_ref, '') FROM host_mdm_actions WHERE host_id = ?`, host.ID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return ctxerr.Wrap(ctx, err, "load the host's wipe")
	}
	var queued []string
	if err := sqlx.SelectContext(ctx, tx, &queued, `SELECT q.command_uuid FROM windows_mdm_command_queue q
		JOIN windows_mdm_commands c ON c.command_uuid = q.command_uuid
		WHERE q.enrollment_id = ? AND q.acked_at IS NULL AND c.target_loc_uri LIKE ?`,
		enrollmentID, "%"+fleet.OpenframeWindowsWipeLocURI+"%"); err != nil {
		return ctxerr.Wrap(ctx, err, "load the enrollment's queued wipes")
	}
	if wipeRef != "" && slices.Contains(queued, wipeRef) {
		return ctxerr.Wrap(ctx, errOpenframeWipePending)
	}
	for _, orphan := range queued {
		if _, err := tx.ExecContext(ctx, `DELETE FROM windows_mdm_command_queue WHERE enrollment_id = ? AND command_uuid = ? AND acked_at IS NULL`,
			enrollmentID, orphan); err != nil {
			return ctxerr.Wrap(ctx, err, "drop a queued wipe no host has recorded")
		}
	}
	if wipeRef == "" {
		return nil
	}
	var wiped bool
	if err := sqlx.GetContext(ctx, tx, &wiped, `SELECT EXISTS (SELECT 1 FROM windows_mdm_command_results
		WHERE enrollment_id = ? AND command_uuid = ? AND status_code LIKE '2%')`, enrollmentID, wipeRef); err != nil {
		return ctxerr.Wrap(ctx, err, "check that the host is not wiped")
	}
	if wiped {
		return ctxerr.Wrap(ctx, fleet.NewInvalidArgumentError("host_id", "Host is already wiped.").WithStatus(http.StatusConflict))
	}
	return nil
}

// openframeWindowsWipeSingleDevice reports whether the enrollment's hardware uuid names one device: the host is the only
// one of any tenant with it, and this is its tenant's only enrollment with it.
func openframeWindowsWipeSingleDevice(ctx context.Context, q sqlx.QueryerContext, enrollmentID, hostID uint) (bool, error) {
	var counts struct {
		Host        int `db:"host"`
		Hosts       int `db:"hosts"`
		Enrollments int `db:"enrollments"`
	}
	team := ""
	if openframeSharedMode(ctx) {
		team = ` AND h.team_id <=> e.team_id`
	}
	if err := sqlx.GetContext(ctx, q, &counts, `SELECT
			(SELECT COUNT(*) FROM hosts h WHERE h.id = ? AND h.uuid = e.host_uuid`+team+`) AS host,
			(SELECT COUNT(*) FROM hosts h WHERE h.uuid = e.host_uuid) AS hosts,
			(SELECT COUNT(*) FROM mdm_windows_enrollments o WHERE o.host_uuid = e.host_uuid AND o.team_id <=> e.team_id) AS enrollments
		FROM mdm_windows_enrollments e WHERE e.id = ?`, hostID, enrollmentID); err != nil { //nolint:gosec // constant team condition
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, ctxerr.Wrap(ctx, err, "check that a wipe reaches one device")
	}
	return counts.Host == 1 && counts.Hosts == 1 && counts.Enrollments == 1, nil
}

const openframeWindowsWipeSelect = `SELECT q.command_uuid, q.enrollment_id, e.team_id, COALESCE(h.id, 0) AS host_id,
		COALESCE(h.uuid, '') AS host_uuid, COALESCE(h.computer_name, '') AS computer_name, COALESCE(h.hostname, '') AS hostname,
		COALESCE(h.hardware_model, '') AS hardware_model, COALESCE(h.hardware_serial, '') AS hardware_serial,
		COALESCE(h.platform, '') AS platform
	FROM mdm_windows_enrollments e
	JOIN windows_mdm_command_queue q ON q.enrollment_id = e.id AND q.acked_at IS NULL
	JOIN windows_mdm_commands c ON c.command_uuid = q.command_uuid AND c.target_loc_uri LIKE ?
	LEFT JOIN host_mdm_actions hma ON hma.wipe_ref = q.command_uuid
	LEFT JOIN hosts h ON h.id = hma.host_id
	WHERE `

// OpenframePendingWindowsWipes lists the wipes the selected devices have not answered yet.
func (ds *Datastore) OpenframePendingWindowsWipes(ctx context.Context, filter fleet.OpenframeWindowsWipeFilter) ([]fleet.OpenframeWindowsWipe, error) {
	var conds []string
	args := []any{"%" + fleet.OpenframeWindowsWipeLocURI + "%"}
	if filter.MDMDeviceID != "" {
		conds, args = append(conds, `e.mdm_device_id = ?`), append(args, filter.MDMDeviceID)
	}
	if filter.MDMHardwareID != "" {
		conds, args = append(conds, `e.mdm_hardware_id = ?`), append(args, filter.MDMHardwareID)
	}
	if filter.HostUUID != "" {
		conds, args = append(conds, `(e.host_uuid = ? AND e.team_id <=> ? AND e.mdm_hardware_id <> ?)`),
			append(args, filter.HostUUID, filter.TeamID, filter.ExceptMDMHardwareID)
	}
	if len(conds) == 0 {
		return nil, nil
	}
	var wipes []fleet.OpenframeWindowsWipe
	if err := sqlx.SelectContext(ctx, ds.writer(ctx), &wipes,
		openframeWindowsWipeSelect+strings.Join(conds, " OR "), args...); err != nil { //nolint:gosec // constant conditions
		return nil, ctxerr.Wrap(ctx, err, "list pending Windows wipes")
	}
	return wipes, nil
}

// OpenframeCheckWindowsWipeDelivery reports whether a queued wipe may be sent to the device now, read on the primary:
// its device still has to answer it, and its uuid still names that one device, whose host has it recorded. One that may
// not be sent because it doesn't is cancelled and returned.
func (ds *Datastore) OpenframeCheckWindowsWipeDelivery(ctx context.Context, enrollmentID uint, commandUUID string) (bool, *fleet.OpenframeWindowsWipe, error) {
	var (
		send     bool
		canceled *fleet.OpenframeWindowsWipe
	)
	err := ds.withRetryTxx(ctx, func(tx sqlx.ExtContext) error {
		send, canceled = false, nil
		var locked uint
		if err := sqlx.GetContext(ctx, tx, &locked,
			`SELECT id FROM mdm_windows_enrollments WHERE id = ? FOR UPDATE`, enrollmentID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return ctxerr.Wrap(ctx, err, "lock the Windows MDM enrollment of a wipe")
		}
		var wipe fleet.OpenframeWindowsWipe
		if err := sqlx.GetContext(ctx, tx, &wipe, openframeWindowsWipeSelect+`e.id = ? AND q.command_uuid = ?`,
			"%"+fleet.OpenframeWindowsWipeLocURI+"%", enrollmentID, commandUUID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return ctxerr.Wrap(ctx, err, "load the wipe to send")
		}
		single, err := openframeWindowsWipeSingleDevice(ctx, tx, enrollmentID, wipe.HostID)
		if err != nil {
			return err
		}
		if single {
			send = true
			return nil
		}
		dropped, err := ds.openframeCancelWindowsWipe(ctx, tx, wipe)
		if err != nil {
			return err
		}
		if dropped {
			canceled = &wipe
		}
		return nil
	})
	if err != nil {
		return false, nil, err
	}
	if canceled != nil {
		ds.logger.WarnContext(ctx, "openframe: wipe canceled, the hardware uuid doesn't name its device any more",
			"enrollment_id", enrollmentID, "host_id", canceled.HostID, "command_uuid", commandUUID)
	}
	return send, canceled, nil
}

// OpenframeCancelWindowsWipe drops a wipe the device has not answered, or whose enrollment is gone, and reports whether
// it did: false when the device has answered it meanwhile.
func (ds *Datastore) OpenframeCancelWindowsWipe(ctx context.Context, wipe fleet.OpenframeWindowsWipe) (bool, error) {
	var canceled bool
	err := ds.withRetryTxx(ctx, func(tx sqlx.ExtContext) error {
		var err error
		canceled, err = ds.openframeCancelWindowsWipe(ctx, tx, wipe)
		return err
	})
	return canceled, err
}

func (ds *Datastore) openframeCancelWindowsWipe(ctx context.Context, tx sqlx.ExtContext, wipe fleet.OpenframeWindowsWipe) (bool, error) {
	var enrolled uint
	err := sqlx.GetContext(ctx, tx, &enrolled, `SELECT id FROM mdm_windows_enrollments WHERE id = ? FOR UPDATE`, wipe.EnrollmentID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, ctxerr.Wrap(ctx, err, "lock the Windows MDM enrollment of a wipe to cancel")
	}
	if enrolled == 0 {
		// The queue and the results went with the enrollment. A host that no longer has the wipe recorded had it answered.
		var wipeRef string
		switch err := sqlx.GetContext(ctx, tx, &wipeRef,
			`SELECT COALESCE(wipe_ref, '') FROM host_mdm_actions WHERE host_id = ? FOR UPDATE`, wipe.HostID); {
		case errors.Is(err, sql.ErrNoRows):
			return true, nil
		case err != nil:
			return false, ctxerr.Wrap(ctx, err, "load a canceled wipe")
		case wipeRef != wipe.CommandUUID:
			return false, nil
		}
		return true, openframeClearCanceledWindowsWipe(ctx, tx, wipe)
	}

	res, err := tx.ExecContext(ctx, `DELETE FROM windows_mdm_command_queue WHERE enrollment_id = ? AND command_uuid = ? AND acked_at IS NULL`,
		wipe.EnrollmentID, wipe.CommandUUID)
	if err != nil {
		return false, ctxerr.Wrap(ctx, err, "dequeue a canceled wipe")
	}
	if dequeued, err := res.RowsAffected(); err != nil || dequeued == 0 {
		return false, ctxerr.Wrap(ctx, err, "dequeue a canceled wipe: rows affected")
	}
	if err := openframeClearCanceledWindowsWipe(ctx, tx, wipe); err != nil {
		return false, err
	}
	return true, ds.recomputeMDMWindowsHasPendingCommandsByEnrollmentIDs(ctx, tx, []uint{wipe.EnrollmentID})
}

func openframeClearCanceledWindowsWipe(ctx context.Context, tx sqlx.ExtContext, wipe fleet.OpenframeWindowsWipe) error {
	if wipe.HostID == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE host_mdm_actions SET wipe_ref = NULL WHERE host_id = ? AND wipe_ref = ?`,
		wipe.HostID, wipe.CommandUUID)
	return ctxerr.Wrap(ctx, err, "clear a canceled wipe")
}

// openframeClearHostMDMActionsOnReenroll clears a re-enrolled host's lock and wipe state as upstream, except, in
// OpenFrame mode, a wipe the device has not answered yet: it is still queued for the device's MDM enrollment.
// The host's platform is the first known one: a machine reimaged to another OS keeps nothing. The wipe is looked
// for with a plain read, as a locking one would hold the command queue during an enrollment; one requested since the
// enrollment's snapshot doesn't match the state that was read, so it is kept, too.
func (ds *Datastore) openframeClearHostMDMActionsOnReenroll(ctx context.Context, tx sqlx.ExtContext, hostID uint, platforms ...string) error {
	// >>> OPENFRAME(macos-wipe): a lock or a wipe the Mac hasn't answered stays, too — openframe/docs/macos-wipe.md
	if fleet.OpenframeMacOSWipeEnabled(ctx) && cmp.Or(platforms...) == "darwin" {
		if unanswered, err := openframeMacOSActionUnanswered(ctx, tx, hostID); err != nil || unanswered {
			return err
		}
	}
	// <<< OPENFRAME(macos-wipe)
	if !openframeWindowsWipeEnabled(ctx) || cmp.Or(platforms...) != "windows" {
		_, err := tx.ExecContext(ctx, `DELETE FROM host_mdm_actions WHERE host_id = ?`, hostID)
		return err
	}
	var state struct {
		WipeRef *string `db:"wipe_ref"`
		Pending bool    `db:"pending"`
	}
	if err := sqlx.GetContext(ctx, tx, &state, `SELECT hma.wipe_ref, EXISTS (SELECT 1 FROM windows_mdm_command_queue q
			WHERE q.command_uuid = hma.wipe_ref AND q.acked_at IS NULL) AS pending
		FROM host_mdm_actions hma WHERE hma.host_id = ?`, hostID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !state.Pending {
		_, err := tx.ExecContext(ctx, `DELETE FROM host_mdm_actions WHERE host_id = ? AND wipe_ref <=> ?`, hostID, state.WipeRef)
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE host_mdm_actions
		SET lock_ref = NULL, unlock_ref = NULL, unlock_pin = NULL, clear_passcode_ref = NULL WHERE host_id = ?`, hostID)
	return err
}

// openframeAnsweredWindowsWipe returns, in OpenFrame mode, the wipe a device has answered and the host it was requested
// for, read before the answer changes the host's state.
func (ds *Datastore) openframeAnsweredWindowsWipe(ctx context.Context, tx sqlx.ExtContext, enrolledDevice *fleet.MDMWindowsEnrolledDevice, cmdUUID string) (*fleet.OpenframeWindowsWipe, error) {
	if !openframeWindowsWipeEnabled(ctx) {
		return nil, nil
	}
	var wipe fleet.OpenframeWindowsWipe
	err := sqlx.GetContext(ctx, tx, &wipe, `SELECT hma.wipe_ref AS command_uuid, e.id AS enrollment_id, e.team_id, h.id AS host_id,
			h.uuid AS host_uuid, h.computer_name, h.hostname, h.hardware_model, h.hardware_serial, h.platform
		FROM hosts h
		JOIN host_mdm_actions hma ON hma.host_id = h.id AND hma.wipe_ref = ?
		JOIN mdm_windows_enrollments e ON e.id = ?
		WHERE h.uuid = ?`, cmdUUID, enrolledDevice.ID, enrolledDevice.HostUUID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, ctxerr.Wrap(ctx, err, "find the host a Windows wipe was requested for")
	}
	return &wipe, nil
}

// <<< OPENFRAME(windows-wipe)
