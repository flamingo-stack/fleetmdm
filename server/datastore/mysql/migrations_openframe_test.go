// OPENFRAME(host-assignments): verifies the separate OpenFrame migration pipeline —
// openframe/docs/migrations.md
//
// IMPORTANT: the datastore test harness loads server/datastore/mysql/schema.sql,
// which is dumped from the UPSTREAM tables/ migrations only — it does NOT contain
// policy_hosts / query_hosts / migration_status_openframe. So any test that needs
// the OpenFrame tables must call ds.MigrateOpenframe(ctx) first (as this test does).
// This also guards the sync hazard documented in
// openframe/docs/upstream-sync-conflict-resolution.md: `make dump-test-schema`
// regenerates schema.sql without the OpenFrame tables.
package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	openframemigrations "github.com/fleetdm/fleet/v4/server/datastore/mysql/migrations/openframe"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/test"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func TestMigrateOpenframeIdempotent(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := context.Background()

	// schema.sql does not include the OpenFrame tables; the first call creates
	// policy_hosts / query_hosts via the separate goose client.
	require.NoError(t, ds.MigrateOpenframe(ctx))

	// Running again must be a no-op: the openframe migrations are idempotent
	// (CREATE TABLE IF NOT EXISTS) and tracked in migration_status_openframe.
	require.NoError(t, ds.MigrateOpenframe(ctx))

	// The join tables must now exist.
	for _, table := range []string{"policy_hosts", "query_hosts"} {
		var n int
		require.NoError(t,
			ds.writer(ctx).GetContext(ctx, &n,
				"SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?",
				table),
			"checking table %s exists", table)
		require.Equal(t, 1, n, "expected table %s to exist after MigrateOpenframe", table)
	}
}

func TestMigrateOpenframeWindowsProfileIdentities(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := t.Context()
	const liveUUID = "w7f2ce213-d8bd-43da-8a57-53eef246f1ac"
	const deletedUUID = "wddf8e93d-374f-4d24-86d4-99608287f206"
	_, err := ds.writer(ctx).ExecContext(ctx, `
		INSERT INTO mdm_windows_configuration_profiles (profile_uuid, name, syncml)
		VALUES (?, 'live profile', '<Replace/>')`, liveUUID)
	require.NoError(t, err)
	_, err = ds.writer(ctx).ExecContext(ctx, `
		INSERT INTO mdm_windows_configuration_profiles_pending_delete (profile_uuid, name, syncml)
		VALUES (?, 'deleted profile', '<Replace/>')`, deletedUUID)
	require.NoError(t, err)

	require.NoError(t, ds.MigrateOpenframe(ctx))

	var identities []string
	require.NoError(t, sqlx.SelectContext(ctx, ds.writer(ctx), &identities,
		`SELECT profile_uuid FROM openframe_windows_profile_identities`))
	require.ElementsMatch(t, []string{liveUUID, deletedUUID}, identities)
}

