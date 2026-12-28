package openframe

import (
	"database/sql"
	"fmt"
)

func init() {
	MigrationClient.AddMigration(Up_20261223000001, Down_20261223000001)
}

// Up_20261223000001 adds the per-host software CDC signal and includes older
// installations missing a host_updates row in the connector's initial snapshot.
func Up_20261223000001(tx *sql.Tx) error {
	exists, err := columnExists(tx, "host_updates", "software_changed_at")
	if err != nil {
		return fmt.Errorf("checking host_updates.software_changed_at: %w", err)
	}
	if !exists {
		if _, err := tx.Exec("ALTER TABLE host_updates ADD COLUMN software_changed_at TIMESTAMP(6) NULL DEFAULT NULL"); err != nil {
			return fmt.Errorf("adding host_updates.software_changed_at: %w", err)
		}
	}
	// Probe by host instead of scanning every installation. Preserve Fleet's
	// software_updated_at or its NULL fallback to host creation time.
	_, err = tx.Exec(`
INSERT IGNORE INTO host_updates (host_id)
SELECT h.id FROM hosts h
LEFT JOIN host_updates u ON u.host_id = h.id
WHERE u.host_id IS NULL AND EXISTS (SELECT 1 FROM host_software s WHERE s.host_id = h.id)`)
	if err != nil {
		return fmt.Errorf("seeding missing software host signals: %w", err)
	}
	return nil
}

// Down_20261223000001 keeps the additive column for mixed-version writers.
func Down_20261223000001(_ *sql.Tx) error { return nil }
