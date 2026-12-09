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

var (
	errOpenframeOnlyInternalScripts = fleet.NewInvalidArgumentError("script",
		"Fleet runs only its own scripts on hosts in OpenFrame mode.")
	errOpenframeLockRaced = fleet.NewInvalidArgumentError("host_id",
		"The host's lock or wipe changed while it was being locked. Reload the host and try again.")
)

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

const openframeHostMDMActionRefs = `SELECT lock_ref, unlock_ref, wipe_ref FROM host_mdm_actions WHERE host_id = ?`

// OpenframeHostMDMActionRefs returns the host's lock, unlock and wipe references as stored, all nil without a row.
func (ds *Datastore) OpenframeHostMDMActionRefs(ctx context.Context, hostID uint) (fleet.OpenframeHostMDMActionRefs, error) {
	return openframeReadHostMDMActionRefs(ctx, ds.writer(ctx), openframeHostMDMActionRefs, hostID)
}

// openframeReadHostMDMActionRefs reads the references, all nil without a row: sqlx allocates the pointers before it
// finds there is none.
func openframeReadHostMDMActionRefs(ctx context.Context, q sqlx.QueryerContext, stmt string, hostID uint) (fleet.OpenframeHostMDMActionRefs, error) {
	var refs fleet.OpenframeHostMDMActionRefs
	switch err := sqlx.GetContext(ctx, q, &refs, stmt, hostID); {
	case errors.Is(err, sql.ErrNoRows):
		return fleet.OpenframeHostMDMActionRefs{}, nil
	case err != nil:
		return fleet.OpenframeHostMDMActionRefs{}, ctxerr.Wrap(ctx, err, "read the host's MDM action references")
	}
	return refs, nil
}

