# How to Deploy Fleet on Kubernetes

This tutorial walks a platform operator or DevOps engineer through deploying Fleet onto an existing Kubernetes cluster using the published Helm chart and its supporting images, so that Fleet's web console and API become reachable from inside the cluster.

The material for this repository documents the delivery chain (what gets published and where) rather than a step-by-step Helm install walkthrough. Where the chart's exact flags or screens are not shown in the material, this document says so plainly instead of inventing them.

## Prerequisites

Before you start, confirm each of the following:

- You have `kubectl` configured against a working Kubernetes cluster, with permission to create namespaces, deployments, and secrets.
- You have Helm 3 installed, since the chart is delivered as an OCI Helm chart.
- You have network access to `ghcr.io`, because both the Helm chart and the container image are published to the GitHub Container Registry under `flamingo-stack/fleetmdm`.
- You have decided where Fleet's two stateful dependencies will run: the chart declares dependencies on the Bitnami `mysql` chart (version 9.12.5) and the Bitnami `redis` chart (version 18.1.6), as recorded in `charts/fleet/Chart.yaml`. You can let the chart install these as subcharts, or point Fleet at databases you already run.
- If you plan to run Fleet on Google Kubernetes Engine (GKE) with Cloud SQL, you have a Cloud SQL instance ready, since the chart's default values reference the `gcr.io/cloud-sql-connectors/cloud-sql-proxy` sidecar image for that scenario.
- You know which Fleet image tag you want. The chart's `values.yaml` pins the application image to `fleetdm/fleet` at tag `v4.81.2`; the organization also publishes its own build to `ghcr.io/flamingo-stack/fleetmdm/fleet` through the `goreleaser` release pipeline, and you should decide which of the two you intend to run before you install.

## Steps

1. Log in to the GitHub Container Registry with the credentials your cluster or workstation uses to pull images, since the Fleet chart is distributed as an OCI artifact at `oci://ghcr.io/flamingo-stack/fleetmdm/helm-charts/fleet`.
2. Pull the chart with `helm pull oci://ghcr.io/flamingo-stack/fleetmdm/helm-charts/fleet`, or reference the OCI chart directly in your `helm install` command, to retrieve the chart defined in `charts/fleet`.
3. Review the chart's default `values.yaml` (`charts/fleet/values.yaml`) to see the pinned application image (`fleetdm/fleet:v4.81.2`), the MySQL and Redis subchart toggles, and the `gke.cloudSQL` section for the Cloud SQL proxy sidecar, then create your own values override file with the settings for your cluster (database connection details, storage class, replica counts, and the Fleet image you chose in the prerequisites).
4. Create a Kubernetes namespace for Fleet with `kubectl create namespace <your-namespace>` if one does not already exist.
5. Install the chart into that namespace with `helm install fleet oci://ghcr.io/flamingo-stack/fleetmdm/helm-charts/fleet --namespace <your-namespace> -f <your-values-file>`, supplying your values override file from step 3.
6. Watch the rollout with `kubectl get pods -n <your-namespace> --watch` until the Fleet server pod(s), and any MySQL/Redis subchart pods you enabled, report `Running`.
7. Expose the Fleet service according to your cluster's ingress or load-balancer conventions; the material here does not show a specific ingress manifest or domain configuration, so follow your organization's existing pattern for exposing HTTP services from this cluster.
8. Open the exposed Fleet URL in a browser to reach the Fleet web console and complete first-time setup there.

## Expected Result

Running `kubectl get pods -n <your-namespace>` shows the Fleet application pod (and, if you enabled the subcharts, MySQL and Redis pods) in `Running` state with their containers marked `Ready`. Opening the Fleet URL you exposed in step 7 loads the Fleet web console's setup or login screen, confirming the API server started and can reach its MySQL and Redis dependencies. The exact setup screen text and fields are not shown in the material available here, so verify what you see against the console itself rather than any assumed wording.

## Troubleshooting

- **Pods stuck in `ImagePullBackOff`**: this means the cluster could not pull from `ghcr.io/flamingo-stack/fleetmdm/fleet` or `fleetdm/fleet`. Re-check the registry login from step 1 and confirm the image reference in your values file matches a tag that actually exists.
- **Fleet pod `CrashLoopBackOff` with database connection errors in its logs**: this points to the MySQL or Redis connection settings in your values override file not matching the subchart's generated service name or your external database's address. Review the MySQL and Redis sections of `charts/fleet/values.yaml` against what you supplied.
- **Cloud SQL proxy sidecar not starting on GKE**: if you enabled the `gke.cloudSQL` option, confirm the `gcr.io/cloud-sql-connectors/cloud-sql-proxy` image (pinned at `2.25.0-alpine` in `charts/fleet/values.yaml`) can be pulled and that the service account attached to the pod has the Cloud SQL Client role; the material here does not document the exact IAM binding steps, so set those up per your own GCP project conventions.
- **No specific error message is documented**: beyond the chart's declared image and dependency versions, the material available for this repository does not include a troubleshooting guide for the Helm installation itself; use `kubectl describe pod` and `kubectl logs` on the failing pod to diagnose further, and compare your values file line by line against `charts/fleet/values.yaml`.

For deploying Fleet without Kubernetes, see the [How to Deploy Fleet with Docker Compose](./deploy-fleet-with-docker-compose.md) guide, and for a general introduction to the project see [Introduction](../introduction.md).