// TestMigrateOpenframeLabelsUniqueByTeam verifies 20260620000001: labels uniqueness moves
// from global UNIQUE(name) to a per-team unique over the generated column
// openframe_team_key = IFNULL(team_id, 0), so tenants can reuse label names while
// NULL-team rows (single-tenant / flag-off mode) keep the original UNIQUE(name) guarantee.
func TestMigrateOpenframeLabelsUniqueByTeam(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := context.Background()

	indexCount := func(index string) int {
		var n int
		require.NoError(t, ds.writer(ctx).GetContext(ctx, &n,
			"SELECT COUNT(*) FROM information_schema.STATISTICS WHERE table_schema = DATABASE() AND table_name = 'labels' AND index_name = ?",
			index))
		return n
	}
	colCount := func() int {
		var n int
		require.NoError(t, ds.writer(ctx).GetContext(ctx, &n,
			"SELECT COUNT(*) FROM information_schema.COLUMNS WHERE table_schema = DATABASE() AND table_name = 'labels' AND column_name = 'openframe_team_key'"))
		return n
	}

	// Baseline from schema.sql: global UNIQUE(name) present, team-scoped one absent.
	require.Positive(t, indexCount("idx_label_unique_name"))
	require.Equal(t, 0, indexCount("idx_label_team_name"))
	require.Equal(t, 0, colCount())

	require.NoError(t, ds.MigrateOpenframe(ctx))

	// After: generated column + team-scoped unique present, the global one dropped.
	require.Equal(t, 0, indexCount("idx_label_unique_name"))
	require.Positive(t, indexCount("idx_label_team_name"))
	require.Equal(t, 1, colCount())

	// Idempotent re-run.
	require.NoError(t, ds.MigrateOpenframe(ctx))
	require.Equal(t, 0, indexCount("idx_label_unique_name"))
	require.Positive(t, indexCount("idx_label_team_name"))
	require.Equal(t, 1, colCount())

	// Behavior — NULL-team rows keep the original global uniqueness (IFNULL collapses
	// them onto sentinel 0): a duplicate name with no team must still be rejected.
	_, err := ds.NewLabel(ctx, &fleet.Label{Name: "openframe-null-dup", Query: "SELECT 1"})
	require.NoError(t, err)
	_, err = ds.NewLabel(ctx, &fleet.Label{Name: "openframe-null-dup", Query: "SELECT 1"})
	require.Error(t, err, "duplicate NULL-team label name must be rejected")

	// Behavior — different teams may reuse the same label name (the multitenancy point),
	// and a team-scoped name does not collide with the NULL-team copy.
	teamA, err := ds.NewTeam(ctx, &fleet.Team{Name: "openframe-labels-a"})
	require.NoError(t, err)
	teamB, err := ds.NewTeam(ctx, &fleet.Team{Name: "openframe-labels-b"})
	require.NoError(t, err)
	_, err = ds.NewLabel(ctx, &fleet.Label{Name: "openframe-per-team", Query: "SELECT 1"})
	require.NoError(t, err)
	_, err = ds.NewLabel(ctx, &fleet.Label{Name: "openframe-per-team", Query: "SELECT 1", TeamID: &teamA.ID})
	require.NoError(t, err)
	_, err = ds.NewLabel(ctx, &fleet.Label{Name: "openframe-per-team", Query: "SELECT 1", TeamID: &teamB.ID})
	require.NoError(t, err)
	_, err = ds.NewLabel(ctx, &fleet.Label{Name: "openframe-per-team", Query: "SELECT 1", TeamID: &teamA.ID})
	require.Error(t, err, "duplicate name within the same team must be rejected")
}

// TestMigrateOpenframeApplyLabelSpecsUpsert verifies that ApplyLabelSpecs'
// INSERT ... ON DUPLICATE KEY UPDATE still upserts (not duplicates) NULL-team labels after
// 20260620000001 — the regression the generated-column unique exists to prevent: a plain
// (team_id, name) composite stops matching NULL-team rows and every spec apply would insert
// a new duplicate row instead of updating.
func TestMigrateOpenframeApplyLabelSpecsUpsert(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := context.Background()

	require.NoError(t, ds.MigrateOpenframe(ctx))

	spec := &fleet.LabelSpec{Name: "openframe-upsert", Query: "SELECT 1", Description: "v1"}
	require.NoError(t, ds.ApplyLabelSpecs(ctx, []*fleet.LabelSpec{spec}))
	spec.Description = "v2"
	require.NoError(t, ds.ApplyLabelSpecs(ctx, []*fleet.LabelSpec{spec}))

	var rows []struct {
		Description string `db:"description"`
	}
	require.NoError(t, ds.writer(ctx).SelectContext(ctx, &rows,
		"SELECT description FROM labels WHERE name = 'openframe-upsert'"))
	require.Len(t, rows, 1, "re-applying the spec must update the existing row, not insert a duplicate")
	require.Equal(t, "v2", rows[0].Description)
}

