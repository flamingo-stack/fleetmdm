// OPENFRAME(software-signal) — openframe/docs/software-windows-details.md
package mysql

import (
	"context"
	"database/sql"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/jmoiron/sqlx"
)

// markSoftwareChanged updates one row in the same transaction as the inventory.
// Windows metadata has its own report and must not move Fleet's public timestamp.
// The row lock serializes writers even when their statement clocks tie or run backwards.
func markSoftwareChanged(ctx context.Context, tx sqlx.ExtContext, hostID uint, inventory bool) error {
	const stmt = `
INSERT INTO host_updates (host_id, software_updated_at, software_changed_at)
VALUES (?, IF(?, CURRENT_TIMESTAMP, NULL), CURRENT_TIMESTAMP(6))
ON DUPLICATE KEY UPDATE
 software_updated_at = COALESCE(VALUES(software_updated_at), software_updated_at),
 software_changed_at = IF(software_changed_at >= CURRENT_TIMESTAMP(6),
                          software_changed_at + INTERVAL 1 MICROSECOND, CURRENT_TIMESTAMP(6))`
	if _, err := tx.ExecContext(ctx, stmt, hostID, inventory); err != nil {
		return ctxerr.Wrap(ctx, err, "mark host software changed")
	}
	return nil
}

func softwareRowsChanged(ctx context.Context, result sql.Result) (bool, error) {
	rows, err := result.RowsAffected()
	if err != nil {
		return false, ctxerr.Wrap(ctx, err, "read affected software rows")
	}
	return rows > 0, nil
}
