// OPENFRAME(server-private-key-kms)
package mysql

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	openframemigrations "github.com/fleetdm/fleet/v4/server/datastore/mysql/migrations/openframe"
	"github.com/go-sql-driver/mysql"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

const openframeTestKMSKey = "projects/p/locations/l/keyRings/r/cryptoKeys/k"

var openframeDiscardLogger = slog.New(slog.DiscardHandler)

var _ OpenframeKeyWrapper = (*openframeFakeKeyWrapper)(nil)

type openframeFakeKeyWrapper struct {
	encrypts   atomic.Int32
	decrypts   atomic.Int32
	decryptErr error
	denied     map[string]bool
}

func (w *openframeFakeKeyWrapper) Encrypt(_ context.Context, keyName string, plaintext, aad []byte) ([]byte, error) {
	w.encrypts.Add(1)
	if w.denied[keyName] {
		return nil, errors.New("permission denied on " + keyName)
	}
	return append(openframeFakeWrapPrefix(keyName, string(aad)), plaintext...), nil
}

func (w *openframeFakeKeyWrapper) Decrypt(_ context.Context, keyName string, ciphertext, aad []byte) ([]byte, error) {
	w.decrypts.Add(1)
	if w.decryptErr != nil {
		return nil, w.decryptErr
	}
	if w.denied[keyName] {
		return nil, errors.New("permission denied on " + keyName)
	}
	prefix := openframeFakeWrapPrefix(keyName, string(aad))
	if !bytes.HasPrefix(ciphertext, prefix) {
		return nil, errors.New("wrapped with another key")
	}
	return bytes.Clone(ciphertext[len(prefix):]), nil
}

func openframeFakeWrapPrefix(keyName, aad string) []byte {
	return []byte(keyName + "|" + aad + "|")
}

func openframeFakeServerKeyWrap(keyName, key string) []byte {
	return append(openframeFakeWrapPrefix(keyName, openframeServerPrivateKeyAAD), key...)
}

func openframeFixedKey(key string) func() (string, error) {
	return func() (string, error) { return key, nil }
}

func TestOpenframeLoadServerPrivateKey(t *testing.T) {
	ds := CreateMySQLDS(t)

	cases := []struct {
		name string
		fn   func(t *testing.T, ds *Datastore)
	}{
		{"CreatesAndReloads", testOpenframeServerPrivateKeyCreatesAndReloads},
		{"AnotherKeyAddsItsWrap", testOpenframeServerPrivateKeyAnotherKeyAddsItsWrap},
		{"AnotherKeyStartsWithoutIt", testOpenframeServerPrivateKeyAnotherKeyStartsWithoutIt},
		{"DecryptError", testOpenframeServerPrivateKeyDecryptError},
		{"RefusesOverEncryptedData", testOpenframeServerPrivateKeyRefusesOverEncryptedData},
		{"ConcurrentStartsAgree", testOpenframeServerPrivateKeyConcurrentStartsAgree},
		{"ConcurrentClustersAgree", testOpenframeServerPrivateKeyConcurrentClustersAgree},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			defer TruncateTables(t, ds)
			c.fn(t, ds)
		})
	}
}

func testOpenframeServerPrivateKeyCreatesAndReloads(t *testing.T, ds *Datastore) {
	ctx := t.Context()
	db := ds.writer(ctx)
	wrapper := &openframeFakeKeyWrapper{}

	key, err := OpenframeLoadServerPrivateKey(ctx, db, openframeDiscardLogger, wrapper, openframeTestKMSKey, openframeFixedKey("first-key-0123456789abcdef0123456789"))
	require.NoError(t, err)
	require.Equal(t, "first-key-0123456789abcdef0123456789", key)
	require.EqualValues(t, 1, wrapper.encrypts.Load())

	require.Equal(t, []openframeServerPrivateKeyRow{
		{KMSKeyName: openframeTestKMSKey, WrappedKey: openframeFakeServerKeyWrap(openframeTestKMSKey, "first-key-0123456789abcdef0123456789")},
	}, openframeStoredServerPrivateKeyWraps(t, db))

	key, err = OpenframeLoadServerPrivateKey(ctx, db, openframeDiscardLogger, wrapper, openframeTestKMSKey, func() (string, error) {
		t.Fatal("a stored key must not be regenerated")
		return "", nil
	})
	require.NoError(t, err)
	require.Equal(t, "first-key-0123456789abcdef0123456789", key)
	require.EqualValues(t, 1, wrapper.encrypts.Load())
}