// TestMigrateOpenframeHostIdentityUniqueByTeam verifies 20260626000001: host osquery-identity
// uniqueness moves from a global UNIQUE(osquery_host_id) to a per-team unique over the generated
// column openframe_team_key = IFNULL(team_id, 0), so the same device can enroll into more than
// one tenant team while NULL-team rows (single-tenant / flag-off mode) keep the original global
// uniqueness. node_key / orbit_node_key stay global-unique (auth secrets) and must be untouched.
func TestMigrateOpenframeHostIdentityUniqueByTeam(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := context.Background()

	indexCount := func(index string) int {
		var n int
		require.NoError(t, ds.writer(ctx).GetContext(ctx, &n,
			"SELECT COUNT(*) FROM information_schema.STATISTICS WHERE table_schema = DATABASE() AND table_name = 'hosts' AND index_name = ?",
			index))
		return n
	}
	colCount := func() int {
		var n int
		require.NoError(t, ds.writer(ctx).GetContext(ctx, &n,
			"SELECT COUNT(*) FROM information_schema.COLUMNS WHERE table_schema = DATABASE() AND table_name = 'hosts' AND column_name = 'openframe_team_key'"))
		return n
	}

	// Baseline from schema.sql: global UNIQUE(osquery_host_id) present, team-scoped one absent.
	require.Positive(t, indexCount("idx_osquery_host_id"))
	require.Equal(t, 0, indexCount("idx_hosts_team_osquery_host_id"))
	require.Equal(t, 0, colCount())

	require.NoError(t, ds.MigrateOpenframe(ctx))

	// After: generated column + team-scoped unique present, the global one dropped.
	require.Equal(t, 0, indexCount("idx_osquery_host_id"))
	require.Positive(t, indexCount("idx_hosts_team_osquery_host_id"))
	require.Equal(t, 1, colCount())

	// The auth-secret uniques are left global-unique (not scoped to team).
	require.Positive(t, indexCount("idx_host_unique_nodekey"))
	require.Positive(t, indexCount("idx_host_unique_orbitnodekey"))

	// Idempotent re-run.
	require.NoError(t, ds.MigrateOpenframe(ctx))
	require.Equal(t, 0, indexCount("idx_osquery_host_id"))
	require.Positive(t, indexCount("idx_hosts_team_osquery_host_id"))

	// Behavior — NULL-team rows keep the original global uniqueness (IFNULL collapses them
	// onto sentinel 0), and different teams may hold the same osquery identity.
	newHost := func(osqueryID, nodeKey string, teamID *uint) error {
		_, err := ds.NewHost(ctx, &fleet.Host{
			DetailUpdatedAt: time.Now(),
			LabelUpdatedAt:  time.Now(),
			PolicyUpdatedAt: time.Now(),
			SeenTime:        time.Now(),
			OsqueryHostID:   &osqueryID,
			NodeKey:         &nodeKey,
			UUID:            "uuid-" + nodeKey,
			Hostname:        "host-" + nodeKey,
			TeamID:          teamID,
		})
		return err
	}
	require.NoError(t, newHost("of-mig-dup", "nk-mig-1", nil))
	require.Error(t, newHost("of-mig-dup", "nk-mig-2", nil),
		"duplicate NULL-team osquery_host_id must be rejected")

	teamA, err := ds.NewTeam(ctx, &fleet.Team{Name: "openframe-hosts-a"})
	require.NoError(t, err)
	teamB, err := ds.NewTeam(ctx, &fleet.Team{Name: "openframe-hosts-b"})
	require.NoError(t, err)
	require.NoError(t, newHost("of-mig-shared", "nk-mig-3", &teamA.ID))
	require.NoError(t, newHost("of-mig-shared", "nk-mig-4", &teamB.ID),
		"the same device identity must be allowed in a different team")
	require.Error(t, newHost("of-mig-shared", "nk-mig-5", &teamA.ID),
		"duplicate osquery_host_id within the same team must be rejected")
}

// TestMigrateOpenframeTeamsTenantUUID verifies 20260629000001: teams gains the
// openframe_tenant_uuid bridge column + unique index, idempotently.
func TestMigrateOpenframeTeamsTenantUUID(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := context.Background()

	colCount := func() int {
		var n int
		require.NoError(t, ds.writer(ctx).GetContext(ctx, &n,
			"SELECT COUNT(*) FROM information_schema.COLUMNS WHERE table_schema = DATABASE() AND table_name = 'teams' AND column_name = 'openframe_tenant_uuid'"))
		return n
	}
	idxCount := func() int {
		var n int
		require.NoError(t, ds.writer(ctx).GetContext(ctx, &n,
			"SELECT COUNT(*) FROM information_schema.STATISTICS WHERE table_schema = DATABASE() AND table_name = 'teams' AND index_name = 'idx_teams_openframe_tenant_uuid'"))
		return n
	}

	// schema.sql is upstream-only: the column/index are absent before the openframe migrations.
	require.Equal(t, 0, colCount())
	require.Equal(t, 0, idxCount())

	require.NoError(t, ds.MigrateOpenframe(ctx))
	require.Equal(t, 1, colCount())
	require.Positive(t, idxCount())

	// Idempotent re-run.
	require.NoError(t, ds.MigrateOpenframe(ctx))
	require.Equal(t, 1, colCount())
	require.Positive(t, idxCount())
}

