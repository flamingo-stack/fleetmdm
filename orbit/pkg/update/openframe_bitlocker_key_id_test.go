// OPENFRAME(windows-disk-encryption): the BitLocker Key ID sent with the key — openframe/docs/windows-disk-encryption.md
package update

import (
	"errors"
	"testing"
	"time"

	"github.com/fleetdm/fleet/v4/orbit/pkg/bitlocker"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/stretchr/testify/require"
)

func TestOpenframeBitLockerKeySentWithItsKeyID(t *testing.T) {
	const keyID = "{3F2A9C1D-7B44-4E1A-9D0C-2B8E61F05A77}"
	var sent []fleet.OrbitHostDiskEncryptionKeyPayload
	var serverErr, keyIDErr error
	var lookedUp []string
	client := &mockDiskEncryptionKeySetter{SetOrUpdateDiskEncryptionKeyImpl: func(p fleet.OrbitHostDiskEncryptionKeyPayload) error {
		sent = append(sent, p)
		return serverErr
	}}
	encrypted := func(status int32) func() ([]bitlocker.VolumeStatus, error) {
		return func() ([]bitlocker.VolumeStatus, error) {
			return []bitlocker.VolumeStatus{{DriveVolume: "C:", Status: &bitlocker.EncryptionStatus{ConversionStatus: status}}}, nil
		}
	}
	newReceiver := func(status int32) *windowsMDMBitlockerConfigReceiver {
		sent, lookedUp, serverErr, keyIDErr = nil, nil, nil, nil
		return &windowsMDMBitlockerConfigReceiver{
			Frequency:                 time.Hour,
			EncryptionResult:          client,
			execGetEncryptionStatusFn: encrypted(status),
			execEncryptVolumeFn:       func(string) (string, error) { return "new-key", nil },
			execRotateRecoveryKeyFn:   func(string) (string, error) { return "rotated-key", nil },
			execKeyProtectorIDFn: func(volume, key string) (string, error) {
				require.Equal(t, "C:", volume)
				lookedUp = append(lookedUp, key)
				return keyID, keyIDErr
			},
		}
	}
	enforce := &fleet.OrbitConfig{Notifications: fleet.OrbitConfigNotifications{EnforceBitLockerEncryption: true}}

	t.Run("a new key", func(t *testing.T) {
		r := newReceiver(bitlocker.ConversionStatusFullyDecrypted)
		require.NoError(t, r.Run(enforce))
		require.Equal(t, []string{"new-key"}, lookedUp)
		require.Len(t, sent, 1)
		require.Equal(t, "new-key", string(sent[0].EncryptionKey))
		require.Equal(t, keyID, sent[0].KeyProtectorID)
	})

	t.Run("a rotated key, and again when Fleet missed it", func(t *testing.T) {
		r := newReceiver(bitlocker.ConversionStatusFullyEncrypted)
		serverErr = errors.New("server down")
		require.NoError(t, r.Run(enforce))
		serverErr = nil
		r.lastRun = time.Time{}
		require.NoError(t, r.Run(enforce))
		require.Equal(t, []string{"rotated-key", "rotated-key"}, lookedUp)
		require.Len(t, sent, 2)
		for _, p := range sent {
			require.Equal(t, "rotated-key", string(p.EncryptionKey))
			require.Equal(t, keyID, p.KeyProtectorID)
		}
	})

	t.Run("a read that fails once is tried again", func(t *testing.T) {
		r := newReceiver(bitlocker.ConversionStatusFullyDecrypted)
		failures := 1
		r.execKeyProtectorIDFn = func(volume, key string) (string, error) {
			lookedUp = append(lookedUp, key)
			if failures > 0 {
				failures--
				return "", errors.New("WMI error")
			}
			return keyID, nil
		}
		require.NoError(t, r.Run(enforce))
		require.Equal(t, []string{"new-key", "new-key"}, lookedUp)
		require.Len(t, sent, 1)
		require.Equal(t, keyID, sent[0].KeyProtectorID)
	})

	t.Run("the key goes without an ID that can't be read twice", func(t *testing.T) {
		r := newReceiver(bitlocker.ConversionStatusFullyDecrypted)
		keyIDErr = errors.New("WMI error")
		require.NoError(t, r.Run(enforce))
		require.Equal(t, []string{"new-key", "new-key"}, lookedUp)
		require.Len(t, sent, 1)
		require.Equal(t, "new-key", string(sent[0].EncryptionKey))
		require.Empty(t, sent[0].KeyProtectorID)
	})

	t.Run("an error has no ID", func(t *testing.T) {
		r := newReceiver(bitlocker.ConversionStatusFullyDecrypted)
		r.execEncryptVolumeFn = func(string) (string, error) { return "", errors.New("no TPM found") }
		require.NoError(t, r.Run(enforce))
		require.Empty(t, lookedUp)
		require.Len(t, sent, 1)
		require.Empty(t, sent[0].KeyProtectorID)
		require.Equal(t, "no TPM found", sent[0].ClientError)
	})
}

func TestOpenframeBitLockerMiddlewareLooksUpTheKeyID(t *testing.T) {
	receiver := ApplyWindowsMDMBitlockerFetcherMiddleware(time.Hour, &mockDiskEncryptionKeySetter{}, &bitlocker.COMWorker{})

	bitlockerReceiver, ok := receiver.(*windowsMDMBitlockerConfigReceiver)
	require.True(t, ok)
	require.NotNil(t, bitlockerReceiver.execKeyProtectorIDFn)
}
