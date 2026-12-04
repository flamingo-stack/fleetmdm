
# First Steps

This guide walks you through what to do right after you have FleetMDM running, using the paths and commands that exist in this repository. It assumes you followed `./quick-start.md` (or `./prerequisites.md` if you are still choosing a setup path) and now have a `fleet serve` process answering requests, whether that is a local Docker Compose stack, a Kubernetes/Helm deployment, or a build from source.

> FleetMDM is Flamingo's fork of the open-source [Fleet](https://fleetdm.com) device management platform, extended for the [OpenFrame](https://openframe.ai) MSP ecosystem. The server binary is `cmd/fleet`, the CLI is `fleetctl` (`cmd/fleetctl/`), and the web console lives under `frontend/`. See `../reference/architecture/overview.md` for the full component map and `../diagrams/architecture/README.md` for the rendered diagrams.

## Before You Begin

If you have not yet installed FleetMDM, go back to `./quick-start.md`. The available bootstrap paths recorded in this repository are, in order of how the setup tooling prefers them:

1. A CLI entrypoint, `server/mdm/nanomdm/cli/cli.go`, used for the Apple MDM/nanoMDM side of the stack.
2. Shell scripts, including `openframe/scripts/verify.sh` (post-install verification) and `openframe/scripts/test_host_assignments.sh`.
3. Docker Compose files at the repository root and under `test/` and `tools/`: `docker-compose.yml`, `docker-compose-redis-cluster.yml`, `tools/upgrade/docker-compose.yml`, `tools/test-orbit-mtls/docker-compose.yml`, and `tools/telemetry/docker-compose.yml`.

## The First 5 Things To Do After Installation

### 1. Confirm The Server Is Actually Up

Check the merged configuration and the running version before touching anything else:

```bash
# Dump the parsed configuration in YAML (CLI flags > env vars > config file > defaults)
fleet config_dump

# Print full version information
fleet version --full
```

`fleet config_dump` is implemented in `cmd/fleet/config_dump.go` and merges configuration from four sources in that precedence order, so it is the fastest way to see what the running process actually resolved — useful when environment variables and a config file disagree.

### 2. Point `fleetctl` At Your Server And Authenticate

`fleetctl` is the CLI client (`cmd/fleetctl/fleetctl/`) and needs its own context before it can talk to the server:

```bash
fleetctl config set --address https://your-fleet-instance.example.com
fleetctl login
```

Internally, `fleetctl` stores contexts (address, token, TLS settings, custom headers) in a config file and resolves them through `clientFromCLI`/`clientConfigFromCLI` (`cmd/fleetctl/fleetctl/api.go`, `cmd/fleetctl/fleetctl/config.go`). If the server has SSO enabled, `fleetctl login` with email/password will not work — the client checks `SSOSettings()` and tells you to authenticate with an API token instead (see the `ssoAuthInstructions` message in `cmd/fleetctl/fleetctl/api.go`).

On Windows, you must also configure either `--rootca` or `--tls-skip-verify`; `unauthenticatedClientFromConfig` refuses to proceed otherwise.

### 3. Run Database Migrations (If You Manage The Deployment Yourself)

If you are not relying on an init container or managed migration step, run:

```bash
fleet prepare db
```

This runs schema and data migrations. Refer to your environment configuration for how this step is wired into your deployment (init container, Helm hook, or manual step) — it is not something to run casually against a shared database without reviewing your rollout process first.

### 4. Enroll Your First Hosts

With the server reachable and `fleetctl` authenticated, build and distribute an enrollment package:

```bash
fleetctl package --type=pkg --fleet-url=http://localhost:8080 --enroll-secret=<secret>
```

This is the first real "feature" most teams exercise: getting a `fleetd`/`orbit` agent checked in. The detailed walkthrough — including enroll secrets, package types per platform, and verifying a host shows up — continues in `./how-to/enroll-hosts-into-fleet.md`.

### 5. Run A Live Query To Prove End-To-End Connectivity

Once at least one host is enrolled, confirm the whole pipeline (agent → API → MySQL → back to CLI) works:

```bash
fleetctl query --hosts hostname --query "SELECT * FROM os_version"
```

If this returns data, your agent, server, and datastore are all talking to each other correctly.

## Common Initial Configuration

### Choosing A Deployment Shape

The repository supports more than one way to run the stack in production, each documented as its own how-to:

