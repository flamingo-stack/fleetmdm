// >>> OPENFRAME(windows-host-mdm): MDM and BitLocker facts of every Windows host — openframe/docs/windows-host-mdm.md

package service

import (
	"context"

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
	if host.FleetPlatform() != "windows" || enrollError == "" {
		return nil
	}
	return svc.ds.OpenframeRecordWindowsMDMEnrollError(ctx, host.ID, enrollError)
}

// <<< OPENFRAME(windows-host-mdm)
