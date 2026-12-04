## Architecture Overview

FleetMDM (`flamingo-stack/fleetmdm`) is Flamingo's fork of the open-source [Fleet](https://fleetdm.com) device management platform, extended for the OpenFrame unified MSP ecosystem. It is a **service** repository combining a Go backend (API server, cron scheduler, MDM protocol orchestration) with a React/TypeScript web console, distributed as a single `fleet` binary, the `fleetctl` CLI, and a Chrome-extension agent.

It provides cross-platform device management — Windows, macOS, Linux, ChromeOS, iOS/iPadOS, and Android — built on osquery agents and native MDM protocols, enriched with OpenFrame multitenancy, Kafka → Pinot streaming analytics, and Flamingo AI capabilities.

According to the organization's code graph (`get_repo_ecosystem`), FleetMDM currently has no recorded upstream dependencies or downstream consumers in the indexed graph. Index coverage is **partial** — some repositories have no fresh graph snapshot — so an empty consumer list does not prove nothing else in the organization builds on FleetMDM; it only means no fresh snapshot currently records such an edge.

> **Note:** This document summarizes the repository's role and internal structure. For module responsibilities and file-level detail, see `docs/reference/architecture/overview.md` and `docs/reference/architecture/ecosystem.md`; for standalone diagram sources see `docs/diagrams/architecture/README.md`.

### High-Level Architecture

Endpoints (agents running on managed devices) enroll and communicate through an OpenFrame gateway in front of the Fleet Server API. The API persists to MySQL, coordinates live queries and host state through Redis, stores installers and carved files in S3-compatible object storage, and streams inventory/compliance events toward Kafka and Pinot for OpenFrame analytics. The React/TypeScript web console and ArgoCD GitOps both talk to the same Fleet Server API.

```mermaid
flowchart TD
    subgraph Endpoints
        WinAgent["Windows Agent (fleetd/orbit)"]
        MacAgent["macOS Agent (fleetd/orbit)"]
        LinuxAgent["Linux Agent (fleetd/orbit)"]
        ChromeExt["Chrome Extension (fleetd-chrome)"]
        iOSiPad["iOS / iPadOS (MDM)"]
        AndroidDev["Android Enterprise"]
    end

    subgraph OpenFrame
        GW["OpenFrame Gateway"]
        FleetAPI["Fleet Server API (Go)"]
        MySQL["MySQL 8.0"]
        Redis["Redis 6+"]
        S3["S3 / GCS"]
        Stream["OpenFrame Stream"]
        Kafka["Kafka"]
        Pinot["Pinot Analytics"]
        WebUI["React / TypeScript Web Console"]
        ArgoCD["ArgoCD GitOps"]
    end

    WinAgent --> GW
    MacAgent --> GW
    LinuxAgent --> GW
    ChromeExt --> GW
    iOSiPad --> GW
    AndroidDev --> GW
    GW --> FleetAPI
    FleetAPI --> MySQL
    FleetAPI --> Redis
    FleetAPI --> S3
    FleetAPI --> Stream
    Stream --> Kafka
    Kafka --> Pinot
    WebUI --> FleetAPI
    ArgoCD --> FleetAPI
```

The core server process (`cmd/fleet/`) exposes a REST API consumed by device agents (`orbit/`), the web console (`frontend/`), and the `fleetctl` CLI. OpenFrame-specific additions — multitenancy, bearer-token agent auth, KMS-wrapped server private keys, and tenant-scoped Redis namespacing — are layered onto the otherwise-upstream Fleet codebase.

### Core Components

