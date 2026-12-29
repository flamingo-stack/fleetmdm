// >>> OPENFRAME(macos-wipe): Mac wipe on Fleet Free — openframe/docs/macos-wipe.md

package mysql

import (
	"context"
	"database/sql"
	"errors"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/jmoiron/sqlx"
)

const (
	openframeMacOSActionHosts = `
		SELECT h.id, h.uuid, h.team_id, h.platform, h.hostname, h.computer_name, h.hardware_model, h.hardware_serial,
			COALESCE(hma.lock_ref, '') AS lock_ref, COALESCE(hma.wipe_ref, '') AS wipe_ref
		FROM host_mdm_actions hma
		JOIN hosts h ON h.id = hma.host_id
		WHERE h.uuid = ? AND h.platform = 'darwin'`

	openframeMacOSUnansweredCommand = `EXISTS (
		SELECT 1 FROM nano_enrollment_queue q
		LEFT JOIN nano_command_results r ON r.command_uuid = q.command_uuid AND r.id = q.id AND r.status <> 'NotNow'
		WHERE q.command_uuid = ? AND q.active = 1 AND r.status IS NULL)`
)

type openframeMacOSActionHost struct {
	fleet.Host
	LockRef string `db:"lock_ref"`
	WipeRef string `db:"wipe_ref"`
}

type openframeMacOSActionConflictError struct{ error }

func (openframeMacOSActionConflictError) IsConflict() bool { return true }

// openframeRefuseQueuedMacOSAction fails with a conflict when the host has a lock or a wipe: of a lock and a wipe queued
// at the same time the second would take the first one's place on the host. The row is locked for the transaction.
func openframeRefuseQueuedMacOSAction(ctx context.Context, tx sqlx.ExtContext, hostID uint) error {
	if !fleet.OpenframeMacOSWipeEnabled(ctx) {
		return nil
	}
	var refs string
	err := sqlx.GetContext(ctx, tx, &refs,
		`SELECT CONCAT(COALESCE(lock_ref, ''), COALESCE(wipe_ref, '')) FROM host_mdm_actions WHERE host_id = ? FOR UPDATE`, hostID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return ctxerr.Wrap(ctx, err, "check the host's lock and wipe")
	}
	if refs != "" {
		return ctxerr.Wrap(ctx, openframeMacOSActionConflictError{errors.New("host already has a lock or a wipe")})
	}
	return nil
}

// OpenframeMacOSHostsPendingWipe returns the host the EraseDevice command was queued for.
func (ds *Datastore) OpenframeMacOSHostsPendingWipe(ctx context.Context, hostUUID, commandUUID string) ([]*fleet.Host, error) {
	found, err := openframeSelectMacOSActionHosts(ctx, ds.writer(ctx), ` AND hma.wipe_ref = ?`, hostUUID, commandUUID)
	if err != nil {
		return nil, err
	}
	hosts := make([]*fleet.Host, 0, len(found))
	for _, h := range found {
		hosts = append(hosts, &h.Host)
	}
	return hosts, nil
}

// OpenframeCheckMacOSWipeDelivery reports whether the queued wipe may be sent to the Mac: a host still has it and the
// command still reaches that host only. Otherwise the wipe is cancelled, and the hosts that had it are returned.
func (ds *Datastore) OpenframeCheckMacOSWipeDelivery(ctx context.Context, hostUUID, commandUUID string) (send bool, canceled []*fleet.Host, err error) {
	err = ds.withRetryTxx(ctx, func(tx sqlx.ExtContext) error {
		send, canceled = false, nil
		found, err := openframeSelectMacOSActionHosts(ctx, tx, ` AND hma.wipe_ref = ? FOR UPDATE OF hma`, hostUUID, commandUUID)
		if err != nil {
			return err
		}
		if len(found) == 1 {
			if send, err = openframeMacOSCommandReachesHost(ctx, tx, found[0].ID); err != nil || send {
				return err
			}
		}
		for _, h := range found {
			if _, err := tx.ExecContext(ctx, `UPDATE host_mdm_actions SET wipe_ref = NULL WHERE host_id = ?`, h.ID); err != nil {
				return ctxerr.Wrap(ctx, err, "clear a cancelled wipe")
			}
			canceled = append(canceled, &h.Host)
		}
		return openframeDequeueMacOSCommand(ctx, tx, hostUUID, commandUUID)
	})
	return send, canceled, err
}

