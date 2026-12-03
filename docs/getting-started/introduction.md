## What Is FleetMDM

FleetMDM is Flamingo's fork of the open-source [Fleet](https://fleetdm.com) device management platform, extended to power device management inside [OpenFrame](https://openframe.ai), Flamingo's unified AI-driven MSP platform. At its core, it is a cross-platform endpoint visibility and management system: a Go API server and cron scheduler, a React/TypeScript web console, and a family of lightweight agents (`fleetd`/`orbit`, the Chrome extension, Android and Apple MDM clients) that report inventory, run policies, and enforce compliance across an organization's fleet of devices.

Where upstream Fleet stops, this fork continues: OpenFrame-specific extensions add multitenancy, a bearer-token agent authorization manager, KMS-wrapped server private keys, and tenant-scoped Redis namespacing, so that a single FleetMDM deployment can safely serve many MSP tenants at once. These OpenFrame-only deltas are marked throughout the codebase with `// >>> OPENFRAME(<slug>)` / `// <<< OPENFRAME(<slug>)` sentinel comments, so the fork boundary against upstream Fleet stays traceable across syncs.

Flamingo (https://flamingo.run) builds an AI-powered MSP platform that replaces expensive proprietary tooling with open-source alternatives enhanced by intelligent automation (Mingo AI for technicians, Fae for clients). OpenFrame is the layer that unifies tools like FleetMDM into a single AI-driven interface, automating IT support operations end to end.

## Key Features And Benefits

- **Cross-platform device management** — Windows, macOS, Linux, ChromeOS, iOS/iPadOS, and Android, all inventoried through osquery-based agents and managed through native MDM protocols (Apple MDM/DEP/SCEP, Microsoft MDM/WSTEP, Android Enterprise).
- **Unified API and CLI** — a single `fleet` server binary exposes a REST API consumed by the web console, agents, and the `fleetctl` command-line tool, which also supports GitOps-style configuration (`fleetctl apply`, `fleetctl gitops`).
- **Live querying and policies** — run ad hoc or scheduled osquery queries across hosts (`fleetctl query`), and define policies that continuously check compliance.
- **Software deployment** — build and distribute enrollment and software installer packages (`fleetctl package`), including a maintained-apps catalog ingested from Homebrew and WinGet.
- **Vulnerability management** — CVE/CPE/MSRC/OSV/OVAL scanning pipelines (`cmd/cve`, `cmd/cpe`, `cmd/msrc`, `cmd/osv-processor`) keep software inventory matched against known vulnerabilities.
- **OpenFrame multitenancy** — a dedicated authorization manager (`server/service/openframe/openframe_authorization_manager.go`), KMS-wrapped server private keys (`cmd/fleet/openframe_private_key_kms.go`), and per-tenant Windows WSTEP certificate pairs (`cmd/fleet/openframe_windows_wstep.go`) let one deployment serve many MSP clients safely.
- **Streaming analytics** — inventory and compliance events can stream toward Kafka and Pinot for OpenFrame-wide analytics and reporting.
- **Observability built in** — OpenTelemetry tracing, metrics, and logs (`cmd/fleet/otel.go`) ready to export to a SigNoz backend.

## Target Audience

FleetMDM is built for the people who run and extend OpenFrame's device management layer:

- **MSP technicians and IT administrators** who enroll devices, run live queries, deploy software, and enforce policies across a fleet of managed endpoints.
- **Platform and DevOps engineers** who deploy and operate FleetMDM itself, via Docker Compose or the Helm chart published from this repository, and who wire it into MySQL, Redis, and object storage.
- **Contributors and developers** extending the Go backend, the React/TypeScript frontend, or the agent code, including anyone working across the upstream Fleet / OpenFrame fork boundary.

## Quick Overview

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
```

This is a condensed view of the full architecture. The `cmd/fleet` server process exposes the REST API that agents, the web console, and `fleetctl` all talk to; it persists state to MySQL, coordinates live queries through Redis, stores installers in S3-compatible storage, and streams events toward Kafka/Pinot for analytics. The deeper breakdown of components, their relationships, and the enrollment sequence lives in the architecture overview and the diagrams directory linked below.

According to the organization's code graph, FleetMDM is registered as a **service** and currently has no recorded upstream dependencies or downstream consumers in the indexed graph. Coverage is marked **partial**, so this absence does not prove nothing else in the organization depends on FleetMDM — it means no fresh snapshot currently records such an edge. What FleetMDM does publish is a set of Go modules (`github.com/fleetdm/fleet/v4` and several CI/tooling submodules) and npm packages (`fleetctl`, `fleetd-for-chrome`, `fleet-slackbot`), plus a Helm chart and container image produced by its release pipeline.

## Where To Go Next

- [Prerequisites](./prerequisites.md) — what you need installed before working with this repository.
- [Quick Start](./quick-start.md) — the fastest path to a running instance.
- [First Steps](./first-steps.md) — what to do once it is up.
- [Deploy Fleet with Docker Compose](./how-to/deploy-fleet-with-docker-compose.md)
- [Deploy Fleet on Kubernetes](./how-to/deploy-fleet-on-kubernetes.md)
- [Enroll Hosts into Fleet](./how-to/enroll-hosts-into-fleet.md)
- [Manage Fleet Configuration with GitOps](./how-to/manage-fleet-configuration-with-gitops.md)
- [Deploy Software Packages to Hosts](./how-to/deploy-software-packages-to-hosts.md)
- [Development Overview](../development/README.md), including [Local Development Setup](../development/setup/local-development.md), [Environment Configuration](../development/setup/environment.md), [Architecture Docs](../development/architecture/README.md), [Security](../development/security/README.md), [Testing](../development/testing/README.md), and [Contributing Guidelines](../development/contributing/guidelines.md).
- [Architecture Overview](../reference/architecture/overview.md) and [Ecosystem Reference](../reference/architecture/ecosystem.md) for a deeper look at how this repository fits together.
- [Architecture Diagrams](../diagrams/architecture/README.md) for the full set of Mermaid diagrams, including the agent enrollment sequence and component relationships.

> For community support and discussion, Flamingo does not use GitHub Issues or GitHub Discussions for this project. Everything is managed through the OpenMSP Slack community at https://www.openmsp.ai/.

## License

This repository ships two license files that apply to different parts of the codebase:

- The root `LICENSE` file states that content under `docs/` is licensed under **Creative Commons: CC BY-SA 4.0**, content under `ee/` is licensed under the terms in `ee/LICENSE`, client-side JavaScript is licensed under **MIT Expat**, and everything else outside those exclusions is available under the **MIT Expat** license (Copyright 2020-present Fleet Device Management Inc, with portions Copyright 2017 Kolide).
- A separate `LICENSE.md` file defines **The Flamingo AI Unified License v1.0**, which governs Flamingo AI's own contributions across its products (including OpenFrame) and layers additional terms — such as a restriction on offering the software as a competing commercial managed service — on top of the upstream licenses listed above.

Refer to both files directly in the repository for the exact terms that apply to the code you are working with.
