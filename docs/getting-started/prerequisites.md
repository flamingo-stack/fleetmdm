## Prerequisites

This page lists what you need installed, configured, and accessible before working with FleetMDM — Flamingo's fork of [Fleet](https://fleetdm.com) for the [OpenFrame](https://openframe.ai) unified MSP platform. It covers the Go/MySQL/Redis API server (`cmd/fleet`), the React/TypeScript web console (`frontend/`), the `fleetctl` CLI, the Chrome-extension agent (`ee/fleetd-chrome`), and the supporting Docker Compose stack.

> Repository: [flamingo-stack/fleetmdm](https://github.com/flamingo-stack/fleetmdm)

Before starting an environment, read `./introduction.md` for an overview of the project, then come back here. Once prerequisites are satisfied, continue to `./quick-start.md`.

---

### Required Software And Versions

| Tool | Required Version | Why | Verified From |
|---|---|---|---|
| Go | 1.26.6 | Builds `fleet`, `fleetctl`, `orbit`, and all `tools/` binaries | `go.mod` (`go 1.26.6`) |
| Node.js | `^24.10.0` | Builds the React/TypeScript web console (`frontend/`) and runs Jest/Storybook | `package.json` (`engines.node`) |
| Yarn | `>=1.22.21` | Package manager for the root frontend workspace (`yarn.lock`, scripts in `package.json`) | `package.json` (`engines.yarn`) |
| Docker and Docker Compose | Current stable | Runs MySQL, Redis, mail test servers, SAML IdP, localstack, and S3-compatible storage for local development | `docker-compose.yml` |
| MySQL | 8.0.44 (image `mysql:8.0.44`) | Primary datastore (also used as `mysql_test` / `mysql_replica_test` services) | `docker-compose.yml` |
| Redis | 6.2 (image `redis:6.2`) | Caching, live-query pub/sub, host status | `docker-compose.yml` |
| make | Any recent GNU Make | Drives the full build/test/lint workflow (`fleet`, `fleetctl`, `serve`, `lint-go`, `test-go`, `dibble`, `openframe-verify` targets) | `Makefile` |
| golangci-lint | Matching `.golangci-incremental.yml` config | Go linting (`make lint-go`) | `Makefile` |
| git | Any recent version | Version metadata (`REVISION`, `BRANCH`) is read from git by the `Makefile` and used in `-ldflags` | `Makefile` |

#### Additional Per-Component Tooling

| Component | Tool | Version | Notes |
|---|---|---|---|
| Android agent (`android/`) | JDK | 17 (toolchain), source/target compatibility 11 | `android/app/build.gradle.kts` |
| Android agent | Android SDK | `compileSdk` 36, `minSdk` 33, `targetSdk` 36 | `android/app/build.gradle.kts` |
| Chrome extension (`ee/fleetd-chrome`) | Node/webpack | `webpack ^5.105.0` | `ee/fleetd-chrome/package.json` |
| `tools/terraform` | Terraform CLI + `tfplugingen-openapi` / `tfplugingen-framework` | — | `tools/terraform/Makefile` |
| `tools/dibble` test-data seeder | Go | 1.26.6 (separate module, `replace` to local checkout) | `tools/dibble/go.mod` |
| `tools/fleet-mcp` | Go binary + `.env` | — | `tools/fleet-mcp/.env.example` |
| `tools/fleet-slackbot` | Node.js + Slack/GitHub/Anthropic credentials | — | `tools/fleet-slackbot/.env.example` |
| Marketing site (`website/`) | Node.js | `^20.18` | `website/package.json` |

> Node and Go are the two hard requirements for the core service and frontend. Everything else in the "additional" table only matters if you touch that specific sub-project.

---

### System Requirements

FleetMDM's `docker-compose.yml` brings up MySQL, two secondary MySQL instances (`mysql_test`, `mysql_replica_test`), Redis, two SMTP test servers (`mailhog`, `mailpit`), a TLS SMTP server (`smtp4dev_test`), a SAML IdP, Prometheus, cAdvisor, localstack, and an S3-compatible store (`rustfs/rustfs`) — all as separate containers. Plan capacity accordingly:

- **CPU**: 4+ cores recommended. Compiling the `fleet` binary (`CGO_ENABLED=1`, `-tags full,fts5,netgo`) plus running the full Compose stack is CPU-intensive.
- **Memory**: 8 GB minimum, 16 GB recommended if running the full Compose stack (three MySQL containers, Redis, Prometheus, cAdvisor, localstack, and the S3 emulator simultaneously) alongside the frontend dev server and Storybook.
- **Disk**: Several GB free for Go module cache, `node_modules`, Docker images/volumes (`mysql-persistent-volume`, `data-s3`), and build artifacts under `build/`.
- **OS**: macOS, Linux, or Windows via WSL. The `Makefile` has explicit branches for `Windows_NT` (binary named `fleet.exe`) versus macOS/Linux (`SHELL := /bin/bash` on Darwin, binary named `fleet`). Script execution and enrollment guides in `assets/scripts/` cover macOS (`enable-scripts-macos.sh`, using `launchctl`/`PlistBuddy`) and Linux (`enable-scripts-linux.sh`, using `systemctl`).
- **Docker platform note**: `docker-compose.yml` lets you override `FLEET_MYSQL_IMAGE` and `FLEET_MYSQL_PLATFORM` (e.g. `arm64v8/mysql:oracle` and `linux/arm64/v8` for Apple Silicon/macOS M1 hosts).
- **Windows caveat**: `fleetctl updates` (TUF update-repository management) is disabled on Windows (`ee/fleetctl/updates_windows.go`) due to filesystem-permission differences; use a Linux or macOS environment for that workflow.

---

### Account And Access Requirements

| Requirement | Purpose |
|---|---|
| GitHub access to `flamingo-stack/fleetmdm` | Clone the repository and open pull requests (this org does not use GitHub Issues/Discussions — see Community below) |
| Docker Hub / registry pull access | Pull base images referenced in `docker-compose.yml` (`mysql:8.0.44`, `redis:6.2`, `mailhog/mailhog`, `axllent/mailpit`, `rnwood/smtp4dev:v3`, `fleetdm/docker-idp`, `gcr.io/cadvisor/cadvisor`, `prom/prometheus`, `localstack/localstack:4.5`, `rustfs/rustfs`) |
| `ghcr.io/flamingo-stack/fleetmdm` registry access (maintainers only) | Pull/push the published container image and Helm chart from the release pipeline (`ghcr.io/flamingo-stack/fleetmdm/fleet`, `oci://ghcr.io/flamingo-stack/fleetmdm/helm-charts/fleet`) |
| A running Fleet instance plus an API token | Required for `fleetctl` commands (`fleetctl config set --address ... --token ...`), the vulnerability dashboard, and the Fleet MCP server; generate the token under Fleet's Settings > Integrations > API as referenced in `tools/fleet-mcp/.env.example` |
| Slack bot and app tokens (optional) | Only needed to run `tools/fleet-slackbot` — see `tools/fleet-slackbot/.env.example` |
| Anthropic API key (optional) | Only needed for the CI auto-fix feature of `tools/fleet-slackbot` |
| GitHub personal access token (optional) | Only needed for `tools/fleet-slackbot`'s GitOps automation against `GITHUB_REPO` |
| OpenMSP Slack community membership | This organization manages discussion and support through Slack rather than GitHub Issues/Discussions — see [openmsp.ai](https://www.openmsp.ai/) |

> Refer to your environment configuration for actual credential values; none are hard-coded in this repository beyond local-development defaults in `docker-compose.yml` (e.g. the `mysql`/`insecure` development database password).

#### Community And Support

This project does not use GitHub Issues or GitHub Discussions. All community support, questions, and discussion happen on the OpenMSP Slack community:

- Website: [openmsp.ai](https://www.openmsp.ai/)
- Slack invite: [join.slack.com/t/openmsp/shared_invite/zt-36bl7mx0h-3~U2nFH6nqHqoTPXMaHEHA](https://join.slack.com/t/openmsp/shared_invite/zt-36bl7mx0h-3~U2nFH6nqHqoTPXMaHEHA)

Pull requests against [flamingo-stack/fleetmdm](https://github.com/flamingo-stack/fleetmdm/pulls) are still the mechanism for proposing code changes.

---

### Environment Variables Needed

FleetMDM's own configuration is primarily driven by `fleet serve` flags/config file/environment variables (precedence: CLI flags > environment variables > config file > defaults, as documented by `fleet config_dump` in `cmd/fleet/config_dump.go`). The variables below come directly from the Compose and tooling files in this repository.

#### Core Server / Database (`docker-compose.yml`, `Makefile`)

| Variable | Default (dev) | Purpose |
|---|---|---|
| `FLEET_MYSQL_IMAGE` | `mysql:8.0.44` | Override the MySQL image (e.g. for MariaDB testing or Apple Silicon) |
| `FLEET_MYSQL_PLATFORM` | `linux/x86_64` | Override the MySQL container platform |
| `FLEET_MYSQL_PORT` | `3306` | Host port mapping for the primary `mysql` service |
| `FLEET_MYSQL_TEST_PORT` | `3307` | Host port mapping for `mysql_test` |
| `FLEET_MYSQL_REPLICA_TEST_PORT` | `3310` | Host port mapping for `mysql_replica_test` |
| `FLEET_REDIS_IMAGE` | `redis:6.2` | Override the Redis image |
| `FLEET_REDIS_PORT` | `6379` | Host port mapping for Redis |
| `FLEET_MAILHOG_WEB_PORT` / `FLEET_MAILHOG_SMTP_PORT` | `8025` / `1025` | Mailhog UI/SMTP ports |
| `FLEET_MAILPIT_WEB_PORT` / `FLEET_MAILPIT_SMTP_PORT` | `8026` / `1026` | Mailpit UI/SMTP ports |
| `FLEET_SMTP4DEV_WEB_PORT` / `FLEET_SMTP4DEV_SMTP_PORT` | `8028` / `1027` | TLS-enabled SMTP test server ports |
| `FLEET_SAML_IDP_HTTP_PORT` / `FLEET_SAML_IDP_HTTPS_PORT` | `9080` / `9443` | SAML IdP container ports |
| `FLEET_CADVISOR_PORT` | `5678` | cAdvisor monitoring UI port |
| `FLEET_PROMETHEUS_PORT` | `9090` | Prometheus UI port |
| `FLEET_LOCALSTACK_PORT` / `FLEET_LOCALSTACK_LEGACY_PORT` | `4566` / `4571` | localstack AWS-emulation endpoints (firehose, kinesis, s3, iam, sts, secretsmanager) |
| `FLEET_S3_PORT` / `FLEET_S3_CONSOLE_PORT` | `9000` / `9001` | S3-compatible storage (`rustfs`) API/console ports |
| `GO_BUILD_RACE_ENABLED` | unset | Enables the Go race detector in `make build`/`make serve` |
| `CI_TEST_PKG` | unset (`main`) | Selects which bundle of Go tests `make test-go` runs (`fast`, `service`, `scripts`, `mysql`, `fleetctl`, `vuln`, `activity`, `main`) |
| `PKG_TO_TEST` | `""` | Packages passed to `make run-go-tests` / `make debug-go-tests` |
| `USE_GOTESTSUM` | unset | Switches `make .run-go-tests` to use `gotestsum` instead of `go test` |
| `VERSION` | derived from branch/git describe | Embedded into the binary via `-ldflags` (`tools/version-from-branch.sh`) |

#### Upgrade Test Stack (`tools/upgrade/docker-compose.yml`)

| Variable | Default | Purpose |
|---|---|---|
| `FLEET_VERSION` | `latest` | Which `fleetdm/fleet` image tag to run against MySQL/Redis in the upgrade-test harness |
| `ENROLL_SECRET` | `foobar` | Enrollment secret used by the osquery test container |

#### Fleet MCP Server (`tools/fleet-mcp/.env.example`)

| Variable | Required | Purpose |
|---|---|---|
| `PORT` | No (default `8080`) | SSE transport port (ignored in stdio mode) |
| `MCP_AUTH_TOKEN` | **Yes** | Bearer token MCP clients must send; generate with `openssl rand -hex 32` |
| `MCP_AUTH_TOKEN_FILE` | No | Alternative to `MCP_AUTH_TOKEN`, reads the token from a file (wins if set) |
| `FLEET_BASE_URL` | **Yes** | Base URL of the target Fleet instance |
| `FLEET_API_KEY` | **Yes** | Fleet API token (Settings > Integrations > API in Fleet) |
| `FLEET_API_KEY_FILE` | No | Alternative to `FLEET_API_KEY`, reads the token from a file (wins if set) |
| `LOG_LEVEL` | No (default `info`) | `debug` / `info` / `warn` / `error` |
| `FLEET_TLS_SKIP_VERIFY` | No | Dev/test only; skip TLS verification against self-signed Fleet |
| `FLEET_CA_FILE` | No | Path to a PEM CA certificate to trust a self-signed Fleet instance |

#### Fleet Slackbot (`tools/fleet-slackbot/.env.example`)

| Variable | Required | Purpose |
|---|---|---|
| `SLACK_BOT_TOKEN` / `SLACK_APP_TOKEN` | Yes | Slack bot/app-level tokens |
| `GITHUB_TOKEN` | Yes | GitHub API token for GitOps automation |
| `GITHUB_REPO` | Yes | Target repo for GitOps PRs (e.g. `fleetdm/fleet`) |
| `GITHUB_BASE_BRANCH` | No (default `main`) | Base branch for generated PRs |
| `GITOPS_BASE_PATH` | No (default `it-and-security`) | GitOps config path |
| `GITHUB_BOT_USERNAME` | Yes | Bot account username |
| `ANTHROPIC_API_KEY` / `ANTHROPIC_MODEL` | Yes (for AI auto-fix) | Claude API access |
| `GITHUB_WEBHOOK_SECRET` | Yes | Validates incoming GitHub webhooks |
| `PORT` | No (default `3000`) | Webhook listener port |
| `GITOPS_CI_CHECK_NAME` | No (default `fleet-gitops`) | CI check name to watch |
| `CI_AUTO_FIX` | No (default `true`) | Toggles automatic CI fix behavior |
| `FLEET_MCP_URL` | Yes | URL of the Fleet MCP server's SSE endpoint |
| `FLEET_MCP_AUTH_TOKEN` | Yes | Bearer token for the Fleet MCP server |

#### Host Assignment Test Script (`openframe/scripts/test_host_assignments.sh`)

| Variable | Default | Purpose |
|---|---|---|
| `FLEET_URL` | `https://localhost:8080` | Target Fleet server for the host-assignment endpoint test suite |
| `FLEET_TOKEN` | (placeholder in script) | API bearer token; override with your own token |

#### Agent / Orbit Script Variables

| Variable | Set By | Purpose |
|---|---|---|
| `ORBIT_ENABLE_SCRIPTS` | `assets/scripts/enable-scripts-linux.sh` / `enable-scripts-macos.sh` | Enables Fleet script execution on an enrolled host (`/etc/default/orbit` on Linux, the LaunchDaemon plist on macOS) |

> This repository also carries an OpenFrame-specific fork layer (multitenancy, Redis key-prefixing, KMS-wrapped server keys) documented in `../reference/architecture/overview.md`. Those fork behaviors are reached through the same `fleet serve` configuration surface (`fleet config_dump`), not through separate environment variables listed here.

---

### Verification Commands To Check Readiness

Run these from the repository root after installing the tools above and before attempting setup:

```bash
# Go toolchain — must report 1.26.6 or compatible
go version

# Node.js — must satisfy ^24.10.0
node --version

# Yarn — must satisfy >=1.22.21
yarn --version

# Docker and Compose
docker --version
docker compose version

# make and git
make --version
git --version
```

Verify the Go module graph resolves and the repository's own fork packages build cleanly:

```bash
# Confirms go.mod dependencies resolve
go mod download

# Builds the fleet and fleetctl binaries (also runs .prefix/.pre-build/.pre-fleet targets)
make build
```

Verify the frontend toolchain:

```bash
# Installs frontend dependencies declared in package.json
yarn install

# Runs ESLint over frontend/**/*.{js,jsx,ts,tsx}
yarn lint

# Runs the Jest suite under frontend/test/jest.config.js
yarn test
```

Bring up the local development dependency stack and confirm containers are healthy:

```bash
# Starts MySQL, Redis, mail servers, SAML IdP, Prometheus, cAdvisor, localstack, and S3 storage
docker compose up -d

# Confirms containers are running
docker compose ps
```

Run the OpenFrame fork sanity check (fast tier, no Docker required) to confirm the fork layer is intact:

```bash
make openframe-verify
```

> `make openframe-verify` runs `bash openframe/scripts/verify.sh`, which builds the fork-touched packages, runs `go vet`, checks for `OPENFRAME(...)` sentinel-comment coverage, and runs the pure-logic Redis key-prefix unit tests. Set `MYSQL_TEST=1` (with Docker running) to additionally include the MySQL-backed fork migration test.

Once the server is built, confirm it starts and reports version information:

```bash
# Prints full version information
./build/fleet version --full

# Dumps the fully-merged configuration (CLI flags > env vars > config file > defaults)
./build/fleet config_dump
```

If all of the above succeed, your environment is ready to continue to the setup and local-development guides referenced from `../development/setup/environment.md` and `../development/setup/local-development.md`.

---

### Notes On Build Flags

The active review rules for this repository require production builds to compile with `CGO_ENABLED=0` and `-trimpath` for reproducible, fully static binaries (see rule `OPENFRAM-010-8`). The default `make fleet`/`make fleetctl` developer targets in the `Makefile` use `CGO_ENABLED=1` (required for the Go race detector and SQLite/FTS5 support via the `full,fts5,netgo` build tags); the static, CI-equivalent build is available as `make fleet-static`. Keep this distinction in mind when comparing a local build to what ships in the `ghcr.io/flamingo-stack/fleetmdm/fleet` image.
