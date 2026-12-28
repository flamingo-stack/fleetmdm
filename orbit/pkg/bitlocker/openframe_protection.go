// >>> OPENFRAME(windows-disk-encryption): BitLocker protection of a drive Windows encrypted by itself — openframe/docs/windows-disk-encryption.md

package bitlocker

import (
	"errors"
	"fmt"
)

const (
	protectionStatusOff int32 = 0

	keyProtectorTypeTPM                 int32 = 1
	keyProtectorTypeTPMAndPIN           int32 = 4
	keyProtectorTypeTPMAndStartupKey    int32 = 5
	keyProtectorTypeTPMPINAndStartupKey int32 = 6
)

var (
	errNoTPMProtector     = errors.New("the drive has no TPM protector, so Windows would ask for the recovery key at every start")
	errProtectionStillOff = errors.New("BitLocker protection is still off after it was turned on")
)

type protectableVolume interface {
	getBitlockerStatus() (*EncryptionStatus, error)
	getKeyProtectorIDs(protectorType int32) ([]string, error)
	protectWithTPM(platformValidationProfile *[]uint8) error
	enableKeyProtectors() error
}

func turnProtectionOn(vol protectableVolume) (bool, error) {
	off, err := encryptedWithProtectionOff(vol)
	if err != nil || !off {
		return false, err
	}

	startsWithTPM, err := hasTPMProtector(vol)
	if err != nil {
		return false, err
	}
	if !startsWithTPM {
		if err := vol.protectWithTPM(nil); err != nil {
			return false, fmt.Errorf("%w: %w", errNoTPMProtector, err)
		}
	}

	if err := vol.enableKeyProtectors(); err != nil {
		return false, err
	}

	off, err = encryptedWithProtectionOff(vol)
	if err != nil {
		return false, err
	}
	if off {
		return false, errProtectionStillOff
	}
	return true, nil
}

func encryptedWithProtectionOff(vol protectableVolume) (bool, error) {
	status, err := vol.getBitlockerStatus()
	if err != nil {
		return false, fmt.Errorf("reading the protection status: %w", err)
	}
	return status.ConversionStatus == ConversionStatusFullyEncrypted && status.ProtectionStatus == protectionStatusOff, nil
}

func hasTPMProtector(vol protectableVolume) (bool, error) {
	for _, protectorType := range []int32{
		keyProtectorTypeTPM,
		keyProtectorTypeTPMAndPIN,
		keyProtectorTypeTPMAndStartupKey,
		keyProtectorTypeTPMPINAndStartupKey,
	} {
		ids, err := vol.getKeyProtectorIDs(protectorType)
		if err != nil {
			return false, fmt.Errorf("listing TPM protectors: %w", err)
		}
		if len(ids) > 0 {
			return true, nil
		}
	}
	return false, nil
}

// <<< OPENFRAME(windows-disk-encryption)