// OpenframeCancelLostMacOSCommands cancels the lock and the wipe the Mac has not answered, and returns the hosts that
// had them. It is for a Mac whose MDM enrollment ends or starts over: it gets no command queued before that.
func (ds *Datastore) OpenframeCancelLostMacOSCommands(ctx context.Context, hostUUID string) ([]fleet.OpenframeMacOSLostCommands, error) {
	var lost []fleet.OpenframeMacOSLostCommands
	err := ds.withRetryTxx(ctx, func(tx sqlx.ExtContext) error {
		lost = nil
		found, err := openframeSelectMacOSActionHosts(ctx, tx, ` FOR UPDATE OF hma`, hostUUID)
		if err != nil {
			return err
		}
		for _, h := range found {
			commands := fleet.OpenframeMacOSLostCommands{Host: &h.Host}
			if commands.Lock, err = openframeCancelUnansweredMacOSCommand(ctx, tx, h, h.LockRef,
				`UPDATE host_mdm_actions SET lock_ref = NULL, unlock_ref = NULL, unlock_pin = NULL WHERE host_id = ?`); err != nil {
				return err
			}
			if commands.Wipe, err = openframeCancelUnansweredMacOSCommand(ctx, tx, h, h.WipeRef,
				`UPDATE host_mdm_actions SET wipe_ref = NULL WHERE host_id = ?`); err != nil {
				return err
			}
			if commands.Lock || commands.Wipe {
				lost = append(lost, commands)
			}
		}
		return nil
	})
	return lost, err
}

func openframeCancelUnansweredMacOSCommand(ctx context.Context, tx sqlx.ExtContext, h *openframeMacOSActionHost, commandUUID, clearStmt string) (bool, error) {
	if commandUUID == "" {
		return false, nil
	}
	var answered bool
	if err := sqlx.GetContext(ctx, tx, &answered,
		`SELECT EXISTS (SELECT 1 FROM nano_command_results WHERE id = ? AND command_uuid = ? AND status <> 'NotNow')`, h.UUID, commandUUID); err != nil {
		return false, ctxerr.Wrap(ctx, err, "check the answer to a Mac's command")
	}
	if answered {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, clearStmt, h.ID); err != nil {
		return false, ctxerr.Wrap(ctx, err, "clear a Mac's lost command")
	}
	return true, openframeDequeueMacOSCommand(ctx, tx, h.UUID, commandUUID)
}

func openframeDequeueMacOSCommand(ctx context.Context, tx sqlx.ExtContext, hostUUID, commandUUID string) error {
	_, err := tx.ExecContext(ctx, `UPDATE nano_enrollment_queue SET active = 0 WHERE id = ? AND command_uuid = ?`, hostUUID, commandUUID)
	return ctxerr.Wrap(ctx, err, "dequeue a Mac's command")
}

// openframeMacOSActionUnanswered reports whether the Mac still has to answer the host's lock or wipe.
func openframeMacOSActionUnanswered(ctx context.Context, tx sqlx.ExtContext, hostID uint) (bool, error) {
	var refs struct {
		LockRef string `db:"lock_ref"`
		WipeRef string `db:"wipe_ref"`
	}
	err := sqlx.GetContext(ctx, tx, &refs,
		`SELECT COALESCE(lock_ref, '') AS lock_ref, COALESCE(wipe_ref, '') AS wipe_ref FROM host_mdm_actions WHERE host_id = ?`, hostID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, ctxerr.Wrap(ctx, err, "load the host's lock and wipe")
	}
	var unanswered bool
	err = sqlx.GetContext(ctx, tx, &unanswered,
		`SELECT `+openframeMacOSUnansweredCommand+` OR `+openframeMacOSUnansweredCommand, refs.LockRef, refs.WipeRef)
	return unanswered, ctxerr.Wrap(ctx, err, "check that the Mac answered its lock and wipe")
}

func openframeSelectMacOSActionHosts(ctx context.Context, q sqlx.QueryerContext, condition string, args ...any) ([]*openframeMacOSActionHost, error) {
	var hosts []*openframeMacOSActionHost
	err := sqlx.SelectContext(ctx, q, &hosts, openframeMacOSActionHosts+condition, args...)
	return hosts, ctxerr.Wrap(ctx, err, "load the Mac's lock and wipe")
}

// <<< OPENFRAME(macos-wipe)
