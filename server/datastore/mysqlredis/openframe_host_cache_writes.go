// OPENFRAME(distributed-write-backpressure): label and policy saves refresh the cached host, so it is not due again on every check-in — openframe/docs/distributed-write-backpressure.md
package mysqlredis

import (
	"context"
	"time"

	"github.com/fleetdm/fleet/v4/server/fleet"
)

func (d *Datastore) RecordLabelQueryExecutions(ctx context.Context, host *fleet.Host, results map[uint]*bool, updated time.Time, deferredSaveHost bool) error {
	if err := d.Datastore.RecordLabelQueryExecutions(ctx, host, results, updated, deferredSaveHost); err != nil {
		return err
	}
	d.hostCacheDeleteByID(ctx, host.ID, "update")
	return nil
}

func (d *Datastore) RecordPolicyQueryExecutions(ctx context.Context, host *fleet.Host, results map[uint]*bool, updated time.Time, deferredSaveHost bool, newlyPassingPolicyIDs []uint) error {
	if err := d.Datastore.RecordPolicyQueryExecutions(ctx, host, results, updated, deferredSaveHost, newlyPassingPolicyIDs); err != nil {
		return err
	}
	d.hostCacheDeleteByID(ctx, host.ID, "update")
	return nil
}
