ic Flamingo's FleetMDM repository bundles a Go backend, a React/TypeScript console, a Chrome-extension agent, an Android client, and a handful of CI-run tool modules. There is no single test runner: each surface uses the tool native to its ecosystem, all wired up to `go test`, `jest`, and Gradle respectively, and all exercised in `.github/workflows/test.yml` on every pull request.

# Testing

## Overview

FleetMDM is Flamingo's fork of the open-source [Fleet](https://fleetdm.com) device management platform (see `../../reference/architecture/overview.md` for the full architecture). Because it spans a Go API server, a React/TypeScript web console, a Chrome extension, and an Android agent, "testing this repository" really means four related but separate test suites:

| Surface | Location | Test Runner | Typical Command |
|---|---|---|---|
| Go server, CLI, agents | `cmd/`, `server/`, `ee/`, `client/`, `orbit/` | Go's built-in `testing` package | `go test ./...` |
| React/TypeScript web console | `frontend/` | Jest (`ts-jest`/`jest-fixed-jsdom`) | `yarn test` |
| Chrome extension agent | `ee/fleetd-chrome/` | Jest (`ts-jest`, ESM) | `yarn test` (run from `ee/fleetd-chrome/`) |
| Android agent | `android/` | JUnit + Robolectric (Gradle/Jacoco) | `./gradlew test` |

All of these are invoked from CI in `.github/workflows/test.yml`, which is the authoritative definition of what "passing tests" means for a pull request against `main`.

> **Note:** This repository is a fork synced weekly from upstream `fleetdm/fleet` (see `.github/workflows/sync-upstream.yml`). Any change to a file that originates upstream must wrap the OpenFrame-specific delta in `// >>> OPENFRAME(<slug>): <why>` / `// <<< OPENFRAME(<slug>)` sentinel comments — this is enforced by the active review rule `FLEETMDM-001` and is as important for test files as for production code, since a sync that cannot locate the fork's test changes will silently drop them.

## Test Structure and Organization

### Go Tests

Go tests live beside the code they cover, using the standard `_test.go` suffix convention, for example:

- `client/arch_test.go` — architecture/dependency tests (see below)
- `client/base_client_test.go`, `client/base_client_errors_test.go` — HTTP client behavior and error parsing
- `client/device_client_test.go` — `DeviceClient` desktop-summary and retry behavior
- `client/orbit_client_eua_test.go`, `client/orbit_client_content_type_test.go` — orbit enrollment and request-header behavior

Several packages provide reusable **test harnesses** rather than `_test.go` files directly:

- `cmd/fleetctl/fleetctl/fleetctltest/fleetctltest.go` — runs the `fleetctl` CLI in-process (`RunAppForTest`, `RunAppCheckErr`) so tests can assert on captured stdout/stderr without spawning a subprocess. It deliberately imports `testing` and must only ever be imported from test code.
- `cmd/fleetctl/fleetctl/testing_utils/testing_utils.go` — `RunServerWithMockedDS` boots a full Fleet server backed by `server/mock.Store` for CLI/API integration-style tests, including MDM asset mocks, software-installer HTTP servers (`StartSoftwareInstallerServer`), and a premium-tier GitOps fixture (`SetupFullGitOpsPremiumServer`).
- `cmd/fleetctl/integrationtest/suite.go` — `WithDS`/`WithServer` suite helpers that spin up a named MySQL datastore (via `mysqltest.CreateNamedMySQLDS`) and an `httptest.Server`, used by test suites that need a real database rather than a mock.
- `ee/server/integrationtest/condaccess/suite.go` and `ee/server/integrationtest/hostidentity/suite.go` — Enterprise-tier integration suites that boot Premium-licensed servers wired to Redis (`redistest.SetupRedis`) and SCEP depots, for conditional-access and host-identity flows.
- `ee/server/calendar/google_calendar_mock.go` and `ee/server/calendar/load_test/calendar_http_handler.go` — an in-memory mock of the Google Calendar API and a SQLite-backed HTTP fake calendar server used for calendar-integration and load testing; the latter package is explicitly excluded from production builds ("not imported in production code").

