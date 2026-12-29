// >>> OPENFRAME(macos-wipe): wipe a Mac on Fleet Free — openframe/docs/macos-wipe.md

package fleet

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenframeMacOSWipeEnabled(t *testing.T) {
	require.False(t, OpenframeMacOSWipeEnabled(t.Context()))
	require.True(t, OpenframeMacOSWipeEnabled(NewOpenframeModeContext(t.Context())))
}

// <<< OPENFRAME(macos-wipe)