// TestOpenframeMigrationLock verifies AcquireOpenframeMigrationLock: a second contender times
// out while the lock is held (GET_LOCK is exclusive across sessions) and succeeds after release.
func TestOpenframeMigrationLock(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := context.Background()

	release, err := ds.AcquireOpenframeMigrationLock(ctx, time.Second)
	require.NoError(t, err)

	// A concurrent run must NOT get the lock while it is held.
	_, err = ds.AcquireOpenframeMigrationLock(ctx, 0)
	require.Error(t, err)
	require.Contains(t, err.Error(), "openframe_fleet_migrations")

	release()

	// After release the lock is free again.
	release2, err := ds.AcquireOpenframeMigrationLock(ctx, time.Second)
	require.NoError(t, err)
	release2()
}

// TestMigrateOpenframeCdcTeamIdStamping verifies 20260722000001 (team_id on the Debezium
// CDC-captured tables) plus the write-path stamping:
//   - unpinned context (flag off / fork-main behavior) leaves team_id NULL;
//   - a team-pinned context stamps query_results rows;
//   - the async policy-membership collector (no pinned context) stamps each row from its
//     host's own team via the flag-gated scalar subselect.
func TestMigrateOpenframeCdcTeamIdStamping(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := context.Background()

	require.NoError(t, ds.MigrateOpenframe(ctx))
	for _, table := range []string{"activity_past", "activity_host_past", "query_results", "policy_membership"} {
		var n int
		require.NoError(t, ds.writer(ctx).GetContext(ctx, &n,
			"SELECT COUNT(*) FROM information_schema.COLUMNS WHERE table_schema = DATABASE() AND table_name = ? AND column_name = 'team_id'",
			table))
		require.Equal(t, 1, n, "expected %s.team_id after MigrateOpenframe", table)
	}

	user := test.NewUser(t, ds, "CDC User", "cdc@example.com", true)
	query := test.NewQuery(t, ds, nil, "CDC Query", "SELECT 1", user.ID, true)
	host := test.NewHost(t, ds, "cdc-host", "192.168.1.10", "cdc-key", "cdc-uuid", time.Now())

	rows := []*fleet.ScheduledQueryResultRow{
		{QueryID: query.ID, HostID: host.ID, LastFetched: time.Now().UTC().Truncate(time.Second)},
	}

	// Unpinned: team_id stays NULL — byte-identical to fork-main.
	_, err := ds.OverwriteQueryResultRows(ctx, rows, fleet.DefaultMaxQueryReportRows)
	require.NoError(t, err)
	var teamIDs []sql.NullInt64
	require.NoError(t, ds.writer(ctx).SelectContext(ctx, &teamIDs,
		"SELECT team_id FROM query_results WHERE host_id = ?", host.ID))
	require.Len(t, teamIDs, 1)
	require.False(t, teamIDs[0].Valid)

	// Pinned: stamped with the pin (overwrite deletes + reinserts the host's rows).
	pinned := fleet.NewOpenframeTeamContext(ctx, 42)
	_, err = ds.OverwriteQueryResultRows(pinned, rows, fleet.DefaultMaxQueryReportRows)
	require.NoError(t, err)
	require.NoError(t, ds.writer(ctx).SelectContext(ctx, &teamIDs,
		"SELECT team_id FROM query_results WHERE host_id = ?", host.ID))
	require.Len(t, teamIDs, 1)
	require.True(t, teamIDs[0].Valid)
	require.EqualValues(t, 42, teamIDs[0].Int64)

	// Async policy membership: stamping comes from the host row via the flag-gated subselect.
	// The gate is (multitenancy env || ctx pin); the pinned context triggers it here without
	// t.Setenv (forbidden — CreateMySQLDS forces t.Parallel), and the SQL ignores the pin value
	// and reads hosts.team_id, exactly as the unpinned production cron path does.
	team, err := ds.NewTeam(ctx, &fleet.Team{Name: "cdc-team"})
	require.NoError(t, err)
	require.NoError(t, ds.AddHostsToTeam(ctx, fleet.NewAddHostsToTeamParams(&team.ID, []uint{host.ID})))
	pol, err := ds.NewGlobalPolicy(ctx, &user.ID, fleet.PolicyPayload{Name: "cdc-policy", Query: "SELECT 1"})
	require.NoError(t, err)

	passes := true
	require.NoError(t, ds.AsyncBatchInsertPolicyMembership(pinned, []fleet.PolicyMembershipResult{
		{PolicyID: pol.ID, HostID: host.ID, Passes: &passes},
	}))
	var memberTeam sql.NullInt64
	require.NoError(t, ds.writer(ctx).GetContext(ctx, &memberTeam,
		"SELECT team_id FROM policy_membership WHERE policy_id = ? AND host_id = ?", pol.ID, host.ID))
	require.True(t, memberTeam.Valid)
	require.EqualValues(t, team.ID, memberTeam.Int64)
}

