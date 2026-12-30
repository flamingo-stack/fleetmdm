// >>> OPENFRAME(macos-lock): Fleet Free locks Macs over MDM and gives out the unlock PIN — openframe/docs/macos-lock.md

package service

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/fleetdm/fleet/v4/server/authz"
	"github.com/fleetdm/fleet/v4/server/contexts/ctxdb"
	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/google/uuid"
)

const openframeDeviceLockRequestType = "DeviceLock"

var (
	errOpenframeMacOSLockNoMDM = fleet.NewInvalidArgumentError("host_id",
		"Can't lock the host because it doesn't have MDM turned on.")
	errOpenframeMacOSLockPersonal = fleet.NewInvalidArgumentError("host_id",
		"Can't lock the host because it is a personal Mac: Apple doesn't allow the lock for its type of MDM enrollment.")
	errOpenframeMacOSLockUnsupported = fleet.NewInvalidArgumentError("host_id",
		"Can't lock the host. A Mac with Apple silicon needs macOS 11.5 or later, and this one has an older version or hasn't reported it yet.")
	errOpenframeMacOSLockNotOneDevice = fleet.NewInvalidArgumentError("host_id",
		"Can't lock the host because its hardware UUID doesn't identify one Mac. Delete a duplicate host, e.g. one left from a reinstall, or turn MDM off and on again on the Mac.")
	errOpenframeMacOSNotLocked = fleet.NewInvalidArgumentError("host_id", "Host is not locked.")
)

func (svc *Service) OpenframeLockMacOSHost(ctx context.Context, hostID uint, message string) (bool, error) {
	host, err := svc.openframeMacOSLockHost(ctx, hostID)
	if err != nil || host == nil {
		return false, err
	}

	message = strings.ReplaceAll(message, "\r\n", "\n")
	if err := openframeValidateWindowsLockMessage(message); err != nil {
		return false, ctxerr.Wrap(ctx, err)
	}
	if err := svc.openframeCheckMacOSLockTarget(ctx, host); err != nil {
		return false, err
	}
	lockWipe, err := svc.ds.GetHostLockWipeStatus(ctxdb.RequirePrimary(ctx, true), host)
	if err != nil {
		return false, ctxerr.Wrap(ctx, err, "get host lock/wipe status")
	}
	if err := openframeRefuseLock(lockWipe); err != nil {
		return false, ctxerr.Wrap(ctx, err)
	}

	if err := svc.mdmAppleCommander.OpenframeDeviceLock(ctx, host, uuid.NewString(), message); err != nil {
		var conflict interface{ IsConflict() bool }
		if errors.As(err, &conflict) && conflict.IsConflict() {
			return false, ctxerr.Wrap(ctx, errOpenframeLockPending)
		}
		return false, ctxerr.Wrap(ctx, err, "lock macOS host")
	}

	if err := svc.NewActivity(ctx, authz.UserFromContext(ctx), fleet.ActivityTypeLockedHost{
		HostID:          host.ID,
		HostDisplayName: host.DisplayName(),
	}); err != nil {
		return false, ctxerr.Wrap(ctx, err, "create activity for lock host request")
	}
	return true, nil
}

// OpenframeReadMacOSUnlockPIN stores nothing: an unlock_ref written while the lock is pending would let the Mac's next
// check-in clear the PIN before the Mac gets the lock.
func (svc *Service) OpenframeReadMacOSUnlockPIN(ctx context.Context, hostID uint) (*fleet.HostLockWipeStatus, error) {
	host, err := svc.openframeMacOSLockHost(ctx, hostID)
	if err != nil || host == nil {
		return nil, err
	}
	lockWipe, err := svc.ds.GetHostLockWipeStatus(ctxdb.RequirePrimary(ctx, true), host)
	if err != nil {
		return nil, ctxerr.Wrap(ctx, err, "get host lock/wipe status")
	}
	if lockWipe.UnlockPIN == "" || (!lockWipe.IsPendingLock() && !lockWipe.IsLocked()) {
		return nil, ctxerr.Wrap(ctx, errOpenframeMacOSNotLocked)
	}

	if err := svc.NewActivity(ctx, authz.UserFromContext(ctx), fleet.ActivityTypeOpenframeReadHostUnlockPIN{
		HostID:          host.ID,
		HostDisplayName: host.DisplayName(),
	}); err != nil {
		return nil, ctxerr.Wrap(ctx, err, "create activity for reading the unlock PIN")
	}
	return lockWipe, nil
}

// openframeMacOSLockHost returns the Mac if the user may lock it, nil for a host of another platform.
func (svc *Service) openframeMacOSLockHost(ctx context.Context, hostID uint) (*fleet.Host, error) {
	if err := svc.authz.Authorize(ctx, &fleet.Host{}, fleet.ActionList); err != nil {
		return nil, err
	}
	host, err := svc.ds.Host(ctx, hostID)
	if err != nil {
		return nil, ctxerr.Wrap(ctx, err, "get host")
	}
	if host.FleetPlatform() != "darwin" {
		return nil, nil
	}
	if err := svc.authz.Authorize(ctx, fleet.MDMCommandAuthz{TeamID: host.TeamID}, fleet.ActionWrite); err != nil {
		return nil, err
	}
	return host, nil
}

