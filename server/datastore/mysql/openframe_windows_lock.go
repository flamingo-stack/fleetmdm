// >>> OPENFRAME(windows-lock): BitLocker hard lock of Windows hosts on Fleet Free — openframe/docs/windows-lock.md

package mysql

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/jmoiron/sqlx"
)

var errOpenframeOnlyInternalScripts = fleet.NewInvalidArgumentError("script",
	"Fleet runs only its own scripts on hosts in OpenFrame mode.")

func openframeWindowsLockEnabled(ctx context.Context) bool {
	return fleet.OpenframeWindowsLockEnabled(ctx) || openframeSharedMode(ctx)
}

// openframeRefuseScript refuses, in OpenFrame mode, a script a user or a policy asked for: fleetd runs scripts there
// for Fleet's own actions only.
func openframeRefuseScript(ctx context.Context, isInternal bool) error {
	if isInternal || !openframeWindowsLockEnabled(ctx) {
		return nil
	}
	return ctxerr.Wrap(ctx, errOpenframeOnlyInternalScripts)
}

// openframeWindowsUnlockDue selects the locked Windows host whose unlock may be queued now: its lock succeeded at least
// the delay ago, nothing else is pending for it, and no unlock was tried within the delay.
const openframeWindowsUnlockDue = `SELECT hma.lock_ref
	FROM host_mdm_actions hma
	JOIN host_script_results lock_result ON lock_result.execution_id = hma.lock_ref AND lock_result.host_id = hma.host_id
	WHERE hma.host_id = ? AND hma.fleet_platform = 'windows' AND hma.unlock_ref IS NULL AND hma.wipe_ref IS NULL
		AND lock_result.exit_code = 0 AND lock_result.updated_at <= CURRENT_TIMESTAMP - INTERVAL ? SECOND
		AND NOT EXISTS (
			SELECT 1 FROM host_script_results attempt
			JOIN script_contents sc ON sc.id = attempt.script_content_id
			WHERE attempt.host_id = hma.host_id AND sc.md5_checksum = UNHEX(?)
				AND attempt.created_at > CURRENT_TIMESTAMP - INTERVAL ? SECOND)`

// OpenframeQueueWindowsUnlock queues the unlock script of a locked Windows host and reports whether it did. A host that
// checks in while it is locked was unlocked with its recovery key; the script confirms the PC restarted after the lock
// and restores what the lock removed.
func (ds *Datastore) OpenframeQueueWindowsUnlock(ctx context.Context, hostID uint, script string, delay time.Duration) (bool, error) {
	seconds := int64(delay / time.Second)
	checksum := md5ChecksumScriptContent(script)
	args := []any{hostID, seconds, checksum, seconds}

	var lockRef string
	switch err := sqlx.GetContext(ctx, ds.reader(ctx), &lockRef, openframeWindowsUnlockDue, args...); {
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	case err != nil:
		return false, ctxerr.Wrap(ctx, err, "check whether a locked Windows host is due its unlock")
	}

	var queued bool
	err := ds.withRetryTxx(ctx, func(tx sqlx.ExtContext) error {
		queued = false
		if err := sqlx.GetContext(ctx, tx, &lockRef, openframeWindowsUnlockDue+` FOR UPDATE OF hma`, args...); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return ctxerr.Wrap(ctx, err, "lock the host's MDM actions")
		}
		contents, err := insertScriptContents(ctx, tx, script)
		if err != nil {
			return err
		}
		contentID, _ := contents.LastInsertId()
		result, err := ds.newHostScriptExecutionRequest(ctx, tx, &fleet.HostScriptRequestPayload{
			HostID:          hostID,
			ScriptContents:  script,
			ScriptContentID: uint(contentID), //nolint:gosec // dismiss G115
		}, true)
		if err != nil {
			return ctxerr.Wrap(ctx, err, "queue the unlock script")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE host_mdm_actions SET unlock_ref = ? WHERE host_id = ? AND lock_ref = ?`,
			result.ExecutionID, hostID, lockRef); err != nil {
			return ctxerr.Wrap(ctx, err, "record the unlock script")
		}
		queued = true
		return nil
	})
	return queued, err
}

// <<< OPENFRAME(windows-lock)
