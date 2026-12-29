// >>> OPENFRAME(windows-wstep): one Windows MDM WSTEP pair per tenant, generated with its first enrollment, its key wrapped with the tenant's Cloud KMS key — openframe/docs/mysql-multitenancy-feature.md

package mysql

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fleetdm/fleet/v4/server/config"
	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"golang.org/x/sync/singleflight"
)

const (
	openframeWindowsWSTEPAADPrefix   = "openframe/fleet/windows-wstep/v1/"
	openframeWindowsWSTEPLoadTimeout = 30 * time.Second
)

type openframeWindowsWSTEPPair struct {
	certPEM []byte
	keyPEM  []byte
}

type openframeTenantKeys struct {
	wrapper     OpenframeKeyWrapper
	keyTemplate string
	pairs       sync.Map
	loads       singleflight.Group
}

type openframeWindowsWSTEPRow struct {
	Certificate []byte `db:"certificate"`
	KMSKeyName  string `db:"kms_key_name"`
	WrappedKey  []byte `db:"wrapped_key"`
}

// WithOpenframeTenantKeys makes the datastore wrap each tenant's Windows MDM WSTEP key with the tenant's
// own Cloud KMS key, named by keyTemplate. Call it before the datastore serves requests.
func (ds *Datastore) WithOpenframeTenantKeys(wrapper OpenframeKeyWrapper, keyTemplate string) {
	ds.openframeTenantKeys = &openframeTenantKeys{wrapper: wrapper, keyTemplate: keyTemplate}
}

func openframeWindowsWSTEPAssetNames(teamID uint) (cert, key fleet.MDMAssetName) {
	return fleet.MDMAssetName(fmt.Sprintf("openframe_windows_wstep_cert/%d", teamID)),
		fleet.MDMAssetName(fmt.Sprintf("openframe_windows_wstep_key/%d", teamID))
}

const openframeWindowsMDMTeamDataExistsQuery = `
SELECT
  EXISTS (
    SELECT 1 FROM mdm_windows_enrollments e
    WHERE e.team_id = ?
      OR (e.team_id IS NULL AND EXISTS (SELECT 1 FROM hosts h WHERE h.uuid = e.host_uuid AND h.team_id = ?))
  ) OR
  EXISTS (
    SELECT 1 FROM host_disk_encryption_keys k
    JOIN hosts h ON h.id = k.host_id
    WHERE h.platform = 'windows' AND h.team_id = ?
  )`

// OpenframeLoadWindowsWSTEP returns the tenant's WSTEP pair, generating and storing it when the
// tenant has none yet. Concurrent first calls agree on one pair: the losing insert is a duplicate
// and every caller reads the stored pair back.
func (ds *Datastore) OpenframeLoadWindowsWSTEP(
	ctx context.Context,
	teamID uint,
	newPair func() (certPEM, keyPEM []byte, err error),
) (certPEM, keyPEM []byte, err error) {
	if teamID == 0 {
		return nil, nil, ctxerr.New(ctx, "a Windows MDM WSTEP pair belongs to a tenant team")
	}

	certPEM, keyPEM, err = ds.OpenframeGetWindowsWSTEP(ctx, teamID)
	if err == nil || !fleet.IsNotFound(err) {
		return certPEM, keyPEM, err
	}
	if ds.openframeTenantKeys == nil {
		return nil, nil, ctxerr.New(ctx, "the tenant Cloud KMS key is required to store the Windows MDM WSTEP pair")
	}

	var exists bool
	if err := sqlx.GetContext(ctx, ds.writer(ctx), &exists, openframeWindowsMDMTeamDataExistsQuery, teamID, teamID, teamID); err != nil {
		return nil, nil, ctxerr.Wrap(ctx, err, "checking the tenant's Windows MDM data")
	}
	if exists {
		return nil, nil, ctxerr.Errorf(ctx, "team %d has no Windows MDM WSTEP pair stored, but its Windows devices are already enrolled or "+
			"have escrowed BitLocker keys; a new pair would break them", teamID)
	}

	certPEM, keyPEM, err = newPair()
	if err != nil {
		return nil, nil, ctxerr.Wrap(ctx, err, "generating Windows MDM WSTEP pair")
	}
	row, err := ds.openframeWrapWindowsWSTEP(ctx, teamID, &openframeWindowsWSTEPPair{certPEM: certPEM, keyPEM: keyPEM})
	if err != nil {
		return nil, nil, err
	}
	if err := openframeInsertWindowsWSTEP(ctx, ds.writer(ctx), teamID, row); err != nil && !IsDuplicate(err) {
		return nil, nil, ctxerr.Wrap(ctx, err, "storing Windows MDM WSTEP pair")
	}

	certPEM, keyPEM, err = ds.OpenframeGetWindowsWSTEP(ctx, teamID)
	if fleet.IsNotFound(err) {
		return nil, nil, ctxerr.New(ctx, "Windows MDM WSTEP pair missing after storing it")
	}
	return certPEM, keyPEM, err
}