**Architecture tests** are a distinct category worth calling out: `client/arch_test.go` uses `github.com/fleetdm/fleet/v4/server/archtest` to assert that the `client` package does **not** import `server/service` or `ee/server/service` packages, with a narrow, explicitly documented OpenFrame exception for `server/service/openframe` (a leaf package with no service-layer dependency). This kind of test enforces module boundaries mechanically rather than through code review alone.

### Frontend (React/TypeScript) Tests

Frontend tests are configured by `frontend/test/jest.config.js` and discovered via the `testMatch` pattern `**/*tests.[jt]s?(x)` — meaning test files anywhere under `frontend/` whose name ends in `tests.ts`, `tests.tsx`, `tests.js`, or `tests.jsx` are picked up automatically; there is no requirement that they sit in a dedicated `__tests__` directory.

Key configuration details from `frontend/test/jest.config.js`:

- `testEnvironment: "jest-fixed-jsdom"` — a patched jsdom environment.
- `setupFilesAfterEnv: ["<rootDir>/frontend/test/test-setup.ts"]` — global test setup run after the framework is installed.
- `moduleNameMapper` stubs out static assets (images, `.sh`/`.ps1` scripts) via `frontend/__mocks__/fileMock.js`, maps CSS/SCSS imports to `identity-obj-proxy`, and redirects `node-sql-parser` to the vendored `@sgress454/node-sql-parser` UMD build.
- `transformIgnorePatterns` explicitly allows a long list of ESM-only packages (`react-markdown`, `remark-*`, `mdast-util-*`, `unified`, etc.) to be transformed, since Jest does not transform `node_modules` by default and several Markdown-rendering dependencies ship as ESM.
- `clearMocks: true` resets mock state between every test automatically.

The devDependencies in `package.json` show the frontend relies on `@testing-library/react`, `@testing-library/jest-dom`, and `@testing-library/user-event` for component-level tests, and `msw` (Mock Service Worker) for intercepting network calls in tests.

Storybook (`@storybook/react-webpack5`, configured in `.storybook/main.ts`) also plays a role adjacent to testing: component stories under `frontend/components/**/*.stories.@(js|jsx|ts|tsx)` and similar globs double as visual/interaction documentation, and `@storybook/test-runner` and `@storybook/addon-a11y` are present in devDependencies for accessibility and interaction checks against those stories.

### Chrome Extension Tests

`ee/fleetd-chrome/` is a separate Jest project with its own `ee/fleetd-chrome/jest.config.js`:

- Uses `ts-jest/presets/default-esm` and runs under Node's experimental VM modules flag (`NODE_OPTIONS=--experimental-vm-modules`), because the extension's `package.json` sets `"type": "module"`.
- `testEnvironment: "./jsdomwithfetch.ts"` — a custom environment (defined in `ee/fleetd-chrome/jsdomwithfetch.ts`) that layers `fetch` support on top of jsdom.
- `setupFilesAfterEnv: ["./jest.setup.ts"]` runs after the framework loads.
- `globals.chrome` stubs the `chrome.*` extension APIs (`runtime`, `privacy`, `idle`, `system.storage`) that neither Jest nor jsdom provide natively, since this code runs as a ChromeOS browser extension.
- `collectCoverage: true` with `coverageProvider: "v8"` is turned on by default for this package, writing to a `coverage/` directory.

Mocking here is handled through `msw` as well: `ee/fleetd-chrome/src/mocks/handlers.ts` and `ee/fleetd-chrome/src/mocks/server.ts` set up a Node-side mock server (`setupServer` from `msw/node`) that, for example, serves the real `wa-sqlite-async.wasm` binary from `node_modules` so that SQLite-backed table tests (`ee/fleetd-chrome/src/tables/*.ts`) run against real WebAssembly rather than a stub.

### Android Tests

`android/app/build.gradle.kts` wires JUnit, Robolectric, and MockK through standard Gradle `testImplementation`/`androidTestImplementation` dependencies:

