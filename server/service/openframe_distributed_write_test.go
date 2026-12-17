// OPENFRAME(distributed-write-backpressure): tests for the distributed/write cap, detached ingestion and host save — openframe/docs/distributed-write-backpressure.md
package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fleetdm/fleet/v4/server/config"
	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	hostctx "github.com/fleetdm/fleet/v4/server/contexts/host"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mock"
	akvmock "github.com/fleetdm/fleet/v4/server/mock/redis_advanced"
	"github.com/fleetdm/fleet/v4/server/platform/endpointer"
	"github.com/stretchr/testify/require"
)

// >>> OPENFRAME(detail-resend-backport): upstream's helper from host_one_time_enroll_secrets_test.go, needed by the ported #58709 tests — openframe/docs/distributed-write-backpressure.md
func memoryKVStore() *akvmock.AdvancedKeyValueStore {
	var mu sync.Mutex
	values := map[string]string{}
	return &akvmock.AdvancedKeyValueStore{
		SetFunc: func(ctx context.Context, key, value string, expireTime time.Duration) error {
			mu.Lock()
			defer mu.Unlock()
			values[key] = value
			return nil
		},
		GetFunc: func(ctx context.Context, key string) (*string, error) {
			mu.Lock()
			defer mu.Unlock()
			v, ok := values[key]
			if !ok {
				return nil, nil
			}
			return &v, nil
		},
	}
}

// <<< OPENFRAME(detail-resend-backport)

var uptimeDetailResult = fleet.OsqueryDistributedQueryResults{
	hostDetailQueryPrefix + "uptime": {{"days": "1", "hours": "0", "minutes": "0", "seconds": "0", "total_seconds": "86400"}},
}

type distributedWriteFixture struct {
	ds    *mock.Store
	svc   *Service
	ctx   context.Context
	host  *fleet.Host
	saved *fleet.Host
}

func newDistributedWriteFixture(t *testing.T, cfg config.FleetConfig) *distributedWriteFixture {
	ds := new(mock.Store)
	svc, ctx := newTestServiceWithConfig(t, ds, cfg, nil, nil)
	f := &distributedWriteFixture{
		ds:   ds,
		svc:  svc.(validationMiddleware).Service.(*Service),
		host: &fleet.Host{ID: 1, Platform: "linux", OsqueryHostID: new("distributed_write_host")},
	}
	f.ctx = hostctx.NewContext(ctx, f.host)
	ds.AppConfigFunc = func(ctx context.Context) (*fleet.AppConfig, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return &fleet.AppConfig{}, nil
	}
	ds.LabelQueriesForHostFunc = func(ctx context.Context, host *fleet.Host) (map[string]string, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return map[string]string{"7": "SELECT 1"}, nil
	}
	ds.RecordLabelQueryExecutionsFunc = func(ctx context.Context, host *fleet.Host, results map[uint]*bool, t time.Time, deferred bool) error {
		return ctx.Err()
	}
	ds.UpdateHostFunc = func(ctx context.Context, host *fleet.Host) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		saved := *host
		f.saved = &saved
		return nil
	}
	return f
}

func (f *distributedWriteFixture) submit(ctx context.Context, results fleet.OsqueryDistributedQueryResults) error {
	return f.svc.SubmitDistributedQueryResults(ctx, results, map[string]fleet.OsqueryStatus{}, map[string]string{}, map[string]*fleet.Stats{})
}

var (
	errAppConfigUnavailable    = errors.New("app config unavailable")
	errLabelQueriesUnavailable = errors.New("label queries unavailable")
)

func (f *distributedWriteFixture) failAppConfigAfterIngestion(failure error) {
	const readsWhileIngestingUptime = 3
	reads := 0
	f.ds.AppConfigFunc = func(ctx context.Context) (*fleet.AppConfig, error) {
		reads++
		if reads > readsWhileIngestingUptime {
			return nil, failure
		}
		return &fleet.AppConfig{}, nil
	}
}

func (f *distributedWriteFixture) failLabelQueries(failure error) {
	f.ds.LabelQueriesForHostFunc = func(ctx context.Context, host *fleet.Host) (map[string]string, error) {
		return nil, failure
	}
}

func TestDistributedWriteCanceledByClientStillSavesDetailTimestamp(t *testing.T) {
	f := newDistributedWriteFixture(t, config.TestConfig())
	clientGaveUp, cancel := context.WithCancel(f.ctx)
	cancel()

	require.NoError(t, f.submit(clientGaveUp, uptimeDetailResult))

	require.NotNil(t, f.saved)
	require.False(t, f.saved.DetailUpdatedAt.IsZero())
	require.Equal(t, 24*time.Hour, f.saved.Uptime)
}

func TestDistributedWriteAppConfigFailureStillSavesHost(t *testing.T) {
	f := newDistributedWriteFixture(t, config.TestConfig())
	f.failAppConfigAfterIngestion(errAppConfigUnavailable)
	results := fleet.OsqueryDistributedQueryResults{
		hostDetailQueryPrefix + "uptime": uptimeDetailResult[hostDetailQueryPrefix+"uptime"],
		hostNoPoliciesWildcard:           {},
	}

	err := f.submit(f.ctx, results)

	require.Equal(t, errAppConfigUnavailable, ctxerr.Cause(err))
	require.NotNil(t, f.saved)
	require.False(t, f.saved.DetailUpdatedAt.IsZero())
	require.False(t, f.ds.RecordPolicyQueryExecutionsFuncInvoked)
}

