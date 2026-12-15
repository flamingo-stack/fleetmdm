// OPENFRAME(windows-host-mdm)
package service

import (
	"context"
	"testing"

	hostctx "github.com/fleetdm/fleet/v4/server/contexts/host"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mock"
	"github.com/stretchr/testify/require"
)

func TestOpenframeRecordWindowsMDMEnrollError(t *testing.T) {
	ds := new(mock.Store)
	svc, ctx := newTestService(t, ds, nil, nil)
	var gotHostID uint
	var gotError string
	ds.OpenframeRecordWindowsMDMEnrollErrorFunc = func(ctx context.Context, hostID uint, enrollError string) error {
		gotHostID, gotError = hostID, enrollError
		return nil
	}

	require.Error(t, svc.OpenframeRecordWindowsMDMEnrollError(ctx, "0x80180014"), "no host in the request")
	require.False(t, ds.OpenframeRecordWindowsMDMEnrollErrorFuncInvoked)

	windows := hostctx.NewContext(ctx, &fleet.Host{ID: 5, Platform: "windows"})
	require.NoError(t, svc.OpenframeRecordWindowsMDMEnrollError(windows, "0x80180014"))
	require.EqualValues(t, 5, gotHostID)
	require.Equal(t, "0x80180014", gotError)

	ds.OpenframeRecordWindowsMDMEnrollErrorFuncInvoked = false
	require.NoError(t, svc.OpenframeRecordWindowsMDMEnrollError(windows, ""))
	require.NoError(t, svc.OpenframeRecordWindowsMDMEnrollError(hostctx.NewContext(ctx, &fleet.Host{ID: 6, Platform: "darwin"}), "error"))
	require.False(t, ds.OpenframeRecordWindowsMDMEnrollErrorFuncInvoked, "an empty error and other platforms are ignored")
}
