// >>> OPENFRAME(macos-enrollment): Apple devices enroll on their tenant's address — openframe/docs/macos-enrollment.md

package service

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"slices"
	"strings"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/fleet"
	apple_mdm "github.com/fleetdm/fleet/v4/server/mdm/apple"
	"github.com/fleetdm/fleet/v4/server/mdm/nanomdm/mdm"
)

// openframeAppleProtocolRoot starts the path of every Apple protocol URL (apple_mdm.MDMPath, apple_mdm.SCEPPath).
const openframeAppleProtocolRoot = "/mdm"

const openframeNoMDMAddressMessage = "This organization can't enroll Apple devices yet: it has no public MDM address."

// openframeAppleMDMAddress is where the Apple devices of a tenant reach this Fleet: public for its pages and API,
// protocol for the paths under /mdm/apple/, which a public address ending in /mdm already has the start of.
type openframeAppleMDMAddress struct {
	public   string
	protocol string
}

func openframeTenantAppleMDMAddress(ctx context.Context, ds fleet.Datastore, teamID *uint) (openframeAppleMDMAddress, error) {
	if teamID == nil || *teamID == 0 {
		return openframeAppleMDMAddress{}, ctxerr.New(ctx, "Apple MDM enrollment has no tenant")
	}
	appConfig, err := ds.AppConfig(fleet.NewOpenframeTeamContext(ctx, *teamID))
	if err != nil {
		return openframeAppleMDMAddress{}, ctxerr.Wrap(ctx, err, "reading the config for the tenant's MDM address")
	}
	public, err := fleet.ParseOpenframeWindowsServerURL(appConfig.MDM.WindowsServerURL)
	if err != nil {
		return openframeAppleMDMAddress{}, ctxerr.Wrap(ctx, &fleet.BadRequestError{Message: openframeNoMDMAddressMessage, InternalErr: err})
	}
	return openframeAppleMDMAddress{public: public, protocol: strings.TrimSuffix(public, openframeAppleProtocolRoot)}, nil
}

// openframeOTAProfileServerURL returns the address the enrollment profile of the secret's tenant sends the device to.
func openframeOTAProfileServerURL(ctx context.Context, ds fleet.Datastore, enrollSecret, serverURL string) (string, error) {
	if !openframeSharedMode(ctx) {
		return serverURL, nil
	}
	secret, err := ds.VerifyEnrollSecret(ctx, enrollSecret)
	if fleet.IsNotFound(err) {
		return "", &fleet.OTAForbiddenError{InternalErr: err}
	}
	if err != nil {
		return "", ctxerr.Wrap(ctx, err, "validating enroll secret")
	}
	address, err := openframeTenantAppleMDMAddress(ctx, ds, secret.GetTeamID())
	return address.public, err
}

// openframeAppleProtocolServerURL returns the address the MDM and SCEP URLs of the tenant's device are built from.
func openframeAppleProtocolServerURL(ctx context.Context, ds fleet.Datastore, teamID *uint, serverURL string) (string, error) {
	if !openframeSharedMode(ctx) {
		return serverURL, nil
	}
	address, err := openframeTenantAppleMDMAddress(ctx, ds, teamID)
	return address.protocol, err
}

// openframeEnrollPagePrefix returns the path the enrollment page is served under on the address of the secret's tenant.
// The page of an unknown secret, or of a tenant without an address, stays as upstream: its download is refused.
func openframeEnrollPagePrefix(ctx context.Context, ds fleet.Datastore, enrollSecret, urlPrefix string) (string, error) {
	if !openframeSharedMode(ctx) {
		return urlPrefix, nil
	}
	public, err := openframeOTAProfileServerURL(ctx, ds, enrollSecret, "")
	var forbidden *fleet.OTAForbiddenError
	var badRequest *fleet.BadRequestError
	switch {
	case errors.As(err, &forbidden), errors.As(err, &badRequest):
		return urlPrefix, nil
	case err != nil:
		return "", err
	}
	address, err := url.Parse(public)
	if err != nil {
		return "", ctxerr.Wrap(ctx, err, "parsing the tenant's MDM address")
	}
	return address.Path, nil
}

// openframeRenewTenantsSCEP renews the certificates of enrollments without a reference, each with a profile of the
// tenant it enrolled into, so that the renewed profile has the tenant's address and not the instance's. Failures are
// reported and don't stop the other renewals of the run; the next run tries the failed ones again.
func openframeRenewTenantsSCEP(
	ctx context.Context,
	ds fleet.Datastore,
	commander *apple_mdm.MDMAppleCommander,
	logger *slog.Logger,
	assocs []fleet.SCEPIdentityAssociation,
	orgName, scepChallenge, topic string,
) {
	if len(assocs) == 0 {
		return
	}
	hostUUIDs := make([]string, 0, len(assocs))
	for _, assoc := range assocs {
		hostUUIDs = append(hostUUIDs, assoc.HostUUID)
	}
	teams, err := ds.OpenframeAppleEnrollmentTeams(ctx, hostUUIDs)
	if err != nil {
		logger.ErrorContext(ctx, "loading the tenants of the Apple enrollments to renew", "err", err)
		ctxerr.Handle(ctx, err)
		return
	}

	byTeam := make(map[uint][]fleet.SCEPIdentityAssociation)
	var teamIDs []uint
	for _, assoc := range assocs {
		teamID, ok := teams[assoc.HostUUID]
		if !ok {
			logger.ErrorContext(ctx, "not renewing the certificate of an Apple enrollment without a tenant", "host_uuid", assoc.HostUUID)
			continue
		}
		if _, seen := byTeam[teamID]; !seen {
			teamIDs = append(teamIDs, teamID)
		}
		byTeam[teamID] = append(byTeam[teamID], assoc)
	}
	slices.Sort(teamIDs)

	for _, teamID := range teamIDs {
		if err := openframeRenewTenantSCEP(ctx, ds, commander, logger, teamID, byTeam[teamID], orgName, scepChallenge, topic); err != nil {
			logger.ErrorContext(ctx, "renewing the certificates of a tenant's Apple enrollments", "team_id", teamID, "err", err)
			ctxerr.Handle(ctx, err)
		}
	}
}

func openframeRenewTenantSCEP(
	ctx context.Context,
	ds fleet.Datastore,
	commander *apple_mdm.MDMAppleCommander,
	logger *slog.Logger,
	teamID uint,
	assocs []fleet.SCEPIdentityAssociation,
	orgName, scepChallenge, topic string,
) error {
	address, err := openframeTenantAppleMDMAddress(ctx, ds, &teamID)
	if err != nil {
		return err
	}
	profile, err := apple_mdm.GenerateEnrollmentProfileMobileconfig(orgName, address.protocol, scepChallenge, topic)
	if err != nil {
		return ctxerr.Wrap(ctx, err, "generating the tenant's enrollment profile")
	}
	return renewMDMAppleEnrollmentProfile(ctx, ds, commander, logger, assocs, profile, orgName+" enrollment")
}

// openframeRecordMacOSMDMCheckIn records a check-in of the device channel; a failure doesn't fail the check-in.
func (svc *MDMAppleCheckinAndCommandService) openframeRecordMacOSMDMCheckIn(r *mdm.Request) {
	if !openframeSharedMode(r.Context) || r.Type != mdm.Device {
		return
	}
	if err := svc.ds.OpenframeRecordMacOSMDMCheckIn(r.Context, r.ID); err != nil {
		svc.logger.WarnContext(r.Context, "recording the Mac's MDM check-in for OpenFrame", "err", err)
		ctxerr.Handle(r.Context, err)
	}
}

// <<< OPENFRAME(macos-enrollment)
