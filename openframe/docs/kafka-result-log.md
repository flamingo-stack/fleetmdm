# Native Kafka log plugin

Slug: `kafka-result-log`.

## Why

OpenFrame reads osquery results through Debezium CDC on `query_results`. That table only keeps
snapshot results and is capped by `server_settings.query_report_cap` (1000 rows per query across
all hosts, plus a hard 1000 rows per host in `OverwriteQueryResultRows`). A query that returns
hundreds of rows per host (e.g. running processes) loses most hosts' results.

Upstream Fleet already sends every result of a query with `automations_enabled = true` to the
result log plugin, with no row cap and for differential queries too. Upstream has no native Kafka
plugin (only `kafkarest`, which needs a REST proxy), so the fork adds one.

## Configuration

The plugin is off unless its flag is on. With the flag off Fleet behaves like upstream: the plugin
value `kafka` is rejected at startup like any unknown plugin (`unknown result log plugin: kafka`), no
Kafka client is created and the `kafka.*` keys have no effect. The flag is independent of
`FLEET_OPENFRAME_MODE`.

| Env var | Config key | Default | Meaning |
|---|---|---|---|
| `FLEET_OPENFRAME_KAFKA_RESULT_LOG_ENABLED` | `openframe.kafka_result_log.enabled` | `false` | Feature flag. Must be `true` for the plugin value `kafka` to be accepted. |
| `FLEET_OSQUERY_RESULT_LOG_PLUGIN=kafka` | `osquery.result_log_plugin` | `filesystem` | Selects the plugin (also valid for status/audit logs). |
| `FLEET_KAFKA_BROKERS` | `kafka.brokers` | — | Comma-separated bootstrap brokers, `host:port`. Required. |
| `FLEET_KAFKA_RESULT_TOPIC` | `kafka.result_topic` | — | Topic for result logs. Required when the result plugin is `kafka`. |
| `FLEET_KAFKA_STATUS_TOPIC` | `kafka.status_topic` | — | Topic for status logs. |
| `FLEET_KAFKA_AUDIT_TOPIC` | `kafka.audit_topic` | — | Topic for audit logs. |
| `FLEET_KAFKA_TIMEOUT` | `kafka.timeout` | `10s` | Upper bound for one write: the request context, the record delivery timeout, and half each for the broker produce timeout and the client request overhead. At least `1s`: a shorter value fails start-up. |
| `FLEET_KAFKA_IDEMPOTENT_WRITES` | `kafka.idempotent_writes` | `false` | Idempotent producer. Off: a record already sent to a broker that stops answering fails once the timeout passes, and may be written twice when osquery resends it. On: no duplicates, but such a record waits for the broker however long that takes, and so does the osquery request. |

Helm: `osquery.logging.resultPlugin: kafka`, `osquery.logging.kafka.enabled: true` and
`osquery.logging.kafka.{brokers,timeout,idempotentWrites,statusTopic,resultTopic}`.

The topics must exist before Fleet writes to them: Fleet does not ask Kafka to create them. OpenFrame
provisions the topic in `openframe-saas-shared` (`manifests/datasources/kafka/values.yaml`,
`provisioning.topics`). Until it exists every produce fails and osquery keeps resending.

Plaintext connection only (the in-cluster Kafka needs no TLS or SASL today).

## Message

One Kafka record per osquery log line:

```json
{"team_id": 7, "host_id": 42, "log": { ...the osquery log line as received... }}
```

- `team_id`: the pinned OpenFrame team (`fleet.OpenframeTeamID`), else the host's team; `null` when neither.
- `host_id`: the Fleet host id from the authenticated host context (same id as `host_id` in the CDC rows); `null` for logs without a host (audit).
- Key: `host_id` as a decimal string, so one host's logs keep their order on one partition. No key when there is no host.

## Delivery

Writes are synchronous (`ProduceSync`, all in-sync replicas must acknowledge). A failed or timed-out
produce returns an error from `SubmitResultLogs`; osquery keeps the logs and resends them on its next
`logger_tls_period`, so a Kafka outage delays results but does not drop them.

With idempotent writes off (the default), every write returns within about `kafka.timeout`, also
while Kafka is down: records not yet sent fail on the request context, and a record already sent
fails when the connection read deadline (produce timeout + request overhead = `kafka.timeout`)
passes. The price is at-least-once delivery: a record the broker stored but never acknowledged is
written again when osquery resends it, so consumers should tolerate duplicates.

## Files

- `server/logging/kafka.go`, `server/logging/kafka_test.go` (new; tests run against the in-memory `kfake` cluster)
- `server/logging/logging.go`, `server/config/config.go`, `cmd/fleet/logging.go` (marked blocks)
- `server/service/service_appconfig.go`, `server/fleet/app.go` (marked blocks): `GET /api/latest/fleet/config` describes the `kafka` plugin (brokers and topics) when the flag is on; with the flag off it fails like upstream for an unknown plugin. Test: `server/service/service_appconfig_kafka_test.go`
- `charts/fleet/templates/deployment.yaml`, `charts/fleet/values.yaml` (marked blocks)
- `go.mod` / `go.sum`: `github.com/twmb/franz-go`, `github.com/twmb/franz-go/pkg/kfake`
