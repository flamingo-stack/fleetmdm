// >>> OPENFRAME(server-private-key-kms): server private key wrapped with Cloud KMS — openframe/docs/server-private-key-kms.md

package mysql

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/go-sql-driver/mysql"
	"github.com/jmoiron/sqlx"
)

type OpenframeKeyWrapper interface {
	Encrypt(ctx context.Context, keyName string, plaintext, aad []byte) ([]byte, error)
	Decrypt(ctx context.Context, keyName string, ciphertext, aad []byte) ([]byte, error)
}

const (
	openframeServerPrivateKeyAAD                = "openframe/fleet/server-private-key/v1"
	openframeServerPrivateKeyLockName           = "openframe_server_private_key"
	openframeServerPrivateKeyLockTimeoutSeconds = 300
)

const openframeTablesWithEncryptedDataQuery = `
SELECT t.name FROM (
  SELECT 'abm_tokens' AS name, EXISTS (SELECT 1 FROM abm_tokens) AS present
  UNION ALL SELECT 'ca_config_assets', EXISTS (SELECT 1 FROM ca_config_assets)
  UNION ALL SELECT 'certificate_authorities', EXISTS (SELECT 1 FROM certificate_authorities)
  UNION ALL SELECT 'host_managed_local_account_passwords', EXISTS (SELECT 1 FROM host_managed_local_account_passwords)
  UNION ALL SELECT 'host_recovery_key_passwords', EXISTS (SELECT 1 FROM host_recovery_key_passwords)
  UNION ALL SELECT 'mdm_config_assets', EXISTS (SELECT 1 FROM mdm_config_assets)
  UNION ALL SELECT 'secret_variables', EXISTS (SELECT 1 FROM secret_variables)
  UNION ALL SELECT 'vpp_tokens', EXISTS (SELECT 1 FROM vpp_tokens)
) t
WHERE t.present
ORDER BY t.name`

type openframeServerPrivateKeyRow struct {
	KMSKeyName string `db:"kms_key_name"`
	WrappedKey []byte `db:"wrapped_key"`
}

// OpenframeLoadServerPrivateKey returns the server private key, or "" when none is wrapped with kmsKeyName
// and no stored wrap can be unwrapped to add one.
func OpenframeLoadServerPrivateKey(
	ctx context.Context,
	db *sqlx.DB,
	logger *slog.Logger,
	wrapper OpenframeKeyWrapper,
	kmsKeyName string,
	newKey func() (string, error),
) (string, error) {
	rows, err := openframeReadServerPrivateKeyWraps(ctx, db)
	if err != nil {
		return "", err
	}
	if row := openframeServerPrivateKeyWrapFor(rows, kmsKeyName); row != nil {
		return openframeUnwrapServerPrivateKey(ctx, wrapper, row)
	}

	conn, err := db.Connx(ctx)
	if err != nil {
		return "", ctxerr.Wrap(ctx, err, "opening a connection to load the server private key")
	}
	defer conn.Close()
	if err := openframeLockServerPrivateKey(ctx, conn); err != nil {
		return "", err
	}
	defer openframeUnlockServerPrivateKey(ctx, conn)

	return openframeLoadServerPrivateKeyLocked(ctx, conn, logger, wrapper, kmsKeyName, newKey)
}