// TestMigrateOpenframeSeedGlobalAppConfig verifies 20260831000001: instance row (id = 1)
// seeded when absent, repaired when degenerate (schema.sql ships exactly that fixture),
// tenant rows and team id 1 protected.
func TestMigrateOpenframeSeedGlobalAppConfig(t *testing.T) {
	ctx := context.Background()

	readFlags := func(t *testing.T, ds *Datastore, id uint) (swInv, hostUsers, histVulns bool, orgName string) {
		var raw []byte
		require.NoError(t, ds.writer(ctx).GetContext(ctx, &raw,
			`SELECT json_value FROM app_config_json WHERE id = ?`, id))
		var ac fleet.AppConfig
		require.NoError(t, json.Unmarshal(raw, &ac))
		return ac.Features.EnableSoftwareInventory, ac.Features.EnableHostUsers,
			ac.Features.HistoricalData.Vulnerabilities, ac.OrgInfo.OrgName
	}

	t.Run("repairs the degenerate row without clobbering siblings", func(t *testing.T) {
		ds := CreateMySQLDS(t)
		// Marker outside features proves JSON_MERGE_PATCH leaves sibling keys alone.
		_, err := ds.writer(ctx).ExecContext(ctx,
			`UPDATE app_config_json SET json_value = JSON_MERGE_PATCH(json_value, '{"org_info":{"org_name":"keep-me"}}') WHERE id = 1`)
		require.NoError(t, err)

		require.NoError(t, ds.MigrateOpenframe(ctx))

		swInv, hostUsers, histVulns, orgName := readFlags(t, ds, 1)
		require.True(t, swInv)
		require.True(t, hostUsers)
		require.True(t, histVulns)
		require.Equal(t, "keep-me", orgName)
	})

	t.Run("seeds the row when absent", func(t *testing.T) {
		ds := CreateMySQLDS(t)
		_, err := ds.writer(ctx).ExecContext(ctx, `DELETE FROM app_config_json`)
		require.NoError(t, err)

		require.NoError(t, ds.MigrateOpenframe(ctx))

		swInv, hostUsers, histVulns, _ := readFlags(t, ds, 1)
		require.True(t, swInv)
		require.True(t, hostUsers)
		require.True(t, histVulns)
	})

	t.Run("tenant rows untouched, team id 1 reserved", func(t *testing.T) {
		ds := CreateMySQLDS(t)
		_, err := ds.writer(ctx).ExecContext(ctx,
			`INSERT INTO app_config_json (id, json_value) VALUES (5, '{"features":{"enable_software_inventory":false}}')`)
		require.NoError(t, err)

		require.NoError(t, ds.MigrateOpenframe(ctx))
		// Idempotent: a second run must not change anything.
		require.NoError(t, ds.MigrateOpenframe(ctx))

		swInv, _, _, _ := readFlags(t, ds, 5)
		require.False(t, swInv, "tenant rows (id > 1) must not be patched")

		team, err := ds.NewTeam(ctx, &fleet.Team{Name: "first-after-reserve"})
		require.NoError(t, err)
		require.Greater(t, team.ID, uint(1), "team id 1 is reserved for the instance config row")
	})
}

