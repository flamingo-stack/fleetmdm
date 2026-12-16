// OPENFRAME(distributed-write-backpressure): concurrency cap and detached ingestion for distributed/write — openframe/docs/distributed-write-backpressure.md
package service

import (
	"context"
	"net/http"
	"sync"
	"time"
)

type distributedWriteGate struct {
	maxConcurrent int
	mu            sync.Mutex
	ingesting     map[uint]struct{}
}

func newDistributedWriteGate(maxConcurrent int) *distributedWriteGate {
	return &distributedWriteGate{maxConcurrent: maxConcurrent, ingesting: make(map[uint]struct{})}
}

func (g *distributedWriteGate) enter(hostID uint) (leave func(), err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.ingesting[hostID]; ok {
		return nil, newDistributedWriteRetryError("a distributed write of this host is still being ingested, retry later")
	}
	if g.maxConcurrent > 0 && len(g.ingesting) >= g.maxConcurrent {
		return nil, newDistributedWriteRetryError("distributed write capacity reached, retry later")
	}
	g.ingesting[hostID] = struct{}{}
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		delete(g.ingesting, hostID)
	}, nil
}

func newDistributedWriteRetryError(message string) *OsqueryError {
	retry := newOsqueryError(message)
	retry.StatusCode = http.StatusServiceUnavailable
	return retry
}

func detachDistributedWriteContext(ctx context.Context, ingestTimeout time.Duration) (context.Context, context.CancelFunc) {
	detached := context.WithoutCancel(ctx)
	if ingestTimeout <= 0 {
		return context.WithCancel(detached)
	}
	return context.WithTimeout(detached, ingestTimeout)
}

func distributedWriteDeadlineError(ctx context.Context) error {
	if ctx.Err() == nil {
		return nil
	}
	return newDistributedWriteRetryError("distributed write ingestion deadline passed, retry later")
}
