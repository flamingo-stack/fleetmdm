# Per-query Kafka result log

Slug: `kafka-result-log`.

## Why

OpenFrame reads osquery results through Debezium CDC on `query_results`. That table only keeps
snapshot results and is capped by `server_settings.query_report_cap` (1000 rows per query across
all hosts, plus a hard 1000 rows per host in `OverwriteQueryResultRows`). A query that returns
hundreds of rows per host (e.g. running processes) loses most hosts' results.

The decision: by default the normal CDC; for OpenFrame's own queries, Kafka. So the fork does not
replace Fleet's result log plugin. Each query may name a Kafka topic, and the result log lines of
that query are also published to that topic, with no row cap and for differential queries too.

## What changes and what does not

- Fleet's result log plugin (`osquery.result_log_plugin`, `filesystem` by default) is untouched: it
  gets exactly the lines it gets upstream.
- `query_results` and the CDC on it are untouched.
- A query with an empty `openframe_result_topic` (the default) never reaches Kafka.
- A query with a topic sends every result log line to that topic, whatever its
  `automations_enabled` and `logging` (snapshot, differential, differential_ignore_removals).
- `GET /api/latest/fleet/config` is not touched by this feature.

## Query field

`queries.openframe_result_topic` (`VARCHAR(255)`, default `''`), migration
`migrations/openframe/20261215000002_AddQueriesOpenframeResultTopic.go`.

Create:

```json
POST /api/latest/fleet/queries
{
  "name": "openframe: processes",
  "query": "SELECT pid, name, path FROM processes",
  "interval": 3600,
  "logging": "differential",
  "openframe_managed": true,
  "openframe_result_topic": "fleet.osquery.processes"
}
```

`PATCH /api/latest/fleet/queries/{id}` takes `"openframe_result_topic": "<topic>"`; `""` clears it,
omitting the field leaves it as is. Every query payload (`GET /queries/{id}`, `GET /queries`)
returns `"openframe_result_topic"`.

The value must be a Kafka topic name: up to 249 of `a-z A-Z 0-9 . _ -`, not `.` or `..`; anything
else is refused with 400. `POST /spec/queries` (`ApplyQueries`) does not name the column, so a spec
apply leaves the topic as it is.

The field is stored whether or not the flag is on; with the flag off it has no effect.

## Configuration

| Env var | Config key | Default | Meaning |
|---|---|---|---|
| `FLEET_OPENFRAME_KAFKA_RESULT_LOG_ENABLED` | `openframe.kafka_result_log.enabled` | `false` | Feature flag. Off: no Kafka client is created, no line is routed, Fleet behaves like upstream. Independent of `FLEET_OPENFRAME_MODE`. |
| `FLEET_KAFKA_BROKERS` | `kafka.brokers` | — | Comma-separated bootstrap brokers, `host:port`. With the flag on and no broker, `fleet serve` refuses to start. |
| `FLEET_KAFKA_TIMEOUT` | `kafka.timeout` | `10s` | Upper bound for one write: the request context, the record delivery timeout, and half each for the broker produce timeout and the client request overhead. |
| `FLEET_KAFKA_IDEMPOTENT_WRITES` | `kafka.idempotent_writes` | `false` | Idempotent producer. Off: a record already sent to a broker that stops answering fails once the timeout passes, and may be written twice when osquery resends it. On: no duplicates, but such a record waits for the broker however long that takes, and so does the osquery request. |

Helm: `osquery.logging.kafka.{enabled,brokers,timeout,idempotentWrites}`; the env vars are only
rendered when `enabled` is true. `osquery.logging.resultPlugin` stays whatever it was.

The topics must exist before Fleet writes to them: Fleet does not ask Kafka to create them. OpenFrame
provisions them in `openframe-saas-shared` (`manifests/datasources/kafka/values.yaml`,
`provisioning.topics`). A query pointing at a topic that does not exist makes every produce fail, and
so blocks the result logs of every host that runs it (see Delivery).

Plaintext connection only (the in-cluster Kafka needs no TLS or SASL today).

## Message

One Kafka record per osquery result log line, on the query's topic:

```json
{"team_id": 7, "host_id": 42, "log": { ...the osquery log line, with the query_id Fleet adds... }}
```

- `team_id`: the pinned OpenFrame team (`fleet.OpenframeTeamID`), else the host's team; `null` when neither.
- `host_id`: the Fleet host id from the authenticated host context (same id as `host_id` in the CDC rows).
- Key: `host_id` as a decimal string, so one host's logs keep their order on one partition.

## Delivery

In `SubmitResultLogs`, after the query reports are saved and before the regular result plugin is
written, the lines of queries with a topic are published in one synchronous `ProduceSync` (all
in-sync replicas must acknowledge). A failed or timed-out produce returns an error to osquery
(HTTP 503) and the regular plugin is not written for that batch; osquery keeps the whole batch and
resends it on its next `logger_tls_period`, so a Kafka outage delays results (including the regular
plugin's lines of the same batch) but does not drop them. If Kafka succeeds and the regular plugin
then fails, the resend publishes the Kafka lines again.

With idempotent writes off (the default), every write returns within about `kafka.timeout`, also
while Kafka is down: records not yet sent fail on the request context, and a record already sent
fails when the connection read deadline (produce timeout + request overhead = `kafka.timeout`)
passes. The price is at-least-once delivery: consumers must tolerate duplicates.

Routing needs the query, which Fleet only loads while query reports are enabled: with
`server_settings.query_reports_disabled = true` nothing is routed to Kafka.

## Files

- new: `server/logging/kafka.go` (the sink: `KafkaResultLogWriter`), `server/fleet/openframe_kafka_result_log.go`
  (`OpenframeResultLog`, `OpenframeResultLogWriter`, topic validation),
  `server/service/osquery_openframe_kafka_result_log.go` (routing), `cmd/fleet/openframe_kafka_result_log.go`
  (builds the sink when the flag is on), `migrations/openframe/20261215000002_AddQueriesOpenframeResultTopic.go`
- modified (marked blocks): `cmd/fleet/serve.go` (passes the sink in `service.OsqueryLogger`),
  `server/service/service.go` (`OsqueryLogger.OpenframeResultTopics`), `server/service/osquery.go`
  (`SubmitResultLogs`), `server/service/queries.go` (create/modify), `server/fleet/queries.go`
  (`Query`, `QueryPayload` and its `Verify`), `server/datastore/mysql/queries.go` (insert, update,
  `QueryByName`, `Query`, `ListQueries`), `server/datastore/mysql/schema.sql`, `server/config/config.go`,
  `charts/fleet/templates/deployment.yaml`, `charts/fleet/values.yaml`
- `go.mod` / `go.sum`: `github.com/twmb/franz-go`, `github.com/twmb/franz-go/pkg/kfake`
- tests: `server/logging/kafka_test.go` (in-memory `kfake` cluster), `cmd/fleet/openframe_kafka_result_log_test.go`,
  `server/service/osquery_openframe_kafka_result_log_test.go`, `server/service/queries_openframe_result_topic_test.go`,
  `server/fleet/openframe_kafka_result_log_test.go`, `server/datastore/mysql/queries_openframe_result_topic_test.go`
  (`MYSQL_TEST=1`), `migrations/openframe/migration_test.go`