// TestMigrateOpenframeWidenSoftwareCveId verifies 20261123000001: with software_cve.id at the INT UNSIGNED
// ceiling, new CVE matches can't be stored (the prod failure of the vulnerability cron); after the migration the
// column is BIGINT UNSIGNED and inserts continue past the old ceiling.
func TestMigrateOpenframeWidenSoftwareCveId(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := t.Context()
	db := ds.writer(ctx)

	idType := func() string {
		var s string
		require.NoError(t, db.GetContext(ctx, &s,
			"SELECT COLUMN_TYPE FROM information_schema.COLUMNS WHERE table_schema = DATABASE() AND table_name = 'software_cve' AND column_name = 'id'"))
		return s
	}
	insert := func(cves ...string) error {
		vulns := make([]fleet.SoftwareVulnerability, 0, len(cves))
		for _, c := range cves {
			vulns = append(vulns, fleet.SoftwareVulnerability{SoftwareID: 1, CVE: c})
		}
		_, err := ds.InsertSoftwareVulnerabilities(ctx, vulns, fleet.NVDSource)
		return err
	}

	require.Equal(t, "int unsigned", idType())

	count := func(cves ...string) int {
		query, args, err := sqlx.In("SELECT COUNT(*) FROM software_cve WHERE cve IN (?)", cves)
		require.NoError(t, err)
		var n int
		require.NoError(t, db.GetContext(ctx, &n, query, args...))
		return n
	}

	// Put the counter at the INT UNSIGNED ceiling: the last id is handed out, after that new CVEs can't be stored.
	// Cloud SQL 8.4 fails the insert with error 1467; MySQL 8.0 turns it into a primary-key duplicate that ON
	// DUPLICATE KEY UPDATE silently applies to the existing row. Either way the new CVEs are missing.
	_, err := db.ExecContext(ctx, "ALTER TABLE software_cve AUTO_INCREMENT = 4294967295")
	require.NoError(t, err)
	require.NoError(t, insert("CVE-2000-0001"))
	_ = insert("CVE-2000-0002", "CVE-2000-0003")
	require.Zero(t, count("CVE-2000-0002", "CVE-2000-0003"))

	require.NoError(t, ds.MigrateOpenframe(ctx))
	require.Equal(t, "bigint unsigned", idType())

	// Existing rows are kept and inserts continue past the old ceiling.
	require.NoError(t, insert("CVE-2000-0002", "CVE-2000-0003"))
	var maxID uint64
	require.NoError(t, db.GetContext(ctx, &maxID, "SELECT MAX(id) FROM software_cve"))
	require.Greater(t, maxID, uint64(4294967295))
	require.Equal(t, 3, count("CVE-2000-0001", "CVE-2000-0002", "CVE-2000-0003"))

	// Idempotent re-run.
	require.NoError(t, ds.MigrateOpenframe(ctx))
	require.Equal(t, "bigint unsigned", idType())
}

// TestMigrateOpenframeWindowsEnrollmentsTeamID verifies 20261127000001: mdm_windows_enrollments gains a
// nullable team_id, rows from before keep NULL, and a second run changes nothing.
func TestMigrateOpenframeWindowsEnrollmentsTeamID(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := t.Context()
	ExecAdhocSQL(t, ds, func(q sqlx.ExtContext) error {
		_, err := q.ExecContext(ctx, `INSERT INTO mdm_windows_enrollments (mdm_device_id, mdm_hardware_id, device_state, device_type,
			device_name, enroll_type, enroll_user_id, enroll_proto_version, enroll_client_version)
			VALUES ('dev-before', 'hw-before', 'enrolled', 'CIMClient_Windows', 'pc', 'ProgrammaticEnrollment', '', '5.0', '10.0')`)
		return err
	})

	require.NoError(t, ds.MigrateOpenframe(ctx))
	var nullable string
	require.NoError(t, ds.writer(ctx).GetContext(ctx, &nullable,
		`SELECT IS_NULLABLE FROM information_schema.COLUMNS
		WHERE table_schema = DATABASE() AND table_name = 'mdm_windows_enrollments' AND column_name = 'team_id'`))
	require.Equal(t, "YES", nullable)
	var teamID sql.NullInt64
	require.NoError(t, ds.writer(ctx).GetContext(ctx, &teamID,
		`SELECT team_id FROM mdm_windows_enrollments WHERE mdm_hardware_id = 'hw-before'`))
	require.False(t, teamID.Valid, "a row from before the migration keeps no tenant")

	require.NoError(t, ds.MigrateOpenframe(ctx))
}

