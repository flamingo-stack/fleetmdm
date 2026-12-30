# Fleet MySQL multi-tenancy (OpenFrame)

Single-document reference for the OpenFrame shared-database multi-tenancy feature in this fork.
It lets **one Fleet server + one shared MySQL serve many tenants**, where **tenant = Fleet team
(`team_id`)**, with row-level isolation enforced at the datastore. Everything is behind a master
flag; **with the flag off, Fleet behaves exactly as the fork did before this feature** (schema
change aside — see [Backward compatibility](#backward-compatibility)).

## The master flag

`FLEET_OPENFRAME_MULTI_TENANCY_ENABLED` (maps the platform property
`openframe.fleet.multi-tenancy.enabled`). Parsed once, cached. Three states:

| State | Meaning |
|---|---|
| **off** (default) | Pre-feature fork behavior. Every fence is inert; a stray `FLEET_OPENFRAME_TEAM_ID` does **not** pin the process. |
| **on + process pin** (`FLEET_OPENFRAME_TENANT_UUID`, or `FLEET_OPENFRAME_TEAM_ID`) | **Pinned mode** — one Fleet per tenant on the shared DB; the whole process is scoped to one team. |
| **on + no pin** | **Shared mode** — one Fleet per cluster; **every request is pinned individually** (X-Tenant-Id header / host team / enroll-secret team), fail-closed. |

`ValidateOpenframeMultitenancy()` (called in `cmd/fleet/serve.go`) refuses to boot only on a
`FLEET_OPENFRAME_TEAM_ID` that is set-but-unparsable (a typo must not silently change the mode).
Key API in `server/fleet/openframe.go`: `IsOpenframeMultitenancy()`, `IsOpenframeSharedMode()`,
`OpenframeTeamID(ctx)`, `NewOpenframeTeamContext(ctx, teamID)`, `SetOpenframeTeamID(teamID)`.

## Identity: the team pin and the UUID→team bridge

`OpenframeTeamID(ctx)` is the single source of the current tenant team, in precedence order:
1. **ctx value** — per-request pin (shared-mode middleware, agent pins, tests);
2. **process pin** — team resolved from `FLEET_OPENFRAME_TENANT_UUID` at startup;
3. **env fallback** — `FLEET_OPENFRAME_TEAM_ID` (inert unless the flag is on).
Returns `ok=false` when none yields a non-zero team; callers must then assume no tenant scope
(fences no-op).

**`EnsureOpenframeTeamID(ctx, tenantUUID)`** (`server/datastore/mysql/openframe.go`) bridges the
platform's UUID tenant identity to Fleet's integer `team_id`: it resolves-or-creates the team keyed
by `teams.openframe_tenant_uuid` (unique; race-safe via insert-lose-reselect). A **newly created
team is seeded, in the same transaction, with one random team-scoped enroll secret** (same default
as EE team creation) — without it a fresh tenant could never enroll an agent (the pinned
`GET /spec/enroll_secret` would be empty). The resolve path never touches an existing team's
secrets. In pinned mode `serve.go` calls this at startup and `SetOpenframeTeamID`s the result.

## Schema migrations (`server/datastore/mysql/migrations/openframe/`)

Applied by `fleet prepare db`. Idempotent (`columnExists`/`indexExists` guards).

| Migration | Change | Why |
|---|---|---|
| `20260629000001_AddTeamsOpenframeTenantUUID` | `teams.openframe_tenant_uuid CHAR(36)` + unique key | the UUID→team bridge |
| `20260626000001_ScopeHostIdentityUniqueToTeam` | `hosts` virtual col `openframe_team_key = IFNULL(team_id,0)` + `UNIQUE(osquery_host_id, openframe_team_key)`, drop global `UNIQUE(osquery_host_id)` | host identity unique **per team** — the same device can exist in two tenants |
| `20260620000001_ScopeLabelUniqueNameToTeam` | same generated-column pattern for `labels.name` | label names unique per team; built-ins stay global |
| `20260722000001_AddTeamIdToCdcTables` | nullable `team_id` on `activity_past`, `activity_host_past`, `query_results`, `policy_membership` (no index, no FK) | the Debezium CDC tables must be self-describing on a shared DB — see "CDC team stamping" below |

The `IFNULL(team_id,0)` sentinel collapses all NULL-team rows onto key `0` (team ids start at 1), so
**flag-off / pre-backfill the uniqueness is bit-for-bit the old global uniqueness**, and the
`labels` ODKU upsert (`ApplyLabelSpecs`) keeps working. `fleet.Label` carries an ignored
`OpenframeTeamKey` field so `SELECT l.*` scans don't break.

## Datastore fences (the tenant boundary)

The pattern everywhere: `if teamID, ok := fleet.OpenframeTeamID(ctx); ok { … AND team_id = ? … }`
— a **no-op when unpinned**. On the shared DB this is the real isolation (the Fleet team was only a
role-authz grouping upstream; here it is a hard boundary regardless of token role). Coverage:

- **hosts** — `ListHosts`/`CountHosts` (in `applyHostFilters`), by-id `Host`/`HostLite`, single and
  bulk delete (`deleteHosts`: `filterHostIDsByTeam`, a foreign id is dropped), enrollment matcher
  (`matchHostDuringEnrollment`), `AddHostsToTeam`, and
  the minor getters `HostLiteByIdentifier`/`HostLiteByID`, `ListHostsLiteByIDs`, `HostIDsByIdentifier`.
  Deliberately **unfenced**: `HostByUUID` (pre-auth iDevice identity lookup — no pin yet).
- **policies** — list/count/by-id (`Policy`, `PolicyLite`, `PoliciesByID`), create→pinned, save
  (verify-on-primary), delete (filter foreign ids); service-layer `DeleteGlobalPolicies` and
  `modifyPolicy` (the global modify endpoint) treat an own-pinned-team policy as global — creation
  re-homes "global" policies to the pinned team, so the tenant UI's global endpoints must accept
  them back.
- **queries** — list/by-id/name, create→pinned, save-verify, delete, `ApplyQueries` re-home.
- **enroll_secrets** (`app_configs.go`) — `GetEnrollSecrets`/`ApplyEnrollSecrets` force `teamID =
  pinned`; `VerifyEnrollSecret` only accepts a secret whose `team_id = pinned` (agent boundary).
- **live-query targets** (`targets.go`) — `HostIDsInTargets`/`CountHostsInTargets` scoped.
- **live-query campaigns** (`campaigns.go`) — `DistributedQueryCampaign`/
  `DistributedQueryCampaignTargetIDs` fenced via the campaign's query team (`EXISTS` against
  `queries.team_id`; pinned creation re-homes ad-hoc query rows, so every campaign's query carries
  its tenant's team). Upstream's only guard is `campaign.UserID`, which is useless on the shared
  Fleet where every tenant operates as the same Admin user.
- **host-assignments** (`policy_hosts`/`query_hosts`) — parent verified in team + foreign host ids
  dropped (pre-existing `OPENFRAME(host-assignments)` feature, extended here).
- **disk encryption** (`openframe_host_disk_encryption`): only the pinned team's Windows and Mac hosts can be required or
  released, a call without a tenant is refused in shared mode, and the requirement counts only in the tenant it was set
  in (`OpenframeSetHostsDiskEncryption`, `OpenframeReplaceHostsDiskEncryption`, `OpenframeHostDiskEncryption`). The
  replacement lifts only rows of the pinned team, and its generation is kept per team. `GetHostArchivedDiskEncryptionKey` does not
  fall back to the hardware serial in OpenFrame mode or for a pinned request ([windows-disk-encryption.md](windows-disk-encryption.md)).
  The FileVault profile reaches only the Macs required in their own team, and a host's key is deleted when it changes team
  ([macos-disk-encryption.md](macos-disk-encryption.md)).
- **teams** — `TeamLite`/`ListTeams` read fence.
- **app_config** cache (`cached_mysql.go`) — cache key includes the pinned team so one tenant's
  config is never served to another; unpinned keeps the constant key.
- **app_config** reads (`app_configs.go`) — tenant rows at `id = team id`; `id = 1` is the
  *instance* row, read by every unpinned path (crons, workers, boot). Unpinned multitenant reads
  select `WHERE id = 1` instead of upstream's bare `LIMIT 1`, which returns an arbitrary row. 
  A missing row falls back to `OpenframeDefaultAppConfig()` for any multitenant read (nothing else 
  seeds `id = 1`; a zero-value config would disable software inventory and historical data instance-wide).
  Non-multitenant keeps the upstream statement and fallback byte-identical. Migration
  `20260831000001` seeds/repairs the row and reserves team id 1.
- **MDM enabled flags** (`app_configs.go`) — `mdm.enabled_and_configured` and
  `mdm.android_enabled_and_configured` describe the instance (one APNs certificate, one Android
  enterprise), so in shared mode they live on the instance row: a pinned read takes them from
  `id = 1`. Only the flows that change a flag write it there, one flag per save, with `JSON_SET`:
  the APNs upload and delete (`server/service/mdm.go`) and `SetAndroidEnabledAndConfigured` mark
  their save with `fleet.NewOpenframeInstanceMDMFlagContext`. Any other pinned save leaves the
  instance row alone, so a stale copy of the config cannot turn a flag back. An APNs upload by one
  tenant turns MDM on for every tenant and for the unpinned enrollment routes, with no restart.
  The tenant row keeps its own stale copy, which is never read. A pinned request that needs the
  instance row itself marks its context with `fleet.OpenframeInstanceConfigContext` (shared mode
  only): `fleet.OpenframeAppConfigTeamID` then reports it unpinned to the app-config row selection
  and to the app-config cache key, and to nothing else. The APNs CSR (org name), the Android
  signup (enabled flag and callback URL) and the Android enterprise check
  (`verifyEnterpriseExistsWithGoogle`, which the signup runs before its 409 check) use it. The
  proxy finds the enterprise by the URL it was created with, so a check with a tenant row's URL
  would report the instance's enterprise as deleted and wipe it for every tenant; with no instance
  URL at all the check fails instead of treating the enterprise as deleted. The marker is for reads only: `SaveAppConfig`
  (and so `NewAppConfig`) refuses a marked context, so a tenant request can never write the
  instance row through it, and the cache never stores a tenant's object under the instance key. `mdm.apple_bm_enabled_and_configured`
  stays on the tenant row. A process-pinned Fleet keeps all flags on its tenant row.
- **software titles + vulnerabilities** (`software_titles.go`, `vulnerabilities.go`) —
  `ListSoftwareTitles`, `SoftwareTitleByID`, `ListVulnerabilities`, `CountVulnerabilities`,
  `Vulnerability`, `SoftwareByCVE`, `OSVersionsByCVE` replace the caller's team scope with the
  pinned team (`openframeTeamScope`), so titles, versions, host counts and CVEs come from the
  per-team rows of `software_titles_host_counts` / `software_host_counts` /
  `vulnerability_host_counts` only. Applied in the datastore, not via the `team_id` param, because
  the service gates `team_id` on titles behind a Premium license. The OpenFrame api reads these
  server-side for Software Management, so the gateway allowlist does not protect them.
  `GET /vulnerabilities`: a pinned empty page reports `counts_updated_at` as the instance's last
  host-count recalculation (`VulnerabilityHostCountsUpdatedAt`, zero if never) instead of `now()`.
  `SoftwareByID` stays unfenced on purpose — the Office vulnerability analyzers call it.
- **host list software filters** (`server/service/hosts.go`) — with `software_version_id` /
  `software_id` / `software_title_id`, a pinned request resolves the `software` / `software_title`
  block within its team and skips the unscoped name lookups (`SoftwareLiteByID`,
  `SoftwareTitleNameForHostFilter`), so another tenant's software is never described.

## Per-request pinning

- **Control-plane / UI** — `service.WithOpenframeTenant` (`server/service/openframe_middleware.go`),
  wired in `serve.go` after `apiendpoints.Validate`. Shared mode only (returns `next` unchanged
  otherwise). Pins each `/api/**` request from the gateway-injected trusted `X-Tenant-Id`; a
  non-exempt request without it is **401 (fail closed)**. Exempt (tenant comes from host/secret):
  paths containing `/osquery/`, `/fleet/orbit/`, `/fleet/device/`, `/api/mdm/`, `/fleet/ota_enrollment`,
  plus four enrollment routes matched by method and exact path (`openframeTenantExemptRoute`):
  `GET /api/{v}/fleet/enrollment_profiles/ota` (enroll secret),
  `GET /api/{v}/fleet/android_enterprise/connect/{token}` (signup token),
  `GET /api/{v}/fleet/android_enterprise/enrollment_token` (enroll secret) and
  `POST /api/{v}/fleet/android_enterprise/pubsub` (Pub/Sub token). They run unpinned, read the
  instance config row (org name, MDM URL, the Android enabled flag) and put the device into the
  team of the enroll secret it enrolled with.
- **Agent plane** — `openframePinHostTeam` pins from the authenticated `host.team_id` in
  `authenticatedHost`/`authenticatedOrbitHost`/`authenticatedDevice` (`endpoint_middleware.go`) and
  the osquery header pre-auth paths (`osquery_header_auth.go`); fail-closed on a team-less host.
- **Enrollment** — after `VerifyEnrollSecret`, `osquery.go`/`orbit.go` pin from `secret.TeamID`
  (reject if the secret has no team). The host row is then created carrying that `team_id`.
  Android enrollment (`server/mdm/android/service/pubsub.go`) takes the team from the secret
  embedded in the Google enrollment token. Upstream then restores the device's last team, found by
  its `enterprise_specific_id`; with one Android enterprise per instance that id is the same in
  every tenant, so a wiped device re-enrolled by another tenant would land in the first tenant's
  team. In shared mode the secret's team wins (`openframeAndroidEnrollTeam`). When the device's
  host row still exists in another tenant, shared mode deletes that host and enrolls the device as
  a new host (`openframeAndroidReenrollAsNewHost`), so the previous tenant's host history does not
  move with it; the `android_devices` row is kept and reused, as upstream does after a host
  deletion. The previous tenant loses the host as soon as the device enrolls elsewhere.
  The deletion is logged with the host id and both team ids, and it uses
  `fleet.NewOpenframeHostTenantChangeContext`, so `deleteHosts` also drops the host's
  `host_mdm_idp_accounts` row, which is keyed by the device UUID and would otherwise show the
  previous tenant's end user on the new host. A deletion without that marker keeps the upstream
  behaviour.
  Apple OTA enrollment (`IngestMDMAppleDeviceFromOTAEnrollment`) skips the insert when any host
  already has the device's serial, and the Authenticate check-in then matches that host, so an
  iPhone enrolled through another tenant's link would stay in the first tenant, and upstream would
  also rewrite that host's UDID and IdP link. Neither OTA nor the check-in proves possession of the
  device (see "Any tenant can obtain a device identity" below), so the fork does not move Apple
  hosts between tenants: in shared mode an OTA request is refused with 409 and logged while a host
  of another team, on any platform, has the request's serial or its UDID as `uuid` (the upstream
  ingest matches on the serial alone and would otherwise rewrite that host's `uuid`), and nothing
  is written. Once the previous
  tenant deletes the host, the upstream path enrolls the device into the new tenant.
- **Live-query results websocket** (`endpoint_campaigns.go`) — the sockjs handler rebuilds its
  context from `context.Background()`, discarding the middleware-pinned upgrade-request context,
  so it **re-pins from `session.Request().Context()`** (read once — polling transports mutate the
  session request). Fail closed: in shared mode an unpinned session is rejected. Without the
  re-pin the whole campaign stream ran unfenced and the `live_query` activity was stamped
  `team_id NULL`.

Agents send **no tenant header** — tenant identity flows in via the enroll secret and thereafter via
the host record (node key → host → team). This is by design and stronger than a header.

## Migration serialization on a shared DB

`fleet prepare db` wraps the migration sequence in a MySQL named lock
`GET_LOCK('openframe_fleet_migrations', 900s)` (`AcquireOpenframeMigrationLock` in
`server/datastore/mysql/openframe.go`, called from `cmd/fleet/prepare.go`) — **flag-gated**. With N
clusters' migration Jobs pointed at one DB, the first wins and migrates; the rest block, then find
the schema already applied and no-op. Session-scoped (auto-released if the Job dies). Flag-off runs
are untouched.

## CDC team stamping (Debezium on the shared DB)

The OpenFrame Debezium pipeline captures `activity_past`, `activity_host_past`, `query_results`
and `policy_membership`. On a shared DB one connector serves every tenant, and its SMTs are
stateless — a CDC record must therefore carry its own tenant discriminator. The fork stamps the
`team_id` column (added by `20260722000001`) at write time:

| Table | Stamp source | Where |
|---|---|---|
| `query_results` | request team pin (`fleet.OpenframeTeamID(ctx)` — the agent plane is always pinned in shared mode) | `OverwriteQueryResultRows` |
| `policy_membership` (sync) | request team pin | `RecordPolicyQueryExecutions` |
| `policy_membership` (async collector) | the row's own host, `(SELECT team_id FROM hosts WHERE id = ?)` — the cron context is never pinned | `AsyncBatchInsertPolicyMembership` |
| `activity_past` | request team pin — the only tenant signal for host-less (user/team-level) activities | `server/activity/internal/mysql/new_activity.go` |
| `activity_host_past` | the row's own host via subselect (host activities can come from unpinned crons; the host is authoritative anyway) | same |

Unpinned writes (flag off, or background crons writing host-less activities) keep the original
statement **byte-identical** and leave `team_id` NULL; the downstream consumer drops NULL-team
events (fail closed). The `teams` table (with the `openframe_tenant_uuid` bridge) is also added
to the connector's capture list platform-side, so consumers can resolve `team_id` → tenant UUID
without touching Fleet's API. Platform side of this pipeline: shared connector registration in
`openframe-saas-shared`, and shared-plane consumption in that repo's `openframe-saas-stream`
(the MeshCentral pattern — per-event tenant resolution, gated by
`openframe.fleet.multi-tenancy.enabled`).

## Helm / config wiring (`charts/fleet/`)

`values.yaml` adds `fleet.openframe.multiTenancy` (`enabled: false` default; `tenantUuid` /
`existingConfigMap`+`tenantUuidKey` / `teamId`). `deployment.yaml` injects
`FLEET_OPENFRAME_MULTI_TENANCY_ENABLED` (+ optional `FLEET_OPENFRAME_TENANT_UUID` /
`FLEET_OPENFRAME_TEAM_ID`); `job-migration.yaml` gets the flag too (so the `GET_LOCK` guard engages).

Shared mode also reads three optional envs at boot (`cmd/fleet/serve.go`, set through the chart's
`environments` map): `FLEET_OPENFRAME_INSTANCE_SERVER_URL`, the instance's public MDM address
(an http(s) URL with a valid host and port and no query, fragment, credentials or whitespace; a
trailing slash is dropped and the scheme and host are lowercased),
`FLEET_OPENFRAME_INSTANCE_ORG_NAME`, and `FLEET_OPENFRAME_INSTANCE_WINDOWS_MDM_ENABLED` (`true` or
`false`). Each set value is written to the instance row
(`server_settings.server_url`, `org_info.org_name`, `mdm.windows_enabled_and_configured`) in the
same boot-time save that recomputes the Apple MDM flags; an unset value leaves the row as it is,
and a malformed URL or flag stops the boot.

Windows MDM runs per tenant. Each tenant has its own public Windows MDM address,
`mdm.windows_server_url` on its tenant row (`https://<tenant domain>/mdm`, an https URL with a valid
host and no query, fragment, credentials or whitespace; `server/fleet/openframe_windows_mdm.go`),
written by OpenFrame. A tenant row is seeded without an org name and a server URL, so in shared mode
a pinned config update accepts them empty as long as the row never had them (`openframeTenantNeverHad`); a tenant that
has them still can't clear them. Every Windows MDM URL is built from it
(`server/service/openframe_windows_mdm.go`): the discovery URL in the pinned orbit config; the policy
and enroll URLs of discovery, which the middleware pins by the gateway's `X-Tenant-Id` (the only
device route under `/api/mdm/` that is pinned: it carries no credential and is reached only on the
tenant's address; `openframeTenantPinnedDevicePath`); the management URL given at enrollment and in
every management response, and the discovery URL recorded in `host_mdm`, both taken from the
device's tenant. That tenant is the team of the host of the orbit node key at enrollment, recorded on
the enrollment as `mdm_windows_enrollments.team_id` (fork migration `20261127000001`); every
management message reads it back with one primary-key query
(`server/datastore/mysql/openframe_windows_mdm.go`). Those requests are not pinned: only the URLs and
the WSTEP pair come from that tenant. The enrollment's other keys (hardware id, device id, host uuid)
come from the device and are not unique across tenants: an agent reports its own hardware uuid, and
the device chooses its device id. Upstream sends commands, keeps profile statuses and resets an
enrollment by those keys, so in shared mode each of these paths is held to the tenant:

- enrollment is readied in one transaction (`OpenframeMDMWindowsPrepareEnrollment`). First the hardware
  uuid is taken back from stale records of the same machine, in any tenant
  (`openframeReleaseStaleHardwareUUID`): Windows hosts with the same uuid and the same real serial that
  have not reported for 24 hours get an empty uuid. The host itself, its history and its recovery key
  stay, and a machine that reports again gets the uuid back with its next details. A host whose tenant
  has an enrollment with the uuid keeps it, unless that enrollment is the enrolling device's own. An
  enrolled device's link to its host does the same (`OpenframeReleaseStaleHardwareUUID`);
- the enrollment is then refused, with nothing changed (the uuids included), when another host of any tenant has the device's hardware uuid,
  another tenant's enrollment still held by its host has it, or the device id is another host's uuid
  or another device's. Then the enrollment the device's hardware id names is removed when it is the
  enrolling tenant's or released, and refused when another tenant's host still holds it. An
  enrollment is released once no host of its tenant has its host uuid any more (for one without a
  tenant: no host of another tenant), so a device moved to another tenant enrolls there once the old
  tenant deletes its host; Fleet has no turning MDM off for a Windows host. The host state cleared
  with the removal (lock and wipe actions, setup experience results, upcoming activities) is the
  enrolling tenant's host's only, and `host_mdm_windows_profiles`, keyed by uuid alone, is cleared
  only when no host of another tenant has the uuid;
- the identifiers are checked again right after the enrollment is inserted with its tenant
  (`openframeRecordWindowsEnrollmentTenant`): the first check can't hold off a concurrent enrollment
  until that insert, so an enrollment that finds a clashing one committed meanwhile removes itself
  and is refused; of two concurrent enrollments at most one stays;
- the link of an enrollment to a host (orbit's EUA token, osquery's MDM device id, the DevDetail
  serial of the management session) is made only when both have the same team, the host named by id
  (`OpenframeUpdateMDMWindowsEnrollmentHost`, `server/service/osquery_utils/queries_openframe_windows_mdm.go`);
- an enrollment without a recorded tenant (enrolled before the migration) gets no management session
  until it re-enrolls, and is linked to no host.
- a command (wipe, custom command, profile, TPM, setup experience) is resolved to an enrollment of the
  request's tenant when the request is pinned; an unpinned one (the profile cron, a device request)
  reaches only an enrollment whose host uuid no host of another tenant has, and an enrollment of the
  host uuid wins over one whose device id merely equals it (`openframeWindowsEnrollmentFence`,
  `getEnrollmentIDsByHostUUIDDB`, `getEnrollmentIDsByHostUUIDOrDeviceIDDB`). A wipe is also refused, or
  cancelled before it is sent, when the uuid does not name one device across all tenants
  ([windows-wipe.md](windows-wipe.md));
- the Windows profile reconciler skips a host whose enrollment is of another tenant or whose uuid a
  host of another tenant has (`openframeWindowsReconcileHostsStmt`): profile statuses are keyed by
  uuid alone;
- the enrollment reset at turn-on (`MDMResetEnrollment`: BitLocker key, certificates, profile
  statuses) and the host looked up for a wipe result are the device's tenant's;
- a host's profile statuses list only its tenant's profiles, a host counts as connected to MDM only
  through an enrollment of its tenant, and the MDM command listings (per host, all hosts, one command)
  show a Windows command only on a host of its enrollment's tenant and of the pinned tenant
  (`GetHostMDMWindowsProfiles`, `IsHostConnectedToFleetMDM`, `AreHostsConnectedToFleetMDM`,
  `listMDMCommandsByHostIdentifier`, `ListMDMCommands`, `getMDMCommand`);
- the WSTEP pair check and a tenant's Windows profile cleanup read the enrollment's `team_id` and skip
  uuids another tenant shares.

A hardware uuid that hosts of two tenants share, both reporting, is fail-closed: neither tenant's device with it gets
profiles from the cron, and the tenant that enrolls second is refused. Left as upstream, read-only,
and needing such a shared uuid: the host list's `connected_to_fleet` filter and labels
(`hostMDMSelect`, `labels.go`), the profile summary counts, the orbit config's ESP flags
(`GetMDMWindowsHostConfigState`) and setup experience lookups by uuid.

A host deleted through `DELETE /api/v1/fleet/hosts/{id}` in shared mode also loses its Windows MDM
enrollment, in the same transaction (`svc.DeleteHost` marks the context with
`fleet.NewOpenframeHostDeleteContext`; `openframeDeleteHostWindowsEnrollments`): the enrollment of the
host's tenant with its uuid that no other host of that tenant holds, or one without a tenant that no
other host's uuid holds; its queued
commands and results go with it (foreign keys). Upstream keeps the row and drops it only on the device's
unenrollment alert (`com.microsoft:mdm.unenrollment.userrequest`), which Windows sends best effort, with
no retry. A row left by a lost alert still names the device's hardware uuid in that tenant, so a host of
the tenant that later reports the uuid would be matched to an enrollment no device answers. Delete a
Windows host this way only after the device has left MDM: a device still enrolled loses its management
session. Bulk delete, host expiry, the pending DEP host cleanup and a tenant change keep the enrollment
as upstream: there the device may still be enrolled.

A device moved to another tenant enrolls there once the old tenant deletes its host. Outside shared mode `team_id` stays NULL and every query is upstream's. Shared mode never
falls back to the server URL, which on a tenant row is the internal address: a tenant without the
address isn't told to enroll, turning Windows MDM on is refused without it, and an address can be
changed but not cleared. Shared mode enrolls only through the agent (programmatic enrollment); automatic (Entra)
enrollment carries no host and is refused.

Each tenant also has its own WSTEP pair (the CA that signs its Windows device certificates and
encrypts its escrowed BitLocker keys), kept in `openframe_windows_wstep` (fork migration
`20261229000001`, one row per team): the certificate in plain, the private key wrapped directly with a
Cloud KMS key (`server/datastore/mysql/openframe_windows_wstep.go`). By default that is the key of
`server.private_key_kms_key`, this Fleet's own; the server private key itself is not involved.

| Env var | YAML key | Description |
|---------|----------|-------------|
| `FLEET_OPENFRAME_TENANT_KMS_KEY` | `openframe.tenant_kms_key` | Optional. Another Cloud KMS key for the tenants' pairs, `projects/<project>/locations/<location>/keyRings/<ring>/cryptoKeys/<key>`, without a key version. `{tenantId}` may stand once in `<key>` and becomes the team's `openframe_tenant_uuid`. Fleet refuses to start on any other form. Empty: the key of `server.private_key_kms_key`. |

Fleet's service account needs `roles/cloudkms.cryptoKeyEncrypterDecrypter` on that key. When every Fleet
cluster on the database has a key of its own, none can read the pairs of another cluster's tenants; so a
tenant's pair does not follow it to another cluster by itself. The tenant uuid is in the additional authenticated data
(`openframe/fleet/windows-wstep/v1/<tenant uuid>`), so a row copied to another team does not decrypt. The
row keeps the name of the key that wrapped it, so a changed setting applies to new rows only. Rotating the
KMS key is safe; destroying a version that wrapped a stored pair loses the pair, and with it the
tenant's enrollments and escrowed BitLocker keys.

The tenant's first enrollment generates a self-signed RSA 4096 CA valid for ten years
(`server/mdm/microsoft/openframe_wstep.go`), wraps its key, unwraps it again to compare, and stores it with
an insert that loses to a concurrent one, so every server of every cluster reads back the same pair; within
a server, concurrent first enrollments of a tenant share one load (single-flight). Each server unwraps a
tenant's key once and keeps the pair in memory. A Cloud KMS error fails that tenant's call only and is tried
again on the next one; it never leads to a new pair. The pair is refused instead when none is stored but the
tenant's hosts already have `mdm_windows_enrollments` rows or Windows `host_disk_encryption_keys`: a new
pair would break those devices and leave the escrowed keys unreadable. Escrowing and decrypting a BitLocker
key use the host's tenant's pair and never generate one.

Earlier versions kept the pair in `mdm_config_assets` as `openframe_windows_wstep_cert/<team id>` /
`openframe_windows_wstep_key/<team id>`, encrypted with the server private key. Such a pair moves on its
first use: Fleet decrypts it, wraps it with the Cloud KMS key, reads it back, and in one transaction stores
the new row and deletes both old ones. When it can't, the old rows stay and the call fails. Moving needs the
server private key; without it the error says so. Fleet logs each move, and on start the number of tenants
still on the old form (`tenants_on_server_private_key`), so the server private key has to stay configured
until that is 0. A Fleet version older than this does not read the new table: once a pair has moved, that
tenant's Windows MDM does not work on the older version. While both versions run side by side, an older server
can also give a tenant that is just enrolling its first PC a second pair in the old form, so stop the older
servers before the first enrollments on this one. A server with neither Cloud KMS setting reads the old
form and neither moves nor generates a pair.

With `FLEET_OPENFRAME_INSTANCE_WINDOWS_MDM_ENABLED=true` boot stops when both
`FLEET_SERVER_PRIVATE_KEY_KMS_KEY` and `FLEET_OPENFRAME_TENANT_KMS_KEY` are missing or a WSTEP pair is also configured through the usual settings
(`cmd/fleet/openframe_windows_wstep.go`); no instance pair exists, so the upstream single-pair paths
(automatic enrollment, the EUA token) are off.

Windows MDM has two switches in shared mode: the instance row's flag, read by the unpinned Windows
device routes (`VerifyMDMWindowsConfigured`) and the Windows profile cron, which only this env sets;
and each tenant row's flag, set by the tenant's own config update and read by its pinned orbit config
and its pinned discovery, which tells that tenant's hosts to enroll or unenroll. The update that gives
the tenant its first `mdm.windows_server_url` also turns its flag on when the instance's is on
and the update doesn't set the flag itself (`openframeTurnOnWindowsMDMWithFirstAddress`). No later update does: a tenant that turned Windows MDM off
stays off, and a tenant whose address came before the instance's flag has to be turned on by its own
config update, so set the instance's flag before the addresses are written. A tenant that turns
Windows MDM off clears only its own hosts' `host_mdm_windows_profiles` rows
(`CleanupAllHostMDMProfilesForPlatform`, `server/datastore/mysql/mdm.go`); unpinned, the cleanup stays
instance-wide as upstream.

In shared mode, Windows profiles use explicit host recipients and tenant-attributed delivery state.
See [Windows profile assignments](windows-profile-assignment.md).

Every cluster on the shared database writes the same row at boot, so the values must be identical
on all of them; different values would flip the row on each restart. Set the URL before the
Android enterprise is created and do not change it afterwards: the proxy finds the enterprise by
the URL it was created with, and the `cleanup_android_enterprise` cron, checking with a new URL,
would treat it as deleted and wipe it for every tenant. Changing the URL therefore means deleting
the enterprise and signing up again (and re-enrolling Android and Apple devices, whose profiles
carry the old address). The
Android enterprise signup reads the URL from the instance row, so in shared mode it is refused
(400) while that row has no server URL with a host; before a version with this change reaches an
environment, check the instance row's `server_settings.server_url` there or set the variable.

## Backward compatibility

Flag off ⇒ pre-feature fork behavior everywhere **except the schema**: the three migrations run
unconditionally at `prepare db`, but are semantics-preserving — all rows are `team_id = NULL` →
generated key `0` → the original global uniqueness, byte-for-byte. Verified locally (fresh
branch-native DB): `prepare db` applies all three, the server boots healthy flag-off,
flag-on-pinned (team auto-created + secret seeded, `team_id=1`), and flag-on-shared. The upstream
`TestLabels`/`TestHosts` suites pass on the migrated schema with no OpenFrame env.

## Tests

MySQL-backed (`MYSQL_TEST=1`), all in `*_openframe_test.go`: enrollment isolation, host-identity
per-team, host by-id/list/identifier fences, policy/query CRUD + by-id + GitOps, enroll-secret
fence, host-assignment fence, live-query target fence, teams read fence, app-config isolation,
`EnsureOpenframeTeamID` (incl. secret seeding), delete-global-policies pin, migration pipeline,
software-title / vulnerability / CVE-detail fences, instance-wide MDM flags through `AppConfig` and
`SaveAppConfig` in shared mode, Android re-enrollment after a host deletion and the IdP link on a
tenant change, Apple OTA refused while another tenant holds the device, the Windows MDM enrollment
removed with a host deleted through the API (`TestOpenframeDeleteHost*WindowsEnrollment`, datastore and
service). Shared mode is switched
on per test through an unexported context key (`openframeSharedModeCtxKey`, in the datastore and the
Android service packages), because `fleet.IsOpenframeSharedMode` is read once per process and the
MySQL tests run in parallel. Android service tests with the mock datastore cover the cross-tenant
re-enrollment.
Flag-parsing / mode-precedence unit tests in `server/fleet/openframe_test.go`. Middleware tests in
`server/service/openframe_middleware_test.go`. Harness: `make openframe-verify` (add `MYSQL_TEST=1`
+ Docker for the deep tier).

## Known deferred (latent, non-applicable to OpenFrame today)

- **Users/sessions, software versions (`/software/versions`), os_versions and activities
  read-views** — unfenced; only matters if the Fleet UI is exposed beyond the gateway allowlist and
  the OpenFrame api does not read them. Not today.
- **Custom-label creation while unpinned** → `team_id NULL` → distributed globally. OpenFrame seeds
  only built-ins and targets via host-assignments; pinned label writes are team-scoped.
- **Legacy 2017 "user packs" scheduled-query-stats join** — resolves by global pack name; packs are
  unused. New-format stats are team-scoped.
- **`IsEnrollSecretAvailable`** — intentionally unfenced (cross-team uniqueness check).
- **`POST /commands/run` (`RunMDMCommand`)** — `authorizeAllHostsTeams` lists the target hosts by
  uuid with a global-admin filter and no tenant fence (`ListHostsLiteByUUIDs`). OpenFrame has no
  caller (neither the gateway allowlist nor the SDK carries it); fence it before adding one. The
  Windows command it enqueues is held to the pinned tenant's enrollments either way.
- **`GET /commands` without a host (`ListMDMCommands`)** — its team filter (`whereFilterHostsByTeams`)
  does not fence a pinned request, so the Apple rows of every tenant are listed; the Windows rows are
  held to the pinned tenant. OpenFrame has no caller.
- **Windows MDM challenge state** — upstream stores the SyncML message of a device that has not yet
  authenticated (`saveResponse` in the Challenge state) and resets its nonce; results keyed by a
  command uuid it cannot guess.
- **A tenant can stop another's Mac profiles** — a host with the device's hardware uuid in another tenant makes the
  profile schedule skip the device until that host is deleted ([macos-enrollment.md](macos-enrollment.md)).
- **A tenant can block another's Mac lock** — as with the Windows wipe below: a host with the Mac's
  hardware uuid in another tenant makes the lock refused until that host is deleted
  ([macos-lock.md](macos-lock.md)).
- **A tenant can block or cancel another's Mac wipe** — by a host with the Mac's hardware uuid, too: the wipe is
  refused, or cancelled before it is sent ([macos-wipe.md](macos-wipe.md)).
- **A tenant can block or cancel another's Windows wipe** — a tenant that knows another's hardware
  uuid can enroll a host with it; the other tenant's wipe is then refused, or cancelled when it is
  still queued, until that host is deleted. Fail-closed on purpose: a wipe that reaches the wrong
  machine can't be undone ([windows-wipe.md](windows-wipe.md)).
- **"Instance" means every Fleet on the shared database** — one instance row, one APNs
  certificate, one Android enterprise and one MDM URL for every cluster on that MySQL (seven on
  prod). The MDM URL on the instance row must be an address that serves all of them, not one
  cluster's domain.
- **One Android enterprise per instance** — `android_enterprises` has no `team_id`. A second
  tenant's signup is refused (409) because the instance flag is already set, but
  `DELETE /android_enterprise` from any tenant removes the instance's enterprise.
- **One APNs certificate and SCEP CA per instance** — `mdm_config_assets` has no `team_id`; a
  later APNs upload or delete changes it for every tenant. Treat APNs, ABM and the Android
  enterprise as operator actions, not tenant settings. ABM tokens are instance-wide too, but
  `apple_bm_enabled_and_configured` stays on each tenant row: only the tenant that added the token
  ever sees it, and the instance row (read by unpinned work such as the DEP sync) gets it only when
  a Fleet restart recomputes it. The OTA enrollment profile, the SCEP URL, the
  Android signup callback and Pub/Sub push URLs and the APNs CSR all take the server URL or org
  name from the instance row; set them with `FLEET_OPENFRAME_INSTANCE_SERVER_URL` and
  `FLEET_OPENFRAME_INSTANCE_ORG_NAME` (see "Helm / config wiring"). A non-empty
  `mdm.apple_server_url` on the instance row still takes precedence for Apple MDM. Windows MDM URLs, and
  those of Apple devices enrolled through a tenant's link ([macos-enrollment.md](macos-enrollment.md)),
  come from each tenant's `mdm.windows_server_url` instead (see "Helm / config wiring").
- **Any tenant can obtain a device identity for the shared SCEP CA** — the SCEP challenge is
  instance-wide and is embedded in every tenant's OTA profile, and nanomdm accepts an Authenticate
  with any new certificate (`nano_cert_auth_associations` keeps the real device's certificate as
  well). Whoever holds one tenant's enrollment link can present another tenant's device serial and
  UDID at OTA and check-in, and a forged check-in resets that device's MDM enrollment. This is why
  an Apple device is never moved between tenants by enrollment (see "Enrollment"); per-tenant SCEP
  challenges or CAs would be needed to close the gap itself.
- **The OTA 409 reveals that a device is enrolled elsewhere** — whoever holds a tenant's
  enrollment link learns that a serial or UDID belongs to some other tenant (not which one).
- **Leftover table from an earlier revision** — an earlier revision of this change added
  `openframe_apple_enrollment_intents` (fork migration `20261111000002`). It was never merged; a
  database that ran that branch keeps the empty table and its migration record, which nothing reads.
  Do not reuse version `20261111000002` for another fork migration: such a database would skip it.

## Deployment / cutover

Roll out in order: (1) deploy the fenced code (inert until pinned); (2) run migrations
(`prepare db`); (3) **backfill each tenant's existing rows' `team_id` before flipping its flag** —
un-backfilled rows fail closed (hide data, never leak); (4) enable the flag per tenant. Greenfield
(empty shared DB, agents re-enroll) skips the backfill at the cost of host history.