func testOpenframeServerPrivateKeyAnotherKeyAddsItsWrap(t *testing.T, ds *Datastore) {
	ctx := t.Context()
	db := ds.writer(ctx)
	wrapper := &openframeFakeKeyWrapper{}

	_, err := OpenframeLoadServerPrivateKey(ctx, db, openframeDiscardLogger, wrapper, openframeTestKMSKey, openframeFixedKey("key-a"))
	require.NoError(t, err)

	other := "projects/p/locations/l/keyRings/r/cryptoKeys/other"
	var logs strings.Builder
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	key, err := OpenframeLoadServerPrivateKey(ctx, db, logger, wrapper, other, func() (string, error) {
		t.Fatal("a stored key must not be regenerated for another KMS key")
		return "", nil
	})
	require.NoError(t, err)
	require.Equal(t, "key-a", key)
	require.ElementsMatch(t, []openframeServerPrivateKeyRow{
		{KMSKeyName: openframeTestKMSKey, WrappedKey: openframeFakeServerKeyWrap(openframeTestKMSKey, "key-a")},
		{KMSKeyName: other, WrappedKey: openframeFakeServerKeyWrap(other, "key-a")},
	}, openframeStoredServerPrivateKeyWraps(t, db))
	require.Contains(t, logs.String(), "level=WARN")
	require.Contains(t, logs.String(), "kms_key="+other)
	require.Contains(t, logs.String(), "unwrapped_with="+openframeTestKMSKey)
	require.NotContains(t, logs.String(), "key-a")

	before := wrapper.encrypts.Load()
	key, err = OpenframeLoadServerPrivateKey(ctx, db, openframeDiscardLogger, wrapper, other, openframeFixedKey("key-b"))
	require.NoError(t, err)
	require.Equal(t, "key-a", key)
	require.Equal(t, before, wrapper.encrypts.Load())
}

func testOpenframeServerPrivateKeyAnotherKeyStartsWithoutIt(t *testing.T, ds *Datastore) {
	ctx := t.Context()
	db := ds.writer(ctx)

	_, err := OpenframeLoadServerPrivateKey(ctx, db, openframeDiscardLogger, &openframeFakeKeyWrapper{}, openframeTestKMSKey, openframeFixedKey("key-a"))
	require.NoError(t, err)

	other := "projects/p/locations/l/keyRings/r/cryptoKeys/other"
	denied := &openframeFakeKeyWrapper{denied: map[string]bool{openframeTestKMSKey: true}}
	var logs strings.Builder
	key, err := OpenframeLoadServerPrivateKey(ctx, db, slog.New(slog.NewTextHandler(&logs, nil)), denied, other, func() (string, error) {
		t.Fatal("a second server private key must not be generated")
		return "", nil
	})
	require.NoError(t, err)
	require.Empty(t, key)
	require.Contains(t, logs.String(), "level=WARN")
	require.Contains(t, logs.String(), "starting without the server private key")
	require.Contains(t, logs.String(), "kms_key="+other)
	require.Contains(t, logs.String(), "permission denied on "+openframeTestKMSKey)
	require.Zero(t, denied.encrypts.Load())
	require.Len(t, openframeStoredServerPrivateKeyWraps(t, db), 1)

	key, err = OpenframeLoadServerPrivateKey(ctx, db, openframeDiscardLogger, &openframeFakeKeyWrapper{}, other, openframeFixedKey("key-b"))
	require.NoError(t, err)
	require.Equal(t, "key-a", key, "the next start adds the wrap once it can unwrap a stored one")
	require.Len(t, openframeStoredServerPrivateKeyWraps(t, db), 2)
}