func TestMigrateOpenframeDiskEncryptionGeneration(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := t.Context()
	db := ds.writer(ctx)
	showCreate := func(table string) string {
		var row struct {
			Table  string `db:"Table"`
			Create string `db:"Create Table"`
		}
		require.NoError(t, sqlx.GetContext(ctx, db, &row, `SHOW CREATE TABLE `+table))
		return row.Create
	}
	const index = `KEY "idx_openframe_host_disk_encryption_team_required" ("team_id","required")`
	fromSchema := showCreate("openframe_team_disk_encryption")
	require.Contains(t, showCreate("openframe_host_disk_encryption"), index)

	_, err := db.ExecContext(ctx, `DROP TABLE openframe_team_disk_encryption`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `DROP INDEX idx_openframe_host_disk_encryption_team_required ON openframe_host_disk_encryption`)
	require.NoError(t, err)
	require.NoError(t, ds.MigrateOpenframe(ctx))
	require.NoError(t, ds.MigrateOpenframe(ctx))

	require.Equal(t, fromSchema, showCreate("openframe_team_disk_encryption"))
	require.Contains(t, showCreate("openframe_host_disk_encryption"), index)
}

func TestMigrateOpenframeWindowsWSTEP(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := t.Context()
	db := ds.writer(ctx)
	showCreate := func() string {
		var row struct {
			Table  string `db:"Table"`
			Create string `db:"Create Table"`
		}
		require.NoError(t, sqlx.GetContext(ctx, db, &row, `SHOW CREATE TABLE openframe_windows_wstep`))
		return row.Create
	}
	fromSchema := showCreate()

	_, err := db.ExecContext(ctx, `DROP TABLE openframe_windows_wstep`)
	require.NoError(t, err)
	require.NoError(t, ds.MigrateOpenframe(ctx))
	require.NoError(t, ds.MigrateOpenframe(ctx))

	require.Equal(t, fromSchema, showCreate())
}

func TestMigrateOpenframeDiskEncryptionKeyProtectorID(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := t.Context()
	db := ds.writer(ctx)

	columnType := func(column string) string {
		var columnType string
		err := db.GetContext(ctx, &columnType,
			"SELECT COLUMN_TYPE FROM information_schema.COLUMNS WHERE table_schema = DATABASE() AND table_name = 'openframe_host_disk_encryption' AND column_name = ?",
			column)
		if errors.Is(err, sql.ErrNoRows) {
			return ""
		}
		require.NoError(t, err)
		return columnType
	}

	_, err := db.ExecContext(ctx, "ALTER TABLE openframe_host_disk_encryption DROP COLUMN encrypted_key_sha256, DROP COLUMN key_protector_id")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx,
		"INSERT INTO openframe_host_disk_encryption (host_id, team_id, required, key_stored_at) VALUES (1, NULL, 1, NOW(6))")
	require.NoError(t, err)

	require.NoError(t, ds.MigrateOpenframe(ctx))
	require.Equal(t, "varchar(38)", columnType("key_protector_id"))
	require.Equal(t, "char(64)", columnType("encrypted_key_sha256"))

	var keyProtectorID, encryptedKeySHA256 string
	require.NoError(t, db.QueryRowxContext(ctx,
		"SELECT key_protector_id, encrypted_key_sha256 FROM openframe_host_disk_encryption WHERE host_id = 1").
		Scan(&keyProtectorID, &encryptedKeySHA256))
	require.Empty(t, keyProtectorID, "a key stored before the migration has no Key ID")
	require.Empty(t, encryptedKeySHA256)

	tx, err := db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback() //nolint:errcheck
	require.NoError(t, openframemigrations.Up_20261213000001(tx.Tx), "a second run finds both columns and changes nothing")
	require.NoError(t, openframemigrations.Down_20261213000001(tx.Tx))
}

func TestMigrateOpenframeHostMDMWithoutWindowsMDM(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := t.Context()
	db := ds.writer(ctx)
	h := test.NewHost(t, ds, "hm-off", "", "hm-off-key", "hm-off-osq", time.Now())
	_, err := db.ExecContext(ctx, "UPDATE hosts SET platform = 'windows' WHERE id = ?", h.ID)
	require.NoError(t, err)
	require.NoError(t, ds.SetOrUpdateMDMData(ctx, h.ID, false, true, "https://intune.example.com", false, "Intune", "", false))
	_, err = db.ExecContext(ctx,
		"UPDATE app_config_json SET json_value = JSON_SET(json_value, '$.mdm.windows_enabled_and_configured', false) WHERE id = 1")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "DROP TABLE IF EXISTS openframe_host_mdm")
	require.NoError(t, err)

	tx, err := db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback() //nolint:errcheck
	require.NoError(t, openframemigrations.Up_20261215000001(tx.Tx))
	var count int
	require.NoError(t, tx.GetContext(ctx, &count, "SELECT COUNT(*) FROM openframe_host_mdm"))
	require.Zero(t, count, "Windows MDM off: the table is created and left empty")
}

