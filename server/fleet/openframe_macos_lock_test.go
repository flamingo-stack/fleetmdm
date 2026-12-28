// OPENFRAME(macos-lock)
package fleet

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenframeMacOSLockSupported(t *testing.T) {
	for _, c := range []struct {
		cpu, os string
		want    bool
	}{
		{"arm64e", "macOS 15.2", true},
		{"arm64e", "macOS 13.3.1 (a)", true},
		{"arm64e", "macOS 11.5", true},
		{"arm64e", "macOS 11.4", false},
		{"arm64e", "", false},
		{"", "macOS 15.2", true},
		{"", "", false},
		{"x86_64h", "Mac OS X 10.15.7", true},
		{"x86_64h", "", true},
	} {
		require.Equal(t, c.want, OpenframeMacOSLockSupported(&Host{CPUType: c.cpu, OSVersion: c.os}), "%s on %s", c.os, c.cpu)
	}
}

func TestOpenframeMacOSLockEnabled(t *testing.T) {
	require.False(t, OpenframeMacOSLockEnabled(t.Context()))
	require.True(t, OpenframeMacOSLockEnabled(NewOpenframeModeContext(t.Context())))
}
