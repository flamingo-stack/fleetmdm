// OPENFRAME(kafka-result-log): per-query Kafka topic for result logs — openframe/docs/kafka-result-log.md
package openframe

import (
	"database/sql"
	"fmt"
)

func init() {
	MigrationClient.AddMigration(Up_20261215000002, Down_20261215000002)
}

func Up_20261215000002(tx *sql.Tx) error {
	const (
		table  = "queries"
		column = "openframe_result_topic"
	)

	hasCol, err := columnExists(tx, table, column)
	if err != nil {
		return fmt.Errorf("checking %s.%s column: %w", table, column, err)
	}
	if hasCol {
		return nil
	}

	if _, err := tx.Exec("ALTER TABLE queries ADD COLUMN openframe_result_topic VARCHAR(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("adding %s.%s column: %w", table, column, err)
	}
	return nil
}

func Down_20261215000002(tx *sql.Tx) error {
	return nil
}
