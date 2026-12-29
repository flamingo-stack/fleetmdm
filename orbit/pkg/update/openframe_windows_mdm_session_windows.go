//go:build windows

// >>> OPENFRAME(agent-windows-mdm-session): enroll in Windows MDM only while a user session is active — openframe/docs/agent-windows-mdm-session.md

// nolint:gosec,G103 // Reason: unsafe required for Windows API calls.
package update

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// openframeSessionActive is also true for a locked screen, where Windows does enroll.
func openframeSessionActive() (bool, error) {
	var (
		sessions *windows.WTS_SESSION_INFO
		count    uint32
	)
	if err := windows.WTSEnumerateSessions(0, 0, 1, &sessions, &count); err != nil {
		return false, fmt.Errorf("list Windows sessions: %w", err)
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(sessions)))

	for _, session := range unsafe.Slice(sessions, count) {
		if session.State == windows.WTSActive {
			return true, nil
		}
	}
	return false, nil
}

// <<< OPENFRAME(agent-windows-mdm-session)