func TestDistributedWriteLabelQueriesFailureStillSavesHost(t *testing.T) {
	f := newDistributedWriteFixture(t, config.TestConfig())
	f.failLabelQueries(errLabelQueriesUnavailable)
	results := fleet.OsqueryDistributedQueryResults{
		hostDetailQueryPrefix + "uptime": uptimeDetailResult[hostDetailQueryPrefix+"uptime"],
		hostLabelQueryPrefix + "7":       {{"1": "1"}},
	}

	err := f.submit(f.ctx, results)

	require.Equal(t, errLabelQueriesUnavailable, ctxerr.Cause(err))
	require.NotNil(t, f.saved)
	require.False(t, f.saved.DetailUpdatedAt.IsZero())
	require.False(t, f.ds.RecordLabelQueryExecutionsFuncInvoked)
}

func TestDistributedWriteReportsBothAppConfigAndLabelQueriesFailures(t *testing.T) {
	f := newDistributedWriteFixture(t, config.TestConfig())
	f.failAppConfigAfterIngestion(errAppConfigUnavailable)
	f.failLabelQueries(errLabelQueriesUnavailable)
	results := fleet.OsqueryDistributedQueryResults{
		hostDetailQueryPrefix + "uptime": uptimeDetailResult[hostDetailQueryPrefix+"uptime"],
		hostLabelQueryPrefix + "7":       {{"1": "1"}},
	}

	err := f.submit(f.ctx, results)

	require.ErrorIs(t, err, errAppConfigUnavailable)
	require.ErrorIs(t, err, errLabelQueriesUnavailable)
	require.NotNil(t, f.saved)
	require.False(t, f.saved.DetailUpdatedAt.IsZero())
}

func TestDistributedWriteRecordsLabelResults(t *testing.T) {
	f := newDistributedWriteFixture(t, config.TestConfig())

	require.NoError(t, f.submit(f.ctx, fleet.OsqueryDistributedQueryResults{hostLabelQueryPrefix + "7": {{"1": "1"}}}))

	require.True(t, f.ds.RecordLabelQueryExecutionsFuncInvoked)
}

func requireRetryLater(t *testing.T, err error) {
	t.Helper()
	var osqueryErr *OsqueryError
	require.ErrorAs(t, err, &osqueryErr)
	require.False(t, osqueryErr.NodeInvalid())
	recorder := httptest.NewRecorder()
	endpointer.EncodeError(t.Context(), err, recorder, FleetErrorEncoder)
	require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
}

func TestDistributedWriteStopsIngestingAfterDeadline(t *testing.T) {
	cfg := config.TestConfig()
	cfg.Osquery.DistributedWriteIngestTimeout = time.Nanosecond
	f := newDistributedWriteFixture(t, cfg)
	appConfigReads := 0
	f.ds.AppConfigFunc = func(ctx context.Context) (*fleet.AppConfig, error) {
		appConfigReads++
		return &fleet.AppConfig{}, nil
	}
	readsBeforeTheLoop := 1

	requireRetryLater(t, f.submit(f.ctx, uptimeDetailResult))

	require.Equal(t, readsBeforeTheLoop, appConfigReads)
	require.Nil(t, f.saved)
}

