//go:build windows

// >>> OPENFRAME(windows-disk-encryption): BitLocker protection of a drive Windows encrypted by itself — openframe/docs/windows-disk-encryption.md

package bitlocker

import (
	"fmt"

	"github.com/go-ole/go-ole/oleutil"
)

// TurnProtectionOn turns BitLocker protection on for a fully encrypted volume that has it off. It reports whether it
// changed anything.
func (w *COMWorker) TurnProtectionOn(targetVolume string) (bool, error) {
	r := w.exec(func() (any, error) { return turnProtectionOnCOMThread(targetVolume) })
	turnedOn, _ := r.val.(bool)
	return turnedOn, r.err
}

func turnProtectionOnCOMThread(targetVolume string) (bool, error) {
	vol, err := bitlockerConnect(targetVolume)
	if err != nil {
		return false, fmt.Errorf("connecting to the volume: %w", err)
	}
	defer vol.bitlockerClose()

	return turnProtectionOn(&vol)
}

// https://learn.microsoft.com/en-us/windows/win32/secprov/enablekeyprotectors-win32-encryptablevolume
func (v *Volume) enableKeyProtectors() error {
	resultRaw, err := oleutil.CallMethod(v.handle, "EnableKeyProtectors")
	if err != nil {
		return fmt.Errorf("enableKeyProtectors(%s): %w", v.letter, err)
	}
	if val, ok := resultRaw.Value().(int32); val != 0 || !ok {
		return fmt.Errorf("enableKeyProtectors(%s): %w", v.letter, encryptErrHandler(val))
	}
	return nil
}

// <<< OPENFRAME(windows-disk-encryption)
