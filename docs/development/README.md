## Overview

This is the entry point for everything you need to build, test, and contribute to FleetMDM — Flamingo's fork of the open-source [Fleet](https://fleetdm.com) device management platform, extended for the [OpenFrame](https://openframe.ai) unified MSP ecosystem. FleetMDM ships as a Go backend service (API server, cron scheduler, MDM orchestration) paired with a React/TypeScript web console, distributed as a single `fleet` binary, the `fleetctl` CLI, and a Chrome-extension agent (`fleetd-for-chrome`).

The repository is a **service** in the organization's code graph: per `get_repo_ecosystem`, it publishes a wide set of Go modules (`github.com/fleetdm/fleet/v4`, `fleetdm-handbook`, `fleet-mcp`, `terraform-provider-fleetdm`, `fleetdm-website`, and several CI tooling modules) and npm packages (`fleetctl`, `fleetd-for-chrome`, `fleet-slackbot`, `@eashaw/sails-generate-landing-page`). Coverage in the graph is **partial** — no downstream consumer is currently recorded, but that does not prove nothing depends on these artifacts; it means no fresh snapshot records such an edge yet.

This **Development** section is where backend engineers, frontend engineers, and contributors go to understand how the pieces fit together, how to get a working environment running, and what rules the automated reviewer enforces before a change merges.

## What Lives Under Development

| Topic | What it covers |
|---|---|
| [Local Development](./setup/local-development.md) | Bootstrapping a working copy of the Go server, the React frontend, and their supporting services on your machine. |
| [Environment Configuration](./setup/environment.md) | Configuration surface for the `fleet` binary and related tooling — flags, env vars, config file precedence. |
| [Architecture](./architecture/README.md) | How `cmd/fleet`, `server/`, `client/`, `orbit/`, and `frontend/` relate, and where the OpenFrame-specific fork logic lives. |
| [Security](./security/README.md) | Security-relevant conventions and practices for this codebase. |
| [Testing](./testing/README.md) | How the Go backend and the React/TypeScript frontend are tested, and the tooling involved. |
| [Contributing Guidelines](./contributing/guidelines.md) | Conventions for submitting changes, including the OpenFrame fork-boundary rule. |

> Each linked document goes deeper into one slice of the development workflow. This page is the map; follow the links below for the detail.

## How the Pieces Fit Together

FleetMDM is simultaneously:

- A **Go monorepo** rooted at `go.mod` (`module github.com/fleetdm/fleet/v4`, Go 1.26.6), containing the server (`cmd/fleet/`), the CLI (`cmd/fleetctl/`), the device agent client libraries (`client/`), vulnerability tooling (`cmd/cpe/`, `cmd/cve/`, `cmd/msrc/`, `cmd/osv-processor/`), and several independently-versioned Go modules nested under their own `go.mod` files (`handbook/go.mod`, `website/go.mod`, `third_party/goval-dictionary/go.mod`, `third_party/vuln-check/go.mod`, `tools/dibble/go.mod`).
- A **Node/React frontend** rooted at `package.json` (`@fleetdm/fleet`), built with Webpack and tested with Jest, using React 18, `react-query`, `react-table`, `recharts`, and documented in Storybook (`.storybook/main.ts`).
- A collection of **Enterprise-only ("ee") subprojects**, each with its own `package.json`: the Chrome extension agent (`ee/fleetd-chrome`, published as `fleetd-for-chrome`), the vulnerability dashboard (`ee/vulnerability-dashboard`), the fleet agent downloader (`ee/fleet-agent-downloader`), and `ee/maintained-apps` (Go) for Homebrew/WinGet app-catalog ingestion.
- A **marketing site** (`website/`) built on Sails.js, versioned and built independently of the core product.
- An **Android client** (`android/`) built with Gradle/Kotlin, targeting Android Enterprise MDM enrollment.

```mermaid
flowchart TD
    subgraph Backend["Go Backend"]
        CMD["cmd/fleet (serve, prepare, cron)"]
        SRV["server/service"]
        DS["server/datastore/mysql"]
        REDIS["server/datastore/redis"]
        MDMAPPLE["server/mdm/apple"]
        MDMMS["server/mdm/microsoft"]
        MDMANDROID["server/mdm/android"]
        OF["server/service/openframe"]
    end
    subgraph Clients["Clients and Agents"]
        CLIENT["client/ HTTP clients"]
        ORBIT["orbit/ agent"]
        FLEETCTL["cmd/fleetctl CLI"]
        CHROME["ee/fleetd-chrome"]
        ANDROIDAPP["android/ Kotlin app"]
    end
    FRONTEND["frontend/ React console"]

    CMD --> SRV
    CMD --> DS
    CMD --> REDIS
    CMD --> MDMAPPLE
    CMD --> MDMMS
    CMD --> MDMANDROID
    SRV --> DS
    SRV --> OF
    CLIENT --> OF
    ORBIT --> CLIENT
    FLEETCTL --> SRV
    FRONTEND --> SRV
    CHROME --> SRV
    ANDROIDAPP --> SRV
```

The [Architecture](./architecture/README.md) document walks through each of these components and their relationships in detail, including the sequence of an agent enrolling and reporting inventory. The broader system picture — how this repository's published artifacts and delivery chain fit the wider Flamingo/OpenFrame ecosystem — is covered in [Architecture Overview](../reference/architecture/overview.md) and [Ecosystem](../reference/architecture/ecosystem.md), with supporting diagrams in [Architecture Diagrams](../diagrams/architecture/README.md).

## Setting Up Your Environment