// OpenframeGetWindowsWSTEP returns the tenant's stored WSTEP pair, or a NotFound error. A pair is
// unwrapped once per server and kept in memory: it never changes once stored.
func (ds *Datastore) OpenframeGetWindowsWSTEP(ctx context.Context, teamID uint) (certPEM, keyPEM []byte, err error) {
	pair, err := ds.openframeWindowsWSTEP(ctx, teamID)
	if err != nil {
		return nil, nil, err
	}
	return pair.certPEM, pair.keyPEM, nil
}

func (ds *Datastore) openframeWindowsWSTEP(ctx context.Context, teamID uint) (*openframeWindowsWSTEPPair, error) {
	keys := ds.openframeTenantKeys
	if keys == nil {
		return ds.openframeServerKeyWindowsWSTEP(ctx, teamID)
	}
	if pair, ok := keys.pairs.Load(teamID); ok {
		return pair.(*openframeWindowsWSTEPPair), nil
	}
	loaded, err, _ := keys.loads.Do(strconv.FormatUint(uint64(teamID), 10), func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), openframeWindowsWSTEPLoadTimeout)
		defer cancel()
		pair, err := ds.openframeUnwrapWindowsWSTEP(ctx, teamID)
		if fleet.IsNotFound(err) {
			pair, err = ds.openframeMoveWindowsWSTEP(ctx, teamID)
		}
		if err != nil {
			return nil, err
		}
		keys.pairs.Store(teamID, pair)
		return pair, nil
	})
	if err != nil {
		return nil, err
	}
	return loaded.(*openframeWindowsWSTEPPair), nil
}

func (ds *Datastore) openframeUnwrapWindowsWSTEP(ctx context.Context, teamID uint) (*openframeWindowsWSTEPPair, error) {
	var row openframeWindowsWSTEPRow
	err := sqlx.GetContext(ctx, ds.writer(ctx), &row,
		`SELECT certificate, kms_key_name, wrapped_key FROM openframe_windows_wstep WHERE team_id = ?`, teamID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, ctxerr.Wrap(ctx, notFound("WindowsWSTEPPair").WithID(teamID))
	case err != nil:
		return nil, ctxerr.Wrap(ctx, err, "reading Windows MDM WSTEP pair")
	}
	tenantUUID, err := ds.openframeTeamTenantUUID(ctx, teamID)
	if err != nil {
		return nil, err
	}
	keyPEM, err := ds.openframeTenantKeys.wrapper.Decrypt(ctx, row.KMSKeyName, row.WrappedKey, openframeWindowsWSTEPAAD(tenantUUID))
	if err != nil {
		return nil, ctxerr.Wrapf(ctx, err, "unwrapping team %d's Windows MDM WSTEP key with %s", teamID, row.KMSKeyName)
	}
	return &openframeWindowsWSTEPPair{certPEM: row.Certificate, keyPEM: keyPEM}, nil
}

