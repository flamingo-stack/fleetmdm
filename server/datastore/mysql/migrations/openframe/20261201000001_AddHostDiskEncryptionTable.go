package openframe

import (
	"database/sql"
	"fmt"
)

func init() {
	MigrationClient.AddMigration(Up_20261201000001, Down_20261201000001)
}

// Up_20261201000001 adds `openframe_host_disk_encryption`: the Windows hosts OpenFrame has ever required to encrypt, and
// whether it still does. A row stays when the requirement is lifted, so that a key on its way is accepted. `team_id` is
// the host's tenant when the row was written: a row does not follow the host to another tenant. `client_error` and
// `key_stored_at` repeat what host_disk_encryption_keys knows without the key, so that this table can be captured by the
// CDC connector and that one never has to be. See openframe/docs/windows-disk-encryption.md.
//
// Idempotent.
func Up_20261201000001(tx *sql.Tx) error {
	if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS openframe_host_disk_encryption (
  host_id INT UNSIGNED NOT NULL,
  team_id INT UNSIGNED DEFAULT NULL,
  required TINYINT(1) NOT NULL,
  client_error VARCHAR(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '',
  key_stored_at TIMESTAMP(6) NULL DEFAULT NULL,
  updated_at TIMESTAMP(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (host_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`); err != nil {
		return fmt.Errorf("creating openframe_host_disk_encryption: %w", err)
	}
	return nil
}

func Down_20261201000001(tx *sql.Tx) error {
	return nil
}