| Component | Location | Language | Responsibility |
|---|---|---|---|
| Fleet Server | `cmd/fleet/` | Go | Main API server; `serve`, `prepare`, `config_dump`, `version` subcommands; cron scheduling and MDM orchestration |
| Web Console | `frontend/` | React 18 / TypeScript | Operator UI for managing devices, policies, and software |
| `fleetd` / orbit agent | `orbit/` | Go | Device-side agent: enrollment, config polling, script execution |
| Base/Device/Orbit HTTP clients | `client/` | Go | Shared HTTP client logic (`base_client.go`, `device_client.go`, `orbit_client.go`) used by orbit and Fleet Desktop |
| MySQL Datastore | `server/datastore/mysql/` | Go | Primary persistence for inventory, policies, software |
| Redis Layer | `server/datastore/redis/`, `cmd/fleet/redis.go` | Go | Caching, live-query pub/sub, host status tracking |
| Apple MDM Stack | `server/mdm/apple/`, `cmd/fleet/mdm_apple.go` | Go | APNs push, nanoMDM, DEP, SCEP, VPP |
| Microsoft MDM | `server/mdm/microsoft/` | Go | Windows MDM protocol, Entra/Azure integration, WSTEP certs |
| Android MDM | `server/mdm/android/` | Go | Android Enterprise service |
| Vulnerability Engine | `server/vulnerabilities/`, `cmd/cpe/`, `cmd/cve/`, `cmd/msrc/`, `cmd/osv-processor/` | Go | NVD/CVE/MSRC/OSV/OVAL scanning and feed generation |
| OpenFrame Integration | `server/service/openframe/` | Go | Multitenancy auth manager (`OpenFrameAuthorizationManager`), machine-identity provider, token rotation |
| `fleetctl` CLI | `cmd/fleetctl/`, `ee/fleetctl/` | Go | GitOps apply, query runner, package builder, TUF update management |
| Chrome Extension | `ee/fleetd-chrome/` | TypeScript | Browser-based osquery agent for ChromeOS |
| Maintained Apps | `ee/maintained-apps/`, `cmd/maintained-apps/` | Go | Homebrew/WinGet app-catalog ingestion for software management |
| Cron Registration | `cmd/fleet/cron_registration.go` | Go | Registers cleanup, vulnerability, MDM, and premium cron schedules |
| Observability (OTEL) | `cmd/fleet/otel.go` | Go | Trace/metric/log providers for SigNoz/OTLP |
| Marketing Site | `website/` | Node.js / Sails | `fleetdm.com` marketing site |
| Load-test Agent | `cmd/osquery-perf/` | Go | Synthetic osquery agent for performance testing |
| Android Agent App | `android/app/` | Kotlin / Jetpack Compose | Native Android Enterprise device agent (SCEP enrollment, jScep/BouncyCastle) |

### Component Relationships

```mermaid
flowchart TD
    CMD["cmd/fleet (serve, prepare, cron)"]
    SRV["server/service"]
    DS["server/datastore/mysql"]
    REDIS["server/datastore/redis + mysqlredis"]
    MDMAPPLE["server/mdm/apple"]
    MDMMS["server/mdm/microsoft"]
    MDMANDROID["server/mdm/android"]
    VULN["server/vulnerabilities"]
    OF["server/service/openframe"]
    CLIENT["client/ (BaseClient, DeviceClient, OrbitClient)"]
    ORBIT["orbit/ agent"]
    FLEETCTL["cmd/fleetctl"]
    FRONTEND["frontend/ (React console)"]
    CHROME["ee/fleetd-chrome"]
    MAPPS["ee/maintained-apps"]

    CMD --> SRV
    CMD --> DS
    CMD --> REDIS
    CMD --> MDMAPPLE
    CMD --> MDMMS
    CMD --> MDMANDROID
    CMD --> VULN
    SRV --> DS
    SRV --> OF
    SRV --> MDMAPPLE
    DS --> REDIS
    CLIENT --> OF
    ORBIT --> CLIENT
    FLEETCTL --> SRV
    FRONTEND --> SRV
    CHROME --> SRV
    MAPPS --> SRV
```

`cmd/fleet/main.go` is the process entry point: it registers the `serve`, `prepare`, `config_dump`, `version`, and `vuln_processing` subcommands on a Cobra root command and supports piping extra CLI arguments via stdin. `cmd/fleet/serve.go` wires the datastore, Redis, MDM stacks, logging, OTEL, and every HTTP endpoint together for the running server process. `cmd/fleet/cron_registration.go` groups background jobs by domain and starts them via `startCronSchedules`.

### Data Flow

#### Agent Enrollment and Inventory Sequence

