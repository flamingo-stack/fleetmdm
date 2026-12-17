// OPENFRAME(windows-host-mdm): MDM and BitLocker facts of every Windows host — openframe/docs/windows-host-mdm.md
package openframe

import (
	"database/sql"
	"errors"
	"fmt"
)

func init() {
	MigrationClient.AddMigration(Up_20261215000001, Down_20261215000001)
}

// Up_20261215000001 adds `openframe_host_mdm`, one row per Windows host with its tenant team, and, where Windows MDM is
// on, fills it from host_mdm and host_disks, so that every host has its last known state before it next reports.
//
// Idempotent.
func Up_20261215000001(tx *sql.Tx) error {
	if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS openframe_host_mdm (
  host_id INT UNSIGNED NOT NULL,
  team_id INT UNSIGNED DEFAULT NULL,
  mdm_enrolled TINYINT(1) DEFAULT NULL,
  mdm_name VARCHAR(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '',
  is_server TINYINT(1) DEFAULT NULL,
  windows_edition_id VARCHAR(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '',
  enroll_error VARCHAR(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '',
  enroll_error_at TIMESTAMP(6) NULL DEFAULT NULL,
  bitlocker_conversion_status TINYINT UNSIGNED DEFAULT NULL,
  bitlocker_protection_status TINYINT UNSIGNED DEFAULT NULL,
  last_mdm_checkin_at TIMESTAMP(6) NULL DEFAULT NULL,
  updated_at TIMESTAMP(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (host_id),
  KEY idx_openframe_host_mdm_team_id (team_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`); err != nil {
		return fmt.Errorf("creating openframe_host_mdm: %w", err)
	}
	var windowsMDM bool
	if err := tx.QueryRow(`
SELECT COALESCE(JSON_EXTRACT(json_value, '$.mdm.windows_enabled_and_configured') = true, false)
FROM app_config_json WHERE id = 1`).Scan(&windowsMDM); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("reading whether Windows MDM is on: %w", err)
	}
	if !windowsMDM {
		return nil
	}
	if _, err := tx.Exec(`
INSERT INTO openframe_host_mdm (host_id, team_id, mdm_enrolled, mdm_name, is_server, bitlocker_conversion_status, bitlocker_protection_status)
SELECT
  h.id,
  h.team_id,
  hm.enrolled,
  CASE WHEN hm.enrolled = 1 THEN COALESCE(mdms.name, '') ELSE '' END,
  hm.is_server,
  CASE WHEN hd.encrypted = 1 THEN 1 END,
  hd.bitlocker_protection_status
FROM hosts h
LEFT JOIN host_mdm hm ON hm.host_id = h.id
LEFT JOIN mobile_device_management_solutions mdms ON mdms.id = hm.mdm_id
LEFT JOIN host_disks hd ON hd.host_id = h.id
WHERE h.platform = 'windows'
  AND NOT EXISTS (SELECT 1 FROM openframe_host_mdm o WHERE o.host_id = h.id)`); err != nil {
		return fmt.Errorf("filling openframe_host_mdm: %w", err)
	}
	return nil
}

func Down_20261215000001(_ *sql.Tx) error {
	return nil
}