func openframeLoadServerPrivateKeyLocked(
	ctx context.Context,
	conn *sqlx.Conn,
	logger *slog.Logger,
	wrapper OpenframeKeyWrapper,
	kmsKeyName string,
	newKey func() (string, error),
) (string, error) {
	rows, err := openframeReadServerPrivateKeyWraps(ctx, conn)
	if err != nil {
		return "", err
	}
	if row := openframeServerPrivateKeyWrapFor(rows, kmsKeyName); row != nil {
		return openframeUnwrapServerPrivateKey(ctx, wrapper, row)
	}

	var key, source string
	if len(rows) > 0 {
		key, source, err = openframeUnwrapAnyServerPrivateKey(ctx, wrapper, rows)
		if err != nil {
			logger.WarnContext(ctx, "no server private key is wrapped with the configured Cloud KMS key and no stored wrap could be unwrapped; "+
				"starting without the server private key", "kms_key", kmsKeyName, "wraps", len(rows), "err", err)
			return "", nil
		}
	} else {
		key, err = openframeNewServerPrivateKey(ctx, conn, newKey)
		if err != nil {
			return "", err
		}
	}

	wrapped, err := wrapper.Encrypt(ctx, kmsKeyName, []byte(key), []byte(openframeServerPrivateKeyAAD))
	if err != nil {
		return "", ctxerr.Wrapf(ctx, err, "wrapping server private key with %s", kmsKeyName)
	}
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO openframe_server_private_key_wraps (kms_key_name, wrapped_key) VALUES (?, ?)`,
		kmsKeyName, wrapped,
	); err != nil {
		return "", ctxerr.Wrap(ctx, err, "storing wrapped server private key")
	}
	if source != "" {
		logger.WarnContext(ctx, "server private key wrapped with a new Cloud KMS key",
			"kms_key", kmsKeyName, "unwrapped_with", source, "wraps", len(rows)+1)
	} else {
		logger.InfoContext(ctx, "new server private key generated and wrapped with Cloud KMS", "kms_key", kmsKeyName)
	}
	return key, nil
}

func openframeNewServerPrivateKey(ctx context.Context, conn *sqlx.Conn, newKey func() (string, error)) (string, error) {
	var tables []string
	if err := sqlx.SelectContext(ctx, conn, &tables, openframeTablesWithEncryptedDataQuery); err != nil {
		return "", ctxerr.Wrap(ctx, err, "checking for data encrypted with the server private key")
	}
	if len(tables) > 0 {
		return "", ctxerr.Errorf(ctx, "no wrapped server private key is stored, but %s already hold data encrypted with another key; "+
			"a new key would make that data unreadable", strings.Join(tables, ", "))
	}
	key, err := newKey()
	if err != nil {
		return "", ctxerr.Wrap(ctx, err, "generating server private key")
	}
	return key, nil
}

func openframeUnwrapAnyServerPrivateKey(
	ctx context.Context,
	wrapper OpenframeKeyWrapper,
	rows []openframeServerPrivateKeyRow,
) (string, string, error) {
	errs := make([]error, 0, len(rows))
	for i := range rows {
		key, err := wrapper.Decrypt(ctx, rows[i].KMSKeyName, rows[i].WrappedKey, []byte(openframeServerPrivateKeyAAD))
		if err == nil {
			return string(key), rows[i].KMSKeyName, nil
		}
		errs = append(errs, ctxerr.Wrap(ctx, err, rows[i].KMSKeyName))
	}
	return "", "", errors.Join(errs...)
}

func openframeServerPrivateKeyWrapFor(rows []openframeServerPrivateKeyRow, kmsKeyName string) *openframeServerPrivateKeyRow {
	for i := range rows {
		if rows[i].KMSKeyName == kmsKeyName {
			return &rows[i]
		}
	}
	return nil
}

func openframeReadServerPrivateKeyWraps(ctx context.Context, db sqlx.QueryerContext) ([]openframeServerPrivateKeyRow, error) {
	var rows []openframeServerPrivateKeyRow
	err := sqlx.SelectContext(ctx, db, &rows,
		`SELECT kms_key_name, wrapped_key FROM openframe_server_private_key_wraps ORDER BY created_at, kms_key_name`)
	if err == nil {
		return rows, nil
	}
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) && mysqlErr.Number == 1146 {
		return nil, ctxerr.New(ctx, "table openframe_server_private_key_wraps does not exist; run fleet prepare db first")
	}
	return nil, ctxerr.Wrap(ctx, err, "reading wrapped server private keys")
}

func openframeLockServerPrivateKey(ctx context.Context, conn *sqlx.Conn) error {
	var acquired sql.NullInt64
	if err := conn.GetContext(ctx, &acquired, `SELECT GET_LOCK(?, ?)`,
		openframeServerPrivateKeyLockName, openframeServerPrivateKeyLockTimeoutSeconds); err != nil {
		return ctxerr.Wrap(ctx, err, "locking the server private key")
	}
	if !acquired.Valid || acquired.Int64 != 1 {
		return ctxerr.Errorf(ctx, "another Fleet server held the server private key lock for %d seconds", openframeServerPrivateKeyLockTimeoutSeconds)
	}
	return nil
}

func openframeUnlockServerPrivateKey(ctx context.Context, conn *sqlx.Conn) {
	_, _ = conn.ExecContext(context.WithoutCancel(ctx), `SELECT RELEASE_LOCK(?)`, openframeServerPrivateKeyLockName)
}

func openframeUnwrapServerPrivateKey(
	ctx context.Context,
	wrapper OpenframeKeyWrapper,
	row *openframeServerPrivateKeyRow,
) (string, error) {
	key, err := wrapper.Decrypt(ctx, row.KMSKeyName, row.WrappedKey, []byte(openframeServerPrivateKeyAAD))
	if err != nil {
		return "", ctxerr.Wrapf(ctx, err, "unwrapping server private key with %s", row.KMSKeyName)
	}
	return string(key), nil
}

// <<< OPENFRAME(server-private-key-kms)
