// >>> OPENFRAME(macos-lock): Mac lock and unlock PIN on Fleet Free — openframe/docs/macos-lock.md

package fleet

import (
	"context"
	"strings"
)

// openframeMacOSLockMinVersion is the first macOS that a Mac with Apple silicon can be locked on: an older one is
// deactivated by the DeviceLock command.
const openframeMacOSLockMinVersion = "11.5"

// OpenframeMacOSLockEnabled reports whether Fleet Free locks Macs over MDM and gives out their unlock PIN. Shared mode
// counts as OpenFrame mode: the two are separate settings.
func OpenframeMacOSLockEnabled(ctx context.Context) bool {
	return IsOpenframeModeContext(ctx) || IsOpenframeSharedMode()
}

// OpenframeMacOSLockSupported reports whether the DeviceLock command locks the Mac. A Mac that hasn't reported its
// processor counts as Apple silicon, and an unknown macOS version as too old.
func OpenframeMacOSLockSupported(host *Host) bool {
	if strings.HasPrefix(strings.ToLower(host.CPUType), "x86") {
		return true
	}
	return IsAtLeastVersion(strings.TrimPrefix(host.OSVersion, "macOS "), openframeMacOSLockMinVersion)
}

type ActivityTypeOpenframeMacOSLockFailedHost struct {
	HostID          uint   `json:"host_id"`
	HostDisplayName string `json:"host_display_name"`
	HostPlatform    string `json:"host_platform"`
	Detail          string `json:"detail"`
}

func (a ActivityTypeOpenframeMacOSLockFailedHost) ActivityName() string {
	return "failed_lock"
}

func (a ActivityTypeOpenframeMacOSLockFailedHost) HostIDs() []uint {
	return []uint{a.HostID}
}

func (a ActivityTypeOpenframeMacOSLockFailedHost) WasFromAutomation() bool {
	return true
}

type ActivityTypeOpenframeReadHostUnlockPIN struct {
	HostID          uint   `json:"host_id"`
	HostDisplayName string `json:"host_display_name"`
}

func (a ActivityTypeOpenframeReadHostUnlockPIN) ActivityName() string {
	return "read_host_unlock_pin"
}

func (a ActivityTypeOpenframeReadHostUnlockPIN) HostIDs() []uint {
	return []uint{a.HostID}
}

// <<< OPENFRAME(macos-lock)
