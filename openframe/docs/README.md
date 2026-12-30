# OpenFrame Fork Documentation

This directory documents **every change this fork makes on top of upstream
[fleetdm/fleet](https://github.com/fleetdm/fleet)**. The fork (`flamingo-stack/fleetmdm`)
adapts Fleet to run as the MDM/osquery tool inside OpenFrame's multi-tenant MSP
platform.

If you add a fork-specific change, add or update a doc here so this index stays a
complete map of the divergence from upstream.

> **See [fork-file-manifest.md](fork-file-manifest.md)** for the path-level
> inventory of every file/directory the fork creates, modifies, and deletes vs.
> upstream Fleet.

## Maintaining the fork (syncing from upstream)

When merging `upstream/main`, follow the
**[upstream-sync-conflict-resolution.md](upstream-sync-conflict-resolution.md)**
runbook — it covers ours/theirs orientation, per-hotspot resolution recipes, the
*semantic-conflict watchlist* (breaks that produce no git conflict), and the
mandatory post-merge steps. Fork edits in shared files are tagged with
`// OPENFRAME(<slug>)` markers; after resolving, run `make openframe-verify`
([openframe/scripts/verify.sh](../scripts/verify.sh)). The repo-root
[`CLAUDE.md`](../../CLAUDE.md) points Claude Code at this protocol automatically.

## The master switch

Most server-side behavior is gated behind a single environment variable:

- **`FLEET_OPENFRAME_MODE=1`** — read by `fleet.IsOpenframeMode()` in
  [`server/fleet/openframe.go`](../../server/fleet/openframe.go). When unset, the
  server behaves like stock Fleet.

The agent has its own switch, `--openframe-mode` / `ORBIT_OPENFRAME_MODE`.

## Server-side features

| Doc | Change |
|-----|--------|
| [architecture-host-assignments.md](architecture-host-assignments.md) | Direct host → policy/query targeting (`policy_hosts` / `query_hosts` join tables), gated by `FLEET_OPENFRAME_MODE`. Design & internals. |
| [api-host-assignments.md](api-host-assignments.md) | REST API for the above (add/remove/replace/list hosts). |
| [managed-policies.md](managed-policies.md) | `policies.openframe_managed` — platform-owned policies omitted from the policy list/count endpoints (and from GitOps deletion) while still running on hosts and reporting results. |
| [managed-queries.md](managed-queries.md) | `queries.openframe_managed` — the queries twin: platform-owned queries omitted from the query listing and its count. |
| [api-expose-osquery-host-id.md](api-expose-osquery-host-id.md) | Exposes `osquery_host_id` in the host JSON so the OpenFrame control plane can match agents. |
| [query-results-ttl-cleanup.md](query-results-ttl-cleanup.md) | Time-based cleanup of `query_results` (keeps the Debezium CDC pipeline alive without unbounded growth). Gated by OpenFrame mode **and** a positive TTL. |
| [kafka-result-log.md](kafka-result-log.md) | Native Kafka log plugin (`FLEET_OSQUERY_RESULT_LOG_PLUGIN=kafka`, behind its own flag `FLEET_OPENFRAME_KAFKA_RESULT_LOG_ENABLED`): osquery result logs published straight to Kafka with the Fleet team and host id, synchronously so osquery retries on failure; no `query_report_cap`. |
| [distributed-write-backpressure.md](distributed-write-backpressure.md) | A slow `distributed/write` cannot loop: ingestion is detached from the client's cancel with its own deadline, app config and label-query failures no longer skip the host save, at most one write per host and `osquery.max_concurrent_distributed_writes` in total ingest at once (the next ones wait up to `osquery.distributed_write_max_wait` for a slot, then get 503), and upstream #58709 holds back detail and policy queries whose last results were not saved, counted as sent only once the read is answered. Label and policy saves drop the cached host. Unconditional, not gated on OpenFrame mode. |
| [redis-key-prefix.md](redis-key-prefix.md) | Per-tenant Redis key/channel prefix (`FLEET_REDIS_KEY_PREFIX`) so tenants can share one Redis. |
| [server-private-key-kms.md](server-private-key-kms.md) | Server private key wrapped with Google Cloud KMS and stored in MySQL (`FLEET_SERVER_PRIVATE_KEY_KMS_KEY`) instead of passed in plaintext. |
| [enroll-machine-identity.md](enroll-machine-identity.md) | One Fleet host per OpenFrame machine: with `FLEET_OPENFRAME_MACHINE_IDENTITY` on, agents enroll with the OpenFrame machine id and move their host to it with the node key they held, so machines sharing a hardware UUID stop overwriting each other; a second machine (another osquery instance) with the same hardware UUID refused while the owner is live, takeover log for alerting, MDM refused for a UUID shared within a team. |
| [windows-wipe.md](windows-wipe.md) | `POST /hosts/{id}/wipe` wipes Windows hosts on Fleet Free, over Windows MDM (RemoteWipe CSP); refused, or cancelled before it is sent, when the hardware UUID does not identify one device; `completed_wipe` activity when the device accepts it. |
| [windows-profile-assignment.md](windows-profile-assignment.md) | Shared Fleet Free API for explicit Windows profile assignments, resend after failure and tenant-attributed device status. |
| [windows-disk-encryption.md](windows-disk-encryption.md) | BitLocker required per Windows host on Fleet Free (`POST`/`DELETE`/`PUT /disk_encryption/hosts`): the fleetd notification, the key and the status follow the host, not its team; archived keys are never looked up by serial. |
| [windows-host-mdm.md](windows-host-mdm.md) | `openframe_host_mdm`: MDM enrollment, edition, enrollment error, BitLocker state and last MDM check-in of every Windows host, with its team, written only on change for the CDC connector; `POST /api/fleet/orbit/windows_mdm_enroll_error`. |
| [windows-lock.md](windows-lock.md) | `POST /hosts/{id}/lock` locks Windows hosts on Fleet Free with BitLocker: forced recovery and a restart, with an optional message on the recovery screen; refused without a recovery key Fleet can decrypt and finds on the drive, and for a second concurrent lock; a startup task on the PC and the unlock script Fleet queues when the PC checks in restore the TPM protector; only Fleet's own scripts in OpenFrame mode; `completed_lock`, `failed_lock` and `failed_unlock` activities. |
| [macos-lock.md](macos-lock.md) | `POST /hosts/{id}/lock` and `/unlock` on Fleet Free for Macs: Apple's `DeviceLock` with a message; refused for a personal enrollment, an Apple silicon Mac before macOS 11.5 and a hardware UUID that doesn't identify one Mac; the unlock PIN is given out only by `/unlock`, recorded each time as `read_host_unlock_pin`; `completed_lock`, `failed_lock` and `unlocked_host` activities. |
| [macos-wipe.md](macos-wipe.md) | `POST /hosts/{id}/wipe` on Fleet Free for Macs: Apple's `EraseDevice`; refused for a personal enrollment and a hardware UUID that doesn't identify one Mac, checked again before it is sent; `completed_wipe` and `failed_wipe` activities, the latter also for a wipe (and `failed_lock` for a lock) lost with the Mac's MDM enrollment. |
| [macos-enrollment.md](macos-enrollment.md) | Shared mode: the enrollment page, OTA profile, enrollment profile and certificate renewal of an Apple device use its tenant's public MDM address; `openframe_host_mdm` gets the MDM enrollment and last MDM check-in of every Mac; a device gets only its tenant's profiles. |
| [macos-disk-encryption.md](macos-disk-encryption.md) | FileVault required per Mac on Fleet Free, with the endpoints of windows-disk-encryption.md: one profile per tenant that only the required Macs get, the escrowed key kept for them, and its result in `openframe_host_disk_encryption`. |

## Agent-side (orbit / fleetd)

| Doc | Change |
|-----|--------|
| [agent-openframe-mode.md](agent-openframe-mode.md) | OpenFrame agent mode: gateway URL prefix, encrypted bearer-token pipeline (extract / decrypt / refresh), custom osqueryd, `orbit uuid` command. |
| [node-key-management.md](node-key-management.md) | Node-key enrollment and 401 re-enrollment. The fork keeps upstream's 401 streak on disk so the 45 s grace period spans orbit restarts; a crash-looping orbit re-enrolls instead of keeping a rejected key. |
| [agent-json-content-type.md](agent-json-content-type.md) | Orbit sets `Content-Type: application/json` on requests with a body (upstream sets none). Without it a WAF cannot JSON-parse the body — Cloud Armor flagged 100% of `/orbit/config` polls as SQLi. Unconditional, not gated on OpenFrame mode. |
| [agent-skip-setup-experience.md](agent-skip-setup-experience.md) | In openframe mode orbit never calls the Premium-only `setup_experience/init` + `/status` endpoints (openframe mode implies `--disable-setup-experience`). In any mode a not-enabled (402) `init` no longer leaves the status poller registered (upstream bug; it 402s every config cycle until restart — the 2026-09-05 prod storm). |
| [agent-host-info-diagnostics.md](agent-host-info-diagnostics.md) | The startup host-info error (`get UUID: invalid number of rows from system info query: N`) carries osqueryd's stderr, and on Windows with zero rows names WMI as the cause. Upstream reports only the row count, so a broken-WMI host could not be diagnosed from logs. Unconditional, not gated on OpenFrame mode. |
| [agent-verify-server-tls.md](agent-verify-server-tls.md) | In openframe mode orbit ignores `--insecure` (stored in every device's launch arguments since install) unless `ORBIT_OPENFRAME_ALLOW_INSECURE` is set, and passes osqueryd a CA bundle (`--fleet-certificate`, else the embedded `certs.pem` plus the roots the OS trusts) through `--tls_server_certs`. A daily check and a refresh script keep the embedded bundle current with Mozilla's root store. |
| [agent-windows-mdm-retry.md](agent-windows-mdm-retry.md) | A failed Windows MDM enroll, unenroll or migrate is retried after a growing, random wait of up to an hour instead of at every 30-second config poll (upstream bug). |
| [agent-options.md](agent-options.md) | Keeps Fleet agent options (`distributed_interval: 10` et al.): skips upstream's setup-time starter-library apply in OpenFrame mode (it nulls the options setup just wrote) and seeds shared-mode tenants with the full new-install defaults. |
| [agent-inventory-waf-shape.md](agent-inventory-waf-shape.md) | The `certificates_darwin`/`certificates_windows` detail queries hex-encode their distinguished-name columns; the ingest decodes them. Raw X.509 DNs are `/`+`=` dense and trip CRS 942431/942432 on every inventory write. Server-side only — no agent upgrade. |

## Database migrations

| Doc | Change |
|-----|--------|
| [migrations.md](migrations.md) | Separate goose client for OpenFrame migrations (`migration_status_openframe`), **and** the in-place rewrite of ~475 upstream migrations to be idempotent. |

## Infrastructure

| Doc | Change |
|-----|--------|
| [helm-chart.md](helm-chart.md) | Fork-owned Helm chart: externalized config (ConfigMaps/Secrets), OpenFrame mode, Redis prefix wiring, restructured migration job. |
| [ci-cd-release-pipeline.md](ci-cd-release-pipeline.md) | Release pipeline, macOS/Windows code signing, GHCR publishing, automated upstream sync. |

## Developer setup

| Doc | Change |
|-----|--------|
| [local-setup.md](local-setup.md) | Build and run Fleet locally in OpenFrame mode. |
| [test_host_assignments.md](test_host_assignments.md) | The `openframe/scripts/test_host_assignments.sh` end-to-end test. |

## Map of fork code surface

New OpenFrame-only code lives in:

- [`server/service/openframe/`](../../server/service/openframe/) — agent token-auth pipeline
- [`server/datastore/mysql/migrations/openframe/`](../../server/datastore/mysql/migrations/openframe/) — OpenFrame migrations
- [`server/datastore/redis/keyprefix.go`](../../server/datastore/redis/keyprefix.go) — Redis prefix wrapper
- [`server/fleet/openframe.go`](../../server/fleet/openframe.go) — the `IsOpenframeMode()` gate
- [`openframe/`](../) — these docs and `scripts/`

Existing Fleet files are also modified (host assignment service/datastore code,
`orbit/cmd/orbit/orbit.go`, `server/service/orbit_client.go`, `cmd/fleet/serve.go`,
`server/config/config.go`, the Helm chart, and the upstream migrations). Each
doc's **Files changed** and **Rebase notes** sections list the specifics.
