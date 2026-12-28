//go:build !windows

// >>> OPENFRAME(windows-disk-encryption): BitLocker protection of a drive Windows encrypted by itself — openframe/docs/windows-disk-encryption.md

package bitlocker

// TurnProtectionOn is a no-op on non-Windows platforms.
func (w *COMWorker) TurnProtectionOn(string) (bool, error) { return false, nil }

// <<< OPENFRAME(windows-disk-encryption)
