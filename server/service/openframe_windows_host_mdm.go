// >>> OPENFRAME(windows-host-mdm): MDM and BitLocker facts of every Windows host — openframe/docs/windows-host-mdm.md

package service

import (
	"context"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	hostctx "github.com/fleetdm/fleet/v4/server/contexts/host"
	"github.com/fleetdm/fleet/v4/server/fleet"
)

func openframePostOrbitWindowsMDMEnrollErrorEndpoint(ctx context.Context, request any, svc fleet.Service) (fleet.Errorer, error) {
	req := request.(*fleet.OpenframeOrbitPostWindowsMDMEnrollErrorRequest)
	err := svc.OpenframeRecordWindowsMDMEnrollError(ctx, req.EnrollError)
	return fleet.OpenframeOrbitPostWindowsMDMEnrollErrorResponse{Err: err}, nil
}

func (svc *Service) OpenframeRecordWindowsMDMEnrollError(ctx context.Context, enrollError string) error {
	// this is not a user-authenticated endpoint
	svc.authz.SkipAuthorization(ctx)

	host, ok := hostctx.FromContext(ctx)
	if !ok {
		return newOsqueryError("internal error: missing host from request context")
	}
	if host.FleetPlatform() != "windows" || enrollError == "" || !svc.openframeWindowsMDMOn(ctx) {
		return nil
	}
	return svc.ds.OpenframeRecordWindowsMDMEnrollError(ctx, host.ID, enrollError)
}

func (svc *Service) openframeRecordWindowsMDMCheckIn(ctx context.Context, device *fleet.MDMWindowsEnrolledDevice, state requestAuthState) {
	if state != RequestAuthStateTrusted || !svc.openframeWindowsMDMOn(ctx) {
		return
	}
	if err := svc.ds.OpenframeRecordWindowsMDMCheckIn(openframeWindowsMDMPinnedContext(ctx), device.HostUUID); err != nil {
		svc.logger.WarnContext(ctx, "recording the Windows MDM check-in for OpenFrame", "err", err)
		ctxerr.Handle(ctx, err)
	}
}

// openframeWindowsMDMOn reports whether this Fleet has Windows MDM on; OpenFrame keeps no MDM facts of a host otherwise.
func (svc *Service) openframeWindowsMDMOn(ctx context.Context) bool {
	appConfig, err := svc.ds.AppConfig(ctx)
	if err != nil {
		svc.logger.WarnContext(ctx, "reading whether Windows MDM is on for OpenFrame's host MDM facts", "err", err)
		ctxerr.Handle(ctx, err)
		return false
	}
	return appConfig.MDM.WindowsEnabledAndConfigured
}

func (svc *Service) openframeHostWindowsMDMContext(ctx context.Context) context.Context {
	if !svc.openframeWindowsMDMOn(ctx) {
		return ctx
	}
	return fleet.NewOpenframeHostWindowsMDMContext(ctx)
}

// <<< OPENFRAME(windows-host-mdm)
