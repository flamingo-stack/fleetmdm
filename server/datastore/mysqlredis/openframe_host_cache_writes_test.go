// OPENFRAME(distributed-write-backpressure): label and policy saves refresh the cached host — openframe/docs/distributed-write-backpressure.md
package mysqlredis

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fleetdm/fleet/v4/server/datastore/redis/redistest"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mock"
	"github.com/stretchr/testify/require"
)

func TestLabelAndPolicySavesRefreshCachedHost(t *testing.T) {
	saves := map[string]func(ctx context.Context, d *Datastore, host *fleet.Host) error{
		"labels": func(ctx context.Context, d *Datastore, host *fleet.Host) error {
			return d.RecordLabelQueryExecutions(ctx, host, map[uint]*bool{1: new(true)}, time.Now(), false)
		},
		"policies": func(ctx context.Context, d *Datastore, host *fleet.Host) error {
			return d.RecordPolicyQueryExecutions(ctx, host, map[uint]*bool{1: new(true)}, time.Now(), false, nil)
		},
	}
	for name, save := range saves {
		t.Run(name, func(t *testing.T) {
			var saveErr error
			ds := new(mock.Store)
			ds.RecordLabelQueryExecutionsFunc = func(context.Context, *fleet.Host, map[uint]*bool, time.Time, bool) error {
				return saveErr
			}
			ds.RecordPolicyQueryExecutionsFunc = func(context.Context, *fleet.Host, map[uint]*bool, time.Time, bool, []uint) error {
				return saveErr
			}
			pool := redistest.SetupRedis(t, hostCacheTestCleanupPrefix, false, false, false)
			t.Cleanup(func() { cleanupHostCacheKeys(t, pool) })
			d := New(ds, pool, WithHostCache(time.Minute))
			nodeKey := "label_policy_save_" + name
			host := &fleet.Host{ID: 71, NodeKey: &nodeKey}

			primeCachedHost(t, d, host.ID, nodeKey)
			saveErr = errors.New("save failed")
			require.ErrorIs(t, save(t.Context(), d, host), saveErr)
			_, result := d.hostCacheGetByNodeKey(t.Context(), nodeKey)
			require.Equal(t, hostCacheLookupHit, result)

			saveErr = nil
			require.NoError(t, save(t.Context(), d, host))
			requireCacheMiss(t, d, nodeKey)
		})
	}
}
