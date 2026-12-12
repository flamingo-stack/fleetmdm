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

// OpenframeDiskEncryptionReplaced is what replacing the full set of a tenant's Windows hosts required to encrypt did.
type OpenframeDiskEncryptionReplaced struct {
	// Hosts is how many of the tenant's Windows hosts are required to encrypt after the call.
	Hosts uint `json:"hosts"`
	// Added is how many of them were not required before.
	Added uint `json:"added"`
	// Lifted is how many hosts are no longer required.
	Lifted uint `json:"lifted"`
}

// OpenframeWindowsDiskEncryptionEnabled reports whether the BitLocker requirement of a Windows host is its own instead
// of its team's. Shared mode counts as OpenFrame mode: the two are separate settings.
func OpenframeWindowsDiskEncryptionEnabled(ctx context.Context) bool {
	return IsOpenframeModeContext(ctx) || IsOpenframeSharedMode()
}

// <<< OPENFRAME(windows-disk-encryption)
