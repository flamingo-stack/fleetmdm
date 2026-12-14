// OPENFRAME(windows-disk-encryption): the BitLocker Key ID of the stored key — openframe/docs/windows-disk-encryption.md
package openframe

import (
	"database/sql"
	"fmt"
)

func init() {
	MigrationClient.AddMigration(Up_20261213000001, Down_20261213000001)
}

// Up_20261213000001 adds to `openframe_host_disk_encryption` the BitLocker Key ID fleetd sends with a key and the SHA-256
// of the stored key's encrypted value, which ties the ID to that key. Neither is secret, so the table stays capturable by
// the CDC connector.
//
// Idempotent.
func Up_20261213000001(tx *sql.Tx) error {
	columns := []struct{ name, definition string }{
		{"key_protector_id", "VARCHAR(38) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' AFTER key_stored_at"},
		{"encrypted_key_sha256", "CHAR(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' AFTER key_protector_id"},
	}
	for _, column := range columns {
		exists, err := columnExists(tx, "openframe_host_disk_encryption", column.name)
		if err != nil {
			return fmt.Errorf("checking openframe_host_disk_encryption.%s: %w", column.name, err)
		}
		if exists {
			continue
		}
		if _, err := tx.Exec(`ALTER TABLE openframe_host_disk_encryption ADD COLUMN ` + column.name + ` ` + column.definition); err != nil {
			return fmt.Errorf("adding openframe_host_disk_encryption.%s: %w", column.name, err)
		}
	}
	return nil
}

func Down_20261213000001(_ *sql.Tx) error {
	return nil
}