func testOpenframeServerPrivateKeyDecryptError(t *testing.T, ds *Datastore) {
	ctx := t.Context()
	db := ds.writer(ctx)

	_, err := OpenframeLoadServerPrivateKey(ctx, db, openframeDiscardLogger, &openframeFakeKeyWrapper{}, openframeTestKMSKey, openframeFixedKey("key-a"))
	require.NoError(t, err)

	failing := &openframeFakeKeyWrapper{decryptErr: errors.New("permission denied")}
	_, err = OpenframeLoadServerPrivateKey(ctx, db, openframeDiscardLogger, failing, openframeTestKMSKey, openframeFixedKey("key-b"))
	require.ErrorContains(t, err, "permission denied")
	require.Zero(t, failing.encrypts.Load())
}

func testOpenframeServerPrivateKeyRefusesOverEncryptedData(t *testing.T, ds *Datastore) {
	ctx := t.Context()
	db := ds.writer(ctx)

	for _, stmt := range []string{
		`INSERT INTO secret_variables (name, value) VALUES ('OPENFRAME_TEST', 'ciphertext')`,
		`INSERT INTO mdm_config_assets (name, value, md5_checksum) VALUES ('apns_key', 'ciphertext', UNHEX(MD5('ciphertext')))`,
	} {
		_, err := db.ExecContext(ctx, stmt)
		require.NoError(t, err)
	}

	wrapper := &openframeFakeKeyWrapper{}
	_, err := OpenframeLoadServerPrivateKey(ctx, db, openframeDiscardLogger, wrapper, openframeTestKMSKey, openframeFixedKey("key-a"))
	require.ErrorContains(t, err, "mdm_config_assets, secret_variables already hold data encrypted with another key")
	require.Zero(t, wrapper.encrypts.Load())

	require.Empty(t, openframeStoredServerPrivateKeyWraps(t, db))
}

func testOpenframeServerPrivateKeyConcurrentStartsAgree(t *testing.T, ds *Datastore) {
	ctx := t.Context()
	db := ds.writer(ctx)
	wrapper := &openframeFakeKeyWrapper{}

	const servers = 7
	keys := make([]string, servers)
	errs := make([]error, servers)
	var wg sync.WaitGroup
	for i := range servers {
		wg.Go(func() {
			keys[i], errs[i] = OpenframeLoadServerPrivateKey(ctx, db, openframeDiscardLogger, wrapper, openframeTestKMSKey,
				openframeFixedKey(fmt.Sprintf("candidate-%d-0123456789abcdef0123456789", i)))
		})
	}
	wg.Wait()

	for i := range servers {
		require.NoError(t, errs[i])
		require.Equal(t, keys[0], keys[i])
	}
	require.Len(t, openframeStoredServerPrivateKeyWraps(t, db), 1)
}

func testOpenframeServerPrivateKeyConcurrentClustersAgree(t *testing.T, ds *Datastore) {
	ctx := t.Context()
	db := ds.writer(ctx)
	wrapper := &openframeFakeKeyWrapper{}

	const clusters = 7
	keys := make([]string, clusters)
	errs := make([]error, clusters)
	var wg sync.WaitGroup
	for i := range clusters {
		wg.Go(func() {
			keys[i], errs[i] = OpenframeLoadServerPrivateKey(ctx, db, openframeDiscardLogger, wrapper,
				fmt.Sprintf("projects/p/locations/l/keyRings/r/cryptoKeys/cluster-%d", i),
				openframeFixedKey(fmt.Sprintf("candidate-%d-0123456789abcdef0123456789", i)))
		})
	}
	wg.Wait()

	for i := range clusters {
		require.NoError(t, errs[i])
		require.Equal(t, keys[0], keys[i])
	}
	rows := openframeStoredServerPrivateKeyWraps(t, db)
	require.Len(t, rows, clusters)
	for _, row := range rows {
		require.Equal(t, openframeFakeServerKeyWrap(row.KMSKeyName, keys[0]), row.WrappedKey)
	}
}