func (ds *Datastore) openframeWrapWindowsWSTEP(ctx context.Context, teamID uint, pair *openframeWindowsWSTEPPair) (*openframeWindowsWSTEPRow, error) {
	tenantUUID, err := ds.openframeTeamTenantUUID(ctx, teamID)
	if err != nil {
		return nil, err
	}
	keys := ds.openframeTenantKeys
	kmsKeyName := strings.Replace(keys.keyTemplate, config.OpenframeTenantIDPlaceholder, tenantUUID, 1)
	aad := openframeWindowsWSTEPAAD(tenantUUID)
	wrapped, err := keys.wrapper.Encrypt(ctx, kmsKeyName, pair.keyPEM, aad)
	if err != nil {
		return nil, ctxerr.Wrapf(ctx, err, "wrapping team %d's Windows MDM WSTEP key with %s", teamID, kmsKeyName)
	}
	unwrapped, err := keys.wrapper.Decrypt(ctx, kmsKeyName, wrapped, aad)
	if err != nil {
		return nil, ctxerr.Wrapf(ctx, err, "reading back team %d's Windows MDM WSTEP key with %s", teamID, kmsKeyName)
	}
	if !bytes.Equal(unwrapped, pair.keyPEM) {
		return nil, ctxerr.Errorf(ctx, "team %d's Windows MDM WSTEP key reads back different from %s", teamID, kmsKeyName)
	}
	return &openframeWindowsWSTEPRow{Certificate: pair.certPEM, KMSKeyName: kmsKeyName, WrappedKey: wrapped}, nil
}

