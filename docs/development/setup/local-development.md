## Local Development

This guide covers cloning FleetMDM, bringing up its local dependencies, running the server and frontend, enabling hot reload, and attaching a debugger. It focuses on the Go server/CLI and the React/TypeScript web console described in the [architecture overview](../../reference/architecture/overview.md).

> For the wider system this repository fits into (published artifacts, delivery chain to `ghcr.io/flamingo-stack/fleetmdm`), see the [ecosystem reference](../../reference/architecture/ecosystem.md).

### Prerequisites

Before you start, review the [Prerequisites](../../getting-started/prerequisites.md) and [Quick Start](../../getting-started/quick-start.md) guides. At minimum you need:

- Go (the module targets Go **1.26.6**, per `go.mod`)
- Node.js **^24.10.0** and Yarn **>=1.22.21** (see the `engines` field in `package.json`)
- Docker and Docker Compose (for MySQL, Redis, and the other local service dependencies)
- `make`

If you plan to debug Go code, also install [Delve](https://github.com/go-delve/delve) (`dlv`), since the Makefile's debug targets and the VS Code launch configuration both drive it.

### Clone And Setup

Clone the fork, not the upstream project:

```bash
git clone https://github.com/flamingo-stack/fleetmdm.git
cd fleetmdm
```

Install JavaScript dependencies with Yarn (the `packageManager` field in `package.json` pins `yarn@1.22.22`):

```bash
yarn install
```

Go dependencies are resolved automatically by the toolchain from `go.mod` the first time you build or test; there is no separate "install" step for Go modules.

#### Bring Up Local Service Dependencies

FleetMDM's local dependencies (MySQL, Redis, mail catchers, SAML IdP, localstack, S3-compatible storage, and observability tools) are defined in `docker-compose.yml` at the repository root. Start them with:

```bash
docker compose up -d mysql redis mailhog
```

Key services defined in `docker-compose.yml` that you can select individually:

| Service | Purpose | Default local port |
|---|---|---|
| `mysql` | Primary datastore | `3306` (`FLEET_MYSQL_PORT`) |
| `mysql_test` | MySQL for running the Go test suite | `3307` (`FLEET_MYSQL_TEST_PORT`) |
| `mysql_replica_test` | MySQL replica for replica-aware tests | `3310` (`FLEET_MYSQL_REPLICA_TEST_PORT`) |
| `redis` | Caching, live-query pub/sub | `6379` (`FLEET_REDIS_PORT`) |
| `mailhog` | Unauthenticated SMTP capture + web UI | `8025` web / `1025` SMTP |
| `mailpit` | SMTP with Basic Auth capture + web UI | `8026` web / `1026` SMTP |
| `smtp4dev_test` | SMTP with TLS | `8028` web / `1027` SMTP |
| `saml_idp` | SAML identity provider for SSO testing | `9080` / `9443` |
| `localstack` | Simulated AWS services (firehose, kinesis, s3, iam, sts, secretsmanager) | `4566` |
| `s3` | S3-compatible object storage (software installers, carves) | `9000` / console `9001` |
| `cadvisor` | Container resource monitoring | `5678` |
| `prometheus` | Metrics scraping, configured via `tools/app/prometheus.yml` | `9090` |

All of these ports are overridable through the environment variables shown in parentheses (for example `FLEET_MYSQL_PORT`), since `docker-compose.yml` reads them with `${VAR:-default}` substitution.

For a Redis Cluster topology instead of standalone Redis, use `docker-compose-redis-cluster.yml`, which stands up a six-node cluster (`redis-cluster-1` through `redis-cluster-6`) plus a `redis-cluster-setup` job that wires them together.

### Running Locally

#### Build And Run The Fleet Server

The `Makefile` is the primary entry point for building and running the server. The `fleet` target compiles the server binary with the tags the project expects:

```bash
make fleet
```

This runs `CGO_ENABLED=1 go build -race=false -tags full,fts5,netgo -o build/fleet ...` against `./cmd/fleet`. A `fleet-dev` variant exists that turns the Go race detector on (`GO_BUILD_RACE_ENABLED_VAR=true`).

> Per the repository's active review rule (`OPENFRAM-010-8`), **production** builds (the release `Makefile` targets and `.goreleaser.yml`) must use `CGO_ENABLED=0` and `-trimpath` for fully static, reproducible binaries. The local `make fleet`/`make fleet-dev` developer targets intentionally use `CGO_ENABLED=1` so cgo-dependent tooling (like the race detector) works; only the race-detector target is the sanctioned exception to the static-build rule, so do not copy `CGO_ENABLED=1` flags into release tooling.

To start the server, use the `serve` (or its alias `up`) target:

```bash
make serve
```

The first time you run `make serve` with no saved arguments, it defaults to:

```bash
./build/fleet serve --server_address=localhost:8080 --dev --dev_license
```

and it persists whatever arguments you pass under `~/.fleet/last-serve-invocation`, so the next plain `make serve` repeats them. Useful variables you can combine with `make serve`:

| Variable | Effect |
|---|---|
| `USE_IP=1` | Binds to the host machine's IP address (via `ipconfig getifaddr en0`) instead of `localhost` |
| `NO_BUILD=true` | Skips rebuilding `fleet` before starting |
| `NO_SAVE=true` | Does not persist the invocation for next time |
| `SHOW=1` | Prints the last saved invocation without starting the server |
| `RESET=1` | Clears the saved invocation file |
| `HELP=1` | Prints `./build/fleet serve --help` |

You can also pass flags directly after `make serve --`, since the Makefile forwards unrecognized CLI arguments to the underlying `fleet serve` invocation.

#### Database Migrations

Before the server can serve traffic against a fresh MySQL instance, run migrations. The `fleet` binary exposes a `prepare db` subcommand (documented in `docs/reference/architecture/overview.md`):

```bash
./build/fleet prepare db
```

#### Build And Run `fleetctl`

```bash
make fleetctl
```

This produces `build/fleetctl`. A `fleetctl-dev` target builds it with the race detector enabled, same pattern as `fleet-dev`.

#### Run The Frontend / Storybook

The web console lives under `frontend/` and is bootstrapped through `package.json` scripts:

```bash
yarn storybook
```

This runs `storybook dev -p 6006`, serving the component explorer defined by `.storybook/main.ts` (which wires up SCSS loaders, a `node-sql-parser` alias, and the `@storybook/react-webpack5` framework). Storybook stories are picked up from `frontend/components/**/*.stories.*`, `frontend/pages/SoftwarePage/components/**/*.stories.*`, and `frontend/pages/admin/IntegrationsPage/**/*.stories.*`.

To build a static Storybook bundle:

```bash
yarn build-storybook
```

The frontend's own JavaScript/TypeScript sources are linted and tested via:

```bash
yarn lint
yarn prettier:check
yarn test
```

`yarn lint` runs ESLint against `frontend` for `.js,.jsx,.ts,.tsx`; `yarn test` runs Jest using `./frontend/test/jest.config.js`.

#### Other Local Binaries

A few auxiliary tools are also built through `make`:

```bash
make fdm       # builds tools/fdm and symlinks it to /usr/local/bin/fdm
make dibble    # builds the test-data seeder at tools/dibble/dibble
```

`make dibble` builds from `tools/dibble`, a separate Go module (see `tools/dibble/go.mod`) that replaces `github.com/fleetdm/fleet/v4` with the local checkout (`replace github.com/fleetdm/fleet/v4 => ../..`) so it can enumerate activity types without being published as part of the main module.

### Hot Reload / Watch Mode

FleetMDM does not ship a single unified "watch" command for the Go server; instead, hot-reload-style workflows are composed from the pieces above:

- **Server changes**: re-run `make serve` (which rebuilds `fleet` unless `NO_BUILD=true` is set) after editing Go source. There is no file-watcher wired into the Makefile `serve` target itself, so a rebuild-and-restart loop is the supported pattern for the Go server.
- **Storybook / component development**: `yarn storybook` runs Storybook's own dev server (`storybook dev -p 6006`), which rebuilds on file change the same way any Storybook/webpack dev server does.
- **Chrome extension agent**: the `ee/fleetd-chrome` package (published as `fleetd-for-chrome`) defines explicit watch scripts in its own `package.json`:

```bash
cd ee/fleetd-chrome
yarn dev      # webpack build using webpack.dev.js
yarn watch    # webpack -w --config webpack.dev.js (rebuilds on change)
yarn build    # production build via webpack.prod.js
```

  Its Jest tests also support a watch mode:

```bash
yarn test-watch
```

  which runs `NODE_OPTIONS=--experimental-vm-modules jest --watch`.

### Debug Configuration

#### VS Code Launch Configurations

The repository ships an editor-agnostic but VS Code–oriented debug setup in `.vscode/launch.json`, with configurations for both Go and the frontend:

| Configuration | What it does |
|---|---|
| `Fleet serve` | Launches `cmd/fleet` with `serve --dev --logging_debug`, built with tags `full,fts5` |
| `Fleet serve (licensed)` | Same, adding `--dev_license` |
| `Fleet vuln_processing (licensed)` | Runs the `vuln_processing` subcommand with `--dev --logging_debug --dev_license` |
| `Test package` / `Test file` | Runs `go test` in debug mode for the current package/file, with `MYSQL_TEST`, `REDIS_TEST`, and `NETWORK_TEST` set to `1` and build flags `-tags='full,fts5'` |
| `Attach to a running Fleet server` | Attaches Delve as a remote debugger on `127.0.0.1:61179` |
| `Fleet UI (Chrome)` / `Fleet UI (Firefox)` | Launches a browser debug session against `https://localhost:8080` |
| `Jest: test current file` / `Jest: run all tests` | Runs the frontend Jest suite (via `./frontend/test/jest.config.js`) in the integrated terminal |

The `.vscode/settings.json` file complements this with Go-specific editor settings: `go.lintTool` set to `golangci-lint`, `go.buildTags` set to `full,fts5`, and `go.testEnvVars` pre-populated with `MYSQL_TEST=1` and `REDIS_TEST=1` so in-editor test runs hit the same dependencies as the Makefile targets.

#### Debugging With Delve From The Command Line

The Makefile wires `dlv test` directly for package-level debugging. The base command is:

```bash
make .debug-go-tests PKG_TO_TEST="server/datastore/mysql"
```

or, using the preset wrapper that also exports `MYSQL_TEST`, `REDIS_TEST`, `S3_STORAGE_TEST`, `SAML_IDP_TEST`, and `NETWORK_TEST`:

```bash
make debug-go-tests PKG_TO_TEST="server/datastore/mysql" TESTS_TO_RUN="TestSomething"
```

Internally this runs:

```bash
dlv test github.com/fleetdm/fleet/v4/server/datastore/mysql --api-version=2 --listen=127.0.0.1:61179 -- -test.v -test.run=TestSomething
```

The listen address (`127.0.0.1:61179`) matches the `Attach to a running Fleet server` launch configuration in `.vscode/launch.json`, so you can start the debug server from the terminal with `make debug-go-tests` and then attach to it from the editor, or drive the whole flow from the editor's own debug configurations.

You can scope which packages or tests are targeted with:

| Variable | Purpose |
|---|---|
| `PKG_TO_TEST` | Space-separated Go packages to test/debug, e.g. `"server/datastore/mysql"` |
| `TESTS_TO_RUN` | Name filter for specific tests within those packages |
| `GO_TEST_EXTRA_FLAGS` | Extra arguments forwarded to `go test` |

#### Running The Full Go Test Suite Locally

```bash
make run-go-tests PKG_TO_TEST="./server/..."
```

This sets `MYSQL_TEST=1 REDIS_TEST=1 S3_STORAGE_TEST=1 SAML_IDP_TEST=1 NETWORK_TEST=1` and runs `go test` with coverage against the package(s) you specify, using the `full,fts5,netgo` build tags. Set `USE_GOTESTSUM=1` to run the same suite through `gotestsum` instead of `go test` directly, for nicer output and a `/tmp/test-output.json` artifact.

#### OpenFrame Fork Verification

Because this repository is a fork of upstream Fleet carrying OpenFrame-specific extensions, there is a dedicated post-merge sanity check at `openframe/scripts/verify.sh`, runnable via:

```bash
make openframe-verify
```

This fast-tier check builds the fork-touched packages, runs `go vet` against the datastore/Redis/config/fleet packages, checks that OpenFrame `OPENFRAME(...)` sentinel-comment markers are still present (a drop to zero markers for a known slug flags that fork logic may have been lost in an upstream merge), and runs the pure-logic Redis key-prefix unit tests. Set `MYSQL_TEST=1` and have Docker running to additionally execute the MySQL-backed migration test (`MigrateOpenframeIdempotent`):

```bash
MYSQL_TEST=1 bash openframe/scripts/verify.sh
```

Run this after resolving any upstream merge conflict, since a clean `git merge` will not by itself catch dropped fork logic, signature drift against upstream changes, or regressions in OpenFrame-only code such as the host-assignment endpoints, managed policies/queries, or Redis key-prefix tenant isolation.

### Linting

Before sending changes, run the linters the CI pipeline also enforces:

```bash
make lint          # runs lint-go and lint-js
make lint-go       # golangci-lint, plus the incremental linter and the no-testing-in-prod check
make lint-js       # yarn lint (ESLint over frontend)
```

`make lint-go` also runs `check-no-testing-in-prod`, which fails the build if any Fleet-owned package reachable from `cmd/fleet`, `cmd/fleetctl`, or `orbit/cmd/orbit` imports the `testing` package.

For day-to-day iteration once your local MySQL/Redis containers are up via `docker-compose.yml`, the typical loop is: edit Go source, `make fleet` (or `make fleet-dev` for race detection), `make serve`, exercise the API or UI at `https://localhost:8080`, and re-run `make lint-go`/`make run-go-tests` before committing. For environment variable and configuration details beyond what is covered here, see [Environment Configuration](./environment.md).
