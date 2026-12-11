// OPENFRAME(windows-profile-hosts): explicit Windows profile delivery and tenant-attributed status.
package openframe

import (
	"database/sql"
	"fmt"
)

func init() {
	MigrationClient.AddMigration(Up_20261202000001, Down_20261202000001)
}

// Up_20261202000001 stores explicit recipients and attributes status rows to their Fleet hosts.
func Up_20261202000001(tx *sql.Tx) error {
	if _, err := tx.Exec(`
		CREATE TABLE IF NOT EXISTS openframe_windows_profile_hosts (
			profile_uuid VARCHAR(37) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci NOT NULL,
			host_id INT UNSIGNED NOT NULL,
			PRIMARY KEY (profile_uuid, host_id),
			KEY (host_id),
			FOREIGN KEY (profile_uuid) REFERENCES mdm_windows_configuration_profiles (profile_uuid) ON DELETE CASCADE,
			FOREIGN KEY (host_id) REFERENCES hosts (id) ON DELETE CASCADE
		) ENGINE=InnoDB`); err != nil {
		return fmt.Errorf("creating Windows profile host assignments: %w", err)
	}

	if err := addWindowsProfileStatusIdentityColumn(tx, "team_id"); err != nil {
		return err
	}
	if err := addWindowsProfileStatusIdentityColumn(tx, "host_id"); err != nil {
		return err
	}
	hasHostIndex, err := indexExists(tx, "host_mdm_windows_profiles", "idx_windows_profile_host")
	if err != nil {
		return err
	}
	if !hasHostIndex {
		if _, err := tx.Exec(`ALTER TABLE host_mdm_windows_profiles ADD INDEX idx_windows_profile_host (host_id)`); err != nil {
			return fmt.Errorf("adding Windows profile status host index: %w", err)
		}
	}

	// Scope historical rows through the live or retained profile and a single host in that
	// tenant. A legacy row with ambiguous or unverifiable ownership stays unattributed.
	if _, err := tx.Exec(`
		UPDATE host_mdm_windows_profiles s
		LEFT JOIN mdm_windows_configuration_profiles p ON p.profile_uuid = s.profile_uuid
		LEFT JOIN mdm_windows_configuration_profiles_pending_delete d ON d.profile_uuid = s.profile_uuid
		JOIN hosts h ON h.uuid = s.host_uuid AND h.team_id = COALESCE(p.team_id, d.team_id)
		LEFT JOIN hosts other ON other.uuid = h.uuid AND other.id <> h.id
		SET s.team_id = h.team_id, s.host_id = h.id
		WHERE s.team_id IS NULL AND s.host_id IS NULL AND h.platform = 'windows'
			AND other.id IS NULL AND h.team_id <> 0`); err != nil {
		return fmt.Errorf("backfilling Windows profile status identities: %w", err)
	}

	return nil
}

// addWindowsProfileStatusIdentityColumn makes each status identity DDL step retryable.
func addWindowsProfileStatusIdentityColumn(tx *sql.Tx, column string) error {
	exists, err := columnExists(tx, "host_mdm_windows_profiles", column)
	if err != nil {
		return err
	}
	if !exists {
		if _, err := tx.Exec("ALTER TABLE host_mdm_windows_profiles ADD COLUMN " + column + " INT UNSIGNED NULL"); err != nil {
			return fmt.Errorf("adding Windows profile status %s: %w", column, err)
		}
	}
	return nil
}

// Down_20261202000001 preserves assignments and attributed status rows on rollback.
func Down_20261202000001(tx *sql.Tx) error {
	return nil
}
