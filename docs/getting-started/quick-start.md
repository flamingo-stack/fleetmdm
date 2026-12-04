
# Quick Start

This guide gets a local FleetMDM server running and your first host enrolled in about 5 minutes, using Docker Compose for the backing services and the `make` targets built into this repository.

FleetMDM is Flamingo's fork of the open-source [Fleet](https://fleetdm.com) device management platform, extended for the [OpenFrame](https://openframe.ai) unified MSP ecosystem. It ships as a single `fleet` server binary plus the `fleetctl` CLI, a React/TypeScript web console, and device-side `fleetd`/`orbit` agents.

> For a deeper architectural tour (components, data flow, the OpenFrame fork boundary) see `../reference/architecture/overview.md`. For background on the platform and ecosystem, read `./introduction.md` first if you have not already.

## Before You Start

Make sure you have reviewed `./prerequisites.md` for the required tools (Go, Node/Yarn, Docker). At minimum you need:

- Go (the repository's `go.mod` pins `go 1.26.6`)
- Node.js `^24.10.0` and Yarn `>=1.22.21` (declared in `package.json`)
- Docker and Docker Compose (used for MySQL, Redis, and other dependencies)
- `make`

## TL;DR: 5-Minute Setup

Run these commands from the root of a clone of this repository.

```bash
# 1. Clone the repository
git clone https://github.com/flamingo-stack/fleetmdm.git
cd fleetmdm

# 2. Install JavaScript dependencies (frontend + build tooling)
yarn install

# 3. Start backing services (MySQL, Redis, mail, S3-compatible storage, etc.)
docker compose up -d

# 4. Build and start the Fleet server (installs default dev settings on first run)
make serve
```

The `docker-compose.yml` file at the repository root defines the services `make serve` expects to find, including `mysql` (port `3306` by default), `redis` (port `6379`), `mailhog`/`mailpit` for outgoing email, and an S3-compatible `s3` service for file carving and software installer storage. Review `docker-compose.yml` if you need to change any of these ports via the `FLEET_MYSQL_PORT`, `FLEET_REDIS_PORT`, or similar environment variables it reads.

`make serve` is a convenience wrapper: on its first run (no saved invocation yet) it executes `./build/fleet serve --server_address=localhost:8080 --dev --dev_license`, which runs the server in development mode with a premium license enabled and persists that invocation to `~/.fleet/last-serve-invocation` for next time. Internally it depends on the `fleet` Makefile target, which compiles the binary with:

```bash
CGO_ENABLED=1 go build -race=false -tags full,fts5,netgo -o build/fleet ./cmd/fleet
```

> `make serve` accepts a few environment-style overrides: `USE_IP=1` binds to your machine's IP instead of `localhost`, `SHOW=1` prints the last saved invocation without starting anything, and `RESET=1` clears the saved invocation. See the `Makefile` for the full `serve`/`up` target definitions (`up` is a plain alias for `serve`).

Once the server logs show it is listening, open the web console at `http://localhost:8080` in a browser and complete the initial setup form shown there (this creates your first admin account — refer to your environment configuration rather than any default credentials).

## Expected Output

After `docker compose up -d` you should see containers for `mysql`, `redis`, `mailhog`, `mailpit`, `smtp4dev_test`, `saml_idp`, `cadvisor`, `prometheus`, `localstack`, and `s3` reported as `Up` by `docker compose ps`.

After `make serve` completes its first build and boot, the terminal keeps running in the foreground and prints structured log lines as the server initializes its MySQL datastore, Redis pool, and HTTP listeners (see `cmd/fleet/serve.go` and `cmd/fleet/datastore.go` for what gets wired up). Leave this process running in its own terminal/tab while you continue.

Visiting `http://localhost:8080` in a browser should show the Fleet setup screen on first boot — there, create your admin account. After login you land on the hosts dashboard, which is empty until you enroll your first device (see "Hello World" below).

## "Hello World": Enroll Your First Host And Run A Query

The FleetMDM equivalent of "Hello World" is enrolling a single host and running a live query against it with `fleetctl`, Fleet's CLI.

### 1. Build `fleetctl`

In a second terminal (keep `make serve` running in the first):

```bash
make fleetctl
```

This runs the `fleetctl` Makefile target, which builds `./build/fleetctl` from `./cmd/fleetctl`.

### 2. Log in with `fleetctl`

```bash
./build/fleetctl config set --address https://localhost:8080 --tls-skip-verify
./build/fleetctl login
```

`fleetctl login` prompts for the admin credentials you created in the setup screen and stores a session token in your local `fleetctl` config so subsequent commands are authenticated.

### 3. Enroll a host

The fastest path in a local dev environment is to build an installer package with `fleetctl package` and run it on a test machine, or use the UI's "Add hosts" flow to copy an enrollment command. From the CLI:

```bash
./build/fleetctl package --type=pkg --fleet-url=https://localhost:8080 --enroll-secret=<secret>
```

Replace `<secret>` with one of the enroll secrets shown under the web console's host-enrollment page, or retrieved with `fleetctl get enroll-secret` (see `cmd/fleetctl/fleetctl/get.go`). For a full walkthrough of enrollment options (packages per OS, orbit/fleetd agents, Chrome extension), see `./how-to/enroll-hosts-into-fleet.md`.

### 4. Run a live query

Once a host shows up as "Online" in the console (or via `fleetctl get hosts`), run a live osquery query against it:

```bash
./build/fleetctl query --hosts <hostname> --query "SELECT * FROM os_version"
```

`fleetctl query` streams results back as the host checks in, giving you a concrete first signal that the server, datastore, Redis-backed live-query channel, and the enrolled agent are all talking to each other correctly.

### Expected Query Output

A successful run prints a table (or JSON, with `--format=json`) containing the `os_version` row(s) reported by the host's osquery process — fields such as `name`, `version`, `platform`, and `build` populated from the actual operating system of the enrolled host. If instead you see an authentication error, re-run `fleetctl login`; if you see no hosts, confirm the host finished enrolling (check the web console's hosts list) before querying.