func TestMigrateOpenframeHostMDM(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := t.Context()
	db := ds.writer(ctx)
	team, err := ds.NewTeam(ctx, &fleet.Team{Name: "openframe-host-mdm"})
	require.NoError(t, err)

	newHost := func(name, platform string) *fleet.Host {
		h := test.NewHost(t, ds, name, "", name+"-key", name+"-osq", time.Now())
		_, err := db.ExecContext(ctx, "UPDATE hosts SET platform = ?, team_id = ? WHERE id = ?", platform, team.ID, h.ID)
		require.NoError(t, err)
		return h
	}
	enrolled, intune, unknown, mac := newHost("hm-fleet", "windows"), newHost("hm-intune", "windows"), newHost("hm-new", "windows"), newHost("hm-mac", "darwin")
	require.NoError(t, ds.SetOrUpdateMDMData(ctx, enrolled.ID, false, true, "https://fleet.example.com", false, fleet.WellKnownMDMFleet, "", false))
	require.NoError(t, ds.SetOrUpdateHostDisksEncryption(ctx, enrolled.ID, true, new(fleet.BitLockerProtectionStatusOn)))
	require.NoError(t, ds.SetOrUpdateMDMData(ctx, intune.ID, true, true, "https://intune.example.com", false, "Intune", "", false))
	require.NoError(t, ds.SetOrUpdateHostDisksEncryption(ctx, intune.ID, false, new(fleet.BitLockerProtectionStatusOff)))
	require.NoError(t, ds.SetOrUpdateMDMData(ctx, mac.ID, false, true, "https://fleet.example.com", false, fleet.WellKnownMDMFleet, "", false))

	_, err = db.ExecContext(ctx, "DROP TABLE IF EXISTS openframe_host_mdm")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx,
		"UPDATE app_config_json SET json_value = JSON_SET(json_value, '$.mdm.windows_enabled_and_configured', true) WHERE id = 1")
	require.NoError(t, err)
	require.NoError(t, ds.MigrateOpenframe(ctx))

	type row struct {
		HostID           uint    `db:"host_id"`
		TeamID           *uint   `db:"team_id"`
		MDMEnrolled      *bool   `db:"mdm_enrolled"`
		MDMName          string  `db:"mdm_name"`
		IsServer         *bool   `db:"is_server"`
		ConversionStatus *int    `db:"bitlocker_conversion_status"`
		ProtectionStatus *int    `db:"bitlocker_protection_status"`
		EnrollError      string  `db:"enroll_error"`
		LastCheckInAt    *string `db:"last_mdm_checkin_at"`
	}
	var rows []row
	require.NoError(t, sqlx.SelectContext(ctx, db, &rows, `
		SELECT host_id, team_id, mdm_enrolled, mdm_name, is_server, bitlocker_conversion_status, bitlocker_protection_status,
			enroll_error, last_mdm_checkin_at
		FROM openframe_host_mdm ORDER BY host_id`))
	require.Equal(t, []row{
		{HostID: enrolled.ID, TeamID: &team.ID, MDMEnrolled: new(true), MDMName: fleet.WellKnownMDMFleet, IsServer: new(false),
			ConversionStatus: new(fleet.BitLockerConversionStatusFullyEncrypted), ProtectionStatus: new(fleet.BitLockerProtectionStatusOn)},
		{HostID: intune.ID, TeamID: &team.ID, MDMEnrolled: new(true), MDMName: "Intune", IsServer: new(true),
			ProtectionStatus: new(fleet.BitLockerProtectionStatusOff)},
		{HostID: unknown.ID, TeamID: &team.ID},
	}, rows, "every Windows host with its last known state; a disk not fully encrypted has no conversion status yet")

	_, err = db.ExecContext(ctx, "UPDATE openframe_host_mdm SET enroll_error = 'kept' WHERE host_id = ?", unknown.ID)
	require.NoError(t, err)
	tx, err := db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback() //nolint:errcheck
	require.NoError(t, openframemigrations.Up_20261215000001(tx.Tx), "a second run")
	var kept string
	require.NoError(t, tx.GetContext(ctx, &kept, "SELECT enroll_error FROM openframe_host_mdm WHERE host_id = ?", unknown.ID))
	require.Equal(t, "kept", kept, "a second run leaves the rows as they are")
	require.NoError(t, openframemigrations.Down_20261215000001(tx.Tx))
}
