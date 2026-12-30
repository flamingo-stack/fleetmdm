package fleet

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenframeWindowsMDMEnrollError(t *testing.T) {
	require.Equal(t, "0x80180014", OpenframeWindowsMDMEnrollError("0x80180014"))

	exact := strings.Repeat("é", OpenframeWindowsMDMEnrollErrorMaxLength)
	require.Equal(t, exact, OpenframeWindowsMDMEnrollError(exact))

	cut := OpenframeWindowsMDMEnrollError(exact + "ü")
	require.Equal(t, exact, cut, "cut by characters, never inside one")

	req := &OpenframeOrbitPostWindowsMDMEnrollErrorRequest{}
	req.SetOrbitNodeKey("node-key")
	require.Equal(t, "node-key", req.OrbitHostNodeKey())
}

func TestOpenframeWindowsMDMRefusedByServer(t *testing.T) {
	for sent, refused := range map[string]bool{
		"RegisterDeviceWithManagement failed: (0x80180008)": true,
		"RegisterDeviceWithManagement failed: (0x80070525)": false,
		"": false,
	} {
		require.Equal(t, refused, OpenframeWindowsMDMRefusedByServer(sent), sent)
	}
}