// OpenframeLockWindowsHostViaScript queues the lock as LockHostViaScript does, in one transaction with a check that
// the host's references are the ones its lock status was read from: of two concurrent locks one is queued.
func (ds *Datastore) OpenframeLockWindowsHostViaScript(ctx context.Context, request *fleet.HostScriptRequestPayload, expected fleet.OpenframeHostMDMActionRefs) error {
	return ds.withRetryTxx(ctx, func(tx sqlx.ExtContext) error {
		current, err := openframeReadHostMDMActionRefs(ctx, tx, openframeHostMDMActionRefs+` FOR UPDATE`, request.HostID)
		if err != nil {
			return err
		}
		if !openframeSameRef(current.LockRef, expected.LockRef) || !openframeSameRef(current.UnlockRef, expected.UnlockRef) ||
			!openframeSameRef(current.WipeRef, expected.WipeRef) {
			return ctxerr.Wrap(ctx, errOpenframeLockRaced)
		}

		contents, err := insertScriptContents(ctx, tx, request.ScriptContents)
		if err != nil {
			return err
		}
		contentID, _ := contents.LastInsertId()
		request.ScriptContentID = uint(contentID) //nolint:gosec // dismiss G115
		result, err := ds.newHostScriptExecutionRequest(ctx, tx, request, true)
		if err != nil {
			return ctxerr.Wrap(ctx, err, "queue the lock script")
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO host_mdm_actions (host_id, lock_ref, fleet_platform) VALUES (?, ?, 'windows')
			ON DUPLICATE KEY UPDATE lock_ref = VALUES(lock_ref)`, request.HostID, result.ExecutionID)
		return ctxerr.Wrap(ctx, err, "record the lock script")
	})
}

func openframeSameRef(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// openframeWindowsUnlockStateQuery selects a locked Windows host whose unlock may be queued: its lock succeeded and no
// unlock or wipe is pending. It returns how long ago the lock succeeded, and how many unlocks were tried since and how
// long ago the last one was.
const openframeWindowsUnlockStateQuery = `SELECT hma.lock_ref,
		TIMESTAMPDIFF(SECOND, lock_result.updated_at, CURRENT_TIMESTAMP) AS since_lock,
		COUNT(attempt.id) AS attempts,
		COALESCE(TIMESTAMPDIFF(SECOND, MAX(attempt.created_at), CURRENT_TIMESTAMP), 0) AS since_attempt
	FROM host_mdm_actions hma
	JOIN host_script_results lock_result ON lock_result.execution_id = hma.lock_ref AND lock_result.host_id = hma.host_id
	LEFT JOIN script_contents sc ON sc.md5_checksum = UNHEX(?)
	LEFT JOIN host_script_results attempt ON attempt.host_id = hma.host_id AND attempt.script_content_id = sc.id
		AND attempt.id > lock_result.id
	WHERE hma.host_id = ? AND hma.fleet_platform = 'windows' AND hma.unlock_ref IS NULL AND hma.wipe_ref IS NULL
		AND lock_result.exit_code = 0
	GROUP BY hma.lock_ref, lock_result.updated_at`

type openframeWindowsUnlockState struct {
	LockRef      string `db:"lock_ref"`
	SinceLock    int64  `db:"since_lock"`
	Attempts     int    `db:"attempts"`
	SinceAttempt int64  `db:"since_attempt"`
}

func (s openframeWindowsUnlockState) due() bool {
	return fleet.OpenframeWindowsUnlockDue(time.Duration(s.SinceLock)*time.Second, s.Attempts, time.Duration(s.SinceAttempt)*time.Second)
}

// OpenframeQueueWindowsUnlock queues the unlock script of a locked Windows host and reports whether it did. A host that
// checks in while it is locked was unlocked with its recovery key; the script confirms the PC restarted after the lock
// and restores what the lock removed.
func (ds *Datastore) OpenframeQueueWindowsUnlock(ctx context.Context, hostID uint, script string) (bool, error) {
	args := []any{md5ChecksumScriptContent(script), hostID}

	var state openframeWindowsUnlockState
	switch err := sqlx.GetContext(ctx, ds.reader(ctx), &state, openframeWindowsUnlockStateQuery, args...); {
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	case err != nil:
		return false, ctxerr.Wrap(ctx, err, "check whether a locked Windows host is due its unlock")
	case !state.due():
		return false, nil
	}

	var queued bool
	err := ds.withRetryTxx(ctx, func(tx sqlx.ExtContext) error {
		queued = false
		var locked string
		if err := sqlx.GetContext(ctx, tx, &locked, `SELECT host_id FROM host_mdm_actions WHERE host_id = ? FOR UPDATE`, hostID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return ctxerr.Wrap(ctx, err, "lock the host's MDM actions")
		}
		if err := sqlx.GetContext(ctx, tx, &state, openframeWindowsUnlockStateQuery, args...); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return ctxerr.Wrap(ctx, err, "check the locked Windows host again")
		}
		if !state.due() {
			return nil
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
			result.ExecutionID, hostID, state.LockRef); err != nil {
			return ctxerr.Wrap(ctx, err, "record the unlock script")
		}
		queued = true
		return nil
	})
	return queued, err
}

// OpenframeReplaceWindowsRecoveryKey marks the host's current recovery key as not decryptable, which makes fleetd of the
// host replace it: the PC is encrypted without a key Fleet can read, so it is told to enforce BitLocker and rotates the
// key on the already encrypted drive. The new key it sends is stored as decryptable. updated_at stays the time the key
// was stored.
func (ds *Datastore) OpenframeReplaceWindowsRecoveryKey(ctx context.Context, hostID uint) error {
	_, err := ds.writer(ctx).ExecContext(ctx, `UPDATE host_disk_encryption_keys SET decryptable = 0, updated_at = updated_at
		WHERE host_id = ? AND base64_encrypted != ''`, hostID)
	return ctxerr.Wrap(ctx, err, "mark the host's recovery key to be replaced")
}

// <<< OPENFRAME(windows-lock)