func TestDistributedWriteDeadlineAfterIngestionIsNotSavedAsComplete(t *testing.T) {
	for _, deferredSaveHost := range []bool{false, true} {
		cfg := config.TestConfig()
		cfg.Osquery.DistributedWriteIngestTimeout = 50 * time.Millisecond
		f := newDistributedWriteFixture(t, cfg)
		f.ds.AppConfigFunc = func(ctx context.Context) (*fleet.AppConfig, error) {
			return &fleet.AppConfig{ServerSettings: fleet.ServerSettings{DeferredSaveHost: deferredSaveHost}}, nil
		}
		f.ds.LabelQueriesForHostFunc = func(ctx context.Context, host *fleet.Host) (map[string]string, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		results := fleet.OsqueryDistributedQueryResults{
			hostDetailQueryPrefix + "uptime": uptimeDetailResult[hostDetailQueryPrefix+"uptime"],
			hostLabelQueryPrefix + "7":       {{"1": "1"}},
		}

		requireRetryLater(t, f.submit(f.ctx, results))

		require.Nil(t, f.saved)
		require.True(t, f.host.DetailUpdatedAt.IsZero())
	}
}

func TestDistributedWriteOverCapAnswers503(t *testing.T) {
	cfg := config.TestConfig()
	cfg.Osquery.MaxConcurrentDistributedWrites = 1
	f := newDistributedWriteFixture(t, cfg)
	leave, err := f.svc.distributedWriteGate.enter(t.Context(), f.host.ID+1)
	require.NoError(t, err)

	requireRetryLater(t, f.submit(f.ctx, uptimeDetailResult))
	require.Nil(t, f.saved)
	require.False(t, f.ds.AppConfigFuncInvoked)

	leave()
	require.NoError(t, f.submit(f.ctx, uptimeDetailResult))
	require.NotNil(t, f.saved)
}

func TestDistributedWriteOfHostStillIngestingAnswers503(t *testing.T) {
	f := newDistributedWriteFixture(t, config.TestConfig())
	leave, err := f.svc.distributedWriteGate.enter(t.Context(), f.host.ID)
	require.NoError(t, err)

	requireRetryLater(t, f.submit(f.ctx, uptimeDetailResult))
	require.Nil(t, f.saved)

	leave()
	require.NoError(t, f.submit(f.ctx, uptimeDetailResult))
	require.NotNil(t, f.saved)
}

func TestDistributedWriteGateIsLeftAfterEachWrite(t *testing.T) {
	cfg := config.TestConfig()
	cfg.Osquery.MaxConcurrentDistributedWrites = 1
	f := newDistributedWriteFixture(t, cfg)

	for range 3 {
		require.NoError(t, f.submit(f.ctx, uptimeDetailResult))
	}
	require.Empty(t, f.svc.distributedWriteGate.hosts)
	require.Empty(t, f.svc.distributedWriteGate.slots)
}

func TestDistributedWriteGateUncappedWhenZero(t *testing.T) {
	gate := newDistributedWriteGate(0, 0)
	for hostID := range uint(100) {
		leave, err := gate.enter(t.Context(), hostID)
		require.NoError(t, err)
		defer leave()
	}
}

func TestDistributedWriteOverCapIsIngestedOnceASlotIsFree(t *testing.T) {
	cfg := config.TestConfig()
	cfg.Osquery.MaxConcurrentDistributedWrites = 1
	cfg.Osquery.DistributedWriteMaxWait = time.Minute
	cfg.Osquery.DistributedWriteIngestTimeout = 500 * time.Millisecond
	f := newDistributedWriteFixture(t, cfg)
	leave, err := f.svc.distributedWriteGate.enter(t.Context(), f.host.ID+1)
	require.NoError(t, err)
	longerThanIngestTimeout := cfg.Osquery.DistributedWriteIngestTimeout + 100*time.Millisecond
	slotHeldUntil := time.Now().Add(longerThanIngestTimeout)
	time.AfterFunc(longerThanIngestTimeout, leave)

	require.NoError(t, f.submit(f.ctx, uptimeDetailResult))

	require.False(t, time.Now().Before(slotHeldUntil))
	require.NotNil(t, f.saved)
}

func TestDistributedWriteGateGivesUpAfterMaxWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := newDistributedWriteGate(1, 10*time.Second)
		leave, err := gate.enter(t.Context(), 1)
		require.NoError(t, err)
		start := time.Now()

		_, err = gate.enter(t.Context(), 2)

		requireRetryLater(t, err)
		require.Equal(t, 10*time.Second, time.Since(start))
		leave()
		_, err = gate.enter(t.Context(), 2)
		require.NoError(t, err)
	})
}

func TestDistributedWriteGateStopsWaitingForDisconnectedClient(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := newDistributedWriteGate(1, 10*time.Second)
		leave, err := gate.enter(t.Context(), 1)
		require.NoError(t, err)
		client, disconnect := context.WithCancel(t.Context())
		time.AfterFunc(time.Second, disconnect)
		start := time.Now()

		_, err = gate.enter(client, 2)

		requireRetryLater(t, err)
		require.Equal(t, time.Second, time.Since(start))
		leave()
		_, err = gate.enter(t.Context(), 2)
		require.NoError(t, err)
	})
}

func TestDistributedWriteGateRejectsSecondWriteOfWaitingHostAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := newDistributedWriteGate(1, 10*time.Second)
		leave, err := gate.enter(t.Context(), 1)
		require.NoError(t, err)
		waited := make(chan error, 1)
		go func() {
			_, err := gate.enter(t.Context(), 2)
			waited <- err
		}()
		synctest.Wait()
		start := time.Now()

		_, err = gate.enter(t.Context(), 2)

		requireRetryLater(t, err)
		require.Zero(t, time.Since(start))
		leave()
		require.NoError(t, <-waited)
	})
}

func TestDetachDistributedWriteContext(t *testing.T) {
	parent, cancelParent := context.WithCancel(t.Context())
	cancelParent()

	withDeadline, cancel := detachDistributedWriteContext(parent, time.Minute)
	defer cancel()
	require.NoError(t, withDeadline.Err())
	deadline, ok := withDeadline.Deadline()
	require.True(t, ok)
	require.WithinDuration(t, time.Now().Add(time.Minute), deadline, 5*time.Second)

	noDeadline, cancelNoDeadline := detachDistributedWriteContext(parent, 0)
	require.NoError(t, noDeadline.Err())
	_, ok = noDeadline.Deadline()
	require.False(t, ok)
	cancelNoDeadline()
	require.ErrorIs(t, noDeadline.Err(), context.Canceled)
}