Before touching code, make sure you've gone through the [Prerequisites](../getting-started/prerequisites.md), [Quick Start](../getting-started/quick-start.md), and [First Steps](../getting-started/first-steps.md) guides in Getting Started — they cover the baseline tooling and initial run-through that Development assumes you already have in place.

From there:

1. **[Local Development](./setup/local-development.md)** walks through running the Go server and the React frontend against the Docker Compose services defined at the repository root (`docker-compose.yml`) and in `docker-compose-redis-cluster.yml`.
2. **[Environment Configuration](./setup/environment.md)** documents how the `fleet` binary resolves configuration (CLI flags, environment variables, config file, defaults) and the flags surfaced by commands like `fleet serve` and `fleet config_dump`.

A few commands you'll use constantly once set up (see `cmd/fleet/main.go` and `cmd/fleetctl/fleetctl/fleetctl.go` for where these are defined):

```bash
# Start the full API server (datastore, Redis, MDM stacks, OTEL, cron schedules)
fleet serve --dev --dev_license

# Run database migrations
fleet prepare db

# Dump the merged configuration (CLI flags > env > file > defaults)
fleet config_dump

# Print version information
fleet version --full
```

On the frontend side, the root `package.json` defines the scripts you'll reach for most often:

```bash
# Lint frontend TypeScript/JavaScript
yarn lint

# Run the Jest test suite
yarn test

# Run Storybook locally for component development
yarn storybook
```

## Finding Your Way Around

Use this quick-navigation table to jump straight to what you need:

| I want to... | Go to |
|---|---|
| Get a working local environment running | [Local Development](./setup/local-development.md) |
| Understand configuration precedence and flags | [Environment Configuration](./setup/environment.md) |
| Understand how components relate to each other | [Architecture](./architecture/README.md) |
| Understand the broader published-artifact and delivery picture | [Architecture Overview](../reference/architecture/overview.md), [Ecosystem](../reference/architecture/ecosystem.md) |
| See the enrollment/inventory sequence and component diagrams | [Architecture Diagrams](../diagrams/architecture/README.md) |
| Run or write tests | [Testing](./testing/README.md) |
| Learn security conventions | [Security](./security/README.md) |
| Learn how to submit a change | [Contributing Guidelines](./contributing/guidelines.md) |
| Enroll hosts into Fleet | [Enroll Hosts into Fleet](../getting-started/how-to/enroll-hosts-into-fleet.md) |
| Deploy with Docker Compose | [Deploy Fleet with Docker Compose](../getting-started/how-to/deploy-fleet-with-docker-compose.md) |
| Deploy on Kubernetes | [Deploy Fleet on Kubernetes](../getting-started/how-to/deploy-fleet-on-kubernetes.md) |
| Manage configuration with GitOps | [Manage Fleet Configuration with GitOps](../getting-started/how-to/manage-fleet-configuration-with-gitops.md) |
| Deploy software packages to hosts | [Deploy Software Packages to Hosts](../getting-started/how-to/deploy-software-packages-to-hosts.md) |
| Get oriented from scratch | [Introduction](../getting-started/introduction.md) |

> **Note:** This repository does not use GitHub Issues or GitHub Discussions for day-to-day coordination. Community discussion happens on the OpenMSP Slack community.

## The OpenFrame Fork Boundary

A convention you'll encounter across the Go backend is important to understand before making changes: wherever OpenFrame-specific logic has been layered onto upstream Fleet code, it is wrapped in sentinel comments of the form `// >>> OPENFRAME(<slug>): <why>` and `// <<< OPENFRAME(<slug>)`. You'll see this pattern in files such as `cmd/fleet/cron_registration.go`, `client/orbit_client.go`, and `cmd/fleet/openframe_windows_wstep.go`. Net-new, fork-only code under paths like `server/service/openframe/` is exempt from the sentinel requirement since it has no upstream counterpart to diff against.

This convention exists so the fork can track and reapply its OpenFrame-specific deltas whenever it syncs with upstream `fleetdm/fleet`. The [Contributing Guidelines](./contributing/guidelines.md) and [Architecture](./architecture/README.md) documents go into more detail on when and how to apply it.

## Enterprise ("ee") Subprojects

Several pieces of functionality live under `ee/` as independently-versioned subprojects, each with its own dependency manifest:

- `ee/fleetd-chrome` — the ChromeOS osquery agent, published as the `fleetd-for-chrome` npm package (version 1.3.5), built with Webpack and tested with Jest (`ee/fleetd-chrome/jest.config.js`).
- `ee/fleet-agent-downloader` — a Sails.js application for distributing the Fleet agent.
- `ee/vulnerability-dashboard` — a Sails.js application (`fleet-vulnerability-dashboard`) for CVE tracking and remediation prioritization.
- `ee/maintained-apps` — Go ingesters (`ee/maintained-apps/ingesters/homebrew`, `ee/maintained-apps/ingesters/winget`) that build the maintained-app catalog used for software deployment.
- `ee/fleetctl` — Enterprise-licensed `fleetctl` extensions, including TUF-based update repository management (`ee/fleetctl/updates.go`); note that `ee/fleetctl/updates_windows.go` disables this on Windows due to filesystem-permission model differences.

If your work touches one of these, check its own `package.json` or `go.mod` for its specific build and test scripts before assuming the root-level commands apply.

## Keeping This Section Up to Date

The documents under Development are generated from the current state of the manifests, source tree, and code-review rule catalog on every merge to `main`. If a linked document seems to lag behind a recent change, the most reliable source of truth in the interim is the relevant manifest or source file itself — `package.json` at the repository root for frontend tooling, `go.mod` for the Go module graph, and the `docker-compose.yml` files for local service wiring.
