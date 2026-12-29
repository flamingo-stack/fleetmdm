// >>> OPENFRAME(macos-lock): Mac lock and unlock on Fleet Free — openframe/docs/macos-lock.md

package mysql

import (
	"context"
	"fmt"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/jmoiron/sqlx"
)

const openframeMacOSLockHosts = `
	SELECT h.id, h.uuid, h.team_id, h.platform, h.hostname, h.computer_name, h.hardware_model, h.hardware_serial, hma.lock_ref
	FROM host_mdm_actions hma
	JOIN hosts h ON h.id = hma.host_id
	WHERE h.uuid = ? AND h.platform = 'darwin'`

type openframeLockedMacOSHost struct {
	fleet.Host
	LockRef string `db:"lock_ref"`
}

// OpenframeMacOSLockReachesHost reports whether a command sent to the host's hardware uuid reaches that host: no other
// host of any tenant has the uuid and, in shared mode, the device enrolled in MDM as one of the host's tenant.
func (ds *Datastore) OpenframeMacOSLockReachesHost(ctx context.Context, hostID uint) (bool, error) {
	return openframeMacOSCommandReachesHost(ctx, ds.writer(ctx), hostID)
}

func openframeMacOSCommandReachesHost(ctx context.Context, q sqlx.QueryerContext, hostID uint) (bool, error) {
	enrollment := ""
	if openframeSharedMode(ctx) {
		enrollment = ` AND EXISTS (
			SELECT 1 FROM nano_enrollments ne JOIN nano_devices nd ON nd.id = ne.device_id
			WHERE ne.id = h.uuid AND ne.enabled = 1 AND nd.enroll_team_id = h.team_id)`
	}
	var reaches bool
	err := sqlx.GetContext(ctx, q, &reaches, `SELECT EXISTS (
		SELECT 1 FROM hosts h
		WHERE h.id = ? AND h.uuid <> '' AND NOT EXISTS (SELECT 1 FROM hosts o WHERE o.uuid = h.uuid AND o.id <> h.id)`+enrollment+`)`, hostID)
	return reaches, ctxerr.Wrap(ctx, err, "check that a command reaches one Mac")
}

// OpenframeMacOSHostsPendingLock returns the host the DeviceLock command was queued for, none once the command's
// success was recorded.
func (ds *Datastore) OpenframeMacOSHostsPendingLock(ctx context.Context, hostUUID, commandUUID string) ([]*fleet.Host, error) {
	locked, err := ds.openframeSelectMacOSLocks(ctx, ` AND hma.lock_ref = ? AND hma.unlock_ref IS NULL`, hostUUID, commandUUID)
	if err != nil {
		return nil, err
	}
	hosts := make([]*fleet.Host, 0, len(locked))
	for _, h := range locked {
		hosts = append(hosts, &h.Host)
	}
	return hosts, nil
}

// OpenframeUnlockMacOSHosts clears the lock of a Mac that checked in, on CleanAppleMDMLock's terms, and returns the
// hosts it unlocked: of two concurrent check-ins one gets them.
func (ds *Datastore) OpenframeUnlockMacOSHosts(ctx context.Context, hostUUID string) ([]*fleet.Host, error) {
	locked, err := ds.openframeSelectMacOSLocks(ctx, fmt.Sprintf(` AND hma.lock_ref IS NOT NULL AND hma.unlock_pin IS NOT NULL AND hma.unlock_ref IS NOT NULL
		AND (STR_TO_DATE(hma.unlock_ref, '%%Y-%%m-%%d %%H:%%i:%%s') IS NULL
			OR STR_TO_DATE(hma.unlock_ref, '%%Y-%%m-%%d %%H:%%i:%%s') <= UTC_TIMESTAMP() - INTERVAL %d MINUTE)`, MDMLockCleanupMinutes), hostUUID)
	if err != nil {
		return nil, err
	}
	var unlocked []*fleet.Host
	for _, h := range locked {
		res, err := ds.writer(ctx).ExecContext(ctx,
			`UPDATE host_mdm_actions SET lock_ref = NULL, unlock_ref = NULL, unlock_pin = NULL WHERE host_id = ? AND lock_ref = ?`, h.ID, h.LockRef)
		if err != nil {
			return unlocked, ctxerr.Wrap(ctx, err, "clear the lock of a Mac")
		}
		if n, _ := res.RowsAffected(); n > 0 {
			unlocked = append(unlocked, &h.Host)
		}
	}
	return unlocked, nil
}

func (ds *Datastore) openframeSelectMacOSLocks(ctx context.Context, condition string, args ...any) ([]*openframeLockedMacOSHost, error) {
	var locked []*openframeLockedMacOSHost
	err := sqlx.SelectContext(ctx, ds.writer(ctx), &locked, openframeMacOSLockHosts+condition, args...)
	return locked, ctxerr.Wrap(ctx, err, "load the locked Mac")
}

// <<< OPENFRAME(macos-lock)
