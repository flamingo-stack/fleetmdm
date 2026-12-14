// OPENFRAME(windows-disk-encryption): the BitLocker Key ID of a recovery key — openframe/docs/windows-disk-encryption.md
package bitlocker

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenframeCreatedKeyProtectorID(t *testing.T) {
	t.Cleanup(func() { rememberCreatedKeyProtector("", "") })

	rememberCreatedKeyProtector("", "")
	_, ok := createdKeyProtectorID("")
	require.False(t, ok, "nothing created yet")

	rememberCreatedKeyProtector("111111-222222", "{A}")
	id, ok := createdKeyProtectorID("111111-222222")
	require.True(t, ok)
	require.Equal(t, "{A}", id)
	_, ok = createdKeyProtectorID("333333-444444")
	require.False(t, ok, "another key")

	rememberCreatedKeyProtector("333333-444444", "{B}")
	_, ok = createdKeyProtectorID("111111-222222")
	require.False(t, ok, "only the last one is kept")
	id, ok = createdKeyProtectorID("333333-444444")
	require.True(t, ok)
	require.Equal(t, "{B}", id)
}
