// >>> OPENFRAME(windows-disk-encryption): BitLocker required per host on Fleet Free — openframe/docs/windows-disk-encryption.md

package fleet

import (
	"context"
	"regexp"
	"strings"
)

// OpenframeDiskEncryption is what OpenFrame asked of a Windows host. The zero value is a host it never required to
// encrypt.
type OpenframeDiskEncryption struct {
	Required bool `db:"required"`
	// EverRequired stays true after the requirement is lifted.
	EverRequired bool `db:"ever_required"`
	// KeyReplaced is true while fleetd has to replace the host's recovery key: someone read it out to unlock the PC.
	KeyReplaced bool `db:"key_replaced"`
}

// OpenframeDiskEncryptionKeyID ties the BitLocker Key ID of a recovery key to the key Fleet stores. The recovery screen
// shows the first 8 characters of the ID, so that the person at the PC and the technician can tell they have the same key.
type OpenframeDiskEncryptionKeyID struct {
	// ProtectorID is the ID of the recovery password's key protector, e.g. {3F2A9C1D-7B44-4E1A-9D0C-2B8E61F05A77}. Empty
	// when fleetd did not send one.
	ProtectorID string
	// EncryptedKeySHA256 is the SHA-256 of the stored key's encrypted value: the ID is only of that key.
	EncryptedKeySHA256 string
}

var openframeKeyProtectorIDPattern = regexp.MustCompile(`^\{[0-9A-F]{8}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{12}\}$`)

// OpenframeKeyProtectorID returns the key protector ID fleetd sent in upper case with braces, or "" when it is not one.
func OpenframeKeyProtectorID(sent string) string {
	id := strings.ToUpper(strings.TrimSpace(sent))
	if !strings.HasPrefix(id, "{") {
		id = "{" + id + "}"
	}
	if !openframeKeyProtectorIDPattern.MatchString(id) {
		return ""
	}
	return id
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
