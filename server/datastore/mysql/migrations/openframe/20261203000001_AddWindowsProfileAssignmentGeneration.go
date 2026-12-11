// OPENFRAME(windows-profile-hosts): retain profile identity and version assignment writes.
package openframe

import (
	"database/sql"
	"fmt"
)

func init() {
	MigrationClient.AddMigration(Up_20261203000001, Down_20261203000001)
}

// Up_20261203000001 stores assignment generations and keeps used profile UUIDs after deletion.
func Up_20261203000001(tx *sql.Tx) error {
	if err := addWindowsProfileAssignmentGeneration(tx); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		CREATE TABLE IF NOT EXISTS openframe_windows_profile_identities (
			profile_uuid VARCHAR(37) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci NOT NULL PRIMARY KEY
		) ENGINE=InnoDB`); err != nil {
		return fmt.Errorf("creating Windows profile identity registry: %w", err)
	}
	_, err := tx.Exec(`
		INSERT INTO openframe_windows_profile_identities (profile_uuid)
		SELECT known.profile_uuid FROM (
			SELECT profile_uuid FROM mdm_windows_configuration_profiles
			UNION
			SELECT profile_uuid FROM mdm_windows_configuration_profiles_pending_delete
		) known
		ON DUPLICATE KEY UPDATE profile_uuid = openframe_windows_profile_identities.profile_uuid`)
	if err != nil {
		return fmt.Errorf("seeding Windows profile identities: %w", err)
	}
	return nil
}

// addWindowsProfileAssignmentGeneration makes the column addition safe to repeat.
func addWindowsProfileAssignmentGeneration(tx *sql.Tx) error {
	exists, err := columnExists(tx, "mdm_windows_configuration_profiles", "assignment_generation")
	if err != nil {
		return fmt.Errorf("checking Windows profile assignment generation: %w", err)
	}
	if exists {
		return nil
	}
	if _, err := tx.Exec(`ALTER TABLE mdm_windows_configuration_profiles
		ADD COLUMN assignment_generation BIGINT NOT NULL DEFAULT 0`); err != nil {
		return fmt.Errorf("adding Windows profile assignment generation: %w", err)
	}
	return nil
}

// Down_20261203000001 preserves accepted generations and used UUIDs on rollback.
func Down_20261203000001(_ *sql.Tx) error {
	return nil
}
