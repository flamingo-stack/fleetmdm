// OPENFRAME(windows-disk-encryption): BitLocker protection of a drive Windows encrypted by itself — openframe/docs/windows-disk-encryption.md

package update

import (
	"errors"
	"testing"
	"time"

	"github.com/fleetdm/fleet/v4/orbit/pkg/bitlocker"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/stretchr/testify/require"
)

func TestOpenframeBitLockerProtectionTurnedOnOnceFleetHasTheKey(t *testing.T) {
	var calls []string
	var serverErr, protectionErr, rotationErr error
	client := &mockDiskEncryptionKeySetter{SetOrUpdateDiskEncryptionKeyImpl: func(p fleet.OrbitHostDiskEncryptionKeyPayload) error {
		calls = append(calls, "send:"+string(p.EncryptionKey))
		return serverErr
	}}
	newReceiver := func(status int32) *windowsMDMBitlockerConfigReceiver {
		calls, serverErr, protectionErr, rotationErr = nil, nil, nil, nil
		return &windowsMDMBitlockerConfigReceiver{
			Frequency:        time.Hour,
			EncryptionResult: client,
			execGetEncryptionStatusFn: func() ([]bitlocker.VolumeStatus, error) {
				return []bitlocker.VolumeStatus{{DriveVolume: "C:", Status: &bitlocker.EncryptionStatus{ConversionStatus: status}}}, nil
			},
			execEncryptVolumeFn: func(string) (string, error) {
				calls = append(calls, "encrypt")
				return "new-key", nil
			},
			execRotateRecoveryKeyFn: func(string) (string, error) {
				calls = append(calls, "rotate")
				return "rotated-key", rotationErr
			},
			openframeProtection: openframeBitLockerProtection{turnOnFn: func(volume string) (bool, error) {
				calls = append(calls, "protect:"+volume)
				return protectionErr == nil, protectionErr
			}},
		}
	}
	enforce := &fleet.OrbitConfig{Notifications: fleet.OrbitConfigNotifications{EnforceBitLockerEncryption: true}}
	quiet := &fleet.OrbitConfig{}

	t.Run("after the rotated key is stored", func(t *testing.T) {
		r := newReceiver(bitlocker.ConversionStatusFullyEncrypted)
		require.NoError(t, r.Run(enforce))
		require.NoError(t, r.Run(quiet))
		require.Equal(t, []string{"rotate", "send:rotated-key", "protect:C:"}, calls)
	})

	t.Run("not before Fleet has the key", func(t *testing.T) {
		r := newReceiver(bitlocker.ConversionStatusFullyEncrypted)
		serverErr = errors.New("server down")
		require.NoError(t, r.Run(enforce))
		require.Equal(t, []string{"rotate", "send:rotated-key"}, calls)

		serverErr = nil
		require.NoError(t, r.Run(enforce))
		require.Equal(t, []string{"rotate", "send:rotated-key", "send:rotated-key", "protect:C:"}, calls)
	})

	t.Run("not when the rotation failed", func(t *testing.T) {
		r := newReceiver(bitlocker.ConversionStatusFullyEncrypted)
		rotationErr = errors.New("WMI error")
		require.NoError(t, r.Run(enforce))
		require.NotContains(t, calls, "protect:C:")
	})

	t.Run("not when fleetd encrypts the drive itself", func(t *testing.T) {
		r := newReceiver(bitlocker.ConversionStatusFullyDecrypted)
		require.NoError(t, r.Run(enforce))
		require.Equal(t, []string{"encrypt", "send:new-key"}, calls)
	})

	t.Run("not while Windows encrypts", func(t *testing.T) {
		r := newReceiver(bitlocker.ConversionStatusEncryptionInProgress)
		require.NoError(t, r.Run(enforce))
		require.Empty(t, calls)
	})

	t.Run("a failure is retried without a new key, also when Fleet no longer asks", func(t *testing.T) {
		r := newReceiver(bitlocker.ConversionStatusFullyEncrypted)
		protectionErr = errors.New("no TPM protector")
		require.NoError(t, r.Run(enforce))
		require.NoError(t, r.Run(quiet))
		require.Equal(t, []string{"rotate", "send:rotated-key", "protect:C:"}, calls)

		calls = nil
		r.openframeProtection.lastTry = time.Now().Add(-2 * time.Hour)
		require.NoError(t, r.Run(quiet))
		require.Equal(t, []string{"protect:C:"}, calls)

		calls, protectionErr = nil, nil
		r.openframeProtection.lastTry = time.Now().Add(-2 * time.Hour)
		require.NoError(t, r.Run(quiet))
		r.openframeProtection.lastTry = time.Now().Add(-2 * time.Hour)
		require.NoError(t, r.Run(quiet))
		require.Equal(t, []string{"protect:C:"}, calls)
	})
}

func TestOpenframeBitLockerMiddlewareTurnsProtectionOn(t *testing.T) {
	receiver := ApplyWindowsMDMBitlockerFetcherMiddleware(time.Hour, &mockDiskEncryptionKeySetter{}, &bitlocker.COMWorker{})

	bitlockerReceiver, ok := receiver.(*windowsMDMBitlockerConfigReceiver)
	require.True(t, ok)
	require.NotNil(t, bitlockerReceiver.openframeProtection.turnOnFn)
}
