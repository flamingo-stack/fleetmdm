// >>> OPENFRAME(kafka-result-log): per-query Kafka result log routing — openframe/docs/kafka-result-log.md

package service

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/fleetdm/fleet/v4/server/fleet"
)

func (svc *Service) writeOpenframeResultLogs(
	ctx context.Context,
	logs []json.RawMessage,
	results []*fleet.ScheduledQueryResult,
	queries map[string]*fleet.Query,
) error {
	writer := svc.osqueryLogWriter.OpenframeResultTopics
	if writer == nil {
		return nil
	}

	routed := routeOpenframeResultLogs(logs, results, queries)
	if len(routed) == 0 {
		return nil
	}

	if err := writer.Write(ctx, routed); err != nil {
		osqueryErr := newOsqueryError("error writing result logs to kafka: " + err.Error())
		osqueryErr.StatusCode = http.StatusServiceUnavailable
		return osqueryErr
	}
	return nil
}

func routeOpenframeResultLogs(
	logs []json.RawMessage,
	results []*fleet.ScheduledQueryResult,
	queries map[string]*fleet.Query,
) []fleet.OpenframeResultLog {
	var routed []fleet.OpenframeResultLog
	for i, result := range results {
		topic := openframeResultTopic(result, queries)
		if topic == "" {
			continue
		}
		routed = append(routed, fleet.OpenframeResultLog{Topic: topic, Log: logs[i]})
	}
	return routed
}

func openframeResultTopic(result *fleet.ScheduledQueryResult, queries map[string]*fleet.Query) string {
	if result == nil {
		return ""
	}
	query, isKnown := queries[result.QueryName]
	if !isKnown {
		return ""
	}
	return query.OpenframeResultTopic
}

// <<< OPENFRAME(kafka-result-log)
