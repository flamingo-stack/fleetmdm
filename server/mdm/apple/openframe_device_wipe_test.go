// OPENFRAME(macos-wipe)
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

func TestOpenframeDeviceWipe(t *testing.T) {
	host := &fleet.Host{ID: 1, UUID: "A"}
	for name, enqueueErr := range map[string]error{"queued": nil, "already being wiped": errors.New("conflict")} {
		t.Run(name, func(t *testing.T) {
			store := &mdmmock.MDMAppleStore{}
			pushFactory, _ := newMockAPNSPushProviderFactory()
			cmdr := NewMDMAppleCommander(store, nanomdm_pushsvc.New(store, store, pushFactory, stdlogfmt.New()))

			store.EnqueueDeviceWipeCommandFunc = func(_ context.Context, wiped *fleet.Host, cmd *mdm.Command) error {
				require.Equal(t, host, wiped)
				var payload struct {
					CommandUUID string
					Command     map[string]string
				}
				require.NoError(t, plist.Unmarshal(cmd.Raw, &payload))
				require.Equal(t, "wipe-1", payload.CommandUUID)
				require.Regexp(t, `^\d{6}$`, payload.Command["PIN"])
				delete(payload.Command, "PIN")
				require.Equal(t, map[string]string{"RequestType": "EraseDevice", "ObliterationBehavior": "ObliterateWithWarning"}, payload.Command)
				return enqueueErr
			}
			store.RetrievePushInfoFunc = func(context.Context, []string) (map[string]*mdm.Push, error) {
				return nil, errors.New("no push")
			}

			err := cmdr.OpenframeDeviceWipe(t.Context(), host, "wipe-1")
			require.ErrorIs(t, err, enqueueErr, "a failed push doesn't fail the wipe")
			require.True(t, store.EnqueueDeviceWipeCommandFuncInvoked)
			require.Equal(t, enqueueErr == nil, store.RetrievePushInfoFuncInvoked)
		})
	}
}
