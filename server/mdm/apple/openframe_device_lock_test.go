// OPENFRAME(macos-lock)
package apple_mdm

import (
	"context"
	"errors"
	"testing"

	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mdm/nanomdm/mdm"
	nanomdm_pushsvc "github.com/fleetdm/fleet/v4/server/mdm/nanomdm/push/service"
	mdmmock "github.com/fleetdm/fleet/v4/server/mock/mdm"
	"github.com/micromdm/nanolib/log/stdlogfmt"
	"github.com/micromdm/plist"
	"github.com/stretchr/testify/require"
)

func TestOpenframeDeviceLock(t *testing.T) {
	host := &fleet.Host{ID: 1, UUID: "A"}
	conflict := errors.New("host already locked")

	for name, c := range map[string]struct {
		message    string
		enqueueErr error
		pushed     bool
	}{
		"with a message":       {message: `Call <IT> & "ask"`, pushed: true},
		"without a message":    {pushed: true},
		"already being locked": {enqueueErr: conflict},
	} {
		t.Run(name, func(t *testing.T) {
			store := &mdmmock.MDMAppleStore{}
			pushFactory, _ := newMockAPNSPushProviderFactory()
			cmdr := NewMDMAppleCommander(store, nanomdm_pushsvc.New(store, store, pushFactory, stdlogfmt.New()))

			store.EnqueueDeviceLockCommandFunc = func(_ context.Context, locked *fleet.Host, cmd *mdm.Command, pin string) error {
				require.Equal(t, host, locked)
				require.Regexp(t, `^\d{6}$`, pin)
				var payload struct {
					CommandUUID string
					Command     map[string]string
				}
				require.NoError(t, plist.Unmarshal(cmd.Raw, &payload))
				require.Equal(t, "lock-1", payload.CommandUUID)
				want := map[string]string{"RequestType": "DeviceLock", "PIN": pin}
				if c.message != "" {
					want["Message"] = c.message
				}
				require.Equal(t, want, payload.Command)
				return c.enqueueErr
			}
			store.RetrievePushInfoFunc = func(context.Context, []string) (map[string]*mdm.Push, error) {
				return nil, errors.New("no push")
			}

			err := cmdr.OpenframeDeviceLock(t.Context(), host, "lock-1", c.message)
			require.ErrorIs(t, err, c.enqueueErr, "a failed push doesn't fail the lock")
			require.True(t, store.EnqueueDeviceLockCommandFuncInvoked)
			require.Equal(t, c.pushed, store.RetrievePushInfoFuncInvoked)
		})
	}
}