- Unit tests run via `testImplementation(libs.junit)`, `libs.robolectric`, `libs.kotlinx.coroutines.test`, `libs.okhttp.mockwebserver`, and `libs.json` for JSON fixtures.
- Instrumented (on-device) tests use `androidx.junit`, `androidx.espresso.core`, Compose's `ui-test-junit4`, and `libs.mockk.android`.
- `enableUnitTestCoverage` and `enableAndroidTestCoverage` are turned on for the `debug` build type, feeding Jacoco.
- A `runIntegrationTests` Gradle project property gates a separate class of integration tests that talk to a real SCEP server; when set, the build **requires** `-Pscep.url=<SCEP_SERVER_URL>` and `-Pscep.challenge=<SCEP_CHALLENGE>` or the build fails fast with a `GradleException` explaining the missing properties.

## Running Tests

### Go

From the repository root, with Go installed per the version pinned in `go.mod` (`go 1.26.6`):

```bash
# Run the full Go test suite
go test ./...

# Run tests for a single package (verbose, with coverage)
go test -v -race -coverprofile=coverage.out ./client/...

# Run a narrowly-scoped set of tests by name, as CI does for OpenFrame-specific checks
go test -race ./server/config ./server/service ./cmd/fleet \
  -run 'Test(OpenframeConfig|OpenframeOsquerySchemaRoute)' -count=1
```

The orbit agent client is tested the same way; `.github/workflows/test.yml`'s `test_client` job runs:

```bash
go test -race -coverprofile=coverage.out ./orbit/...
```

Some integration-style suites (`cmd/fleetctl/integrationtest/suite.go`, `ee/server/integrationtest/*`) require a reachable MySQL instance (via `mysqltest.CreateNamedMySQLDS`) and, for Enterprise suites, Redis (`redistest.SetupRedis`). The `docker-compose.yml` and `docker-compose-redis-cluster.yml` files at the repository root provide local MySQL/Redis services for this purpose; consult `../setup/local-development.md` and `../setup/environment.md` for environment bring-up.

### Frontend

From the repository root (the `package.json` `test` script points Jest at the frontend config):

```bash
# Run the full frontend Jest suite
yarn test

# Equivalent explicit invocation
jest --config ./frontend/test/jest.config.js

# CI mode: no watch, with coverage, suitable for pipelines
yarn test:ci
# equivalent to: jest --config ./frontend/test/jest.config.js --ci --coverage
```

Before running frontend tests, install JS dependencies as CI does:

```bash
# from package.json engines: node ^24.10.0, yarn >=1.22.21
yarn install
```

