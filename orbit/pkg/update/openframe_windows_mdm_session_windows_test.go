//go:build windows

// OPENFRAME(agent-windows-mdm-session)
package update

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenframeSessionActive(t *testing.T) {
	_, err := openframeSessionActive()
	require.NoError(t, err, "whether a session is active depends on the machine that runs the test")
}
