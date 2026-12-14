package openframe

import (
	"database/sql"
	"fmt"
)

func init() {
	MigrationClient.AddMigration(Up_20261212000001, Down_20261212000001)
}

// Up_20261212000001 adds `openframe_team_disk_encryption`: the last generation of the full set of a tenant's Windows
// hosts required to encrypt that Fleet accepted. `team_id` 0 stands for a request without a pin. It also indexes
// `openframe_host_disk_encryption` by tenant and requirement, which the replacement reads to find the hosts to lift.
// See openframe/docs/windows-disk-encryption.md.
//
// Idempotent.
func Up_20261212000001(tx *sql.Tx) error {
	if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS openframe_team_disk_encryption (
  team_id INT UNSIGNED NOT NULL,
  generation BIGINT NOT NULL DEFAULT 0,
  updated_at TIMESTAMP(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (team_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`); err != nil {
		return fmt.Errorf("creating openframe_team_disk_encryption: %w", err)
	}
	exists, err := indexExists(tx, "openframe_host_disk_encryption", "idx_openframe_host_disk_encryption_team_required")
	if err != nil {
		return fmt.Errorf("checking the openframe_host_disk_encryption team index: %w", err)
	}
	if exists {
		return nil
	}
	if _, err := tx.Exec(`CREATE INDEX idx_openframe_host_disk_encryption_team_required
		ON openframe_host_disk_encryption (team_id, required)`); err != nil {
		return fmt.Errorf("indexing openframe_host_disk_encryption by team: %w", err)
	}
	return nil
}

func Down_20261212000001(_ *sql.Tx) error {
	return nil
}