## Running Database Migrations

If you need to run or re-run schema migrations manually (for example after pulling new changes), use:

```bash
./build/fleet prepare db
```

This is the same step `make serve` relies on implicitly via the dev workflow; see `cmd/fleet/prepare.go` for the migration entrypoint and `docs/reference/architecture/overview.md` for how OpenFrame multitenancy adds an advisory-lock step before upstream migrations run.

## Other Ways to Start the Backend

Besides the default `docker-compose.yml`, this repository also ships:

- `docker-compose-redis-cluster.yml` — a 6-node Redis Cluster topology for testing Redis Cluster mode instead of single-node Redis.
- `tools/upgrade/docker-compose.yml` — a minimal MySQL + Redis + `fleetdm/fleet` image + `osquery` stack used for upgrade testing.
- `tools/test-orbit-mtls/docker-compose.yml` and `tools/telemetry/docker-compose.yml` — focused stacks for mTLS-orbit testing and telemetry, respectively.

For a GitOps-driven configuration workflow instead of manual UI/CLI setup, see `./how-to/manage-fleet-configuration-with-gitops.md`. For deploying with Docker Compose beyond this local quick start, see `./how-to/deploy-fleet-with-docker-compose.md`. For Kubernetes, this repository publishes a Helm chart (`charts/fleet`, released as `oci://ghcr.io/flamingo-stack/fleetmdm/helm-charts/fleet`) — see `./how-to/deploy-fleet-on-kubernetes.md`.

## Running The Frontend In Isolation

The React/TypeScript web console lives under `frontend/` and is bundled by Webpack (`webpack.config.js` at the repo root) as part of the `fleet serve` dev flow. To work on frontend components in isolation with Storybook:

```bash
yarn storybook
```

This starts Storybook on port `6006` per the `storybook` script in `package.json`, using the story globs and Sass/webpack configuration defined in `.storybook/main.ts`.

To run the JavaScript/TypeScript test suite:

```bash
yarn test
```

This invokes Jest using `./frontend/test/jest.config.js`, per the `test` script in `package.json`.

## Verifying Your Setup

A quick sanity list once `make serve` is running:

```text
1. docker compose ps            -> mysql, redis, and friends show "Up"
2. curl -k https://localhost:8080/healthz   -> HTTP 200
3. fleetctl login                -> succeeds with your admin credentials
4. fleetctl get hosts            -> lists at least the one enrolled test host
5. fleetctl query ...             -> returns osquery result rows
```

## Next Steps

- Walk through `./first-steps.md` for a guided tour of the console and core concepts after your first successful boot.
- Read `./how-to/enroll-hosts-into-fleet.md` for enrollment across macOS, Windows, Linux, ChromeOS, and the Android/iOS MDM paths this fork supports.
- Read `./how-to/deploy-software-packages-to-hosts.md` once you have hosts enrolled and want to push software via Fleet's software management features.
- Read `./how-to/manage-fleet-configuration-with-gitops.md` to manage policies, queries, and teams declaratively with `fleetctl gitops` instead of the UI.
- For local development conventions, environment variables, and IDE setup beyond this quick start, see `../development/README.md`, `../development/setup/environment.md`, and `../development/setup/local-development.md`.
- For the fork's architecture, the OpenFrame multitenancy layer, and how this repository fits the broader ecosystem, see `../reference/architecture/overview.md` and `../reference/architecture/ecosystem.md`, plus the diagrams indexed in `../diagrams/architecture/README.md`.
- Before contributing changes, review `../development/contributing/guidelines.md`, `../development/security/README.md`, and `../development/testing/README.md`.

> This repository does not use GitHub Issues or GitHub Discussions for day-to-day support. Community discussion happens on the OpenMSP Slack community.
