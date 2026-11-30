// >>> OPENFRAME(windows-wipe): Fleet Free wipes Windows hosts through Windows MDM — openframe/docs/windows-wipe.md

package service

import (
	"context"
	"fmt"
	"net/http"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/google/uuid"
)

const openframeWindowsWipeLocURI = "." + fleet.OpenframeWindowsWipeLocURI

func (svc *Service) openframeValidateWindowsWipe(ctx context.Context) error {
	appCfg, err := svc.ds.AppConfig(ctx)
	if err != nil {
		return err
	}
	if !appCfg.MDM.WindowsEnabledAndConfigured {
		return fleet.NewInvalidArgumentError("host_id", fleet.WindowsMDMNotConfiguredMessage).WithStatus(http.StatusBadRequest)
	}
	return nil
}

func (svc *Service) openframeWipeWindowsHost(ctx context.Context, host *fleet.Host, metadata *fleet.MDMWipeMetadata) error {
	wipeType := fleet.MDMWindowsWipeTypeDoWipeProtected
	if metadata != nil && metadata.Windows != nil {
		wipeType = metadata.Windows.WipeType
	}
	cmdUUID := uuid.NewString()
	locURI := openframeWindowsWipeLocURI + wipeType.String()
	rawCmd := fmt.Sprintf(`<Exec>
	<CmdID>%s</CmdID>
	<Item>
		<Target>
			<LocURI>%s</LocURI>
		</Target>
		<Meta>
			<Type xmlns="syncml:metinf">text/plain</Type>
			<Format xmlns="syncml:metinf">chr</Format>
		</Meta>
		<Data></Data>
	</Item>
</Exec>`, cmdUUID, locURI)

	return ctxerr.Wrap(ctx, svc.ds.WipeHostViaWindowsMDM(ctx, host, &fleet.MDMWindowsCommand{
		CommandUUID:  cmdUUID,
		RawCommand:   []byte(rawCmd),
		TargetLocURI: locURI,
	}), "enqueuing wipe request for windows")
}

// openframeWindowsWipedHost is the host a wipe result is about: the one the wipe was requested for, or, outside OpenFrame
// mode, the one with the device's uuid as upstream, read in the device's tenant.
func (svc *Service) openframeWindowsWipedHost(ctx context.Context, result *fleet.MDMWindowsWipeResult) (*fleet.Host, error) {
	if result.OpenframeWipe != nil {
		return result.OpenframeWipe.Host(), nil
	}
	return svc.ds.HostByIdentifier(openframeWindowsMDMPinnedContext(ctx), result.HostUUID)
}

// openframeWindowsWipeActivityContext is the context a wipe's result is recorded with: pinned to the tenant the device
// enrolled into, so that the activity carries it, and not cancelled with the request, which a device that is resetting
// drops and does not repeat.
func openframeWindowsWipeActivityContext(ctx context.Context, teamID *uint) context.Context {
	if !fleet.OpenframeWindowsWipeEnabled(ctx) {
		return openframeWindowsMDMPinnedContext(ctx)
	}
	ctx = context.WithoutCancel(ctx)
	if teamID != nil && openframeWindowsMDMEnrollTeamID(ctx) != nil {
		return fleet.NewOpenframeTeamContext(ctx, *teamID)
	}
	return openframeWindowsMDMPinnedContext(ctx)
}

// openframeRecordWindowsWipeCompleted records, in OpenFrame mode, that the device accepted the wipe: wiped_host
// is recorded when the wipe is requested. It comes before the cleanup that can fail the request, as the
// device is already resetting and may not answer again.
func (svc *Service) openframeRecordWindowsWipeCompleted(ctx context.Context, host *fleet.Host) {
	if !fleet.OpenframeWindowsWipeEnabled(ctx) {
		return
	}
	if err := svc.NewActivity(openframeWindowsWipeActivityContext(ctx, host.TeamID), nil, fleet.ActivityTypeOpenframeWipeCompletedHost{
		HostID:          host.ID,
		HostDisplayName: host.DisplayName(),
		HostPlatform:    host.Platform,
	}); err != nil {
		svc.logger.ErrorContext(ctx, "failed to create completed_wipe activity", "host_id", host.ID, "err", err)
		ctxerr.Handle(ctx, err)
	}
}

