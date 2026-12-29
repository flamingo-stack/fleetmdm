// >>> OPENFRAME(windows-wstep): each tenant's Windows MDM WSTEP pair is generated with its first enrollment and wrapped with the tenant's Cloud KMS key — openframe/docs/mysql-multitenancy-feature.md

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
// the tenants' WSTEP pairs: no tenant Cloud KMS key to wrap them with, or an instance pair
// configured through the usual settings that the tenants' devices would never use.
func openframeCheckWindowsWSTEP(cfg *config.FleetConfig) error {
	if cfg.MDM.IsMicrosoftWSTEPSet() {
		return errors.New("FLEET_OPENFRAME_INSTANCE_WINDOWS_MDM_ENABLED gives every tenant its own WSTEP pair in the database; unset the configured WSTEP certificate and key")
	}
	if cfg.Openframe.TenantKMSKey == "" {
		return errors.New("FLEET_OPENFRAME_INSTANCE_WINDOWS_MDM_ENABLED needs FLEET_OPENFRAME_TENANT_KMS_KEY: each tenant's WSTEP key is stored wrapped with the tenant's own Cloud KMS key")
	}
	return nil
}

func openframeUseTenantKMSKeys(ctx context.Context, cfg *config.FleetConfig, ds *mysql.Datastore, logger *slog.Logger, kmsOpts ...option.ClientOption) error {
	if cfg.Openframe.TenantKMSKey == "" {
		return nil
	}
	svc, err := cloudkms.NewService(ctx, kmsOpts...)
	if err != nil {
		return err
	}
	ds.WithOpenframeTenantKeys(openframeCloudKMS{svc: svc, maxElapsed: openframeTenantKMSMaxElapsed}, cfg.Openframe.TenantKMSKey)

	remaining, err := ds.OpenframeServerKeyWindowsWSTEPCount(ctx)
	if err != nil {
		return err
	}
	logger.InfoContext(ctx, "Windows MDM WSTEP keys use the tenants' Cloud KMS keys",
		"kms_key", cfg.Openframe.TenantKMSKey, "tenants_on_server_private_key", remaining)
	return nil
}

// <<< OPENFRAME(windows-wstep)
