# Fork File Manifest — what diverges from upstream Fleet

A path-level inventory of everything this fork **creates, modifies, and deletes**
relative to upstream [`fleetdm/fleet`](https://github.com/fleetdm/fleet). Use it as
the index for "what did the fork touch"; the per-feature docs in this directory
explain *why*.

## How this was computed (and its limits)

The fork does **not** clean-merge upstream — it periodically squash-rebases
upstream code into its own commits (e.g. `CI to build Fleet` re-imported entire
upstream trees in one commit). So there is no single upstream commit to diff
against, and a raw `git diff upstream/main HEAD` is dominated by the ~8,200
upstream commits the fork has not pulled.

This manifest is therefore built by:

1. Taking the files touched by the **genuine fork commits** (`upstream/main..HEAD`,
   non-merge), **excluding** the squashed re-sync commit `01a6bb8a63` (4,837 files
   of pure upstream churn).
2. Classifying each path by whether it exists in the fork tree vs. the upstream
   universe (current `upstream/main` ∪ the fork's base-era tags `v4.81.2` /
   `v4.80.0`).

**Baseline:** the fork tracks Fleet **~v4.81.2** (`charts/fleet/Chart.yaml`
`appVersion`). **As of** fork commit `cb06c5d367`.

> Caveat: a handful of files dated between upstream releases (e.g. two
> `migrations/tables/2025122*_*.go`) were added by upstream, inherited by the
> fork, and later renamed upstream — they are counted under *modified migrations*,
> not fork creations.

## Summary

| Class | Files | Where |
|-------|------:|-------|
| **Created** | ~30 | `openframe/`, `server/service/openframe/`, `migrations/openframe/`, `redis/keyprefix.go`, fork CI, 4 chart templates |
| **Modified** | ~516 | 473 upstream migrations made idempotent + ~43 server/orbit/chart/CI files |
| **Deleted** | ~84 | entirely under `.github/` (upstream CI/CD, issue templates, scripts) |

**No top-level directory was deleted.** The fork keeps all of upstream's
`website/`, `ee/`, `frontend/`, `articles/`, `android/`, etc. Deletions are
confined to `.github/`. New directories are purely additive.

## Directory-level view

| Directory | Status | Notes |
|-----------|--------|-------|
| `openframe/` | **created** | Fork docs (`docs/`) + scripts (`scripts/`). Net-new top-level dir. |
| `server/service/openframe/` | **created** | Agent token-auth pipeline (4 files). |
| `server/datastore/mysql/migrations/openframe/` | **created** | Separate goose migration pipeline (3 files). |
| `.github/steps/` | **created** | macOS/Windows signing composite actions. |
| `server/datastore/mysql/migrations/tables/` + `…/data/` | **modified (bulk)** | 473 upstream migrations rewritten idempotent. |
| `charts/fleet/` | **modified + created files** | Fork-owned chart; 4 new templates (`configmap.yaml`, `secret.yaml`, `vulnprocessing/pvc.yaml`, `vulnprocessing/bind-job.yaml`), 8 modified; vuln-processing templates live under `templates/vulnprocessing/`. |
| `server/fleet/`, `server/datastore/`, `server/service/`, `server/mock/`, `cmd/fleet/` | **modified** | Host-assignment, Redis-prefix, TTL-cleanup, osquery-id features. |
| `orbit/cmd/orbit/`, `orbit/pkg/osquery/` | **modified** | Agent OpenFrame mode. |
| `.github/workflows/`, `.github/ISSUE_TEMPLATE/`, `.github/scripts/`, `.github/actions/` | **mostly deleted** | Upstream CI/community automation stripped; replaced by the fork's lean pipeline. |

## Created

### New directories / fork-only code

```
openframe/                                         # net-new top-level dir
├── docs/                                           # this documentation set
└── scripts/
    └── test_host_assignments.sh

server/service/openframe/                           # agent token-auth pipeline
├── openframe-encryption-service.go
├── openframe-token-extractor.go
├── openframe_authorization_manager.go
└── openframe_token_refresher.go

server/datastore/mysql/migrations/openframe/        # separate goose client
├── migration.go
├── 20260301000001_AddPolicyHostsJoinTable.go
├── 20260301000002_AddQueryHostsJoinTable.go
├── 20260818000001_AddPoliciesOpenframeManagedColumn.go   # policies.openframe_managed
├── 20260818000002_AddQueriesOpenframeManagedColumn.go    # queries.openframe_managed
└── 20260831000001_SeedGlobalAppConfigRow.go              # instance app_config row (id=1)

server/datastore/redis/keyprefix.go                 # per-tenant Redis prefix
server/fleet/openframe.go                           # IsOpenframeMode() gate
server/fleet/openframe_instance_settings.go         # shared mode: instance MDM address, org name and Windows MDM flag from env; instance-config marker
server/fleet/openframe_instance_settings_test.go
server/mdm/android/service/pubsub_openframe.go      # shared mode: Android enrollment keeps the enroll secret's team, re-creates another tenant's host
server/mdm/android/service/pubsub_openframe_test.go
server/datastore/mysql/android_openframe_test.go
server/datastore/mysql/apple_ota_openframe.go       # shared mode: refuse an Apple OTA enrollment while another tenant holds the device
server/datastore/mysql/apple_ota_openframe_test.go
server/datastore/mysql/windows_mdm_openframe_test.go
server/datastore/mysql/openframe_windows_wstep.go   # shared mode: each tenant's Windows MDM WSTEP pair, generated with its first enrollment, its key wrapped with Cloud KMS
server/datastore/mysql/openframe_windows_wstep_test.go
server/datastore/mysql/migrations/openframe/20261229000001_AddWindowsWSTEPTable.go # openframe_windows_wstep, one pair per tenant team
server/config/openframe_tenant_kms_key.go           # openframe.tenant_kms_key and its check
server/config/openframe_tenant_kms_key_test.go
server/mdm/microsoft/openframe_wstep.go             # the WSTEP CA a tenant gets
server/datastore/mysql/openframe_windows_mdm.go     # shared mode: a Windows MDM enrollment's tenant, re-enrollment and host link within it
server/datastore/mysql/openframe_windows_mdm_test.go
cmd/fleet/openframe_windows_wstep.go                # shared mode: boot refuses a configured WSTEP pair or a missing Cloud KMS key; sets up the KMS client
cmd/fleet/openframe_windows_wstep_test.go
server/fleet/openframe_windows_mdm.go               # the tenant's mdm.windows_server_url check
server/fleet/openframe_windows_mdm_test.go
server/service/openframe_windows_mdm.go             # shared mode: Windows MDM URLs and WSTEP pair from the device's tenant
server/service/openframe_windows_mdm_test.go
server/service/osquery_utils/queries_openframe_windows_mdm.go # shared mode: a Windows MDM enrollment is linked only to a host of its tenant
server/service/hosts_openframe_test.go              # shared mode: a host deleted through the API drops its Windows MDM enrollment, within its tenant
server/datastore/mysql/migrations/openframe/20261127000001_AddTeamIdToMdmWindowsEnrollments.go # mdm_windows_enrollments.team_id
server/fleet/openframe_windows_wipe.go              # a queued wipe and its host; the completed_wipe activity
server/service/openframe_distributed_write.go       # distributed/write concurrency cap and detached ingestion context
server/service/openframe_distributed_write_test.go
server/service/openframe_distributed_read.go        # queries count as sent only once the read is answered
server/service/openframe_distributed_read_test.go
server/datastore/mysqlredis/openframe_host_cache_writes.go # label and policy saves drop the cached host
server/datastore/mysqlredis/openframe_host_cache_writes_test.go
server/service/openframe_windows_wipe.go            # Windows branch of the Free WipeHost: config check, the RemoteWipe command, completed_wipe, cancelled wipes
server/service/openframe_windows_wipe_test.go
server/datastore/mysql/openframe_windows_wipe.go    # a wipe is queued once and only for one device, checked again before it is sent, kept over an agent re-enrollment
server/datastore/mysql/openframe_windows_wipe_test.go
server/datastore/mysql/migrations/openframe/20261202000001_AddWindowsProfileAssignments.go # explicit Windows profile hosts and tenant/host status columns
server/datastore/mysql/migrations/openframe/20261203000001_AddWindowsProfileAssignmentGeneration.go # reject stale assignment writes and keep used profile UUIDs
server/datastore/mysql/openframe_windows_profiles.go # tenant-owned profile assignments, status and reconcile writes
server/datastore/mysql/openframe_windows_profiles_test.go
server/service/openframe_windows_profiles.go        # tenant-pinned Free Windows profile routes and eligible host count
server/service/openframe_windows_profiles_test.go
orbit/cmd/orbit/openframe_identifier_test.go        # `orbit uuid` identifier-file tests
orbit/cmd/orbit/tls_openframe.go                    # openframe mode: drop a stored --insecure, CA bundle for osqueryd
orbit/cmd/orbit/tls_openframe_windows.go            # osqueryd CA bundle: candidate roots from the Windows ROOT store
orbit/cmd/orbit/tls_openframe_darwin.go             # osqueryd CA bundle: candidate roots from the macOS System keychain, kept by the admin trust settings
orbit/cmd/orbit/tls_openframe_stub.go               # osqueryd CA bundle: no OS roots on other platforms
orbit/cmd/orbit/tls_openframe_test.go
orbit/cmd/orbit/tls_openframe_darwin_test.go
orbit/cmd/orbit/openframe_certs.pem                 # copy of orbit/pkg/packaging/certs.pem (a test keeps them equal)
orbit/pkg/osquery/openframe_command.go              # osqueryd command without --openframe-secret, for logging
orbit/pkg/osquery/openframe_command_test.go
```

### New CI / packaging files

```
.github/steps/sign-macos-package/action.yml
.github/steps/sign-windows-package/action.yml
.github/workflows/release.yml
.github/workflows/test.yml
.github/workflows/changes.yaml
.github/workflows/sync-upstream.yml
.github/workflows/ca-bundle.yml                     # daily + pre-release check that the osqueryd CA bundle is current
openframe/scripts/check-ca-bundle.sh                # compares the CA bundle with Mozilla's root store
openframe/scripts/update-ca-bundle.sh               # refreshes both CA bundle copies from upstream's orbit/pkg/cabundle
charts/fleet/templates/configmap.yaml
charts/fleet/templates/secret.yaml
charts/fleet/templates/vulnprocessing/bind-job.yaml
charts/fleet/templates/vulnprocessing/pvc.yaml
```

### Documentation (`openframe/docs/`)

All fork documentation lives here (the `docs/node-key-management.md` that upstream
never had was relocated into this directory):

```
README.md                       agent-openframe-mode.md
architecture-host-assignments.md  api-host-assignments.md
api-expose-osquery-host-id.md   query-results-ttl-cleanup.md
redis-key-prefix.md             migrations.md
helm-chart.md                   ci-cd-release-pipeline.md
node-key-management.md          local-setup.md
test_host_assignments.md        fork-file-manifest.md   (this file)
```

## Modified

### Upstream migrations made idempotent (~473 files)

Every file under `server/datastore/mysql/migrations/tables/` and
`server/datastore/mysql/migrations/data/` that contained `CREATE TABLE`,
`INSERT`, or `DROP TABLE` was rewritten with `IF NOT EXISTS` / `INSERT IGNORE` /
`IF EXISTS` and tagged `// Idempotent migration.`. See
[migrations.md](migrations.md). This is the largest single category by file count
and the heaviest standing rebase cost.

### Server / agent feature code (~43 files)

| Area | Files |
|------|-------|
| Host assignments | `server/fleet/{policies,queries,hosts,datastore,service}.go`, `server/datastore/mysql/{policies,queries,hosts}.go`, `server/service/{global_policies,queries,handler,labels_util}.go`, `server/mock/{datastore,datastore_mock}.go`, `server/mock/service/service_mock.go`, `server/datastore/mysql/mysql.go`, `cmd/fleet/prepare.go` |
| Managed queries / policies | flag: `server/fleet/{queries,policies}.go`, `server/service/{queries,global_policies,team_policies}.go`, `server/datastore/mysql/{queries,policies}.go`, `schema.sql`; queries listing opt-in (`include_openframe_managed`): `server/fleet/{app,api_queries,service}.go`, `server/service/{global_schedule,team_schedule,queries_test}.go`, `server/mock/service/service_mock.go`; tests: `server/datastore/mysql/{queries,policies}_openframe_managed_test.go` — see [managed-queries.md](managed-queries.md), [managed-policies.md](managed-policies.md) |
| osquery host id | `server/fleet/hosts.go` |
| Software Windows details | `server/fleet/{software,software_installer,datastore,openframe_software_windows_details}.go`, `server/datastore/mysql/{software,software_titles,hosts,openframe_host_software_windows_details}.go`, `migrations/openframe/20261105000001_AddHostSoftwareWindowsDetailsTable.go`, `schema.sql`, `server/service/osquery.go`, `server/service/osquery_utils/{queries,queries_openframe_software_windows_details}.go`, `server/mock/datastore_mock.go`; tests: `server/datastore/mysql/openframe_host_software_windows_details_test.go`, `server/service/osquery_openframe_software_windows_details_test.go`, `server/service/osquery_utils/{queries_test,queries_openframe_software_windows_details_test}.go` — see [software-windows-details.md](software-windows-details.md) |
| Winget packages (`openframe/docs/winget-packages.md`) | `server/service/{osquery,osquery_openframe_winget_details}.go`, `server/datastore/mysql/{software,openframe_host_software_windows_details}.go`, `migrations/openframe/20261111000001_AddHostSoftwareWindowsDetailsWingetId.go`, `schema.sql`, `server/fleet/openframe_software_windows_details.go`, `server/service/osquery_utils/queries_openframe_software_windows_details.go`, `server/service/osquery_utils/{queries,queries_openframe_winget_packages}.go`, `server/vulnerabilities/nvd/{cpe,cpe_openframe_winget_packages}.go`; tests: `server/vulnerabilities/nvd/cpe_openframe_winget_packages_test.go`, `server/datastore/mysql/openframe_host_software_windows_details_test.go`, `server/service/osquery_utils/queries_openframe_software_windows_details_test.go`, `server/service/{osquery_test,osquery_openframe_winget_packages_test}.go`, `server/service/osquery_utils/{queries_test,queries_openframe_winget_packages_test}.go` |
| Homebrew casks (`openframe/docs/homebrew-casks.md`) | `server/service/osquery.go`, `server/service/osquery_utils/{queries,queries_openframe_homebrew_casks}.go`, `server/vulnerabilities/nvd/cpe_openframe_winget_packages.go`; tests: `server/service/osquery_utils/{queries_test,queries_openframe_homebrew_casks_test}.go`, `server/service/osquery_openframe_homebrew_casks_test.go`, `server/vulnerabilities/nvd/cpe_openframe_winget_packages_test.go` |
| Query-results TTL cleanup | `server/config/config.go`, `server/fleet/{cron_schedules,datastore}.go`, `server/datastore/mysql/query_results.go`, `cmd/fleet/{cron,serve}.go` |
| Kafka log plugin (`openframe/docs/kafka-result-log.md`) | new: `server/logging/kafka.go`; modified: `server/logging/logging.go`, `server/config/config.go`, `cmd/fleet/logging.go`, `server/service/service_appconfig.go`, `server/fleet/app.go`, `charts/fleet/templates/deployment.yaml`, `charts/fleet/values.yaml`, `go.mod`, `go.sum`; tests: `server/logging/kafka_test.go`, `server/service/service_appconfig_kafka_test.go` |
| distributed/write back-pressure | `server/service/{osquery,service,openframe_distributed_write,openframe_distributed_read}.go`, `server/datastore/mysqlredis/openframe_host_cache_writes.go`, `server/config/config.go`, `changes/54721-detail-resend-backoff` (upstream); tests: `server/service/{osquery_test,openframe_distributed_write_test,openframe_distributed_read_test}.go`, `server/datastore/mysqlredis/openframe_host_cache_writes_test.go`, `server/config/config_openframe_test.go` — see [distributed-write-backpressure.md](distributed-write-backpressure.md) |
| Redis key prefix | `server/datastore/redis/redis.go`, `server/config/config.go`, `cmd/fleet/serve.go` |
| Server private key through Cloud KMS | `server/config/{config,openframe_private_key_kms}.go`, `cmd/fleet/{serve,openframe_private_key_kms}.go`, `server/datastore/mysql/openframe_server_private_key.go`, `migrations/openframe/{20261116000001_AddServerPrivateKeyTable,20261220000001_AddServerPrivateKeyWrapsTable}.go`, `schema.sql`; tests: `server/config/openframe_private_key_kms_test.go`, `cmd/fleet/openframe_private_key_kms_test.go`, `server/datastore/mysql/openframe_server_private_key_test.go`, `migrations/openframe/migration_test.go` — see [server-private-key-kms.md](server-private-key-kms.md) |
| Enrollment by OpenFrame machine id | agent: `orbit/cmd/orbit/{orbit,enroll_identifier_openframe}.go`, `client/{orbit_client,orbit_identifier_openframe}.go`; server: `server/datastore/mysql/{hosts,openframe,apple_mdm}.go`, `server/datastore/mysql/migrations/openframe/20261123000002_AddHostEnrollOwnersTable.go`, `server/datastore/mysql/schema.sql`, `server/fleet/{api_orbit,orbit,osquery,capabilities,openframe,datastore}.go`, `server/mock/datastore_mock.go`, `server/service/{orbit,osquery}.go`, `server/service/osquery_utils/queries.go`, `cmd/fleet/serve.go`; tests: `server/datastore/mysql/hosts_machine_identity_openframe_test.go`, `orbit/cmd/orbit/enroll_identifier_openframe_test.go`, `client/orbit_identifier_openframe_test.go`, `server/service/osquery_utils/queries_openframe_mdm_link_test.go`, `server/fleet/{openframe,openframe_mode_context}_test.go` — see [enroll-machine-identity.md](enroll-machine-identity.md) |
| Wider `software_cve.id` (shared database burns INT ids: one vulnerability cron per tenant cluster) | `migrations/openframe/20261123000001_WidenSoftwareCveId.go`; tests: `server/datastore/mysql/migrations_openframe_test.go`, `migrations/openframe/migration_test.go` |
| Agent OpenFrame mode | `orbit/cmd/orbit/orbit.go`, `orbit/cmd/orbit/openframe_identifier_test.go`, `orbit/pkg/constant/constant.go`, `orbit/pkg/osquery/osquery.go`, `orbit/pkg/osquery/openframe_command.go`, `orbit/pkg/osquery/openframe_command_test.go`, `client/orbit_client.go`, `server/fleet/api_orbit.go`, `server/fleet/orbit.go`, `server/service/orbit.go`, `server/service/orbit_client.go`, `server/service/base_client.go` |
| Shared-mode MDM | instance-wide MDM flags: `server/fleet/openframe.go`, `server/datastore/mysql/app_configs.go`, `server/service/mdm.go`; instance settings and instance-config reads: `cmd/fleet/serve.go`, `server/datastore/cached_mysql/cached_mysql.go`, `server/mdm/android/service/service.go`; enrollment routes: `server/service/openframe_middleware.go`; Android enrollment: `server/mdm/android/service/pubsub.go`; tenant change: `server/datastore/mysql/{hosts,openframe}.go`; Windows MDM enrollment dropped with a host deleted through the API: `server/service/hosts.go`, `server/fleet/openframe.go`, `server/datastore/mysql/{hosts,openframe_windows_mdm}.go`; Apple OTA: `server/datastore/mysql/apple_mdm.go`; Windows profile cleanup: `server/datastore/mysql/mdm.go`; per-tenant Windows MDM: `server/fleet/{app,datastore,microsoft_mdm,openframe_windows_mdm}.go`, `server/service/{openframe_windows_mdm,orbit,microsoft_mdm,hosts,appconfig,service,openframe_middleware}.go`, `server/service/osquery_utils/{queries,queries_openframe_windows_mdm}.go`, `{cmd/fleet,server/datastore/mysql}/openframe_windows_wstep.go`, `server/config/{config,openframe_tenant_kms_key}.go`, `cmd/fleet/openframe_private_key_kms.go`, `server/datastore/mysql/{mysql,openframe_server_private_key}.go`, `schema.sql`, `server/datastore/mysql/{microsoft_mdm,microsoft_mdm_batched,apple_mdm,openframe_windows_mdm}.go`, `migrations/openframe/{20261127000001_AddTeamIdToMdmWindowsEnrollments,20261229000001_AddWindowsWSTEPTable}.go`, `server/mdm/microsoft/openframe_wstep.go`, `server/mock/datastore_mock.go`; tests: `server/datastore/mysql/{app_configs,android,apple_ota,windows_mdm}_openframe_test.go`, `server/datastore/mysql/openframe_windows_{wstep,mdm}_test.go`, `server/service/{openframe_middleware,openframe_windows_mdm,hosts_openframe}_test.go`, `server/service/osquery_utils/queries_openframe_mdm_link_test.go`, `migrations/openframe/migration_test.go`, `server/fleet/openframe_windows_mdm_test.go`, `cmd/fleet/openframe_windows_wstep_test.go`, `server/config/openframe_tenant_kms_key_test.go`, `server/datastore/mysql/migrations_openframe_test.go`, `server/mdm/android/service/pubsub_openframe_test.go` — see [mysql-multitenancy-feature.md](mysql-multitenancy-feature.md) |
| Windows wipe (`openframe/docs/windows-wipe.md`) | `server/service/{scripts,mdm,microsoft_mdm,openframe_windows_mdm,openframe_windows_wipe}.go`, `server/fleet/{datastore,microsoft_mdm,openframe_windows_wipe}.go`, `server/mock/datastore_mock.go`, `server/datastore/mysql/{microsoft_mdm,hosts,openframe_windows_wipe}.go`; tests: `server/service/openframe_windows_wipe_test.go`, `server/datastore/mysql/openframe_windows_wipe_test.go` |
| Windows profile assignments | `server/service/{handler,mdm,microsoft_mdm,openframe_windows_profiles}.go`, `server/fleet/{datastore,service,microsoft_mdm,windows_mdm}.go`, `server/datastore/mysql/{hosts,microsoft_mdm,microsoft_mdm_batched,openframe_windows_profiles}.go`, `server/mdm/microsoft/reconcile.go`, `server/mock/{datastore_mock,service/service_mock}.go`, `migrations/openframe/20261202000001_AddWindowsProfileAssignments.go`; tests: `server/{service,datastore/mysql}/openframe_windows_profiles_test.go`, `server/mdm/microsoft/reconcile_test.go` — see [windows-profile-assignment.md](windows-profile-assignment.md). |
| Windows disk encryption (`openframe/docs/windows-disk-encryption.md`) | `server/service/{orbit,hosts,handler,openframe_windows_disk_encryption}.go`, `server/fleet/{datastore,service,hosts,orbit,api_orbit,openframe_windows_disk_encryption}.go`, `server/mock/datastore_mock.go`, `server/mock/service/service_mock.go`, `server/datastore/mysql/{apple_mdm,disk_encryption,hosts,microsoft_mdm,openframe_windows_disk_encryption}.go`, `migrations/openframe/{20261201000001_AddHostDiskEncryptionTable,20261212000001_AddDiskEncryptionGeneration,20261213000001_AddDiskEncryptionKeyProtectorID}.go`, `schema.sql`, `client/orbit_client.go`, `orbit/pkg/update/notifications.go`, `orbit/pkg/bitlocker/bitlocker_management_windows.go`, `orbit/pkg/bitlocker/openframe_key_protector_id_{windows,notwindows}.go`, `orbit/pkg/bitlocker/openframe_created_key_protector.go`, `orbit/pkg/bitlocker/openframe_protection{,_windows,_notwindows}.go`, `orbit/pkg/update/openframe_bitlocker_protection.go`; tests: `server/service/openframe_windows_disk_encryption_test.go`, `server/service/openframe_windows_disk_encryption_key_id_test.go`, `server/fleet/openframe_windows_disk_encryption_test.go`, `server/datastore/mysql/openframe_windows_disk_encryption_test.go`, `server/datastore/mysql/hosts_test.go`, `server/datastore/mysql/migrations_openframe_test.go`, `migrations/openframe/migration_test.go`, `orbit/pkg/update/openframe_bitlocker_key_id_test.go`, `orbit/pkg/update/openframe_bitlocker_protection_test.go`, `orbit/pkg/bitlocker/openframe_protection_test.go`, `orbit/pkg/bitlocker/openframe_created_key_protector_test.go` |
| Windows host MDM facts (`openframe/docs/windows-host-mdm.md`) | `server/service/{handler,microsoft_mdm,openframe_windows_host_mdm}.go`, `server/service/osquery_utils/{queries,openframe_windows_host_mdm}.go`, `server/fleet/{datastore,service,openframe_windows_host_mdm}.go`, `server/mock/datastore_mock.go`, `server/mock/service/service_mock.go`, `server/datastore/mysql/{hosts,openframe_windows_host_mdm}.go`, `migrations/openframe/20261215000001_AddHostMDMTable.go`, `schema.sql`, `client/orbit_client.go`, `orbit/pkg/update/{notifications,openframe_windows_mdm_enroll_error}.go`; tests: `server/datastore/mysql/openframe_windows_host_mdm_test.go`, `server/datastore/mysql/migrations_openframe_test.go`, `migrations/openframe/migration_test.go`, `server/service/openframe_windows_host_mdm_test.go`, `server/service/microsoft_mdm_test.go`, `server/service/osquery_utils/{queries,openframe_windows_host_mdm}_test.go`, `orbit/pkg/update/openframe_windows_mdm_enroll_error_test.go`, `server/fleet/openframe_windows_host_mdm_test.go`, `client/orbit_client_windows_mdm_enroll_error_openframe_test.go`, `server/datastore/mysql/hosts_test.go` |
| Windows lock (`openframe/docs/windows-lock.md`) | `server/service/{scripts,orbit,osquery,openframe_windows_lock}.go`, `server/fleet/{api_scripts,datastore,service,openframe_windows_lock}.go`, `server/mock/datastore_mock.go`, `server/mock/service/service_mock.go`, `server/datastore/mysql/{scripts,openframe_windows_lock}.go`; tests: `server/service/openframe_windows_lock_test.go`, `server/datastore/mysql/openframe_windows_lock_test.go`, `server/fleet/openframe_windows_lock_test.go` |
| Mac lock (`openframe/docs/macos-lock.md`) | `server/service/{scripts,mdm,apple_mdm,openframe_macos_lock}.go`, `server/fleet/{datastore,service,openframe_macos_lock}.go`, `server/mdm/apple/openframe_device_lock.go`, `server/mock/datastore_mock.go`, `server/mock/service/service_mock.go`, `server/datastore/mysql/openframe_macos_lock.go`; tests: `server/service/openframe_macos_lock_test.go`, `server/fleet/openframe_macos_lock_test.go`, `server/mdm/apple/openframe_device_lock_test.go`, `server/datastore/mysql/openframe_macos_lock_test.go` |
| Mac wipe (`openframe/docs/macos-wipe.md`) | `server/service/{scripts,apple_mdm,handler,openframe_macos_wipe}.go`, `server/fleet/{datastore,openframe_macos_wipe}.go`, `server/mdm/apple/openframe_device_wipe.go`, `server/mock/datastore_mock.go`, `server/datastore/mysql/{nanomdm_storage,openframe_macos_lock,openframe_macos_wipe,openframe_windows_wipe}.go`; tests: `server/{service,fleet}/openframe_macos_wipe_test.go`, `server/mdm/apple/openframe_device_wipe_test.go`, `server/datastore/mysql/openframe_macos_wipe_test.go` |
| Mac enrollment (`openframe/docs/macos-enrollment.md`) | `server/service/{apple_mdm,frontend,openframe_macos_enrollment}.go`, `server/service/osquery_utils/{queries,openframe_macos_enrollment}.go`, `server/fleet/datastore.go`, `server/mock/datastore_mock.go`, `server/datastore/mysql/{apple_mdm,apple_mdm_batched,openframe_macos_enrollment}.go`; tests: `server/service/openframe_macos_enrollment_test.go`, `server/service/osquery_utils/openframe_macos_enrollment_test.go`, `server/datastore/mysql/openframe_macos_enrollment_test.go` |
| Mac disk encryption (`openframe/docs/macos-disk-encryption.md`) | `cmd/fleet/cron.go`, `server/service/{apple_mdm_batched,openframe_macos_disk_encryption,openframe_windows_disk_encryption}.go`, `server/service/osquery_utils/{disk_encryption_helpers,openframe_macos_disk_encryption}.go`, `server/mdm/apple/mobileconfig/openframe_filevault.go`, `server/fleet/datastore.go`, `server/mock/datastore_mock.go`, `server/datastore/mysql/{apple_mdm_batched,disk_encryption,mdm_label_memberships,openframe_macos_disk_encryption,openframe_windows_disk_encryption}.go`; tests: `server/service/openframe_macos_disk_encryption_test.go`, `server/service/osquery_utils/openframe_macos_disk_encryption_test.go`, `server/datastore/mysql/openframe_macos_disk_encryption_test.go` |
| Agent options kept | `cmd/fleet/serve.go` (starter-library skip under multitenancy), `server/fleet/openframe.go` (trimmed seed/fallback defaults), `server/datastore/mysql/teams_openframe_test.go`, `server/fleet/openframe_test.go` |
| Agent JSON content-type | `client/orbit_client.go`, `client/device_client.go`, `orbit/cmd/fetch_cert/main.go`, `client/orbit_client_content_type_test.go` |
| Orbit 401 streak across restarts | `client/orbit_client.go`, `client/orbit_reenroll_openframe.go`; tests: `client/orbit_reenroll_openframe_test.go` — see [node-key-management.md](node-key-management.md) |
| Agent skip setup experience | `orbit/cmd/orbit/orbit.go`, `orbit/pkg/setup_experience/setup_experience.go`, `orbit/cmd/orbit/setup_experience_openframe_test.go`, `orbit/pkg/setup_experience/setup_experience_openframe_test.go` |
| Agent host-info diagnostics | `orbit/cmd/orbit/orbit.go`, `orbit/cmd/orbit/host_info_openframe.go`, `orbit/cmd/orbit/host_info_openframe_test.go` |
| Agent verifies server TLS | `orbit/cmd/orbit/orbit.go`, `orbit/cmd/orbit/tls_openframe.go`, `orbit/cmd/orbit/tls_openframe_{windows,darwin,stub}.go`, `orbit/cmd/orbit/openframe_certs.pem`, `orbit/pkg/packaging/certs.pem` (refreshed by `openframe/scripts/update-ca-bundle.sh`, checked by `openframe/scripts/check-ca-bundle.sh` and `.github/workflows/ca-bundle.yml`); tests: `orbit/cmd/orbit/tls_openframe_test.go`, `orbit/cmd/orbit/tls_openframe_darwin_test.go` — see [agent-verify-server-tls.md](agent-verify-server-tls.md) |
| Agent Windows MDM retries (`openframe/docs/agent-windows-mdm-retry.md`) | `orbit/pkg/update/{notifications,openframe_windows_mdm_retry}.go`; tests: `orbit/pkg/update/openframe_windows_mdm_{retry,enroll_error}_test.go` |
| macOS profiles test | `orbit/pkg/profiles/profiles_darwin_test.go`: the invalid output case expects the plist decoder's error instead of `io.EOF` |
| Build / meta | `go.mod`, `go.sum`, `.gitignore`, `README.md`, `.github/pull_request_template.md`, `server/archtest/*` |

### Helm chart (~9 files)

`charts/fleet/values.yaml`, `Chart.yaml`, and templates
`deployment.yaml`, `job-migration.yaml`, `vulnprocessing/cronjob.yaml`,
`_helpers.tpl`, `rbac.yaml`, `sa.yaml` (+ `charts/example-tuf-skaffold.yaml`).
See [helm-chart.md](helm-chart.md).

## Deleted (~84 files, all under `.github/`)

The fork removed upstream Fleet's heavy CI/CD and community automation, which it
does not run, and replaced it with the lean pipeline in
[ci-cd-release-pipeline.md](ci-cd-release-pipeline.md).

| Group | Count | Examples |
|-------|------:|----------|
| `.github/workflows/` | 65 | `build-binaries.yaml`, `build-orbit.yaml`, `goreleaser-fleet.yaml`, `release-fleetd-base.yml`, `deploy-fleet-website.yml`, `dogfood-*.yml`, `fleetd-tuf.yml`, `test-go.yaml`, `test-js.yml`, `scorecards-analysis.yml`, `trivy-scan.yml`, `codeql-analysis.yml`, … |
| `.github/ISSUE_TEMPLATE/` | 11 | all upstream issue/story/timebox templates |
| `.github/scripts/` | 6 | dogfood / infra helper scripts |
| `.github/actions/` | 1 | `r2-upload` |
| `.github/dependabot.yml` | 1 | upstream dependabot config |

> Some of these names (e.g. `code-sign-windows.yml`, `goreleaser-*`) overlap
> conceptually with the fork's own pipeline, but the fork's signing/release logic
> lives in the **new** files listed under *Created*, not these upstream ones.

## Reproducing this manifest

```bash
# genuine fork commits (exclude the squashed re-sync)
git log --no-merges --format=%H upstream/main..HEAD | grep -v 01a6bb8a63

# classify a path: present in fork but not in any upstream baseline => created
git cat-file -e HEAD:<path>          && echo in-fork
git cat-file -e upstream/main:<path> || git cat-file -e v4.81.2:<path> || echo upstream-only-absent
```

---

## Appendix: full file lists

Computed from the fork working tree vs the upstream baseline
(`upstream/main` ∪ `v4.81.2` ∪ `v4.80.0`). **Excludes**
`server/datastore/mysql/migrations/tables/` and
`server/datastore/mysql/migrations/data/` (the ~473 idempotent upstream migrations —
see [migrations.md](migrations.md)). Paths are repo-root-relative.

### Added (40)

```
.github/steps/sign-macos-package/action.yml
.github/steps/sign-windows-package/action.yml
.github/workflows/changes.yaml
.github/workflows/release.yml
.github/workflows/sync-upstream.yml
.github/workflows/test.yml
CLAUDE.md
charts/fleet/templates/configmap.yaml
charts/fleet/templates/secret.yaml
charts/fleet/templates/vulnprocessing/bind-job.yaml
charts/fleet/templates/vulnprocessing/pvc.yaml
openframe/docs/README.md
openframe/docs/agent-openframe-mode.md
openframe/docs/api-expose-osquery-host-id.md
openframe/docs/api-host-assignments.md
openframe/docs/architecture-host-assignments.md
openframe/docs/ci-cd-release-pipeline.md
openframe/docs/fork-file-manifest.md
openframe/docs/helm-chart.md
openframe/docs/local-setup.md
openframe/docs/migrations.md
openframe/docs/node-key-management.md
openframe/docs/query-results-ttl-cleanup.md
openframe/docs/redis-key-prefix.md
openframe/docs/test_host_assignments.md
openframe/docs/upstream-sync-conflict-resolution.md
openframe/scripts/test_host_assignments.sh
openframe/scripts/verify.sh
server/datastore/mysql/migrations/openframe/20260301000001_AddPolicyHostsJoinTable.go
server/datastore/mysql/migrations/openframe/20260301000002_AddQueryHostsJoinTable.go
server/datastore/mysql/migrations/openframe/20260722000001_AddTeamIdToCdcTables.go
server/datastore/mysql/migrations/openframe/migration.go
server/datastore/mysql/migrations_openframe_test.go
server/datastore/redis/keyprefix.go
server/datastore/redis/keyprefix_test.go
server/fleet/openframe.go
server/service/openframe/openframe-encryption-service.go
server/service/openframe/openframe-token-extractor.go
server/service/openframe/openframe_authorization_manager.go
server/service/openframe/openframe_token_refresher.go
```

### Modified (53)

```
.github/pull_request_template.md
.gitignore
Makefile
README.md
charts/example-tuf-skaffold.yaml
charts/fleet/Chart.yaml
charts/fleet/templates/_helpers.tpl
charts/fleet/templates/vulnprocessing/cronjob.yaml
charts/fleet/templates/deployment.yaml
charts/fleet/templates/job-migration.yaml
charts/fleet/templates/rbac.yaml
charts/fleet/templates/sa.yaml
charts/fleet/values.yaml
client/orbit_client.go
cmd/fleet/cron.go
cmd/fleet/prepare.go
cmd/fleet/serve.go
cmd/osquery-perf/agent.go
go.mod
go.sum
orbit/cmd/orbit/orbit.go
orbit/pkg/constant/constant.go
orbit/pkg/osquery/osquery.go
server/activity/internal/mysql/new_activity.go
server/archtest/README.md
server/archtest/test_files/dependency/dependency.go
server/config/config.go
server/datastore/mysql/hosts.go
server/datastore/mysql/mysql.go
server/datastore/mysql/policies.go
server/datastore/mysql/queries.go
server/datastore/mysql/query_results.go
server/datastore/redis/redis.go
server/fleet/api_orbit.go
server/fleet/api_queries.go
server/fleet/app.go
server/fleet/cron_schedules.go
server/fleet/datastore.go
server/fleet/hosts.go
server/fleet/orbit.go
server/fleet/policies.go
server/fleet/queries.go
server/fleet/service.go
server/mock/datastore.go
server/mock/datastore_mock.go
server/mock/service/service_mock.go
server/service/base_client.go
server/service/global_policies.go
server/service/global_schedule.go
server/service/handler.go
server/service/handler_test.go
server/service/labels_util.go
server/service/orbit.go
server/service/orbit_client.go
server/service/osquery_utils/queries.go
server/service/queries.go
server/service/team_schedule.go
server/vulnerabilities/nvd/cpe.go
```