(`.github/workflows/test.yml`'s `test` job uses `make deps-js`, retried up to three times, to install JS dependencies before building; `yarn install` directly is the equivalent for local work.)

To run a single test file or filter by name, pass standard Jest CLI flags through:

```bash
yarn test -- SoftwarePage
yarn test -- --testPathPattern frontend/components/Table
```

### Chrome Extension

The Chrome extension has its own dependency tree and must be tested from inside `ee/fleetd-chrome/`:

```bash
cd ee/fleetd-chrome
yarn install
yarn test
# watch mode
yarn test-watch
```

Both scripts set `NODE_OPTIONS=--experimental-vm-modules` internally (see the `scripts.test` / `scripts.test-watch` entries in `ee/fleetd-chrome/package.json`), which is required because the project uses native ESM.

### Android

From the `android/` directory:

```bash
cd android
./gradlew test               # unit tests (Robolectric)
./gradlew jacocoTestReport    # unit-test coverage report (HTML + XML)
./gradlew connectedAndroidTest  # instrumented tests, requires a device/emulator
```

To run the SCEP-dependent integration tests:

```bash
./gradlew test -PrunIntegrationTests=true \
  -Pscep.url=https://your-scep-server.example/scep \
  -Pscep.challenge=your-challenge-password
```

Omitting either `-Pscep.url` or `-Pscep.challenge` while `-PrunIntegrationTests=true` is set causes the build to fail immediately with a descriptive `GradleException`, by design — this is a deliberate guard against silently skipped integration coverage.

Note that `-PrunIntegrationTests=true` without any SCEP properties set does not run integration tests implicitly; the Gradle config only validates and wires systemProperty values when the flag is present at all, so omit the flag entirely for a plain unit-test run.

### What CI Runs

`.github/workflows/test.yml` triggers on pull requests targeting `main` and on `merge_group` events, and fans out based on which paths changed (via the shared `.github/workflows/changes.yaml` filter):

- **`scan`** — runs Trivy source-code scanning (`./.github/steps/trivy`) on every pull request.
- **`test_client`** — runs `go test -race -coverprofile=coverage.out ./orbit/...`, then cross-compiles the orbit binary for macOS and Windows, only when `orbit/**` or shared Go module files changed.
- **`test`** — runs the OpenFrame-specific Go test subset shown above, tags a local `v9.9.9` release, builds a GoReleaser snapshot, and scans the resulting `fleet:test-amd64` image with Trivy; gated on changes under `server/**`, `cmd/**`, `ee/**`, etc.
- **`test_helm`** — runs `helm template fleet charts/fleet` against the Helm chart (legacy `helm lint` is gated behind the `FLEETMDM_LEGACY_CHECKS` repository variable, since an equivalent check runs in the separate Flamingo Code Review pipeline).
- **`all-checks`** — a fan-in job that fails if any of the above failed or were cancelled; this is the required status check.

There is no separate workflow step for `yarn test` in `test.yml` directly — frontend/unit JS coverage is exercised as part of local development and the `test:ci` script is the CI-equivalent entry point if wired into a future job; always check `.github/workflows/test.yml` directly for the current job list before assuming a step exists.

## Writing New Tests

### Go Conventions

- Co-locate `_test.go` files with the code under test, in the same package, following the existing files in `client/` as a model (`base_client_test.go`, `device_client_test.go`, `orbit_client_eua_test.go`).
- Use table-driven tests where the existing code does — see `TestExtractServerErrorText` in `client/base_client_errors_test.go` and `TestParseResponseKnownErrors` in `client/base_client_test.go` for the established `[]struct{ name, input, expected }` pattern with `t.Run(tt.name, ...)` subtests.
- Prefer `testify`'s `require` package (`github.com/stretchr/testify/require`) for assertions that should stop the test immediately on failure, and `assert` where a batch of independent checks should all be evaluated — both appear throughout `client/*_test.go`.
- When a test needs an HTTP server, use `net/http/httptest.NewServer` (plain) or `httptest.NewUnstartedServer` with a custom `tls.Config` for client-certificate scenarios, as in `TestClientCertificateAuth` in `client/base_client_test.go`.
- Per the active review rule `FLEETMDM-002-2`, wrap every error returned from a called function with `fmt.Errorf("<context>: %w", err)` at the call boundary — this applies to test helper code as much as production code, since helpers like `testing_utils.go` are shared across suites.
- If you are modifying a test file that originates upstream (i.e., not something new and OpenFrame-only), wrap your changes in `// >>> OPENFRAME(<slug>): <why> — openframe/docs/<doc>.md` / `// <<< OPENFRAME(<slug>)` sentinels, exactly as done in `client/arch_test.go` and `client/orbit_client_content_type_test.go`. This is enforced by review rule `FLEETMDM-001` and is what lets the weekly `sync-upstream.yml` job reconcile fork-specific test changes against upstream Fleet changes without losing them.
- For integration tests that need a datastore, reuse `cmd/fleetctl/integrationtest/suite.go`'s `WithDS`/`WithServer` pattern or the Enterprise suite helpers under `ee/server/integrationtest/` rather than hand-rolling datastore setup — they already configure `AppConfig`, the "All Hosts" label, and server URL wiring correctly.
- If a helper package is test-only infrastructure (imports `testing` directly), name it and document it the way `fleetctltest.go` does, with a package comment explicitly warning it must not be imported from production code.

### Frontend Conventions

- Name test files so they match the Jest `testMatch` pattern: the filename must end in `tests.ts`, `tests.tsx`, `tests.js`, or `tests.jsx` (not the more common `*.test.tsx`) — check existing files under `frontend/` for the exact naming before adding a new one, since `frontend/test/jest.config.js` would silently skip a file using a different suffix.
- Use `@testing-library/react` and `@testing-library/user-event` for component tests, following existing patterns in the frontend tree, and prefer `msw` request handlers over ad hoc `fetch`/`axios` mocking when a test needs to intercept network calls, consistent with how the devDependencies are set up.
- Remember that `moduleNameMapper` in `frontend/test/jest.config.js` stubs out binary/style imports; a new test importing an image or SCSS file does not need special handling, it will resolve through the existing mocks automatically.
- If a new dependency is ESM-only (publishes only `.mjs`/`type: module`), it must be added to the `esModules` regex list in `frontend/test/jest.config.js`'s `transformIgnorePatterns`, or Jest will fail to parse it.

### Chrome Extension Conventions

- New table/source modules under `ee/fleetd-chrome/src/tables/` that read OS- or Chrome-API state should have a corresponding Jest test using the `chrome` global stubbed in `ee/fleetd-chrome/jest.config.js`'s `globals.chrome`; extend that stub (rather than mocking `chrome` per-test) if a new API surface is needed broadly.
- Prefer adding an `msw` handler in `ee/fleetd-chrome/src/mocks/handlers.ts` over inline `fetch` mocks when a test needs network or WASM-asset behavior, following the existing pattern that serves the real `wa-sqlite-async.wasm` file.

### Android Conventions

- Unit tests go under the standard Gradle `src/test/` tree and run with Robolectric for Android-framework shims; use `MockWebServer` (`libs.okhttp.mockwebserver`) for HTTP-dependent code rather than hand-rolled fakes.
- Instrumented (device/emulator) tests go under `src/androidTest/` and use Espresso plus Compose's `ui-test-junit4` and `mockk-android`.
- Tests that depend on a live SCEP server must be gated behind the `runIntegrationTests` project property exactly as the existing block in `android/app/build.gradle.kts` does, including the fail-fast validation of `scep.url`/`scep.challenge` — do not add a new ad hoc property for similar external dependencies without following that same validate-or-fail pattern.

## Coverage Requirements

Coverage is tracked per-surface, with different tools and no single repository-wide coverage gate enforced through the visible CI configuration:

| Surface | Tool | Configuration |
|---|---|---|
| Go (server, orbit, client) | `go test -coverprofile` | Invoked ad hoc by CI jobs (for example `test_client`'s `-coverprofile=coverage.out`); no enforced minimum threshold is defined in the workflow files shown |
| Frontend (Jest) | V8/Jest coverage via `yarn test:ci` | `package.json`'s `test:ci` script runs `jest --config ./frontend/test/jest.config.js --ci --coverage` |
| Chrome extension (Jest) | V8 coverage | `ee/fleetd-chrome/jest.config.js` sets `collectCoverage: true` and `coverageProvider: "v8"` by default, writing to `coverage/` |
| Android | Jacoco | `android/app/build.gradle.kts` registers a `jacocoTestReport` Gradle task (XML + HTML output) built on `testDebugUnitTest`, and enables `enableUnitTestCoverage`/`enableAndroidTestCoverage` for the `debug` build type |

The Android Jacoco task excludes generated and boilerplate code from coverage accounting — `R.class`, `BuildConfig.*`, `Manifest*.*`, test classes themselves, and Compose-generated code are filtered out via `fileFilter` in `android/app/build.gradle.kts` — so coverage numbers reflect hand-written application and agent logic, not generated scaffolding.

Because no workflow file in this material enforces a numeric coverage floor (for example, a "coverage must not drop below X%" CI gate), treat the configured coverage collection as a **reporting and local-feedback mechanism**: run `go test -coverprofile=coverage.out ./...` or `yarn test:ci` locally before opening a pull request to catch obviously under-tested new code, and open the Jacoco HTML report (`android/app/build/reports/jacoco/jacocoTestReport/html/index.html` after running `./gradlew jacocoTestReport`) for Android changes. If your repository instance enforces a stricter threshold through branch protection or an organization-level check not reflected in the files above, follow that configuration instead.

## Where This Fits

For the broader system this repository sits in, see `../../reference/architecture/overview.md` and `../../reference/architecture/ecosystem.md` — FleetMDM publishes Go modules (`github.com/fleetdm/fleet/v4` and several CI tool modules) and npm packages (`fleetd-for-chrome`, `fleetctl`) but, per the organization's code graph, has no other repository recorded as consuming it directly; the graph's coverage is partial, so this should be read as "nothing currently visible depends on it," not as a guarantee. For environment setup needed before any of these test suites can run locally (Go, Node, Docker services), see `../setup/environment.md` and `../setup/local-development.md`. For contribution conventions beyond testing, see `../contributing/guidelines.md`.
