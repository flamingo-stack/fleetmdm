// >>> OPENFRAME(macos-wipe): Fleet Free wipes Macs over MDM — openframe/docs/macos-wipe.md

package service

import (
	"context"
	"errors"
	"net/http"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mdm/nanomdm/mdm"
	nanomdm_service "github.com/fleetdm/fleet/v4/server/mdm/nanomdm/service"
	"github.com/google/uuid"
)

const (
	openframeEraseDeviceRequestType = "EraseDevice"

	openframeMacOSLostByEnrollment   = "The Mac's MDM enrollment was renewed or started again before the Mac answered the command."
	openframeMacOSLostByUnenrollment = "MDM was turned off on the Mac before it answered the command."
	openframeMacOSWipeNotOneDevice   = "The wipe was cancelled before it was sent: the hardware UUID doesn't identify one Mac any more."
)

var (
	errOpenframeMacOSWipePersonal = fleet.NewInvalidArgumentError("host_id",
		"Can't wipe the host because it is a personal Mac: Apple doesn't allow the wipe for its type of MDM enrollment.")
	errOpenframeMacOSWipeNotOneDevice = fleet.NewInvalidArgumentError("host_id",
		"Can't wipe the host because its hardware UUID doesn't identify one Mac. Delete a duplicate host, e.g. one left from a reinstall, or turn MDM off and on again on the Mac.")
	errOpenframeMacOSWipePending = fleet.NewInvalidArgumentError("host_id", "Host has a pending lock or wipe request.")
)

func (svc *Service) openframeValidateMacOSWipe(ctx context.Context) error {
	if !fleet.OpenframeMacOSWipeEnabled(ctx) {
		return fleet.ErrMissingLicense
	}
	appCfg, err := svc.ds.AppConfig(ctx)
	if err != nil {
		return ctxerr.Wrap(ctx, err, "get app config")
	}
	if !appCfg.MDM.EnabledAndConfigured {
		return ctxerr.Wrap(ctx, fleet.NewInvalidArgumentError("host_id", fleet.AppleMDMNotConfiguredMessage).WithStatus(http.StatusBadRequest))
	}
	return nil
}

func (svc *Service) openframeWipeMacOSHost(ctx context.Context, host *fleet.Host) error {
	if host.MDM.EnrollmentStatus != nil && *host.MDM.EnrollmentStatus == fleet.MDMEnrollmentStatusPersonal {
		return ctxerr.Wrap(ctx, errOpenframeMacOSWipePersonal)
	}
	reaches, err := svc.ds.OpenframeMacOSLockReachesHost(ctx, host.ID)
	if err != nil {
		return ctxerr.Wrap(ctx, err, "check the Mac to wipe")
	}
	if !reaches {
		return ctxerr.Wrap(ctx, errOpenframeMacOSWipeNotOneDevice)
	}
	if err := svc.mdmAppleCommander.OpenframeDeviceWipe(ctx, host, uuid.NewString()); err != nil {
		var conflict interface{ IsConflict() bool }
		if errors.As(err, &conflict) && conflict.IsConflict() {
			return ctxerr.Wrap(ctx, errOpenframeMacOSWipePending)
		}
		return ctxerr.Wrap(ctx, err, "wipe macOS host")
	}
	return nil
}

// openframeMacOSHostsPendingWipe returns the host whose wipe a command result answers. It is read before the result is
// recorded, as a failure clears the reference to the wipe.
func (svc *MDMAppleCheckinAndCommandService) openframeMacOSHostsPendingWipe(ctx context.Context, requestType, hostUUID, commandUUID string) ([]*fleet.Host, error) {
	if !fleet.OpenframeMacOSWipeEnabled(ctx) || requestType != openframeEraseDeviceRequestType {
		return nil, nil
	}
	hosts, err := svc.ds.OpenframeMacOSHostsPendingWipe(ctx, hostUUID, commandUUID)
	return hosts, ctxerr.Wrap(ctx, err, "get the host of a wipe result")
}