- Docker Compose, using the root `docker-compose.yml` (and `docker-compose-redis-cluster.yml` if you need a clustered Redis) — continues in `./how-to/deploy-fleet-with-docker-compose.md`.
- Kubernetes via the Helm chart at `charts/fleet` — continues in `./how-to/deploy-fleet-on-kubernetes.md`. The chart's own dependencies are pinned in `charts/fleet/Chart.yaml` (Bitnami `mysql` 9.12.5, Bitnami `redis` 18.1.6) and it defaults to the `fleetdm/fleet` image at `v4.81.2` plus `gcr.io/cloud-sql-connectors/cloud-sql-proxy` for GKE Cloud SQL, per `charts/fleet/values.yaml`.

### Managing Configuration As Code

Rather than click through settings by hand, most teams should move configuration into GitOps once the server is reachable:

```bash
fleetctl gitops --config fleet.yml --fleet-url http://localhost:8080
```

`fleetctl generate-gitops` (`cmd/fleetctl/fleetctl/generate_gitops.go`) and `fleetctl gitops` (`cmd/fleetctl/fleetctl/gitops.go`) let you declare teams, policies, and software in YAML and apply it idempotently. The full procedure, including file layout, continues in `./how-to/manage-fleet-configuration-with-gitops.md`.

### Server-Side Config Sources

`fleet serve` (`cmd/fleet/serve.go`) wires the datastore, Redis, MDM stacks, logging, and OTEL from a `FleetConfig` struct that is populated, in precedence order, from CLI flags, environment variables, a YAML config file, and defaults — exactly as `fleet config_dump` describes. Key pieces you will likely touch early:

| Area | Where it is wired |
|---|---|
| MySQL connection pool | `cmd/fleet/datastore.go` (`initDatastore`, `buildMySQLOpts`) |
| Redis pool / tenant key prefixing | `cmd/fleet/redis.go` (`initRedis`, `buildRedisPoolConfig`) |
| Apple MDM / APNs / SCEP | `cmd/fleet/mdm_apple.go` |
| Windows MDM WSTEP certs (OpenFrame multitenancy) | `cmd/fleet/openframe_windows_wstep.go` |
| Server private key wrapped via KMS | `cmd/fleet/openframe_private_key_kms.go` |
| OTEL tracing/metrics/logs | `cmd/fleet/otel.go` |
| Background jobs (cleanup, vulnerabilities, MDM, premium) | `cmd/fleet/cron_registration.go` |

A development-mode convenience path exists in `cmd/fleet/main.go` (`applyDevFlags`): when running against the local Docker Compose stack, it fills in sane defaults for MySQL password and S3-compatible storage (carves and software installers buckets) so you do not have to set every value by hand while developing.

### Deploying Software To Managed Hosts

Once hosts are enrolled, a very common next configuration task is pushing installers out to them instead of relying only on live queries and policies. That workflow continues in `./how-to/deploy-software-packages-to-hosts.md`.

## Exploring Key Features

FleetMDM combines a Go API server, cron-driven background processing, and a React/TypeScript web console. The pieces worth exploring first:

```mermaid
flowchart TD
    WinAgent["Windows Agent (fleetd/orbit)"]
    MacAgent["macOS Agent (fleetd/orbit)"]
    LinuxAgent["Linux Agent (fleetd/orbit)"]
    ChromeExt["Chrome Extension (fleetd-chrome)"]
    GW["OpenFrame Gateway"]
    FleetAPI["Fleet Server API (Go)"]
    MySQL["MySQL"]
    Redis["Redis"]
    WebUI["React / TypeScript Web Console"]

    WinAgent --> GW
    MacAgent --> GW
    LinuxAgent --> GW
    ChromeExt --> GW
    GW --> FleetAPI
    FleetAPI --> MySQL
    FleetAPI --> Redis
    WebUI --> FleetAPI
```

### Device Inventory And Live Queries

Agents (`client/orbit_client.go`, `client/device_client.go`, `client/base_client.go`) enroll, poll for configuration, and report osquery results back over HTTP. Try:

```bash
fleetctl get hosts
fleetctl query --hosts hostname --query "SELECT * FROM system_info"
```

### MDM Protocols Across Platforms

The server bundles protocol-specific stacks: Apple MDM (APNs push, nanoMDM, DEP, SCEP, VPP) wired from `cmd/fleet/mdm_apple.go`, Microsoft/Windows MDM (WSTEP certs, Entra/Azure integration) touched via `cmd/fleet/openframe_windows_wstep.go`, and Android Enterprise under `server/mdm/android/`. Use `fleetctl mdm` (`cmd/fleetctl/fleetctl/mdm.go`) to inspect and manage MDM profiles once devices are enrolled.

### GitOps-Managed Teams, Policies, And Scripts

Instead of configuring teams and policies by hand, declare them as YAML and apply with `fleetctl gitops` or `fleetctl apply` (`cmd/fleetctl/fleetctl/apply.go`). Scripts can be run against hosts with `fleetctl scripts` (`cmd/fleetctl/fleetctl/scripts.go`).

