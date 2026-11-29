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

// <<< OPENFRAME(windows-wipe)
