# distributed/write back-pressure

## Overview

A slow `POST /api/osquery/distributed/write` must not turn into a loop that only a restart ends. Five changes keep a slowdown from feeding itself:

| Change | Slug | Where |
|---|---|---|
| A host whose last detail or policy send was not saved is not sent the same queries again for 5 minutes | `detail-resend-backport` | `server/service/osquery.go` (`detailQueriesForHost`, `policyQueriesForHost`, helpers) |
| A write that has started ingesting finishes even if the client gives up, within its own deadline | `distributed-write-backpressure` | `server/service/osquery.go` (`SubmitDistributedQueryResults`), `server/service/openframe_distributed_write.go` |
| At most N writes ingest at once; the next one waits briefly for a free slot, then is answered 503 | `distributed-write-backpressure` | same, plus `server/service/service.go` and `server/config/config.go` |
| Queries count as sent only once the read is answered to a client that is still connected | `distributed-write-backpressure` | `server/service/osquery.go` (`GetDistributedQueries`, `recordSend`), `server/service/openframe_distributed_read.go` |
| Saving label or policy results refreshes the cached host | `distributed-write-backpressure` | `server/datastore/mysqlredis/openframe_host_cache_writes.go` |

## The loop it breaks

1. A write takes longer than the gateway in front of Fleet waits (30 s on the shared client gateway).
2. The gateway cancels. Before this change the request context was cancelled with it: the reads that follow ingestion (`getting app config`, `retrieve label queries`) failed on the cancelled context and returned before the host was saved, so `detail_updated_at` did not move.
3. On its next `distributed/read` the host was due again and got the full detail and policy set.
4. osquery keeps a failed write and sends it again until one succeeds, so every host re-sent its full inventory, every write was slow, and the next writes timed out too.

## Resend backport (upstream fleetdm/fleet#58709)

