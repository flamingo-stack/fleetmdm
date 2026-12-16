// OPENFRAME(distributed-write-backpressure): queries that never reached the host do not hold it back — openframe/docs/distributed-write-backpressure.md
package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/WatchBeam/clock"
	"github.com/fleetdm/fleet/v4/server/config"
	hostctx "github.com/fleetdm/fleet/v4/server/contexts/host"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/live_query/live_query_mock"
	"github.com/fleetdm/fleet/v4/server/mock"
	"github.com/stretchr/testify/require"
)

type distributedReadFixture struct {
	svc           fleet.Service
	ctx           context.Context
	onPolicyQuery func() error
}

func newDistributedReadFixture(t *testing.T) *distributedReadFixture {
	ds := new(mock.Store)
	lq := live_query_mock.New(t)
	f := &distributedReadFixture{onPolicyQuery: func() error { return nil }}
	host := &fleet.Host{ID: 1, Platform: "linux", OsqueryHostID: new("distributed_read_host")}
	svc, ctx := newTestServiceWithConfig(t, ds, config.TestConfig(), nil, lq, &TestServerOpts{Clock: clock.NewMockClock(), KeyValueStore: memoryKVStore()})
	f.svc, f.ctx = svc, hostctx.NewContext(ctx, host)
	ds.AppConfigFunc = func(context.Context) (*fleet.AppConfig, error) {
		return &fleet.AppConfig{}, nil
	}
	ds.LabelQueriesForHostFunc = func(context.Context, *fleet.Host) (map[string]string, error) {
		return nil, nil
	}
	ds.PolicyQueriesForHostFunc = func(context.Context, *fleet.Host) (map[string]string, error) {
		return map[string]string{"1": "SELECT 1"}, f.onPolicyQuery()
	}
	ds.GetHostAwaitingConfigurationFunc = func(context.Context, string) (bool, error) {
		return false, nil
	}
	ds.ListSetupExperienceResultsByHostUUIDFunc = func(context.Context, string, uint) ([]*fleet.SetupExperienceStatusResult, error) {
		return nil, nil
	}
	lq.On("QueriesForHost", host.ID).Return(map[string]string{}, nil)
	return f
}

func (f *distributedReadFixture) requireSent(t *testing.T, want bool) {
	t.Helper()
	queries, _, _, err := f.svc.GetDistributedQueries(f.ctx)
	require.NoError(t, err)
	var detail, policy bool
	for name := range queries {
		detail = detail || strings.HasPrefix(name, hostDetailQueryPrefix)
		policy = policy || strings.HasPrefix(name, hostPolicyQueryPrefix)
	}
	require.Equal(t, want, detail)
	require.Equal(t, want, policy)
}

func TestDistributedReadOfDisconnectedClientDoesNotHoldBackHost(t *testing.T) {
	f := newDistributedReadFixture(t)
	readCtx, disconnect := context.WithCancel(f.ctx)
	f.onPolicyQuery = func() error {
		disconnect()
		return nil
	}
	_, _, _, err := f.svc.GetDistributedQueries(readCtx)
	require.NoError(t, err)

	f.onPolicyQuery = func() error { return nil }
	f.requireSent(t, true)
	f.requireSent(t, false)
}

func TestDistributedReadThatFailedDoesNotHoldBackHost(t *testing.T) {
	f := newDistributedReadFixture(t)
	f.onPolicyQuery = func() error { return errors.New("database stalled") }
	_, _, _, err := f.svc.GetDistributedQueries(f.ctx)
	require.ErrorContains(t, err, "database stalled")

	f.onPolicyQuery = func() error { return nil }
	f.requireSent(t, true)
	f.requireSent(t, false)
}
