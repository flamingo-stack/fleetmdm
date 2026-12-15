package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	hostctx "github.com/fleetdm/fleet/v4/server/contexts/host"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	routedProcessesTopic = "fleet.osquery.processes"
	routedPortsTopic     = "fleet.osquery.listening-ports"
)

type recordingResultLogWriter struct {
	logs []fleet.OpenframeResultLog
	err  error
}

func (w *recordingResultLogWriter) Write(_ context.Context, logs []fleet.OpenframeResultLog) error {
	w.logs = append(w.logs, logs...)
	return w.err
}

func TestSubmitResultLogsRoutesOnlyQueriesWithTopicToKafka(t *testing.T) {
	sink := &recordingResultLogWriter{}
	resultLogger := &testJSONLogger{}
	svc, ctx := newResultLogRoutingService(t, resultLogger, sink)

	err := svc.SubmitResultLogs(ctx, routingTestLogs(t))

	require.NoError(t, err)
	require.Len(t, sink.logs, 2)
	assert.Equal(t, routedProcessesTopic, sink.logs[0].Topic)
	assert.Equal(t, "pack/Global/processes", resultLogName(t, sink.logs[0].Log))
	assert.Equal(t, routedPortsTopic, sink.logs[1].Topic)
	assert.Equal(t, "pack/Global/listening_ports", resultLogName(t, sink.logs[1].Log))
	assert.Contains(t, string(sink.logs[0].Log), `"query_id":1`)
	assert.Equal(t, []string{"pack/Global/processes", "pack/Global/users"}, resultLogNames(t, resultLogger.logs))
}

func TestSubmitResultLogsReturnsErrorWhenKafkaFails(t *testing.T) {
	sink := &recordingResultLogWriter{err: errors.New("kafka down")}
	svc, ctx := newResultLogRoutingService(t, &testJSONLogger{}, sink)

	err := svc.SubmitResultLogs(ctx, routingTestLogs(t))

	require.Error(t, err)
	var osqueryErr *OsqueryError
	require.ErrorAs(t, err, &osqueryErr)
	assert.Equal(t, http.StatusServiceUnavailable, osqueryErr.Status())
}

func TestSubmitResultLogsWithoutKafkaSinkWritesOnlyResultPlugin(t *testing.T) {
	resultLogger := &testJSONLogger{}
	svc, ctx := newResultLogRoutingService(t, resultLogger, nil)

	err := svc.SubmitResultLogs(ctx, routingTestLogs(t))

	require.NoError(t, err)
	assert.Equal(t, []string{"pack/Global/processes", "pack/Global/users"}, resultLogNames(t, resultLogger.logs))
}

func newResultLogRoutingService(
	t *testing.T,
	resultLogger fleet.JSONLogger,
	sink fleet.OpenframeResultLogWriter,
) (fleet.Service, context.Context) {
	ds := new(mock.Store)
	svc, ctx := newTestService(t, ds, nil, nil)
	serv := ((svc.(validationMiddleware)).Service).(*Service)
	serv.osqueryLogWriter = &OsqueryLogger{Result: resultLogger, OpenframeResultTopics: sink}

	queries := map[string]*fleet.Query{
		"processes":       {ID: 1, Name: "processes", AutomationsEnabled: true, Logging: fleet.LoggingDifferential, OpenframeResultTopic: routedProcessesTopic},
		"listening_ports": {ID: 2, Name: "listening_ports", AutomationsEnabled: false, Logging: fleet.LoggingSnapshot, OpenframeResultTopic: routedPortsTopic},
		"users":           {ID: 3, Name: "users", AutomationsEnabled: true, Logging: fleet.LoggingDifferential},
		"apps":            {ID: 4, Name: "apps", AutomationsEnabled: false, Logging: fleet.LoggingSnapshot},
	}
	ds.AppConfigFunc = func(ctx context.Context) (*fleet.AppConfig, error) {
		return &fleet.AppConfig{}, nil
	}
	ds.QueryByNameFunc = func(ctx context.Context, teamID *uint, name string) (*fleet.Query, error) {
		return queries[name], nil
	}
	ds.ResultCountForQueryFunc = func(ctx context.Context, queryID uint) (int, error) {
		return 0, nil
	}
	ds.OverwriteQueryResultRowsFunc = func(ctx context.Context, rows []*fleet.ScheduledQueryResultRow, maxQueryReportRows int) (int, error) {
		return len(rows), nil
	}

	ctx = hostctx.NewContext(ctx, &fleet.Host{ID: 42})
	return svc, ctx
}

func routingTestLogs(t *testing.T) []json.RawMessage {
	raw := `[
		{"name":"pack/Global/processes","hostIdentifier":"h","unixTime":1,"action":"added","columns":{"pid":"1"}},
		{"name":"pack/Global/listening_ports","hostIdentifier":"h","unixTime":1,"action":"snapshot","snapshot":[{"port":"22"}]},
		{"name":"pack/Global/users","hostIdentifier":"h","unixTime":1,"action":"added","columns":{"uid":"0"}},
		{"name":"pack/Global/apps","hostIdentifier":"h","unixTime":1,"action":"snapshot","snapshot":[{"name":"a"}]}
	]`
	var logs []json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(raw), &logs))
	return logs
}

func resultLogNames(t *testing.T, logs []json.RawMessage) []string {
	names := make([]string, 0, len(logs))
	for _, log := range logs {
		names = append(names, resultLogName(t, log))
	}
	return names
}

func resultLogName(t *testing.T, log json.RawMessage) string {
	var result struct {
		Name string `json:"name"`
	}
	require.NoError(t, json.Unmarshal(log, &result))
	return result.Name
}