func (svc *MDMAppleCheckinAndCommandService) openframeRecordMacOSWipeResult(ctx context.Context, hosts []*fleet.Host, succeeded bool, detail string) error {
	if !succeeded {
		svc.openframeRecordMacOSWipesFailed(ctx, hosts, detail)
		return nil
	}
	for _, host := range hosts {
		svc.openframeRecordMacOSLockActivity(ctx, host, fleet.ActivityTypeOpenframeWipeCompletedHost{
			HostID: host.ID, HostDisplayName: host.DisplayName(), HostPlatform: host.Platform,
		})
		if _, err := svc.ds.BatchCancelAllHostUpcomingActivities(ctx, host.ID); err != nil {
			return ctxerr.Wrap(ctx, err, "cancel upcoming activities after wipe")
		}
	}
	return nil
}

func (svc *MDMAppleCheckinAndCommandService) openframeRecordMacOSWipesFailed(ctx context.Context, hosts []*fleet.Host, detail string) {
	for _, host := range hosts {
		svc.openframeRecordMacOSLockActivity(ctx, host, fleet.ActivityTypeOpenframeMacOSWipeFailedHost{
			HostID: host.ID, HostDisplayName: host.DisplayName(), HostPlatform: host.Platform, Detail: detail,
		})
	}
}

// openframeFailLostMacOSCommands records the lock and the wipe lost with the Mac's MDM enrollment as failed.
func (svc *MDMAppleCheckinAndCommandService) openframeFailLostMacOSCommands(ctx context.Context, hostUUID, detail string) error {
	if !fleet.OpenframeMacOSWipeEnabled(ctx) {
		return nil
	}
	lost, err := svc.ds.OpenframeCancelLostMacOSCommands(ctx, hostUUID)
	if err != nil {
		return ctxerr.Wrap(ctx, err, "cancel the commands lost with a Mac's MDM enrollment")
	}
	for _, commands := range lost {
		hosts := []*fleet.Host{commands.Host}
		if commands.Lock {
			svc.openframeRecordMacOSLockResult(ctx, hosts, false, detail)
		}
		if commands.Wipe {
			svc.openframeRecordMacOSWipesFailed(ctx, hosts, detail)
		}
	}
	return nil
}

// openframeMacOSWipeStore is the store nanomdm takes the commands to send from.
type openframeMacOSWipeStore struct {
	fleet.MDMAppleStore
	svc *MDMAppleCheckinAndCommandService
}

func openframeCheckMacOSWipes(store fleet.MDMAppleStore, svc nanomdm_service.CheckinAndCommandService) fleet.MDMAppleStore {
	checkinSvc, ok := svc.(*MDMAppleCheckinAndCommandService)
	if !ok {
		return store
	}
	return &openframeMacOSWipeStore{MDMAppleStore: store, svc: checkinSvc}
}

// RetrieveNextCommand leaves out a wipe that may not be sent any more, e.g. one whose host was deleted or whose hardware
// UUID another tenant's host has by now: a wipe can't be undone. The Mac gets the next command of its queue instead.
func (s *openframeMacOSWipeStore) RetrieveNextCommand(r *mdm.Request, skipNotNow bool) (*mdm.CommandWithSubtype, error) {
	canceledUUID := ""
	for {
		cmd, err := s.MDMAppleStore.RetrieveNextCommand(r, skipNotNow)
		if err != nil || cmd == nil || cmd.Command.Command.RequestType != openframeEraseDeviceRequestType || !fleet.OpenframeMacOSWipeEnabled(r.Context) {
			return cmd, err
		}
		if cmd.CommandUUID == canceledUUID {
			return nil, nil
		}
		send, canceled, err := s.svc.ds.OpenframeCheckMacOSWipeDelivery(r.Context, r.ID, cmd.CommandUUID)
		if err != nil {
			return nil, ctxerr.Wrap(r.Context, err, "check a wipe before it is sent")
		}
		if send {
			return cmd, nil
		}
		s.svc.openframeRecordMacOSWipesFailed(r.Context, canceled, openframeMacOSWipeNotOneDevice)
		canceledUUID = cmd.CommandUUID
	}
}

// <<< OPENFRAME(macos-wipe)
