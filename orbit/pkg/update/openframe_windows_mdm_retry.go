// >>> OPENFRAME(agent-windows-mdm-retry): the wait after a failed Windows MDM enroll or unenroll — openframe/docs/agent-windows-mdm-retry.md

package update

import (
	"math/rand/v2"
	"time"

	"github.com/fleetdm/fleet/v4/orbit/pkg/backoff"
)

const openframeMDMRetryBase = 30 * time.Second

type openframeMDMRetry struct {
	failures *backoff.Tracker
}

// failed returns the last run time to store, set back so that the receiver's check against limit passes once the wait is over.
func (r *openframeMDMRetry) failed(limit time.Duration) time.Time {
	if r.failures == nil {
		r.failures = backoff.New(openframeMDMRetryBase, limit)
	}
	r.failures.RecordFailure()
	wait := r.failures.Interval()
	// Interval has no jitter once it reaches the limit.
	wait -= rand.N(wait / 3) //nolint:gosec // jitter does not need cryptographic randomness
	return time.Now().Add(wait - limit)
}

func (r *openframeMDMRetry) succeeded() {
	r.failures = nil
}

// <<< OPENFRAME(agent-windows-mdm-retry)