func (svc *Service) openframeCheckMacOSLockTarget(ctx context.Context, host *fleet.Host) error {
	appCfg, err := svc.ds.AppConfig(ctx)
	if err != nil {
		return ctxerr.Wrap(ctx, err, "get app config")
	}
	if !appCfg.MDM.EnabledAndConfigured {
		return ctxerr.Wrap(ctx, fleet.NewInvalidArgumentError("host_id", fleet.AppleMDMNotConfiguredMessage).WithStatus(http.StatusBadRequest))
	}
	connected, err := svc.ds.IsHostConnectedToFleetMDM(ctx, host)
	if err != nil {
		return ctxerr.Wrap(ctx, err, "checking if host is connected to Fleet")
	}
	if !connected {
		return ctxerr.Wrap(ctx, errOpenframeMacOSLockNoMDM)
	}
	if host.MDM.EnrollmentStatus != nil && *host.MDM.EnrollmentStatus == fleet.MDMEnrollmentStatusPersonal {
		return ctxerr.Wrap(ctx, errOpenframeMacOSLockPersonal)
	}
	if !fleet.OpenframeMacOSLockSupported(host) {
		return ctxerr.Wrap(ctx, errOpenframeMacOSLockUnsupported)
	}
	reaches, err := svc.ds.OpenframeMacOSLockReachesHost(ctx, host.ID)
	if err != nil {
		return ctxerr.Wrap(ctx, err, "check the Mac to lock")
	}
	if !reaches {
		return ctxerr.Wrap(ctx, errOpenframeMacOSLockNotOneDevice)
	}
	return nil
}

// openframeHideLockPIN takes the DeviceLock commands, which carry the PIN, out of MDM command results: the PIN is given
// out only by OpenframeReadMacOSUnlockPIN, which records who read it.
func openframeHideLockPIN(ctx context.Context, results []*fleet.MDMCommandResult) {
	if !fleet.OpenframeMacOSLockEnabled(ctx) {
		return
	}
	for _, result := range results {
		if result.RequestType == openframeDeviceLockRequestType {
			result.Payload = nil
		}
	}
}

// openframeMacOSHostsPendingLock returns the host whose lock a command result answers. It is read before the result is
// recorded, as a failure clears the reference to the lock.
func (svc *MDMAppleCheckinAndCommandService) openframeMacOSHostsPendingLock(ctx context.Context, requestType, hostUUID, commandUUID string) ([]*fleet.Host, error) {
	if !fleet.OpenframeMacOSLockEnabled(ctx) || requestType != openframeDeviceLockRequestType {
		return nil, nil
	}
	hosts, err := svc.ds.OpenframeMacOSHostsPendingLock(ctx, hostUUID, commandUUID)
	return hosts, ctxerr.Wrap(ctx, err, "get the host of a lock result")
}

func (svc *MDMAppleCheckinAndCommandService) openframeRecordMacOSLockResult(ctx context.Context, hosts []*fleet.Host, succeeded bool, detail string) {
	for _, host := range hosts {
		if succeeded {
			svc.openframeRecordMacOSLockActivity(ctx, host, fleet.ActivityTypeOpenframeLockCompletedHost{
				HostID: host.ID, HostDisplayName: host.DisplayName(), HostPlatform: host.Platform,
			})
			continue
		}
		svc.openframeRecordMacOSLockActivity(ctx, host, fleet.ActivityTypeOpenframeMacOSLockFailedHost{
			HostID: host.ID, HostDisplayName: host.DisplayName(), HostPlatform: host.Platform, Detail: detail,
		})
	}
}

// openframeUnlockMacOSHosts marks a locked Mac that checked in as unlocked: it checks in only after someone typed the
// PIN.
func (svc *MDMAppleCheckinAndCommandService) openframeUnlockMacOSHosts(ctx context.Context, hostUUID string) error {
	if !fleet.OpenframeMacOSLockEnabled(ctx) {
		return nil
	}
	hosts, err := svc.ds.OpenframeUnlockMacOSHosts(ctx, hostUUID)
	for _, host := range hosts {
		svc.openframeRecordMacOSLockActivity(ctx, host, fleet.ActivityTypeUnlockedHost{
			HostID: host.ID, HostDisplayName: host.DisplayName(), HostPlatform: host.Platform,
		})
	}
	return ctxerr.Wrap(ctx, err, "unlock macOS host")
}

func (svc *MDMAppleCheckinAndCommandService) openframeRecordMacOSLockActivity(ctx context.Context, host *fleet.Host, activity fleet.ActivityDetails) {
	ctx = openframeMacOSLockActivityContext(ctx, host.TeamID, fleet.IsOpenframeSharedMode())
	if err := svc.newActivityFn(ctx, nil, activity); err != nil {
		svc.logger.ErrorContext(ctx, "failed to create the activity of a Mac lock", "host_id", host.ID, "activity", activity.ActivityName(), "err", err)
		ctxerr.Handle(ctx, err)
	}
}

// openframeMacOSLockActivityContext pins the activity to the host's tenant in shared mode, as a Mac's MDM request names
// none, and keeps it when the Mac drops the request.
func openframeMacOSLockActivityContext(ctx context.Context, teamID *uint, shared bool) context.Context {
	ctx = context.WithoutCancel(ctx)
	if shared && teamID != nil {
		return fleet.NewOpenframeTeamContext(ctx, *teamID)
	}
	return ctx
}

// <<< OPENFRAME(macos-lock)
