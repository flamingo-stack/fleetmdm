// >>> OPENFRAME(macos-wipe): Mac wipe on Fleet Free — openframe/docs/macos-wipe.md

package fleet

import "context"

// OpenframeMacOSWipeEnabled reports whether Fleet Free wipes Macs over MDM. Shared mode counts as OpenFrame mode: the
// two are separate settings.
func OpenframeMacOSWipeEnabled(ctx context.Context) bool {
	return IsOpenframeModeContext(ctx) || IsOpenframeSharedMode()
}

// OpenframeMacOSLostCommands are the commands a host waited for that its Mac will not get any more.
type OpenframeMacOSLostCommands struct {
	Host *Host
	Lock bool
	Wipe bool
}

type ActivityTypeOpenframeMacOSWipeFailedHost struct {
	HostID          uint   `json:"host_id"`
	HostDisplayName string `json:"host_display_name"`
	HostPlatform    string `json:"host_platform"`
	Detail          string `json:"detail"`
}

func (a ActivityTypeOpenframeMacOSWipeFailedHost) ActivityName() string {
	return "failed_wipe"
}

func (a ActivityTypeOpenframeMacOSWipeFailedHost) HostIDs() []uint {
	return []uint{a.HostID}
}

func (a ActivityTypeOpenframeMacOSWipeFailedHost) WasFromAutomation() bool {
	return true
}

// <<< OPENFRAME(macos-wipe)
