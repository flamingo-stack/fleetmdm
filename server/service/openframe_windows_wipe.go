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

const openframeWindowsWipeLocURI = "./Device/Vendor/MSFT/RemoteWipe/"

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

// openframeRecordWindowsWipeCompleted records, in OpenFrame mode, that the device accepted the wipe: wiped_host
// is recorded when the wipe is requested. It comes before the cleanup that can fail the request, as the
// device is already resetting and may not answer again.
func (svc *Service) openframeRecordWindowsWipeCompleted(ctx context.Context, host *fleet.Host) {
	if !fleet.IsOpenframeModeContext(ctx) {
		return
	}
	if err := svc.NewActivity(openframeWindowsMDMPinnedContext(ctx), nil, fleet.ActivityTypeOpenframeWipeCompletedHost{
		HostID:          host.ID,
		HostDisplayName: host.DisplayName(),
		HostPlatform:    host.Platform,
	}); err != nil {
		svc.logger.ErrorContext(ctx, "failed to create completed_wipe activity", "host_id", host.ID, "err", err)
		ctxerr.Handle(ctx, err)
	}
}

// <<< OPENFRAME(windows-wipe)
