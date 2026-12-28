// OPENFRAME(software-signal) — openframe/docs/software-windows-details.md
package mysql

import (
	"context"
	"fmt"
	"testing"
	"time"

	openframemigrations "github.com/fleetdm/fleet/v4/server/datastore/mysql/migrations/openframe"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/ptr"
	"github.com/fleetdm/fleet/v4/server/test"
	"github.com/stretchr/testify/require"
)

func TestOpenframeSoftwareSignal(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := t.Context()
	host := test.NewHost(t, ds, "host", "", "key", "uuid", time.Now())
	db := ds.writer(ctx)
	read := func() time.Time {
		t.Helper()
		var stamp time.Time
		require.NoError(t, db.GetContext(ctx, &stamp, "SELECT software_changed_at FROM host_updates WHERE host_id=?", host.ID))
		return stamp
	}
	report := func(items ...fleet.Software) {
		t.Helper()
		_, err := ds.UpdateHostSoftware(ctx, host.ID, items)
		require.NoError(t, err)
	}
	app := fleet.Software{Name: "Editor", Version: "1", Source: "programs"}
	report(app)
	first := read()
	report(app)
	require.Equal(t, first, read())
	opened := time.Now().UTC().Truncate(time.Second)
	app.LastOpenedAt = &opened
	report(app)
	require.Equal(t, first, read(), "launch only")
	var stored time.Time
	require.NoError(t, db.GetContext(ctx, &stored, "SELECT last_opened_at FROM host_software WHERE host_id=?", host.ID))
	require.True(t, opened.Equal(stored))

	// Force a clock tie or reversal without sleeping or depending on machine speed.
	_, err := db.ExecContext(ctx, "UPDATE host_updates SET software_changed_at=NOW(6)+INTERVAL 1 HOUR WHERE host_id=?", host.ID)
	require.NoError(t, err)
	before := read()
	app.Version = "2"
	report(app)
	require.Equal(t, before.Add(time.Microsecond), read(), "one signal for delete + insert")
	report()
	require.Equal(t, before.Add(2*time.Microsecond), read(), "last uninstall")
	report()
	require.Equal(t, before.Add(2*time.Microsecond), read(), "still empty")
}

func TestOpenframeSoftwareSignalWindows(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := t.Context()
	host := test.NewHost(t, ds, "win", "", "key", "uuid", time.Now())
	db := ds.writer(ctx)
	var apps []fleet.Software
	details := map[string]fleet.SoftwareWindowsDetails{}
	var sample string
	addApp := func(i int) {
		t.Helper()
		app := fleet.Software{Name: fmt.Sprintf("App %d", i), Version: "1", Source: "programs"}
		apps = append(apps, app)
		raw, err := app.ComputeRawChecksum()
		require.NoError(t, err)
		sample = string(raw)
		details[sample] = fleet.SoftwareWindowsDetails{ArpKey: ptr.String("Example"), SystemComponent: ptr.Bool(false)}
	}
	for i := 0; i <= openframeHostSoftwareWindowsDetailsBatchSize; i++ {
		addApp(i)
	}
	_, err := ds.UpdateHostSoftware(ctx, host.ID, apps)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "UPDATE host_updates SET software_changed_at=NOW(6)+INTERVAL 1 HOUR, software_updated_at='2020-01-01' WHERE host_id=?", host.ID)
	require.NoError(t, err)
	var base time.Time
	require.NoError(t, db.GetContext(ctx, &base, "SELECT software_changed_at FROM host_updates WHERE host_id=?", host.ID))
	check := func(changes int) {
		t.Helper()
		require.NoError(t, ds.OpenframeReplaceHostSoftwareWindowsDetails(ctx, host.ID, details))
		var stamp time.Time
		require.NoError(t, db.GetContext(ctx, &stamp, "SELECT software_changed_at FROM host_updates WHERE host_id=? AND software_updated_at='2020-01-01'", host.ID))
		require.Equal(t, base.Add(time.Duration(changes)*time.Microsecond), stamp)
	}
	check(1)
	check(1)
	details[sample] = fleet.SoftwareWindowsDetails{ArpKey: ptr.String("example"), SystemComponent: ptr.Bool(false)}
	check(2)
	details[sample] = fleet.SoftwareWindowsDetails{ArpKey: ptr.String("example")}
	check(3)
	delete(details, sample)
	check(4)
	clear(details)
	check(5)
	check(5)
}

func TestOpenframeSoftwareSignalRollback(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := t.Context()
	host := test.NewHost(t, ds, "host", "", "key", "uuid", time.Now())
	db := ds.writer(ctx)
	app := fleet.Software{Name: "Editor", Version: "1", Source: "programs"}
	_, err := ds.UpdateHostSoftware(ctx, host.ID, []fleet.Software{app})
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `CREATE TRIGGER reject_signal BEFORE UPDATE ON host_updates
		FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'signal failed'`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.ExecContext(context.Background(), "DROP TRIGGER reject_signal")
		require.NoError(t, err)
	})
	_, err = ds.UpdateHostSoftware(ctx, host.ID, nil)
	require.ErrorContains(t, err, "signal failed")
	raw, err := app.ComputeRawChecksum()
	require.NoError(t, err)
	err = ds.OpenframeReplaceHostSoftwareWindowsDetails(ctx, host.ID, map[string]fleet.SoftwareWindowsDetails{
		string(raw): {ArpKey: ptr.String("Editor")},
	})
	require.ErrorContains(t, err, "signal failed")
	var count int
	require.NoError(t, db.GetContext(ctx, &count, "SELECT COUNT(*) FROM host_software WHERE host_id=?", host.ID))
	require.Equal(t, 1, count)
	require.NoError(t, db.GetContext(ctx, &count, "SELECT COUNT(*) FROM host_software_windows_details WHERE host_id=?", host.ID))
	require.Zero(t, count)
}

func TestOpenframeSoftwareSignalMigration(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := t.Context()
	legacy := test.NewHost(t, ds, "legacy", "", "key1", "uuid1", time.Now())
	active := test.NewHost(t, ds, "active", "", "key2", "uuid2", time.Now())
	db := ds.writer(ctx)
	_, err := db.ExecContext(ctx, "ALTER TABLE host_updates DROP COLUMN software_changed_at")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "INSERT INTO host_software (host_id, software_id) VALUES (?,1), (?,2)", legacy.ID, active.ID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "INSERT INTO host_updates (host_id, software_updated_at) VALUES (?, '2020-01-01')", active.ID)
	require.NoError(t, err)
	migrate := func() {
		t.Helper()
		tx, err := db.BeginTxx(ctx, nil)
		require.NoError(t, err)
		defer tx.Rollback()
		require.NoError(t, openframemigrations.Up_20261223000001(tx.Tx))
		require.NoError(t, tx.Commit())
	}
	migrate()
	migrate()
	var ids []uint
	require.NoError(t, db.SelectContext(ctx, &ids, `SELECT host_id FROM host_updates WHERE software_changed_at IS NULL
		AND ((host_id=? AND software_updated_at IS NULL) OR (host_id=? AND software_updated_at='2020-01-01'))`, legacy.ID, active.ID))
	require.ElementsMatch(t, []uint{legacy.ID, active.ID}, ids)
}
