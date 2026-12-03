// >>> OPENFRAME(windows-lock): BitLocker hard lock of Windows hosts on Fleet Free — openframe/docs/windows-lock.md

package fleet

import (
	"context"
	"time"
)

// OpenframeWindowsLockMessageMaxLength is the longest message, in characters, a lock may show on the recovery screen.
const OpenframeWindowsLockMessageMaxLength = 240

// OpenframeWindowsUnlockDelay is how long after a lock succeeded, and after an unlock attempt, the host must check in
// before the unlock script is queued: the PC restarts to the recovery screen shortly after it reports the lock.
const OpenframeWindowsUnlockDelay = 15 * time.Minute

// OpenframeWindowsLockEnabled reports whether Fleet Free locks Windows hosts with BitLocker and runs only its own
// scripts on hosts. Shared mode counts as OpenFrame mode: the two are separate settings.
func OpenframeWindowsLockEnabled(ctx context.Context) bool {
	return IsOpenframeModeContext(ctx) || IsOpenframeSharedMode()
}

type ActivityTypeOpenframeLockCompletedHost struct {
	HostID          uint   `json:"host_id"`
	HostDisplayName string `json:"host_display_name"`
	HostPlatform    string `json:"host_platform"`
}

func (a ActivityTypeOpenframeLockCompletedHost) ActivityName() string {
	return "completed_lock"
}

func (a ActivityTypeOpenframeLockCompletedHost) HostIDs() []uint {
	return []uint{a.HostID}
}

func (a ActivityTypeOpenframeLockCompletedHost) WasFromAutomation() bool {
	return true
}

type ActivityTypeOpenframeLockFailedHost struct {
	HostID          uint   `json:"host_id"`
	HostDisplayName string `json:"host_display_name"`
	HostPlatform    string `json:"host_platform"`
	ExitCode        int    `json:"exit_code"`
}

func (a ActivityTypeOpenframeLockFailedHost) ActivityName() string {
	return "failed_lock"
}

func (a ActivityTypeOpenframeLockFailedHost) HostIDs() []uint {
	return []uint{a.HostID}
}

func (a ActivityTypeOpenframeLockFailedHost) WasFromAutomation() bool {
	return true
}

// <<< OPENFRAME(windows-lock)
