// OPENFRAME(server-private-key-kms): one wrap of the server private key per Cloud KMS key — openframe/docs/server-private-key-kms.md
package openframe

import (
	"database/sql"
	"fmt"
)

func init() {
	MigrationClient.AddMigration(Up_20261220000001, Down_20261220000001)
}

func Up_20261220000001(tx *sql.Tx) error {
	if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS openframe_server_private_key_wraps (
  kms_key_name VARCHAR(512) COLLATE utf8mb4_unicode_ci NOT NULL,
  wrapped_key VARBINARY(1024) NOT NULL,
  created_at TIMESTAMP(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (kms_key_name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`); err != nil {
		return fmt.Errorf("creating openframe_server_private_key_wraps: %w", err)
	}
	if _, err := tx.Exec(`
INSERT IGNORE INTO openframe_server_private_key_wraps (kms_key_name, wrapped_key, created_at)
SELECT kms_key_name, wrapped_key, created_at FROM openframe_server_private_key`); err != nil {
		return fmt.Errorf("copying the wrapped server private key: %w", err)
	}
	return nil
}

func Down_20261220000001(tx *sql.Tx) error {
	return nil
}
