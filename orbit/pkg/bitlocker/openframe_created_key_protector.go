// >>> OPENFRAME(windows-disk-encryption): the BitLocker Key ID of a recovery key — openframe/docs/windows-disk-encryption.md

package bitlocker

import (
	"crypto/sha256"
	"sync"
)

var createdKeyProtector struct {
	sync.Mutex
	keyHash [sha256.Size]byte
	id      string
}

// rememberCreatedKeyProtector keeps the ID of the recovery password protector fleetd just added, by the SHA-256 of its
// password, so that the Key ID sent with the key needs no second WMI call. Only the last one is kept.
func rememberCreatedKeyProtector(recoveryKey, protectorID string) {
	createdKeyProtector.Lock()
	defer createdKeyProtector.Unlock()
	createdKeyProtector.keyHash = sha256.Sum256([]byte(recoveryKey))
	createdKeyProtector.id = protectorID
}

// createdKeyProtectorID returns the ID of the protector fleetd added last when its password is recoveryKey.
func createdKeyProtectorID(recoveryKey string) (string, bool) {
	createdKeyProtector.Lock()
	defer createdKeyProtector.Unlock()
	if createdKeyProtector.id == "" || createdKeyProtector.keyHash != sha256.Sum256([]byte(recoveryKey)) {
		return "", false
	}
	return createdKeyProtector.id, true
}

// <<< OPENFRAME(windows-disk-encryption)
