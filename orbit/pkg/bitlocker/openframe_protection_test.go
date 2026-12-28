// OPENFRAME(windows-disk-encryption): BitLocker protection of a drive Windows encrypted by itself — openframe/docs/windows-disk-encryption.md

package bitlocker

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type fakeProtectableVolume struct {
	conversion    int32
	protection    int32
	protectors    map[int32][]string
	statusErr     error
	protectorsErr error
	addTPMErr     error
	enableErr     error
	staysOff      bool
	enableCalls   int
	addTPMCalls   int
}

func (f *fakeProtectableVolume) getBitlockerStatus() (*EncryptionStatus, error) {
	if f.statusErr != nil {
		return nil, f.statusErr
	}
	return &EncryptionStatus{ConversionStatus: f.conversion, ProtectionStatus: f.protection}, nil
}

func (f *fakeProtectableVolume) getKeyProtectorIDs(protectorType int32) ([]string, error) {
	return f.protectors[protectorType], f.protectorsErr
}

func (f *fakeProtectableVolume) protectWithTPM(*[]uint8) error {
	f.addTPMCalls++
	return f.addTPMErr
}

func (f *fakeProtectableVolume) enableKeyProtectors() error {
	f.enableCalls++
	if f.enableErr == nil && !f.staysOff {
		f.protection = 1
	}
	return f.enableErr
}

func TestOpenframeTurnProtectionOn(t *testing.T) {
	const recoveryPassword int32 = 3
	wmiErr := errors.New("WMI error")
	recoveryOnly := map[int32][]string{recoveryPassword: {"{R}"}}
	withTPM := func(protectorType int32) map[int32][]string {
		return map[int32][]string{recoveryPassword: {"{R}"}, protectorType: {"{T}"}}
	}

	for _, tc := range []struct {
		name        string
		vol         fakeProtectableVolume
		turnedOn    bool
		err         error
		enableCalls int
		addTPMCalls int
	}{
		{name: "off with a TPM protector", vol: fakeProtectableVolume{conversion: ConversionStatusFullyEncrypted, protectors: withTPM(1)}, turnedOn: true, enableCalls: 1},
		{name: "off with a TPM and PIN protector", vol: fakeProtectableVolume{conversion: ConversionStatusFullyEncrypted, protectors: withTPM(4)}, turnedOn: true, enableCalls: 1},
		{name: "off with a TPM and startup key protector", vol: fakeProtectableVolume{conversion: ConversionStatusFullyEncrypted, protectors: withTPM(5)}, turnedOn: true, enableCalls: 1},
		{name: "off with a TPM, PIN and startup key protector", vol: fakeProtectableVolume{conversion: ConversionStatusFullyEncrypted, protectors: withTPM(6)}, turnedOn: true, enableCalls: 1},
		{name: "off without a TPM protector", vol: fakeProtectableVolume{conversion: ConversionStatusFullyEncrypted, protectors: recoveryOnly}, turnedOn: true, addTPMCalls: 1, enableCalls: 1},
		{name: "a TPM protector can't be added", vol: fakeProtectableVolume{conversion: ConversionStatusFullyEncrypted, protectors: recoveryOnly, addTPMErr: wmiErr}, err: errNoTPMProtector, addTPMCalls: 1},
		{name: "on already", vol: fakeProtectableVolume{conversion: ConversionStatusFullyEncrypted, protection: 1, protectors: withTPM(1)}},
		{name: "unknown", vol: fakeProtectableVolume{conversion: ConversionStatusFullyEncrypted, protection: 2, protectors: withTPM(1)}},
		{name: "still encrypting", vol: fakeProtectableVolume{conversion: ConversionStatusEncryptionInProgress, protectors: withTPM(1)}},
		{name: "not encrypted", vol: fakeProtectableVolume{conversion: ConversionStatusFullyDecrypted}},
		{name: "status can't be read", vol: fakeProtectableVolume{statusErr: wmiErr}, err: wmiErr},
		{name: "protectors can't be read", vol: fakeProtectableVolume{conversion: ConversionStatusFullyEncrypted, protectorsErr: wmiErr}, err: wmiErr},
		{name: "Windows refuses", vol: fakeProtectableVolume{conversion: ConversionStatusFullyEncrypted, protectors: withTPM(1), enableErr: wmiErr}, err: wmiErr, enableCalls: 1},
		{name: "stays off", vol: fakeProtectableVolume{conversion: ConversionStatusFullyEncrypted, protectors: withTPM(1), staysOff: true}, err: errProtectionStillOff, enableCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			turnedOn, err := turnProtectionOn(&tc.vol)
			require.ErrorIs(t, err, tc.err)
			require.Equal(t, tc.turnedOn, turnedOn)
			require.Equal(t, tc.enableCalls, tc.vol.enableCalls)
			require.Equal(t, tc.addTPMCalls, tc.vol.addTPMCalls)
		})
	}
}

func TestOpenframeTurnProtectionOnReportsWhyTPMFailed(t *testing.T) {
	bootableDisc := errors.New("bootable disc in the drive")
	_, err := turnProtectionOn(&fakeProtectableVolume{conversion: ConversionStatusFullyEncrypted, addTPMErr: bootableDisc})
	require.ErrorIs(t, err, bootableDisc)
}
