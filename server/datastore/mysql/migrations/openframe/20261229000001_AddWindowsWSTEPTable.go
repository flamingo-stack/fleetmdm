// OPENFRAME(windows-wstep): each tenant's Windows MDM WSTEP pair, its key wrapped with the tenant's Cloud KMS key — openframe/docs/mysql-multitenancy-feature.md
package openframe

import (
	"database/sql"
	"fmt"
)

func init() {
	MigrationClient.AddMigration(Up_20261229000001, Down_20261229000001)
}

func Up_20261229000001(tx *sql.Tx) error {
	if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS openframe_windows_wstep (
  team_id INT UNSIGNED NOT NULL,
  certificate BLOB NOT NULL,
  kms_key_name VARCHAR(512) COLLATE utf8mb4_unicode_ci NOT NULL,
  wrapped_key VARBINARY(8192) NOT NULL,
  created_at TIMESTAMP(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (team_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`); err != nil {
		return fmt.Errorf("creating openframe_windows_wstep: %w", err)
	}
	return nil
}

func Down_20261229000001(tx *sql.Tx) error {
	return nil
}
