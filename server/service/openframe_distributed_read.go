// OPENFRAME(distributed-write-backpressure): queries count as sent only once the read is answered to a client that is still connected — openframe/docs/distributed-write-backpressure.md
package service

import (
	"context"
	"time"
)

type pendingSend struct {
	kind      string
	hostID    uint
	updatedAt time.Time
}

type pendingSends struct{ sends []pendingSend }

type pendingSendsKey struct{}

func withPendingSends(ctx context.Context) (context.Context, *pendingSends) {
	pending := new(pendingSends)
	return context.WithValue(ctx, pendingSendsKey{}, pending), pending
}

func holdPendingSend(ctx context.Context, kind string, hostID uint, updatedAt time.Time) bool {
	pending, ok := ctx.Value(pendingSendsKey{}).(*pendingSends)
	if !ok {
		return false
	}
	pending.sends = append(pending.sends, pendingSend{kind: kind, hostID: hostID, updatedAt: updatedAt})
	return true
}

func (svc *Service) recordPendingSends(ctx context.Context, pending *pendingSends) {
	if ctx.Err() != nil {
		return
	}
	for _, send := range pending.sends {
		svc.recordSend(ctx, send.kind, send.hostID, send.updatedAt)
	}
}
