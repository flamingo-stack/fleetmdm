// OPENFRAME(distributed-write-backpressure): concurrency cap and detached ingestion for distributed/write — openframe/docs/distributed-write-backpressure.md
package service

import (
	"context"
	"net/http"
	"sync"
	"time"
)

type distributedWriteGate struct {
	slots   chan struct{}
	maxWait time.Duration
	mu      sync.Mutex
	hosts   map[uint]struct{}
}

func newDistributedWriteGate(maxConcurrent int, maxWait time.Duration) *distributedWriteGate {
	gate := &distributedWriteGate{maxWait: maxWait, hosts: make(map[uint]struct{})}
	if maxConcurrent > 0 {
		gate.slots = make(chan struct{}, maxConcurrent)
	}
	return gate
}

func (g *distributedWriteGate) enter(ctx context.Context, hostID uint) (leave func(), err error) {
	if !g.reserveHost(hostID) {
		return nil, newDistributedWriteRetryError("a distributed write of this host is still in progress, retry later")
	}
	if !g.takeSlot(ctx) {
		g.releaseHost(hostID)
		return nil, newDistributedWriteRetryError("distributed write capacity reached, retry later")
	}
	return func() {
		g.freeSlot()
		g.releaseHost(hostID)
	}, nil
}

func (g *distributedWriteGate) reserveHost(hostID uint) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.hosts[hostID]; ok {
		return false
	}
	g.hosts[hostID] = struct{}{}
	return true
}

func (g *distributedWriteGate) releaseHost(hostID uint) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.hosts, hostID)
}

func (g *distributedWriteGate) takeSlot(ctx context.Context) bool {
	if g.slots == nil {
		return true
	}
	select {
	case g.slots <- struct{}{}:
		return true
	default:
	}
	timeout := time.NewTimer(g.maxWait)
	defer timeout.Stop()
	select {
	case g.slots <- struct{}{}:
		return true
	case <-timeout.C:
		return false
	case <-ctx.Done():
		return false
	}
}

func (g *distributedWriteGate) freeSlot() {
	if g.slots != nil {
		<-g.slots
	}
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
