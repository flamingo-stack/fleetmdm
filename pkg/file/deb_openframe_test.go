package file

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

// OPENFRAME(deb-ar-panic-guard): a member header with a negative size makes blakesmith/ar panic on Read.
func TestExtractDebMetadataNegativeMemberSize(t *testing.T) {
	var buf bytes.Buffer
	buf.WriteString("!<arch>\n")
	// name(16) mtime(12) uid(6) gid(6) mode(8) size(10) magic(2)
	fmt.Fprintf(&buf, "%-16s%-12s%-6s%-6s%-8s%-10s`\n", "control.tar", "0", "0", "0", "100644", "-5")
	buf.WriteString("payload")

	require.NotPanics(t, func() {
		_, err := ExtractDebMetadata(&buf)
		require.ErrorContains(t, err, "malformed deb archive")
	})
}
