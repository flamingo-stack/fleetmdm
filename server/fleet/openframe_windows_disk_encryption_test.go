// OPENFRAME(windows-disk-encryption)
package fleet

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenframeKeyProtectorID(t *testing.T) {
	const id = "{3F2A9C1D-7B44-4E1A-9D0C-2B8E61F05A77}"
	for sent, want := range map[string]string{
		id: id,
		" {3f2a9c1d-7b44-4e1a-9d0c-2b8e61f05a77} ": id,
		"3F2A9C1D-7B44-4E1A-9D0C-2B8E61F05A77":     id,
		"":                                         "",
		"{3F2A9C1D}":                               "",
		"{3F2A9C1D-7B44-4E1A-9D0C-2B8E61F05A7Z}":   "",
		"{{3F2A9C1D-7B44-4E1A-9D0C-2B8E61F05A77}}": "",
	} {
		require.Equal(t, want, OpenframeKeyProtectorID(sent), sent)
	}
}

func TestOpenframeWindowsDiskEncryptionEnabled(t *testing.T) {
	if IsOpenframeMode() || IsOpenframeSharedMode() {
		t.Skip("OpenFrame mode is on for the whole process")
	}
	require.False(t, OpenframeWindowsDiskEncryptionEnabled(t.Context()))
	require.True(t, OpenframeWindowsDiskEncryptionEnabled(NewOpenframeModeContext(t.Context())))
}