// openframeRecordWindowsWipeFailed records a wipe that will not happen. Nothing is recorded for one whose host is gone.
func (svc *Service) openframeRecordWindowsWipeFailed(ctx context.Context, wipe fleet.OpenframeWindowsWipe) {
	if wipe.HostID == 0 {
		return
	}
	host := wipe.Host()
	if err := svc.NewActivity(openframeWindowsWipeActivityContext(ctx, wipe.TeamID), nil, fleet.ActivityTypeWipeFailedHost{
		HostID:          host.ID,
		HostDisplayName: host.DisplayName(),
		HostPlatform:    host.Platform,
	}); err != nil {
		svc.logger.ErrorContext(ctx, "failed to create failed_wipe activity", "host_id", host.ID, "err", err)
		ctxerr.Handle(ctx, err)
	}
}

// openframeSendableWindowsWipes takes out of the commands to send, in OpenFrame mode, a wipe that may not be sent to the
// device any more, and records a cancelled one as failed.
func (svc *Service) openframeSendableWindowsWipes(ctx context.Context, enrollmentID uint, cmds []*fleet.MDMWindowsCommand) ([]*fleet.MDMWindowsCommand, error) {
	if !fleet.OpenframeWindowsWipeEnabled(ctx) {
		return cmds, nil
	}
	sendable := make([]*fleet.MDMWindowsCommand, 0, len(cmds))
	for _, cmd := range cmds {
		if fleet.OpenframeIsWindowsWipe(cmd.TargetLocURI) {
			send, canceled, err := svc.ds.OpenframeCheckWindowsWipeDelivery(ctx, enrollmentID, cmd.CommandUUID)
			if err != nil {
				return nil, ctxerr.Wrap(ctx, err, "check a wipe before it is sent")
			}
			if canceled != nil {
				svc.openframeRecordWindowsWipeFailed(ctx, *canceled)
			}
			if !send {
				continue
			}
		}
		sendable = append(sendable, cmd)
	}
	return sendable, nil
}

// openframeFailLostWindowsWipes runs remove, which ends MDM enrollments, and records, in OpenFrame mode, the unanswered
// wipes lost with them as failed. Nothing is cancelled when remove fails: a refused enrollment must not end a wipe.
func (svc *Service) openframeFailLostWindowsWipes(ctx context.Context, filter fleet.OpenframeWindowsWipeFilter, remove func() error) error {
	if !fleet.OpenframeWindowsWipeEnabled(ctx) {
		return remove()
	}
	lost, err := svc.ds.OpenframePendingWindowsWipes(ctx, filter)
	if err != nil {
		return ctxerr.Wrap(ctx, err, "list the wipes of a Windows MDM enrollment")
	}
	if err := remove(); err != nil {
		return err
	}
	svc.openframeFailWindowsWipes(ctx, lost)
	return nil
}

// openframeFailReplacedWindowsWipes records, in OpenFrame mode, the unanswered wipes of the host's other enrollments as
// failed: with the one just stored the host's uuid names two, so they will not be sent. It comes after the insert, as a
// refused enrollment must not end a wipe, and doesn't fail the request, as the device is enrolled by then.
func (svc *Service) openframeFailReplacedWindowsWipes(ctx context.Context, device *fleet.MDMWindowsEnrolledDevice) {
	if !fleet.OpenframeWindowsWipeEnabled(ctx) || device.HostUUID == "" {
		return
	}
	replaced, err := svc.ds.OpenframePendingWindowsWipes(context.WithoutCancel(ctx), fleet.OpenframeWindowsWipeFilter{
		HostUUID: device.HostUUID, TeamID: device.OpenframeTeamID, ExceptMDMHardwareID: device.MDMHardwareID,
	})
	if err != nil {
		svc.logger.ErrorContext(ctx, "failed to list the wipes of a Windows host's other MDM enrollments", "host_uuid", device.HostUUID, "err", err)
		ctxerr.Handle(ctx, err)
		return
	}
	svc.openframeFailWindowsWipes(ctx, replaced)
}

func (svc *Service) openframeFailWindowsWipes(ctx context.Context, wipes []fleet.OpenframeWindowsWipe) {
	for _, wipe := range wipes {
		canceled, err := svc.ds.OpenframeCancelWindowsWipe(context.WithoutCancel(ctx), wipe)
		if err != nil {
			svc.logger.ErrorContext(ctx, "failed to cancel a wipe lost with its Windows MDM enrollment", "host_id", wipe.HostID, "err", err)
			ctxerr.Handle(ctx, err)
			continue
		}
		if canceled {
			svc.openframeRecordWindowsWipeFailed(ctx, wipe)
		}
	}
}

// <<< OPENFRAME(windows-wipe)
