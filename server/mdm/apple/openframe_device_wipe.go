// >>> OPENFRAME(macos-wipe): EraseDevice whose error means the Mac is not erased — openframe/docs/macos-wipe.md

package apple_mdm

import (
	"context"
	"fmt"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mdm/nanomdm/mdm"
)

// OpenframeDeviceWipe queues the wipe of a Mac. With upstream's ObliterationBehavior, Default, a Mac can answer with an
// error and erase itself all the same; with ObliterateWithWarning it acknowledges such a wipe. Once the wipe is queued a
// failed push is only reported: Fleet pushes again to devices with pending commands.
func (svc *MDMAppleCommander) OpenframeDeviceWipe(ctx context.Context, host *fleet.Host, uuid string) error {
	pin, err := GenerateRandomPin(6)
	if err != nil {
		return ctxerr.Wrap(ctx, err, "generating random PIN for EraseDevice")
	}
	cmd, err := mdm.DecodeCommand(fmt.Appendf(nil, `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
  <dict>
    <key>CommandUUID</key>
    <string>%s</string>
    <key>Command</key>
    <dict>
      <key>RequestType</key>
      <string>EraseDevice</string>
      <key>PIN</key>
      <string>%s</string>
      <key>ObliterationBehavior</key>
      <string>ObliterateWithWarning</string>
    </dict>
  </dict>
</plist>`, uuid, pin))
	if err != nil {
		return ctxerr.Wrap(ctx, err, "decoding EraseDevice command")
	}

	if err := svc.storage.EnqueueDeviceWipeCommand(ctx, host, cmd); err != nil {
		return ctxerr.Wrap(ctx, err, "enqueuing for EraseDevice")
	}
	if err := svc.SendNotifications(ctx, []string{host.UUID}); err != nil {
		ctxerr.Handle(ctx, ctxerr.Wrap(ctx, err, "sending notifications for EraseDevice"))
	}
	return nil
}

// <<< OPENFRAME(macos-wipe)
