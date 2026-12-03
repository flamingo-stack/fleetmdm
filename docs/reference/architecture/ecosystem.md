# Ecosystem: FleetMDM

> Generated from the repository graph by the flamingo documentation pipeline. Do not edit by hand: it is rebuilt from the manifests and sources on every merge.

## Role

FleetMDM is a **service** (bash, go, javascript, python, tsx, typescript).

## Published artifacts

| Ecosystem | Artifact | Version |
|---|---|---|
| npm | `fleetd-for-chrome` | 1.3.5 |
| npm | `fleet-slackbot` | 1.0.0 |
| npm | `fleetctl` | v4.86.2 |
| npm | `@eashaw/sails-generate-landing-page` | 1.0.0 |
| go | `github.com/fleetdm/fleet/v4` | n/a |
| go | `fleetdm-handbook` | n/a |
| go | `github.com/fleetdm/fleet/v4/tools/ci/apiparamcheck` | n/a |
| go | `github.com/fleetdm/fleet/v4/tools/ci/setboolcheck` | n/a |
| go | `github.com/fleetdm/fleet/v4/tools/dibble` | n/a |
| go | `fleet-mcp` | n/a |
| go | `fleetdm/gm` | n/a |
| go | `bitlocker` | n/a |
| go | `qacheck` | n/a |
| go | `github.com/fleetdm/fleet/tools/screencap` | n/a |
| go | `github.com/fleetdm/fleet/v4/tools/snapshot` | n/a |
| go | `terraform-provider-fleetdm` | n/a |
| go | `fleetdm-website` | n/a |

## Upstream dependencies

None recorded.

## Downstream consumers

None recorded.

## Delivery chain

| Kind | Env | From | To | Detail | Source |
|---|---|---|---|---|---|
| ci_chart | all | `release` | `oci://ghcr.io/flamingo-stack/fleetmdm/helm-charts/fleet` | ./charts/fleet | `.github/workflows/release.yml` |
| ci_image | all | `goreleaser` | `ghcr.io/flamingo-stack/fleetmdm/fleet` | docker fleet-amd64 | `.goreleaser.yml` |
| chart_dependency | all | `charts/fleet` | `https://charts.bitnami.com/bitnami/mysql` | 9.12.5 · helm | `charts/fleet/Chart.yaml` |
| chart_dependency | all | `charts/fleet` | `https://charts.bitnami.com/bitnami/redis` | 18.1.6 · helm | `charts/fleet/Chart.yaml` |
| chart_image | all | `charts/fleet` | `fleetdm/fleet` | v4.81.2 · . | `charts/fleet/values.yaml` |
| chart_image | all | `charts/fleet` | `gcr.io/cloud-sql-connectors/cloud-sql-proxy` | 2.25.0-alpine · gke.cloudSQL | `charts/fleet/values.yaml` |
| chart_image | all | `charts/tuf` | `nginx` | . | `charts/tuf/values.yaml` |
| terraform_release | all | `infrastructure/dogfood/terraform/aws-tf-module/signoz` | `https://aws.github.io/eks-charts#aws-load-balancer-controller` | kube-system | `infrastructure/dogfood/terraform/aws-tf-module/signoz/main.tf` |
| terraform_release | all | `infrastructure/dogfood/terraform/aws-tf-module/signoz` | `https://charts.signoz.io#signoz` | signoz | `infrastructure/dogfood/terraform/aws-tf-module/signoz/main.tf` |
| terraform_release | all | `infrastructure/loadtesting/terraform/signoz` | `https://charts.signoz.io#signoz` | signoz | `infrastructure/loadtesting/terraform/signoz/main.tf` |

## Graph

```mermaid
flowchart LR
  r_058e0ab440154224b4b5cd64["FleetMDM"]
  class r_058e0ab440154224b4b5cd64 roleService
  classDef roleLibrary stroke-width:2px
  classDef roleService stroke-width:2px
  classDef roleApp stroke-width:2px
  classDef roleInfra stroke-dasharray:4 2
  classDef roleFork stroke-dasharray:2 2
  classDef roleUnknown stroke-dasharray:1 3
  classDef stateStale stroke-dasharray:6 3,stroke-width:3px
  classDef stateMissing stroke-dasharray:2 4,stroke-width:1px
```

## Index state

- Snapshot: `1efa55d14dc7` on `main`, indexed 2026-12-03T21:49:00.836+00:00
- Coverage: partial (some repositories have no fresh graph, so an empty consumer list proves nothing about them)
- Not indexed: 1 repository not visible to this repository
