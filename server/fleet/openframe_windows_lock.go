// >>> OPENFRAME(windows-lock): BitLocker hard lock of Windows hosts on Fleet Free — openframe/docs/windows-lock.md

package fleet

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"time"
)

// OpenframeWindowsLockMessageMaxLength is the longest message, in characters, a lock may show on the recovery screen.
const OpenframeWindowsLockMessageMaxLength = 240

// The unlock script of a locked Windows host is queued when the host checks in at least OpenframeWindowsUnlockFirstDelay
// after its lock succeeded: the PC restarts to the recovery screen 30 seconds after it reports the lock. A failed
// attempt is tried again after OpenframeWindowsUnlockRetryDelay, doubled after each further one up to
// OpenframeWindowsUnlockMaxRetryDelay.
const (
	OpenframeWindowsUnlockFirstDelay    = 2 * time.Minute
	OpenframeWindowsUnlockRetryDelay    = 15 * time.Minute
	OpenframeWindowsUnlockMaxRetryDelay = 24 * time.Hour
)

// OpenframeWindowsUnlockDue reports whether the unlock of a locked host may be queued now, given how long ago its lock
// succeeded, how many unlocks were tried since, and how long ago the last one was.
func OpenframeWindowsUnlockDue(sinceLock time.Duration, attempts int, sinceLastAttempt time.Duration) bool {
	if sinceLock < OpenframeWindowsUnlockFirstDelay {
		return false
	}
	if attempts == 0 {
		return true
	}
	delay := OpenframeWindowsUnlockRetryDelay
	for i := 1; i < attempts && delay < OpenframeWindowsUnlockMaxRetryDelay; i++ {
		delay *= 2
	}
	return sinceLastAttempt >= min(delay, OpenframeWindowsUnlockMaxRetryDelay)
}

// OpenframeWindowsUnlockNotRestarted is the exit code of an unlock script on a PC that hasn't restarted since the lock.
const OpenframeWindowsUnlockNotRestarted = 10

// OpenframeWindowsLockEnabled reports whether Fleet Free locks Windows hosts with BitLocker and runs only its own
// scripts on hosts. Shared mode counts as OpenFrame mode: the two are separate settings.
func OpenframeWindowsLockEnabled(ctx context.Context) bool {
	return IsOpenframeModeContext(ctx) || IsOpenframeSharedMode()
}

// DecodeBody reads the optional message of a lock. The body is optional: upstream's callers send none.
func (req *LockHostRequest) DecodeBody(_ context.Context, r io.Reader, _ url.Values, _ []*x509.Certificate) error {
	if r == nil {
		return nil
	}
	var body struct {
		Message string `json:"message"`
	}
	if err := json.NewDecoder(io.LimitReader(r, 16*1024)).Decode(&body); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return &BadRequestError{Message: "failed to unmarshal request body", InternalErr: err}
	}
	req.OpenframeMessage = body.Message
	return nil
}

// OpenframeHostMDMActionRefs are the lock, unlock and wipe references of a host as stored, nil when unset.
type OpenframeHostMDMActionRefs struct {
	LockRef   *string `db:"lock_ref"`
	UnlockRef *string `db:"unlock_ref"`
	WipeRef   *string `db:"wipe_ref"`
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

type ActivityTypeOpenframeUnlockFailedHost struct {
	HostID          uint   `json:"host_id"`
	HostDisplayName string `json:"host_display_name"`
	HostPlatform    string `json:"host_platform"`
	ExitCode        int    `json:"exit_code"`
}

func (a ActivityTypeOpenframeUnlockFailedHost) ActivityName() string {
	return "failed_unlock"
}

func (a ActivityTypeOpenframeUnlockFailedHost) HostIDs() []uint {
	return []uint{a.HostID}
}

func (a ActivityTypeOpenframeUnlockFailedHost) WasFromAutomation() bool {
	return true
}

// <<< OPENFRAME(windows-lock)
