// >>> OPENFRAME(macos-lock): DeviceLock with a message — openframe/docs/macos-lock.md

package apple_mdm

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mdm/nanomdm/mdm"
)

// OpenframeDeviceLock queues the lock of a Mac with a new PIN, which it doesn't return, and the message, if any, for
// the lock screen. A lock the host already has makes it fail with a conflict. Once the lock is queued a failed push is
// only reported: Fleet pushes again to devices with pending commands.
func (svc *MDMAppleCommander) OpenframeDeviceLock(ctx context.Context, host *fleet.Host, uuid, message string) error {
	pin, err := GenerateRandomPin(6)
	if err != nil {
		return ctxerr.Wrap(ctx, err, "generating random PIN for DeviceLock")
	}

	var messageKey string
	if message != "" {
		var escaped bytes.Buffer
		if err := xml.EscapeText(&escaped, []byte(message)); err != nil {
			return ctxerr.Wrap(ctx, err, "escaping the DeviceLock message")
		}
		messageKey = fmt.Sprintf(`
      <key>Message</key>
      <string>%s</string>`, escaped.String())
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
      <string>DeviceLock</string>
      <key>PIN</key>
      <string>%s</string>%s
    </dict>
  </dict>
</plist>`, uuid, pin, messageKey))
	if err != nil {
		return ctxerr.Wrap(ctx, err, "decoding DeviceLock command")
	}

	if err := svc.storage.EnqueueDeviceLockCommand(ctx, host, cmd, pin); err != nil {
		return ctxerr.Wrap(ctx, err, "enqueuing for DeviceLock")
	}
	if err := svc.SendNotifications(ctx, []string{host.UUID}); err != nil {
		ctxerr.Handle(ctx, ctxerr.Wrap(ctx, err, "sending notifications for DeviceLock"))
	}
	return nil
}

// <<< OPENFRAME(macos-lock)