// openframeMoveWindowsWSTEP moves a pair stored encrypted with the server private key to the tenant's own
// Cloud KMS key. The old rows go in the transaction that stores the new one, so the pair is never lost.
func (ds *Datastore) openframeMoveWindowsWSTEP(ctx context.Context, teamID uint) (*openframeWindowsWSTEPPair, error) {
	pair, err := ds.openframeServerKeyWindowsWSTEP(ctx, teamID)
	if fleet.IsNotFound(err) {
		return ds.openframeUnwrapWindowsWSTEP(ctx, teamID)
	}
	if err != nil {
		return nil, err
	}
	row, err := ds.openframeWrapWindowsWSTEP(ctx, teamID, pair)
	if err != nil {
		return nil, err
	}

	certName, keyName := openframeWindowsWSTEPAssetNames(teamID)
	err = ds.withRetryTxx(ctx, func(tx sqlx.ExtContext) error {
		if err := openframeInsertWindowsWSTEP(ctx, tx, teamID, row); err != nil {
			return err
		}
		var stored int
		if err := sqlx.GetContext(ctx, tx, &stored,
			`SELECT COUNT(*) FROM openframe_windows_wstep WHERE team_id = ? AND certificate = ? AND wrapped_key = ?`,
			teamID, row.Certificate, row.WrappedKey); err != nil {
			return ctxerr.Wrap(ctx, err, "reading back the moved Windows MDM WSTEP pair")
		}
		if stored != 1 {
			return ctxerr.Errorf(ctx, "team %d's moved Windows MDM WSTEP pair reads back different", teamID)
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM mdm_config_assets WHERE name IN (?, ?)`, certName, keyName)
		return ctxerr.Wrap(ctx, err, "deleting the old Windows MDM WSTEP pair")
	})
	if IsDuplicate(err) {
		return ds.openframeUnwrapWindowsWSTEP(ctx, teamID)
	}
	if err != nil {
		return nil, ctxerr.Wrap(ctx, err, "moving Windows MDM WSTEP pair to the tenant's Cloud KMS key")
	}
	ds.logger.InfoContext(ctx, "Windows MDM WSTEP pair moved to the tenant's Cloud KMS key", "team_id", teamID, "kms_key", row.KMSKeyName)
	return pair, nil
}

func (ds *Datastore) openframeServerKeyWindowsWSTEP(ctx context.Context, teamID uint) (*openframeWindowsWSTEPPair, error) {
	certName, keyName := openframeWindowsWSTEPAssetNames(teamID)
	names := []fleet.MDMAssetName{certName, keyName}
	if ds.serverPrivateKey == "" {
		stored, err := ds.openframeWindowsWSTEPAssetCount(ctx, names)
		if err != nil {
			return nil, err
		}
		if stored > 0 {
			return nil, ctxerr.Errorf(ctx, "team %d's Windows MDM WSTEP pair is still encrypted with the server private key, which is not configured", teamID)
		}
		return nil, ctxerr.Wrap(ctx, notFound("WindowsWSTEPPair").WithID(teamID))
	}
	assets, err := ds.GetAllMDMConfigAssetsByName(ctx, names, ds.writer(ctx))
	switch {
	case fleet.IsNotFound(err):
		return nil, ctxerr.Wrap(ctx, notFound("WindowsWSTEPPair").WithID(teamID))
	case errors.Is(err, ErrPartialResult):
		return nil, ctxerr.Errorf(ctx, "only one half of team %d's Windows MDM WSTEP pair is stored", teamID)
	case err != nil:
		return nil, ctxerr.Wrap(ctx, err, "reading Windows MDM WSTEP pair")
	}
	return &openframeWindowsWSTEPPair{certPEM: assets[certName].Value, keyPEM: assets[keyName].Value}, nil
}

func (ds *Datastore) openframeWindowsWSTEPAssetCount(ctx context.Context, names []fleet.MDMAssetName) (int, error) {
	stmt, args, err := sqlx.In(`SELECT COUNT(*) FROM mdm_config_assets WHERE name IN (?) AND deletion_uuid = ''`, names)
	if err != nil {
		return 0, ctxerr.Wrap(ctx, err, "building the Windows MDM WSTEP pair lookup")
	}
	var count int
	err = sqlx.GetContext(ctx, ds.writer(ctx), &count, stmt, args...)
	return count, ctxerr.Wrap(ctx, err, "looking up Windows MDM WSTEP pair")
}

// OpenframeServerKeyWindowsWSTEPCount returns how many tenants still have their pair encrypted with the
// server private key.
func (ds *Datastore) OpenframeServerKeyWindowsWSTEPCount(ctx context.Context) (int, error) {
	var count int
	err := sqlx.GetContext(ctx, ds.writer(ctx), &count,
		`SELECT COUNT(*) FROM mdm_config_assets WHERE name LIKE 'openframe\_windows\_wstep\_key/%' AND deletion_uuid = ''`)
	return count, ctxerr.Wrap(ctx, err, "counting Windows MDM WSTEP pairs encrypted with the server private key")
}

func (ds *Datastore) openframeTeamTenantUUID(ctx context.Context, teamID uint) (string, error) {
	var tenantUUID sql.NullString
	err := sqlx.GetContext(ctx, ds.writer(ctx), &tenantUUID, `SELECT openframe_tenant_uuid FROM teams WHERE id = ?`, teamID)
	if err != nil {
		return "", ctxerr.Wrapf(ctx, err, "reading team %d's tenant uuid", teamID)
	}
	if parsed, err := uuid.Parse(tenantUUID.String); err != nil || !strings.EqualFold(parsed.String(), tenantUUID.String) {
		return "", ctxerr.Errorf(ctx, "team %d has no valid tenant uuid to name its Cloud KMS key", teamID)
	}
	return tenantUUID.String, nil
}

func openframeInsertWindowsWSTEP(ctx context.Context, tx sqlx.ExecerContext, teamID uint, row *openframeWindowsWSTEPRow) error {
	_, err := tx.ExecContext(ctx,
		`INSERT INTO openframe_windows_wstep (team_id, certificate, kms_key_name, wrapped_key) VALUES (?, ?, ?, ?)`,
		teamID, row.Certificate, row.KMSKeyName, row.WrappedKey)
	return err
}

func openframeWindowsWSTEPAAD(tenantUUID string) []byte {
	return []byte(openframeWindowsWSTEPAADPrefix + tenantUUID)
}

// <<< OPENFRAME(windows-wstep)
