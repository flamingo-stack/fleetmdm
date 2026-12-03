// OPENFRAME(windows-lock)
package fleet

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenframeWindowsLockEnabled(t *testing.T) {
	if IsOpenframeMode() || IsOpenframeSharedMode() {
		t.Skip("OpenFrame mode is on for the whole process")
	}
	require.False(t, OpenframeWindowsLockEnabled(t.Context()))
	require.True(t, OpenframeWindowsLockEnabled(NewOpenframeModeContext(t.Context())))
}