Copied from upstream commit `bf75e98637` ahead of a sync, with one fork change: the policy marker uses `svc.task.GetHostPolicyReportedAt` (the timestamp the fork's policy gate reads) instead of `host.PolicyUpdatedAt`. Both are the same while async host processing is off, which it is in every OpenFrame deployment.

- When detail or policy queries go out on their interval, Fleet stores the host's timestamp for them in Redis (`distributed_resend:<detail|policy>:<host id>`, 5 minutes). The per-tenant Redis key prefix applies to it like every other key.
- If the host checks in again before that timestamp moved, the queries are not resent and the host's policy list is not read.
- Refetches, hosts in setup experience (policies) and hosts enrolled in the last 15 minutes are not held back. If Redis errors, queries are sent as before.

### When a send counts

Upstream records the marker while it is still building the answer. A read that then fails, or whose client has already gone, left the host held back for 5 minutes for queries it never received; in a slowdown that was nearly every host. The fork collects the markers during the read and `recordPendingSends` stores them at the end, only if the read succeeded and the request was not cancelled. An answer lost on its way back after that point still holds the host back, for 5 minutes at most.

## Cached host after label and policy saves

Fleet caches each host in Redis (`redis.host_cache_ttl`, 3 minutes by default) and reads `label_updated_at` and `policy_updated_at` from that copy. Upstream drops the copy when the whole host is saved, not when only label or policy results are. While a host's details were held back nothing refreshed it, so its label queries were sent again on every check-in and their writes filled the concurrency cap. `RecordLabelQueryExecutions` and `RecordPolicyQueryExecutions` now drop the cached host after a successful save.

## Detached ingestion

`SubmitDistributedQueryResults` runs on `context.WithoutCancel(ctx)` with its own deadline (`osquery.distributed_write_ingest_timeout`, default 2 minutes; 0 means none). Context values (host, logging, tracing) are kept. A client that gives up no longer cancels the work: the results are saved and the host is not sent the same queries on its next read. The same pattern already covers `serialUpdateHost` upstream.

The host save writes the whole row as it was read when the request started, so a save that lands late can undo a change made meanwhile (a refetch request, a new node key after a re-enrollment). Upstream has the same window. Here it is at most the wait for a slot plus the ingestion deadline, 2 minutes 10 seconds by default, so do not raise either without need.

The deadline is checked before each query result and again before the host save. Once it has passed the write is answered `503` and the host is not saved: a partial inventory must not be recorded as a complete one, and osquery keeps the results and sends them again.

A failure to read the app config or the host's label queries after the loop no longer skips the host save. The host is saved first, so its details are not queried again, and the error is returned after that, so osquery sends the results again and the unrecorded ones are not lost:

- app config unavailable: policy results are not recorded, and the host is saved without the deferred-save path;
- label queries unavailable: label results are not recorded.

If both fail, the returned error carries both causes.

## Concurrency cap

`osquery.max_concurrent_distributed_writes` (default 20; 0 means no cap) bounds how many writes ingest at once in one Fleet process, across all its tenants. A write over the cap waits for a free slot for up to `osquery.distributed_write_max_wait` (default 10 seconds; 0 means no wait), then gets `503` with an osquery error body. It stops waiting when its client disconnects. The body is already decoded and the host authenticated by then; what is delayed or skipped is the ingestion and its datastore calls.

Without the wait, osquery's growing retry pauses left slots idle after a slowdown while the rejected hosts slept, and the last of them were not saved for many minutes.

The ingestion deadline starts once the write has its slot. Keep the wait well below the shortest timeout in front of Fleet (30 s), so a write that gets a slot late still has time to be answered.

A host has at most one write waiting or ingesting at a time, also with no cap. osquery re-sends a write whose client timed out while the first attempt is still running; that second attempt gets `503` at once instead of a second slot.

Do not raise the cap above `FLEET_MYSQL_MAX_OPEN_CONNS`: the extra writes only queue for a connection. The default equals OpenFrame's pool of 20. `/healthz`, reads and crons of the same process share that pool, so lower the cap if they starve during a slowdown.

osquery keeps a rejected write and sends it again after 1 s, 4 s, 9 s and so on (`distributed_tls_max_attempts`, 10 in orbit), then on its next interval.

## Configuration

| Env var | YAML key | Default |
|---|---|---|
| `FLEET_OSQUERY_DISTRIBUTED_WRITE_INGEST_TIMEOUT` | `osquery.distributed_write_ingest_timeout` | `2m` |
| `FLEET_OSQUERY_MAX_CONCURRENT_DISTRIBUTED_WRITES` | `osquery.max_concurrent_distributed_writes` | `20` |
| `FLEET_OSQUERY_DISTRIBUTED_WRITE_MAX_WAIT` | `osquery.distributed_write_max_wait` | `10s` |

Read at startup; a change needs a pod restart. None is set in the chart: the defaults apply.

## Tests

- `server/service/osquery_test.go`: `TestDistributedReadSkipsUnsavedResend`, `TestDistributedReadDoesNotHoldBackNewHosts` (upstream, ported).
- `server/service/openframe_distributed_write_test.go`: a write whose client already gave up still saves the detail timestamp; app config and label-query failures save the host and return the error, both errors if both fail; a write past the deadline is answered 503 and not saved; a write over the cap is ingested once a slot is free, and answered 503 without ingesting when the wait runs out or its client disconnects; a second write of a host that is waiting or ingesting is answered 503 at once; the gate is left after each write.
- `server/config/config_openframe_test.go`: defaults and env names of the three settings.
- `server/service/openframe_distributed_read_test.go`: a read that failed, or whose client had gone, does not hold the host back.
- `server/datastore/mysqlredis/openframe_host_cache_writes_test.go` (needs Redis): a label or policy save drops the cached host; a failed save keeps it.

## Upstream sync

- `detail-resend-backport`: take upstream's `osquery.go` and `osquery_test.go` and delete the sentinel blocks; re-check that the policy gate and the marker read the same timestamp. Delete `memoryKVStore` from `openframe_distributed_write_test.go` (upstream defines it in `host_one_time_enroll_secrets_test.go`). Delete `changes/54721-detail-resend-backoff` if it conflicts.
- `distributed-write-backpressure`: keep the blocks in `SubmitDistributedQueryResults` and `GetDistributedQueries`, the block at the top of `recordSend` (put it back into upstream's version after taking it), `openframe_host_cache_writes.go`, the three config keys, the `distributedWriteGate` field and its initialisation in `NewService`.