func openframeStoredServerPrivateKeyWraps(t *testing.T, db sqlx.QueryerContext) []openframeServerPrivateKeyRow {
	var rows []openframeServerPrivateKeyRow
	require.NoError(t, sqlx.SelectContext(t.Context(), db, &rows,
		`SELECT kms_key_name, wrapped_key FROM openframe_server_private_key_wraps ORDER BY kms_key_name`))
	return rows
}

func TestOpenframeLoadServerPrivateKeyMissingTable(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { sqlDB.Close() })
	db := sqlx.NewDb(sqlDB, "mysql")

	mock.ExpectQuery("SELECT kms_key_name, wrapped_key FROM openframe_server_private_key_wraps").
		WillReturnError(&mysql.MySQLError{Number: 1146, Message: "Table 'fleet.openframe_server_private_key_wraps' doesn't exist"})

	_, err = OpenframeLoadServerPrivateKey(t.Context(), db, openframeDiscardLogger, &openframeFakeKeyWrapper{}, openframeTestKMSKey, openframeFixedKey("key"))
	require.ErrorContains(t, err, "run fleet prepare db first")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMigrateOpenframeServerPrivateKeyTableMatchesSchema(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := t.Context()
	db := ds.writer(ctx)

	showCreate := func() string {
		var row struct {
			Table  string `db:"Table"`
			Create string `db:"Create Table"`
		}
		require.NoError(t, sqlx.GetContext(ctx, db, &row, `SHOW CREATE TABLE openframe_server_private_key`))
		return row.Create
	}
	fromSchema := showCreate()

	_, err := db.ExecContext(ctx, `DROP TABLE openframe_server_private_key`)
	require.NoError(t, err)
	require.NoError(t, ds.MigrateOpenframe(ctx))
	require.Equal(t, fromSchema, showCreate())

	_, err = db.ExecContext(ctx, `INSERT INTO openframe_server_private_key (id, kms_key_name, wrapped_key) VALUES (2, 'k', 'w')`)
	require.ErrorContains(t, err, "ck_openframe_server_private_key_single_row")
}

func TestMigrateOpenframeServerPrivateKeyWrapsTable(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := t.Context()
	db := ds.writer(ctx)

	showCreate := func() string {
		var row struct {
			Table  string `db:"Table"`
			Create string `db:"Create Table"`
		}
		require.NoError(t, sqlx.GetContext(ctx, db, &row, `SHOW CREATE TABLE openframe_server_private_key_wraps`))
		return row.Create
	}
	fromSchema := showCreate()

	_, err := db.ExecContext(ctx, `INSERT INTO openframe_server_private_key (id, kms_key_name, wrapped_key) VALUES (1, 'k', 'w')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `DROP TABLE openframe_server_private_key_wraps`)
	require.NoError(t, err)
	require.NoError(t, ds.MigrateOpenframe(ctx))
	require.Equal(t, fromSchema, showCreate())
	require.Equal(t, []openframeServerPrivateKeyRow{{KMSKeyName: "k", WrappedKey: []byte("w")}}, openframeStoredServerPrivateKeyWraps(t, db))

	for range 2 {
		tx, err := db.BeginTx(ctx, nil)
		require.NoError(t, err)
		require.NoError(t, openframemigrations.Up_20261220000001(tx))
		require.NoError(t, tx.Commit())
	}
	require.Len(t, openframeStoredServerPrivateKeyWraps(t, db), 1)

	_, err = db.ExecContext(ctx, `DELETE FROM openframe_server_private_key`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `DELETE FROM openframe_server_private_key_wraps`)
	require.NoError(t, err)
}
