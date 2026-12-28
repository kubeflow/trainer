# Installation

This guide describes how to install Kubeflow Trainer control plane on a Kubernetes cluster.

You can skip these steps if [the Kubeflow platform](https://www.kubeflow.org/docs/started/installing-kubeflow/)
is already deployed using manifests or package distributions, as it includes Kubeflow Trainer by default.

## Prerequisites

These are the minimal requirements to install Kubeflow Trainer control plane:

- Kubernetes >= 1.31
- `kubectl` >= 1.31

:::{tip}
If you don't have Kubernetes cluster, you can quickly create one locally using [Kind](https://kind.sigs.k8s.io/docs/user/quick-start#installing-with-a-package-manager):

```bash
kind create cluster # or minikube start
```

:::

## Installing the Kubeflow Trainer Controller Manager

Run the following command to deploy a released version of Kubeflow Trainer control plane:

```bash
export VERSION=v2.4.0
helm install kubeflow-trainer oci://ghcr.io/kubeflow/charts/kubeflow-trainer \
    --namespace kubeflow-system \
    --create-namespace \
    --version ${VERSION#v}
```

For the latest changes run
([where `48e7a93`](https://github.com/kubeflow/trainer/commit/48e7a93) is the desired commit):

```bash
helm install kubeflow-trainer oci://ghcr.io/kubeflow/charts/kubeflow-trainer \
    --namespace kubeflow-system \
    --create-namespace \
    --version 0.0.0-sha-48e7a93
```

:::{note}
The Trainer CRDs (`TrainJob`, `TrainingRuntime`, `ClusterTrainingRuntime`, `OptimizationJob`) are installed by the chart by default.
If you manage the CRDs out-of-band (previously via Helm's `--skip-crds` flag), set `--set crds.enabled=false` to skip
installing them with the chart.
:::

You can enable the default ClusterTrainingRuntimes together with the control plane in a single
step. A post-install Helm hook applies the runtimes once the CRDs and controller are ready:

```bash
helm install kubeflow-trainer oci://ghcr.io/kubeflow/charts/kubeflow-trainer \
    --namespace kubeflow-system \
    --create-namespace \
    --version ${VERSION#v} \
    --set runtimes.defaultEnabled=true
```

To enable specific runtimes instead of all of them:

```bash
helm install kubeflow-trainer oci://ghcr.io/kubeflow/charts/kubeflow-trainer \
    --namespace kubeflow-system \
    --create-namespace \
    --version ${VERSION#v} \
    --set runtimes.torchDistributed.enabled=true \
    --set runtimes.deepspeedDistributed.enabled=true
```

You can also enable runtimes on an existing installation with `helm upgrade` using the same
`--set` flags. The hook reconciles runtimes on every upgrade: newly enabled runtimes are applied
and disabled ones are removed. Disabling *all* runtimes removes the installer itself, so in that
case delete any remaining runtimes manually or with `helm uninstall`.

For the available Helm values to configure runtimes, see the
[kubeflow-trainer Helm chart documentation](https://github.com/kubeflow/trainer/tree/master/charts/kubeflow-trainer).

## Install with Kustomize

Run the following command to deploy Kubeflow Trainer control plane with kustomize:

```bash
kubectl apply --server-side -k "https://github.com/kubeflow/trainer.git/manifests/overlays/manager?ref=${VERSION}"
```

For the latest changes run:

```bash
kubectl apply --server-side -k "https://github.com/kubeflow/trainer.git/manifests/overlays/manager?ref=master"
```

Run the following command to deploy Kubeflow Trainer built-in runtimes:

```bash
kubectl apply --server-side -k "https://github.com/kubeflow/trainer.git/manifests/overlays/runtimes?ref=${VERSION}"
```

For the latest changes run:

```bash
kubectl apply --server-side -k "https://github.com/kubeflow/trainer.git/manifests/overlays/runtimes?ref=master"
```

## Verify the Control Plane

Ensure that the JobSet and Trainer controller manager pods are running:

```bash
$ kubectl get pods -n kubeflow-system

NAME                                                  READY   STATUS    RESTARTS   AGE
jobset-controller-manager-54968bd57b-88dk4            2/2     Running   0          65s
kubeflow-trainer-controller-manager-cc6468559-dblnw   1/1     Running   0          65s
```

## TrainJob network isolation

The alpha `TrainJobNetworkPolicy` feature gate is disabled by default. To enable it,
set the following controller Configuration (under `manager.config` in Helm values).
For Kustomize, patch `manifests/base/manager/controller_manager_config.yaml` through
your overlay. Restart the controller after configuration changes.

```yaml
featureGates:
  TrainJobNetworkPolicy: true
```

The controller also accepts `--feature-gates=TrainJobNetworkPolicy=true`.
There is no separate network-policy configuration field or tenant opt-out.

Trainer restricts ingress to each job's workload pods and private cache to pods
belonging to that same TrainJob in the same namespace. Jobs using the same runtime
remain isolated from each other. No TrainingRuntime fields or TrainJob API/SDK
changes are introduced.

Trainer does not restrict egress. DNS, Trainer status, Kubernetes APIs and storage
remain reachable when permitted by existing platform policies. Jobs can also reach
unprotected services and external destinations. This gate provides inbound
job/cache isolation, not outbound containment. Trainer does not discover network
infrastructure or watch Services or EndpointSlices for policy construction.

Each job gets `trainjob-<UID>` for JobSet pods and `trainjob-cache-<UID>` for
private LWS cache pods. Cache policies select `trainer.kubeflow.org/cache-trainjob-uid`
with the owning TrainJob UID, never the LWS name alone. New cache templates set
this label; existing caches are labeled in place only after the controller checks
the TrainJob, LWS, StatefulSet and Pod ownership UIDs. Unrelated same-name caches
are neither trusted nor selected. LWS must be installed before the controller
starts for cache watches and backfill to be enabled. Older cache templates are
not rolled automatically: replacement Pods from those templates require the
enabled controller to receive their UID label. Migrate such caches to UID-labeled
templates before disabling or downgrading the controller if their Pods may restart.

Cache names exceeding the 63-character label limit omit
the cache policy. The existing policy builder reconciles policies before workload
objects are applied; policy errors block new workloads with errors and Events.
Active jobs have edited/deleted policies repaired. Updates check ownership and
resource versions; foreign policies are never adopted or overwritten, including
concurrent creation and replacement.

Finished jobs retain existing policies until deletion, but do not gain policies
when enabling. Kubernetes garbage-collects owned policies when the TrainJob is
deleted. Disabling the gate or downgrading the controller stops management and
retains existing policies. Administrators who need unrestricted ingress must
explicitly review and remove the appropriate Trainer-owned policies; toggling
the gate does not silently remove protections.

Platform owners can allow additional ingress, such as monitoring or approved
shared-cache clients, through separate Kubernetes NetworkPolicies. Policies are
additive: another policy can broaden ingress access. Existing egress restrictions
and ingress restrictions on shared services still apply. RBAC is installed
independently of the gate; disabling it does not revoke controller permissions.

Use a NetworkPolicy-capable CNI and verify allowed and denied connections.
Policy propagation is not atomic; existing connections are CNI-specific.
Prevent tenants from spoofing controller pod labels, modifying operator
configuration, or creating bypass policies. This is not authentication,
encryption, or a boundary against namespace administrators. Validate custom
networking and service meshes before enabling isolation for existing workloads.

Run the real-network regression on a disposable cluster configured with
`test/e2e/testdata/network-policy-values.yaml` (HTTP workloads and native LWS
caches, no GPUs). These values enable the optional LWS dependency:

```sh
TRAINER_NETWORK_POLICY_E2E=true go test ./test/e2e \
  -ginkgo.focus='TrainJob network isolation' -ginkgo.v
```

The suite checks same-job and cache communication, cross-job and cross-namespace
ingress denial, unrelated cache name collisions, existing-cache identity repair,
egress to an unprotected service, DNS, policy repair and cleanup.

## Change the Feature Gates Configuration

Kubeflow Trainer uses a mechanism similar to [Kubernetes Feature Gates](https://kubernetes.io/docs/reference/command-line-tools-reference/feature-gates/) to stage new features on `kubeflow-trainer-controller-manager`. All Trainer feature gates, defaults, and dependencies are defined in [`pkg/features/features.go`](https://github.com/kubeflow/trainer/blob/master/pkg/features/features.go).

You can configure feature gates through the controller `Configuration` ConfigMap (via Kustomize or Helm values):

- **Edit the `kubeflow-trainer-config` `ConfigMap` (Kustomize)** and add the `featureGates` map under `controller_manager_config.yaml`:

   ```yaml
   apiVersion: v1
   kind: ConfigMap
   metadata:
     name: kubeflow-trainer-config
     namespace: kubeflow-system
   data:
     controller_manager_config.yaml: |
       apiVersion: config.trainer.kubeflow.org/v1alpha1
       kind: Configuration
       featureGates:
         TrainJobDynamicResourceAllocation: true
   ```

   After changing the `ConfigMap`, restart the `kubeflow-trainer-controller-manager` Deployment so the controller picks up the updated configuration at startup:

   ```bash
   kubectl rollout restart deployment/kubeflow-trainer-controller-manager -n kubeflow-system
   ```

- **With Helm**, set values under `manager.config.featureGates` (defined in [`charts/kubeflow-trainer/values.yaml`](https://github.com/kubeflow/trainer/blob/master/charts/kubeflow-trainer/values.yaml)). On an existing release, pass `--reuse-values` (or pass your complete values file with `-f values.yaml`) and set `VERSION` to the installed chart version so other custom Helm values are preserved:

   ```bash
   helm upgrade kubeflow-trainer oci://ghcr.io/kubeflow/charts/kubeflow-trainer \
       --namespace kubeflow-system \
       --version ${VERSION#v} \
       --reuse-values \
       --set manager.config.featureGates.TrainJobDynamicResourceAllocation=true
   ```

### Feature Gate Lifecycle and Compatibility

| Stage | Default | Operator Can Toggle? | Stability & Upgrade Expectations |
| --- | --- | --- | --- |
| **Alpha** | `false` *(disabled)* | Yes (`true` / `false`) | Experimental. May contain bugs, change in backward-incompatible ways, or be removed at any point without deprecation or backwards/forwards compatibility guarantees. Not recommended for production. |
| **Beta** | `true` *(enabled)* | Yes (`true` / `false`) | Feature-complete and tested. Treated with GA-level compatibility expectations (no breaking changes); operators can still disable a Beta gate (`=false`) as an opt-out if needed. |
| **GA** | `true` *(locked)* | **No** *(locked to `true`)* | Permanently enabled (`LockToDefault: true`). Passing `<FeatureName>=false` fails controller startup. GA features graduate without a separate enable/disable flag unless Beta feedback shows operators need an opt-out, and GA gates remain in the binary for at least two minor releases before removal (as agreed in [maintainer discussion](https://github.com/kubeflow/trainer/issues/4566#issuecomment-7384858920)). |

:::{note}
Once a feature gate reaches GA (`LockToDefault: true`), remove any explicit `=false` setting from Helm values and `controller_manager_config.yaml` before upgrading. Once a GA gate is later removed from the binary after its retention window, remove any remaining `=true` references as well, because unrecognized feature gates prevent `kubeflow-trainer-controller-manager` from starting.
:::

### Feature Gates for Alpha and Beta Features

Each row below records when a feature gate entered a maturity stage (`Since`), when it transitioned to the next stage (`Until`), and any required gates (`Dependencies`):

| Feature | Default | Stage | Since | Until | Dependencies |
| --- | --- | --- | --- | --- | --- |
| `OptimizationJob` | `false` | Alpha | `v2.4` | — | `TrainJobStatus` |
| `TrainJobDynamicResourceAllocation` | `false` | Alpha | `v2.4` | — | — |
| `TrainJobNetworkPolicy` | `false` | Alpha | TBD | — | — |
| `TrainJobStatus` | `false` | Alpha | `v2.2` | `v2.5` | — |
| `TrainJobStatus` | `true` | Beta | `v2.5` | — | — |
| `TrainJobWorkloadAwareScheduling` | `false` | Alpha | `v2.4` | — | — |

Enabling a gate while any entry in its **Dependencies** column is disabled fails controller startup (for example, setting `OptimizationJob=true` with `TrainJobStatus=false` fails with `OptimizationJob is enabled, but depends on features that are disabled: [TrainJobStatus]`).

Feature details and prerequisites:

- **`TrainJobNetworkPolicy`**: Enables per-job ingress isolation for workloads and private caches; requires an enforcing CNI. The first release is pending review. See [TrainJob network isolation](#trainjob-network-isolation).

- **`OptimizationJob`**: Enables the `OptimizationJob` controller and webhooks (requires `TrainJobStatus`). See [OptimizationJob](../user-guides/optimizationjob).
- **`TrainJobDynamicResourceAllocation`**: Enables Kubernetes DRA support (`spec.trainer.resourceClaimsPerNode` and DRA `runtimePatches`). See [Dynamic Resource Allocation (DRA)](dynamic-resource-allocation).
- **`TrainJobStatus`**: Enables the TrainJob status server and `trainjobstatus` plugin for real-time progress and metrics reporting. See [TrainJob Progress and Training Metrics](../user-guides/trainjob-progress).
- **`TrainJobWorkloadAwareScheduling`**: Enables `spec.scheduling` and `Workload`/`PodGroup` creation (`scheduling.k8s.io/v1beta1`). See [Workload-Aware Scheduling](workload-aware-scheduling).

### Feature Gates for Graduated or Deprecated Features

No Kubeflow Trainer feature gates have reached GA, been deprecated, or been removed yet. As feature gates graduate to GA (locked to `true` for at least two minor releases before removal, per [maintainer consensus](https://github.com/kubeflow/trainer/issues/4566#issuecomment-7384858920)) or are deprecated, their `GA` and `Deprecated` stage history will be tracked here.

## Next Steps

- How to [migrate from Kubeflow Training Operator v1](migration).
- Explore [the Kubeflow Trainer Runtime guide](runtime).
