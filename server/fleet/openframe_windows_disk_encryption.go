// >>> OPENFRAME(windows-disk-encryption): BitLocker required per host on Fleet Free — openframe/docs/windows-disk-encryption.md

package fleet

import "context"

// OpenframeDiskEncryption is what OpenFrame asked of a Windows host. The zero value is a host it never required to
// encrypt.
type OpenframeDiskEncryption struct {
	Required bool `db:"required"`
	// EverRequired stays true after the requirement is lifted.
	EverRequired bool `db:"ever_required"`
	// KeyReplaced is true while fleetd has to replace the host's recovery key: someone read it out to unlock the PC.
	KeyReplaced bool `db:"key_replaced"`
}

// OpenframeWindowsDiskEncryptionEnabled reports whether the BitLocker requirement of a Windows host is its own instead
// of its team's. Shared mode counts as OpenFrame mode: the two are separate settings.
func OpenframeWindowsDiskEncryptionEnabled(ctx context.Context) bool {
	return IsOpenframeModeContext(ctx) || IsOpenframeSharedMode()
}

// <<< OPENFRAME(windows-disk-encryption)
