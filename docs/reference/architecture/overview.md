# fleetmdm Module Documentation

## Overview

FleetMDM is Flamingo's fork of the open-source [Fleet](https://fleetdm.com) device management platform, extended for the [OpenFrame](https://openframe.ai) unified MSP ecosystem. It provides cross-platform device management (Windows, macOS, Linux, ChromeOS, iOS/iPadOS, Android) backed by osquery agents and MDM protocols, enriched with OpenFrame multitenancy, Kafka → Pinot streaming analytics, and Flamingo AI capabilities.

The repository is both a Go backend service (API server, cron scheduler, MDM orchestration) and a React/TypeScript web console, distributed as a single `fleet` binary plus the `fleetctl` CLI and a Chrome-extension agent.

## Architecture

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

The core server process (`cmd/fleet`) exposes a REST API consumed by agents (`orbit`), the web console (`frontend/`), and `fleetctl`. It persists state to MySQL, caches and coordinates live queries through Redis, stores installers/carves in S3-compatible storage, and streams inventory/compliance events toward Kafka and Pinot for OpenFrame analytics. A series of OpenFrame-specific forks — clearly delimited by `OPENFRAME(...)` sentinel comments in otherwise-upstream files — add multitenancy, a bearer-token agent auth manager, KMS-wrapped server private keys, and tenant-scoped Redis namespacing.

## Core Components

| Component | Location | Language | Responsibility |
|---|---|---|---|
| Fleet Server | `cmd/fleet/` | Go | Main API server, cron scheduling, MDM orchestration, serve/prepare/config_dump/version commands |
| Web Console | `frontend/` | React 18 / TypeScript | Operator UI for managing devices, policies, and software |
| `fleetd` / orbit agent | `orbit/` | Go | Device-side agent: enrollment, config polling, script execution |
| Base/Device/Orbit HTTP clients | `client/` | Go | Shared HTTP client logic (`BaseClient`, `DeviceClient`, `OrbitClient`) used by orbit and Fleet Desktop |
| MySQL Datastore | `server/datastore/mysql/` | Go | Primary persistence for inventory, policies, software |
| Redis Layer | `server/datastore/redis/`, `cmd/fleet/redis.go` | Go | Caching, live query pub/sub, host status tracking |
| Apple MDM Stack | `server/mdm/apple/`, `cmd/fleet/mdm_apple.go` | Go | APNs push, nanoMDM, DEP, SCEP, VPP |
| Microsoft MDM | `server/mdm/microsoft/` | Go | Windows MDM protocol, Entra/Azure integration, WSTEP certs |
| Android MDM | `server/mdm/android/` | Go | Android Enterprise service |
| Vulnerability Engine | `server/vulnerabilities/`, `cmd/cpe/`, `cmd/cve/`, `cmd/msrc/`, `cmd/osv-processor/`, `cmd/winoffice/` | Go | NVD/CVE/MSRC/OSV/OVAL scanning and feed generation |
| OpenFrame Integration | `server/service/openframe/` | Go | Multitenancy auth manager (`OpenFrameAuthorizationManager`), machine-identity provider, token rotation |
| `fleetctl` CLI | `cmd/fleetctl/`, `ee/fleetctl/` | Go | GitOps apply, query runner, package builder, TUF update management |
| Chrome Extension | `ee/fleetd-chrome/` | TypeScript | Browser-based osquery agent for ChromeOS |
| Maintained Apps | `ee/maintained-apps/` | Go | Homebrew/WinGet app-catalog ingestion for software management |
| Cron Registration | `cmd/fleet/cron.go`, `cmd/fleet/cron_registration.go` | Go | Registers cleanup, vulnerability, MDM, and premium cron schedules |
| OTEL/Observability | `cmd/fleet/otel.go` | Go | Trace/metric/log providers for SigNoz/OTLP |
| Marketing Site | `website/` | Node.js / Sails | `fleetdm.com` marketing site (Sails app) |
| Load-test Agent | `cmd/osquery-perf/` | Go | Synthetic osquery agent for performance testing |