An agent (fleetd/orbit) enrolls through the OrbitClient, obtains an OpenFrame bearer token, and is assigned a node key by the Fleet Server API. It then enters a recurring config-polling loop: fetching osquery configuration and policies, submitting inventory and policy results, and triggering a publish to the OpenFrame Stream (Kafka → Pinot) on every cycle.

```mermaid
sequenceDiagram
    participant Agent as "fleetd / orbit"
    participant Client as "OrbitClient"
    participant API as "Fleet Server API"
    participant Auth as "OpenFrame Auth Manager"
    participant DB as "MySQL"
    participant Cache as "Redis"
    participant Stream as "OpenFrame Stream"

    Agent->>Client: enroll with secret
    Client->>Auth: obtain/verify bearer token (openframe mode)
    Auth-->>Client: token
    Client->>API: POST enroll (node key request)
    API->>DB: persist host, assign node key
    API-->>Client: node key
    loop config polling
        Client->>API: request config
        API->>Cache: read/write live-query state
        API-->>Client: osquery config, policies
        Agent->>Client: submit inventory and policy results
        Client->>API: POST results
        API->>DB: store inventory, compliance
        API->>Stream: publish event
        Stream->>Stream: Kafka to Pinot
    end
```

Key files behind this flow:

- `client/orbit_client.go` — carries the OpenFrame bearer-token `authManager`/`machineIdProvider` fields alongside the shared orbit HTTP client logic.
- `client/orbit_identifier_openframe.go`, `client/orbit_reenroll_openframe.go` — OpenFrame-specific identity-move and 401-streak-persistence logic used during orbit re-enrollment.
- `server/service/openframe/` — defines `OpenFrameAuthorizationManager`, the multitenancy auth manager referenced from the agent/client code.
- `cmd/fleet/redis.go` — builds the Redis pool and `mysqlredis`/`cached_mysql` wrapper chain, including OpenFrame `KeyPrefix` tenant namespacing.
- `cmd/fleet/datastore.go` — constructs the MySQL connection pool and carve store consumed by inventory and policy-result persistence.

### Key Design Decisions

**Single binary, multiple entry points.** The `fleet` binary (`cmd/fleet/main.go`) bundles `serve`, `prepare`, `config_dump`, `version`, and `vuln_processing` as Cobra subcommands rather than shipping separate executables. `fleetctl` (`cmd/fleetctl/main.go`) is a distinct binary that talks to the running server over its REST API, and registers the `goquery` subcommand (`cmd/fleetctl/fleetctl/goquerycmd/goquery.go`) in a way that keeps the `github.com/AbGuthrie/goquery/v2` dependency out of the server binary's link graph.

**MySQL as the system of record, Redis as cache and coordination layer.** `server/datastore/mysql/` holds inventory, policy, and software state; Redis (`server/datastore/redis/`, `cmd/fleet/redis.go`) layers caching, live-query pub/sub, and host-status tracking on top, with an OpenFrame-specific `KeyPrefix` scheme so multiple tenants can share a Redis deployment without key collisions.

**OpenFrame as an explicit fork overlay, not a silent divergence.** Per the active review rule `FLEETMDM-001`, any edit to a file that originates from upstream `fleetdm/fleet` must be wrapped in `// >>> OPENFRAME(<slug>): <why>` / `// <<< OPENFRAME(<slug>)` sentinel comments — visible in files such as `cmd/fleet/cron_registration.go`, `client/orbit_client.go`, and `cmd/fleet/openframe_windows_wstep.go`. Net-new, fork-only code under `server/service/openframe/` is exempt from the sentinel requirement. This convention is what lets the team track and reapply OpenFrame-specific deltas whenever the fork re-syncs with upstream Fleet.

**Per-protocol MDM stacks instead of one generic MDM module.** Apple (`server/mdm/apple/`, `cmd/fleet/mdm_apple.go`), Microsoft (`server/mdm/microsoft/`), and Android (`server/mdm/android/`) each get a dedicated package because the underlying protocols (APNs/nanoMDM/DEP/SCEP/VPP vs. Windows MDM/WSTEP vs. Android Enterprise) are different enough that a shared abstraction would leak details in both directions. `cmd/fleet/mdm_apple.go` shows this concretely: `initAppleMDMStorages` builds three distinct NanoMDM-backed storages (MDM, DEP, SCEP) from the MySQL datastore, and `reconcileAppleMDMAPNsAndSCEPAssets`/`reconcileAppleMDMABMAssets` reconcile certificate/key assets between server configuration and the datastore idempotently on startup.