### Vulnerability Processing

FleetMDM ships a vulnerability engine spanning `server/vulnerabilities/`, `cmd/cpe/`, `cmd/cve/`, `cmd/msrc/`, `cmd/osv-processor/`, and `cmd/winoffice/`, driven by feeds (NVD, MSRC, OSV, OVAL). It normally runs on the server's own cron schedule, but you can trigger it standalone:

```bash
fleet vuln_processing --lock_duration=60m
```

### Maintained App Catalog

`ee/maintained-apps/` ingests Homebrew and WinGet catalogs (see `ee/maintained-apps/ingesters/homebrew/ingester.go` and `ee/maintained-apps/ingesters/winget/ingester.go`) so you can deploy well-known third-party software without hand-building installers yourself — this is the catalog behind the software-deployment workflow in `./how-to/deploy-software-packages-to-hosts.md`.

### Enterprise TUF Update Repository

If you are on an Enterprise license and need to pin or control agent auto-update channels, `fleetctl updates` (`ee/fleetctl/updates.go`) manages a TUF-based update repository:

```bash
fleetctl updates init --path .
```

Note that this subcommand is disabled on Windows (`ee/fleetctl/updates_windows.go`) because of filesystem-permission model differences; run it from a Linux or macOS environment instead.

### Browser-Based Agent For ChromeOS

`ee/fleetd-chrome/` is a Chrome extension (published as the `fleetd-for-chrome` npm package, version 1.3.5) that acts as an osquery-style agent for ChromeOS devices, reporting tables like `chrome_extensions`, `os_version`, and `system_info` back to the server (see `ee/fleetd-chrome/src/tables/`).

### Web Console

The operator UI under `frontend/` is a React 18 / TypeScript single-page app, bootstrapped from `frontend/index.jsx` and routed via `frontend/router`. It is built with webpack (`webpack.config.js`) and documented in component form via Storybook (`.storybook/main.ts`), run locally with:

```bash
npm run storybook
```

### OpenFrame Multitenancy Layer

If you are running FleetMDM as part of the broader OpenFrame platform, the fork-specific multitenancy logic lives in `server/service/openframe/` (notably `OpenFrameAuthorizationManager`), with client-side counterparts in `client/orbit_identifier_openframe.go` and `client/orbit_reenroll_openframe.go`. Per the repository's active review rule `FLEETMDM-001`, any edit to a file inherited from upstream `fleetdm/fleet` must be wrapped in `// >>> OPENFRAME(<slug>): <why>` / `// <<< OPENFRAME(<slug>)` sentinel comments — net-new code under `server/service/openframe/` is exempt from this requirement. Keep this in mind before modifying shared files; it is what lets the fork reapply its deltas across upstream Fleet syncs.

## Where To Get Help

This project does not use GitHub Issues or GitHub Discussions. All community support, questions, and discussion happen on the OpenMSP Slack community:

- Website: [https://www.openmsp.ai/](https://www.openmsp.ai/)
- Slack invite: [https://join.slack.com/t/openmsp/shared_invite/zt-36bl7mx0h-3~U2nFH6nqHqoTPXMaHEHA](https://join.slack.com/t/openmsp/shared_invite/zt-36bl7mx0h-3~U2nFH6nqHqoTPXMaHEHA)

For engineering-facing material once you are ready to contribute code rather than just operate the platform, see:

- `../development/README.md` for the development overview.
- `../development/setup/environment.md` and `../development/setup/local-development.md` for a local dev environment.
- `../development/architecture/README.md` for a deeper architectural walkthrough.
- `../development/security/README.md` for security practices.
- `../development/testing/README.md` for how tests are organized and run.
- `../development/contributing/guidelines.md` before opening a pull request.

## Next: Pick A Deployment And Go Deeper

From here, the natural continuation depends on what you are trying to do next:

- Enrolling more hosts and understanding enroll secrets in depth: `./how-to/enroll-hosts-into-fleet.md`
- Running the full stack with Docker Compose: `./how-to/deploy-fleet-with-docker-compose.md`
- Running the full stack on Kubernetes with the Helm chart: `./how-to/deploy-fleet-on-kubernetes.md`
- Managing teams, policies, and queries as code: `./how-to/manage-fleet-configuration-with-gitops.md`
- Pushing software installers to managed hosts: `./how-to/deploy-software-packages-to-hosts.md`

If you have not yet read the architecture reference, `../reference/architecture/overview.md` and `../reference/architecture/ecosystem.md` describe how the server, datastore, MDM stacks, and OpenFrame integration fit together, and `../diagrams/architecture/README.md` holds the rendered diagram set.
