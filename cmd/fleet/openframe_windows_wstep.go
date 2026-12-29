// >>> OPENFRAME(windows-wstep): each tenant's Windows MDM WSTEP pair is generated with its first enrollment and wrapped with Cloud KMS — openframe/docs/mysql-multitenancy-feature.md

package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/fleetdm/fleet/v4/server/config"
	"github.com/fleetdm/fleet/v4/server/datastore/mysql"
	"google.golang.org/api/cloudkms/v1"
	"google.golang.org/api/option"
)

const openframeTenantKMSMaxElapsed = 10 * time.Second

// openframeCheckWindowsWSTEP refuses a shared-mode boot with Windows MDM on that could not keep
// the tenants' WSTEP pairs: no Cloud KMS key to wrap them with, or an instance pair
// configured through the usual settings that the tenants' devices would never use.
func openframeCheckWindowsWSTEP(cfg *config.FleetConfig) error {
	if cfg.MDM.IsMicrosoftWSTEPSet() {
		return errors.New("FLEET_OPENFRAME_INSTANCE_WINDOWS_MDM_ENABLED gives every tenant its own WSTEP pair in the database; unset the configured WSTEP certificate and key")
	}
	if openframeWindowsWSTEPKMSKey(cfg) == "" {
		return errors.New("FLEET_OPENFRAME_INSTANCE_WINDOWS_MDM_ENABLED needs FLEET_SERVER_PRIVATE_KEY_KMS_KEY or FLEET_OPENFRAME_TENANT_KMS_KEY: each tenant's WSTEP key is stored wrapped with a Cloud KMS key")
	}
	return nil
}

func openframeWindowsWSTEPKMSKey(cfg *config.FleetConfig) string {
	if cfg.Openframe.TenantKMSKey != "" {
		return cfg.Openframe.TenantKMSKey
	}
	return cfg.Server.PrivateKeyKMSKey
}

func openframeUseTenantKMSKeys(ctx context.Context, cfg *config.FleetConfig, ds *mysql.Datastore, logger *slog.Logger, kmsOpts ...option.ClientOption) error {
	kmsKey := openframeWindowsWSTEPKMSKey(cfg)
	if kmsKey == "" {
		return nil
	}
	svc, err := cloudkms.NewService(ctx, kmsOpts...)
	if err != nil {
		return err
	}
	ds.WithOpenframeTenantKeys(openframeCloudKMS{svc: svc, maxElapsed: openframeTenantKMSMaxElapsed}, kmsKey)

	remaining, err := ds.OpenframeServerKeyWindowsWSTEPCount(ctx)
	if err != nil {
		return err
	}
	logger.InfoContext(ctx, "tenants' Windows MDM WSTEP keys are wrapped with Cloud KMS",
		"kms_key", kmsKey, "tenants_on_server_private_key", remaining)
	return nil
}

// <<< OPENFRAME(windows-wstep)