## Component Relationships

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

## Data Flow

### Agent Enrollment And Inventory Sequence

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

## Key Files

- `cmd/fleet/main.go` — process entrypoint; registers `serve`, `prepare`, `config_dump`, `version`, and `vuln_processing` subcommands.
- `cmd/fleet/serve.go` — `createServeCmd`/`runServeCmd`: wires datastore, Redis, MDM stacks, logging, OTEL, and all HTTP endpoints for the main server process.
- `cmd/fleet/cron_registration.go` — `startCronSchedules` and the domain-grouped `register*Crons` helpers that start every background job.
- `cmd/fleet/datastore.go` — `initDatastore`/`buildMySQLOpts`: constructs the MySQL connection pool and carve store.
- `cmd/fleet/redis.go` — `initRedis`/`buildRedisPoolConfig`: builds the Redis pool and the `mysqlredis`/`cached_mysql` wrapper chain, including the OpenFrame `KeyPrefix` tenant namespacing.
- `cmd/fleet/mdm_apple.go` — Apple MDM storage/push-service bootstrap and APNs/SCEP asset reconciliation.
- `cmd/fleet/openframe_private_key_kms.go` — wraps the server private key with Google Cloud KMS (`openframeServerPrivateKeyFromKMS`).
- `cmd/fleet/openframe_windows_wstep.go` — guards shared-mode boot so each OpenFrame tenant gets its own Windows MDM WSTEP pair.
- `client/base_client.go`, `client/device_client.go`, `client/orbit_client.go` — shared HTTP client stack used by `orbit` and Fleet Desktop; `orbit_client.go` carries the OpenFrame bearer-token `authManager`/`machineIdProvider` fields.
- `client/orbit_identifier_openframe.go`, `client/orbit_reenroll_openframe.go` — OpenFrame-specific identity-move and 401-streak-persistence logic for orbit re-enrollment.
- `server/service/openframe/openframe_authorization_manager.go` — defines `OpenFrameAuthorizationManager`, the multitenancy auth manager referenced throughout the agent/client code.
- `server/utils.go` — shared crypto/random/template helpers (`GenerateRandomPwd`, `DecodePrivateKeyPEM`, `GetTemplate`).
- `cmd/fleetctl/main.go` — `fleetctl` CLI entrypoint, including the `goquery` subcommand wiring.
- `ee/fleetctl/updates.go` — TUF-based update-repository management (`fleetctl updates`), Enterprise-licensed.
- `ee/maintained-apps/maintained_apps.go` — shared types (`FMAManifestApp`, `Ingester`) for the Homebrew/WinGet maintained-app catalog.
- `frontend/index.jsx`, `frontend/router` — web console bootstrap and routing.
- `webpack.config.js`, `.storybook/main.ts` — frontend build and component-story tooling.

## Dependencies

FleetMDM's position in the organization's code graph (from `get_repo_ecosystem`) shows it as a **service** with no recorded upstream dependencies or downstream consumers in the indexed graph — coverage is **partial**, so this does not prove no other repository builds on it; it means no fresh snapshot currently records such an edge.

### Published artifacts

| Ecosystem | Artifact | Version |
|---|---|---|
| go | `github.com/fleetdm/fleet/v4` | — |
| go | `fleetdm-handbook` | — |
| go | `github.com/fleetdm/fleet/v4/tools/ci/apiparamcheck` | — |
| go | `github.com/fleetdm/fleet/v4/tools/ci/setboolcheck` | — |
| go | `github.com/fleetdm/fleet/v4/tools/dibble` | — |
| go | `fleet-mcp` | — |
| go | `fleetdm/gm` | — |
| go | `bitlocker` | — |
| go | `qacheck` | — |
| go | `github.com/fleetdm/fleet/tools/screencap` | — |
| go | `github.com/fleetdm/fleet/v4/tools/snapshot` | — |
| go | `terraform-provider-fleetdm` | — |
| go | `fleetdm-website` | — |
| npm | `fleetd-for-chrome` | 1.3.5 |
| npm | `fleet-slackbot` | 1.0.0 |
| npm | `fleetctl` | v4.86.2 |
| npm | `@eashaw/sails-generate-landing-page` | 1.0.0 |

