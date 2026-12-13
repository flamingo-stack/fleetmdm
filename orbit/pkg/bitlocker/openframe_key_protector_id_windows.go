//go:build windows

// >>> OPENFRAME(windows-disk-encryption): the BitLocker Key ID of a recovery key — openframe/docs/windows-disk-encryption.md

package bitlocker

import (
	"fmt"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
)

// KeyProtectorID returns the ID of the volume's recovery password protector whose password is recoveryKey, "" when the
// volume has none. The BitLocker recovery screen shows the first 8 characters of it.
func (w *COMWorker) KeyProtectorID(targetVolume, recoveryKey string) (string, error) {
	r := w.exec(func() (any, error) { return keyProtectorIDOnCOMThread(targetVolume, recoveryKey) })
	id, _ := r.val.(string)
	return id, r.err
}

func keyProtectorIDOnCOMThread(targetVolume, recoveryKey string) (string, error) {
	vol, err := bitlockerConnect(targetVolume)
	if err != nil {
		return "", fmt.Errorf("connecting to the volume: %w", err)
	}
	defer vol.bitlockerClose()

	protectorIDs, err := vol.getKeyProtectorIDs(KeyProtectorTypeNumericalPassword)
	if err != nil {
		return "", fmt.Errorf("listing recovery key protectors: %w", err)
	}
	for _, protectorID := range protectorIDs {
		password, err := vol.numericalPassword(protectorID)
		if err != nil {
			return "", err
		}
		if password == recoveryKey {
			return protectorID, nil
		}
	}
	return "", nil
}

// numericalPassword returns the recovery password of the protector.
// https://learn.microsoft.com/en-us/windows/win32/secprov/getkeyprotectornumericalpassword-win32-encryptablevolume
func (v *Volume) numericalPassword(protectorID string) (string, error) {
	var password ole.VARIANT
	_ = ole.VariantInit(&password)
	defer ole.VariantClear(&password) //nolint:errcheck

	resultRaw, err := oleutil.CallMethod(v.handle, "GetKeyProtectorNumericalPassword", protectorID, &password)
	if err != nil {
		return "", fmt.Errorf("GetKeyProtectorNumericalPassword(%s): %w", v.letter, err)
	}
	if val, ok := resultRaw.Value().(int32); val != 0 || !ok {
		return "", fmt.Errorf("GetKeyProtectorNumericalPassword(%s): %w", v.letter, encryptErrHandler(val))
	}
	return password.ToString(), nil
}

// <<< OPENFRAME(windows-disk-encryption)