**Tenant-aware server private key.** `cmd/fleet/openframe_private_key_kms.go` wraps the server's private key with Google Cloud KMS (`openframeServerPrivateKeyFromKMS`) rather than relying solely on a config-file secret, and `cmd/fleet/openframe_windows_wstep.go` guards shared-mode boot so each OpenFrame tenant gets its own Windows MDM WSTEP certificate pair — both additions specific to running Fleet as a multitenant OpenFrame service rather than a single-tenant deployment.

**Vulnerability processing can run inline or out-of-band.** The `fleet vuln_processing` subcommand lets operators run NVD/CVE/MSRC/OSV/OVAL scanning (`server/vulnerabilities/`, `cmd/cpe/`, `cmd/cve/`, `cmd/msrc/`, `cmd/osv-processor/`) outside the server's normal cron schedule, decoupling expensive vulnerability-database work from the main API process's cron loop.

**Separate Go modules for tooling that must not ship in the main module zip.** `handbook/go.mod`, `website/go.mod`, and `third_party/vuln-check/go.mod` each declare their own module specifically so that non-server code (documentation tooling, the marketing site, and a dependency-scanning shim) is excluded from the published `github.com/fleetdm/fleet/v4` module. `tools/dibble/go.mod` takes the opposite approach for its activity-seeding tool: it `replace`s `github.com/fleetdm/fleet/v4 => ../..` to build directly against the local checkout, since `dibble` is only ever built from inside this repository.

**Enterprise-only features are package-isolated under `ee/`.** Apple/Microsoft VPP, SCIM, conditional access, Puppet integration, and the Chrome extension agent live under `ee/` (`ee/server/`, `ee/fleetctl/`, `ee/fleetd-chrome/`, `ee/maintained-apps/`, `ee/tools/puppet/`) so that licensing (`ee/server/licensing/licensing.go`) gates them without entangling community-edition code paths. `ee/fleetctl/updates_windows.go` disables `fleetctl updates` (TUF update-repository management) on Windows entirely, because of filesystem-permission model differences from Linux/macOS, rather than attempting a partial Windows implementation.

**Dedicated software-catalog ingesters instead of a single app source.** `ee/maintained-apps/ingesters/homebrew/` and `ee/maintained-apps/ingesters/winget/` are separate ingestion pipelines (invoked from `cmd/maintained-apps/main.go`) that each produce the same `maintained_apps.FMAManifestApp` shape, so Fleet's maintained-software catalog can pull from heterogeneous upstream package registries (Homebrew casks, WinGet manifests) while downstream consumers see one normalized format.

### Local Development Surfaces

The repository ships multiple Docker Compose files for different development and test scenarios rather than one monolithic compose file:

| File | Purpose |
|---|---|
| `docker-compose.yml` | Primary local dev stack — MySQL, a second `mysql_test` instance, MailHog/Mailpit/smtp4dev, Redis, SAML IdP, cAdvisor, Prometheus, LocalStack (AWS emulation), and an S3-compatible object store |
| `docker-compose-redis-cluster.yml` | Six-node Redis cluster topology for testing Redis Cluster mode |
| `tools/upgrade/docker-compose.yml` | Upgrade-path testing: MySQL, Redis, a pinned `fleetdm/fleet` image, and an osquery container |
| `tools/test-orbit-mtls/docker-compose.yml` | mTLS testing harness for the orbit agent |
| `tools/telemetry/docker-compose.yml` | Telemetry/observability stack for local testing |
| `tools/fleetd-linux/docker-compose.yml` | Linux fleetd agent containers (Ubuntu, Fedora, Debian) for cross-distro agent testing |

The frontend is a Yarn-managed workspace (`package.json`, Node `^24.10.0`) built with Webpack and documented through Storybook (`.storybook/main.ts`); `frontend/index.jsx` is its browser entry point. The Go side is a single module rooted at `go.mod` (`module github.com/fleetdm/fleet/v4`, Go 1.26.6).

