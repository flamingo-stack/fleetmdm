// OPENFRAME(windows-disk-encryption)
package fleet

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenframeWindowsDiskEncryptionEnabled(t *testing.T) {
	if IsOpenframeMode() || IsOpenframeSharedMode() {
		t.Skip("OpenFrame mode is on for the whole process")
	}
	require.False(t, OpenframeWindowsDiskEncryptionEnabled(t.Context()))
	require.True(t, OpenframeWindowsDiskEncryptionEnabled(NewOpenframeModeContext(t.Context())))
}
