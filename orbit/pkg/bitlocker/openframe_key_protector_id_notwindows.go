//go:build !windows

// >>> OPENFRAME(windows-disk-encryption): the BitLocker Key ID of a recovery key — openframe/docs/windows-disk-encryption.md

package bitlocker

// KeyProtectorID is a no-op on non-Windows platforms.
func (w *COMWorker) KeyProtectorID(string, string) (string, error) { return "", nil }

// <<< OPENFRAME(windows-disk-encryption)
