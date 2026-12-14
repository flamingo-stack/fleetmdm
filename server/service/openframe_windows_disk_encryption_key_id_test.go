// OPENFRAME(windows-disk-encryption): the BitLocker Key ID of the stored key — openframe/docs/windows-disk-encryption.md
package service

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"testing"

	activity_api "github.com/fleetdm/fleet/v4/server/activity/api"
	"github.com/fleetdm/fleet/v4/server/config"
	hostctx "github.com/fleetdm/fleet/v4/server/contexts/host"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mock"
	"github.com/fleetdm/fleet/v4/server/test"
	"github.com/smallstep/pkcs7"
	"github.com/stretchr/testify/require"
)

const openframeTestKeyProtectorID = "{3F2A9C1D-7B44-4E1A-9D0C-2B8E61F05A77}"

func TestOpenframeDiskEncryptionKeyIDRecorded(t *testing.T) {
	ds := new(mock.Store)
	cfg := config.TestConfig()
	cfg.MDM.WindowsWSTEPIdentityCert = "testdata/server.pem"
	cfg.MDM.WindowsWSTEPIdentityKey = "testdata/server.key"
	svc, ctx := newTestServiceWithConfig(t, ds, cfg, nil, nil)
	host := &fleet.Host{ID: 1, Platform: "windows", TeamID: new(uint(7))}
	ds.IsHostConnectedToFleetMDMFunc = func(context.Context, *fleet.Host) (bool, error) { return true, nil }
	ds.OpenframeHostDiskEncryptionFunc = func(context.Context, *fleet.Host) (fleet.OpenframeDiskEncryption, error) {
		return fleet.OpenframeDiskEncryption{Required: true, EverRequired: true}, nil
	}
	var storedKey string
	ds.SetOrUpdateHostDiskEncryptionKeyFunc = func(_ context.Context, _ *fleet.Host, key, _ string, _ *bool) (bool, error) {
		storedKey = key
		return false, nil
	}
	var recorded fleet.OpenframeDiskEncryptionKeyID
	var keyStored bool
	ds.OpenframeRecordDiskEncryptionResultFunc = func(_ context.Context, _ *fleet.Host, _ string, stored bool, keyID fleet.OpenframeDiskEncryptionKeyID) error {
		keyStored, recorded = stored, keyID
		return nil
	}
	openframe := hostctx.NewContext(fleet.NewOpenframeModeContext(ctx), host)

	cases := []struct {
		name, sent, want string
	}{
		{"as Windows returns it", openframeTestKeyProtectorID, openframeTestKeyProtectorID},
		{"lower case without braces", "3f2a9c1d-7b44-4e1a-9d0c-2b8e61f05a77", openframeTestKeyProtectorID},
		{"not a key protector ID", "{not-an-id}", ""},
		{"an older fleetd sends none", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.NoError(t, svc.OpenframeSetOrUpdateDiskEncryptionKey(openframe, "123456-123456", "", c.sent))
			require.True(t, keyStored, "the key is stored whatever the ID")
			require.Equal(t, c.want, recorded.ProtectorID)
			require.Equal(t, openframeSHA256(storedKey), recorded.EncryptedKeySHA256)
		})
	}

	t.Run("an error has no key and no ID", func(t *testing.T) {
		require.NoError(t, svc.OpenframeSetOrUpdateDiskEncryptionKey(openframe, "", "no TPM found", openframeTestKeyProtectorID))
		require.False(t, keyStored)
		require.Equal(t, fleet.OpenframeDiskEncryptionKeyID{}, recorded)
	})

	t.Run("upstream's call sends no ID", func(t *testing.T) {
		require.NoError(t, svc.SetOrUpdateDiskEncryptionKey(openframe, "123456-123456", ""))
		require.True(t, keyStored)
		require.Empty(t, recorded.ProtectorID)
		require.NotEmpty(t, recorded.EncryptedKeySHA256)
	})
}

func TestOpenframeEncryptionKeyWithKeyID(t *testing.T) {
	ds := new(mock.Store)
	cfg := config.TestConfig()
	cfg.MDM.WindowsWSTEPIdentityCert = "testdata/server.pem"
	cfg.MDM.WindowsWSTEPIdentityKey = "testdata/server.key"
	wstep, _, _, err := cfg.MDM.MicrosoftWSTEP()
	require.NoError(t, err)
	encrypted, err := pkcs7.Encrypt([]byte("123456-123456"), []*x509.Certificate{wstep.Leaf})
	require.NoError(t, err)
	encryptedKey := base64.StdEncoding.EncodeToString(encrypted)

	opts := &TestServerOpts{}
	svc, ctx := newTestServiceWithConfig(t, ds, cfg, nil, nil, opts)
	opts.ActivityMock.NewActivityFunc = func(context.Context, *activity_api.User, activity_api.ActivityDetails) error { return nil }
	host := &fleet.Host{ID: 1, Platform: "windows", TeamID: new(uint(7))}
	ds.AppConfigFunc = func(context.Context) (*fleet.AppConfig, error) {
		return &fleet.AppConfig{MDM: fleet.MDM{WindowsEnabledAndConfigured: true}}, nil
	}
	ds.HostLiteFunc = func(context.Context, uint) (*fleet.Host, error) { return host, nil }
	ds.GetHostDiskEncryptionKeyFunc = func(context.Context, uint) (*fleet.HostDiskEncryptionKey, error) {
		return &fleet.HostDiskEncryptionKey{HostID: host.ID, Base64Encrypted: encryptedKey}, nil
	}
	ds.GetHostArchivedDiskEncryptionKeyFunc = func(context.Context, *fleet.Host) (*fleet.HostArchivedDiskEncryptionKey, error) {
		return nil, newNotFoundError()
	}
	var readErr error
	ds.OpenframeDiskEncryptionKeyProtectorIDFunc = func(_ context.Context, _ *fleet.Host, encryptedKeySHA256 string) (string, error) {
		if encryptedKeySHA256 != openframeSHA256(encryptedKey) {
			return "", nil
		}
		return openframeTestKeyProtectorID, readErr
	}
	admin := test.UserContext(ctx, test.UserAdmin)
	openframe := fleet.NewOpenframeModeContext(admin)

	key, err := svc.HostEncryptionKey(openframe, host.ID)
	require.NoError(t, err)
	require.Equal(t, "123456-123456", key.DecryptedValue)
	require.Equal(t, openframeTestKeyProtectorID, key.KeyProtectorID)

	ds.OpenframeDiskEncryptionKeyProtectorIDFuncInvoked = false
	key, err = svc.HostEncryptionKey(admin, host.ID)
	require.NoError(t, err)
	require.Empty(t, key.KeyProtectorID, "upstream outside OpenFrame mode")
	require.False(t, ds.OpenframeDiskEncryptionKeyProtectorIDFuncInvoked)

	readErr = errors.New("database is down")
	key, err = svc.HostEncryptionKey(openframe, host.ID)
	require.NoError(t, err, "the key is read out without its ID")
	require.Equal(t, "123456-123456", key.DecryptedValue)
	require.Empty(t, key.KeyProtectorID)
}