### Delivery chain

The repository's CI/CD pipeline publishes a Helm chart and a container image, and the Helm chart in turn pulls third-party charts and images:

| Kind | From | To | Detail |
|---|---|---|---|
| CI chart | `release` workflow | `oci://ghcr.io/flamingo-stack/fleetmdm/helm-charts/fleet` | `./charts/fleet` |
| CI image | `goreleaser` | `ghcr.io/flamingo-stack/fleetmdm/fleet` | docker fleet-amd64 |
| Chart dependency | `charts/fleet` | Bitnami `mysql` chart | 9.12.5 |
| Chart dependency | `charts/fleet` | Bitnami `redis` chart | 18.1.6 |
| Chart image | `charts/fleet` | `fleetdm/fleet` | v4.81.2 |
| Chart image | `charts/fleet` | `gcr.io/cloud-sql-connectors/cloud-sql-proxy` | 2.25.0-alpine (gke.cloudSQL) |
| Chart image | `charts/tuf` | `nginx` | — |
| Terraform release | infra `signoz` modules (dogfood + loadtesting) | SigNoz / AWS Load Balancer Controller Helm releases | observability stack |

### Notable third-party Go dependencies seen in source

Beyond the pinned manifest data above, the code itself imports (non-exhaustively): `github.com/spf13/cobra` (CLI command trees), `github.com/go-kit/kit` (endpoint/metrics middleware), `go.opentelemetry.io/otel` and its OTLP gRPC exporters (tracing/metrics/logs to SigNoz), `google.golang.org/api/cloudkms` (server private key wrapping), `github.com/getsentry/sentry-go`, `github.com/prometheus/client_golang`, `github.com/urfave/cli/v2` (fleetctl), `github.com/theupdateframework/go-tuf` (TUF update repository management), and `github.com/pandatix/nvdapi` (NVD CVE/CPE ingestion). These are consumed directly in Go source under `cmd/`, `server/`, and `ee/`, not published by this repository.

### OpenFrame fork boundary

Per the active review rule `FLEETMDM-001`, every change to a file that originates from upstream `fleetdm/fleet` must be wrapped in `// >>> OPENFRAME(<slug>): <why>` / `// <<< OPENFRAME(<slug>)` sentinel comments (see `cmd/fleet/cron_registration.go`, `client/orbit_client.go`, `cmd/fleet/openframe_windows_wstep.go` for examples). Net-new fork-only code under `server/service/openframe/` and similar paths is exempt. This convention is what lets the fork track and reapply its OpenFrame-specific deltas across upstream Fleet syncs.

## CLI Commands

```bash
# Start the server
fleet serve --dev --dev_license

# Run database migrations
fleet prepare db

# Dump merged configuration (CLI flags > env > file > defaults)
fleet config_dump

# Print version information
fleet version --full

# Run vulnerability processing outside the server's cron schedule
fleet vuln_processing --lock_duration=60m

# Apply GitOps configuration
fleetctl gitops --config fleet.yml --fleet-url http://localhost:8080

# Run a live query across hosts
fleetctl query --hosts hostname --query "SELECT * FROM os_version"

# Build an enrollment package
fleetctl package --type=pkg --fleet-url=http://localhost:8080 --enroll-secret=<secret>

# Manage TUF update repository (Enterprise, Linux/macOS only)
fleetctl updates init --path .
```

The `fleet serve` command boots the full API server (datastore, Redis, MDM stacks, OTEL, cron schedules); `fleet prepare db` runs schema/data migrations and, under OpenFrame multitenancy, acquires a named MySQL advisory lock (`AcquireOpenframeMigrationLock`) before migrating, then runs the fork-only `MigrateOpenframe` step for host-assignment tables. `fleetctl updates` is disabled on Windows (`ee/fleetctl/updates_windows.go`) due to filesystem-permission model differences and instead points operators to a Linux/macOS environment.
