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

## Change the Feature Gates Configuration

Kubeflow Trainer uses a mechanism similar to [Kubernetes Feature Gates](https://kubernetes.io/docs/reference/command-line-tools-reference/feature-gates/) to stage new features on `kubeflow-trainer-controller-manager`. All Trainer feature gates, defaults, and dependencies are defined in [`pkg/features/features.go`](https://github.com/kubeflow/trainer/blob/master/pkg/features/features.go).

You can configure feature gates through the controller `Configuration` ConfigMap (via Kustomize or Helm values) or via controller command-line flags:

1. **Edit the `kubeflow-trainer-config` `ConfigMap` (Kustomize)** and add the `featureGates` map under `controller_manager_config.yaml`:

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

2. **With Helm**, set values under `manager.config.featureGates` (defined in [`charts/kubeflow-trainer/values.yaml`](https://github.com/kubeflow/trainer/blob/master/charts/kubeflow-trainer/values.yaml)). On an existing release, pass `--reuse-values` (or pass your complete values file with `-f values.yaml`) and set `VERSION` to the installed chart version so other custom Helm values are preserved:

   ```bash
   helm upgrade kubeflow-trainer oci://ghcr.io/kubeflow/charts/kubeflow-trainer \
       --namespace kubeflow-system \
       --version ${VERSION#v} \
       --reuse-values \
       --set manager.config.featureGates.TrainJobDynamicResourceAllocation=true
   ```

   If `helm upgrade` only updates the ConfigMap without recreating the controller Pod, restart the Deployment with `kubectl rollout restart deployment/kubeflow-trainer-controller-manager -n kubeflow-system`.

3. **Alternatively, edit the `kubeflow-trainer-controller-manager` `Deployment`** in `kubeflow-system` and add `--feature-gates=<FeatureName>=<true|false>` to the `manager` container `args`:

   ```diff
   kind: Deployment
   ...
   spec:
     template:
       spec:
         containers:
         - name: manager
           args:
           - --config=/controller_manager_config.yaml
           - --zap-log-level=2
   +       - --feature-gates=TrainJobDynamicResourceAllocation=true
   ```

Feature gates are read once at controller startup: `featureGates` from `controller_manager_config.yaml` is loaded and validated first, and `--feature-gates` command-line flags then override those values. Because `controller_manager_config.yaml` is validated before CLI flags are applied, the config file must satisfy gate dependency rules on its own (for example, a CLI `--feature-gates=TrainJobStatus=true` flag cannot override a ConfigMap that enables `OptimizationJob` while disabling `TrainJobStatus`). Passing an unrecognized feature gate name in either place also causes `kubeflow-trainer-controller-manager` startup to fail.

### Feature Gate Lifecycle and Compatibility

| Stage | Default | Operator Can Toggle? | Stability & Upgrade Expectations |
| --- | --- | --- | --- |
| **Alpha** | `false` *(disabled)* | Yes (`true` / `false`) | Experimental. May contain bugs and change in backward-incompatible ways or be removed across releases without deprecation. Not recommended for production. |
| **Beta** | `true` *(enabled)* | Yes (`true` / `false`) | Feature-complete and tested. Treated with GA-level compatibility expectations (no breaking changes); operators can still disable a Beta gate (`=false`) as an opt-out if needed. |
| **GA** | `true` *(locked)* | **No** *(locked to `true`)* | Permanently enabled (`LockToDefault: true`). Passing `<FeatureName>=false` fails controller startup. GA features graduate without a separate enable/disable flag unless Beta feedback shows operators need an opt-out, and GA gates remain in the binary for **at least 2 minor releases** before removal. |

:::{warning}
Before upgrading past a GA gate's removal release, remove all explicit references to that gate (`=true` or `=false`) from `--feature-gates`, Helm values, and `controller_manager_config.yaml`. Because removed gates are no longer recognized by the binary, leaving them configured prevents `kubeflow-trainer-controller-manager` from starting.
:::

### Feature Gate Dependencies

Feature gates can declare dependencies on other gates (`defaultFeatureGateDependencies` in `pkg/features/features.go`). Currently, **`OptimizationJob` depends on `TrainJobStatus`** because optimization trials report their objective metrics through the TrainJob status server:

- **Trainer v2.5+**: `TrainJobStatus` is **Beta** (`true` by default), so enabling `OptimizationJob=true` works on its own. Explicitly disabling `TrainJobStatus` while `OptimizationJob` is enabled (`--feature-gates=OptimizationJob=true,TrainJobStatus=false`) fails controller startup with `OptimizationJob is enabled, but depends on features that are disabled: [TrainJobStatus]`.
- **Trainer v2.4**: `TrainJobStatus` was **Alpha** (`false` by default), so enabling `OptimizationJob` required enabling both `TrainJobStatus=true` and `OptimizationJob=true`.

### Feature Gates for Alpha and Beta Features

Each row below records when a feature gate entered a maturity stage (`Since`) and when it transitioned to the next stage (`Until`):

| Feature | Default | Stage | Since | Until |
| --- | --- | --- | --- | --- |
| `OptimizationJob` | `false` | Alpha | `v2.4` | — |
| `TrainJobDynamicResourceAllocation` | `false` | Alpha | `v2.4` | — |
| `TrainJobStatus` | `false` | Alpha | `v2.2` | `v2.5` |
| `TrainJobStatus` | `true` | Beta | `v2.5` | — |
| `TrainJobWorkloadAwareScheduling` | `false` | Alpha | `v2.4` | — |

Feature details and prerequisites:

- **`OptimizationJob`**: Enables the `OptimizationJob` controller and webhooks (requires `TrainJobStatus`). See [OptimizationJob](../user-guides/optimizationjob).
- **`TrainJobDynamicResourceAllocation`**: Enables Kubernetes DRA support (`spec.trainer.resourceClaimsPerNode` and DRA `runtimePatches`). See [Dynamic Resource Allocation (DRA)](dynamic-resource-allocation).
- **`TrainJobStatus`**: Enables the TrainJob status server and `trainjobstatus` plugin for real-time progress and metrics reporting. See [TrainJob Progress and Training Metrics](../user-guides/trainjob-progress).
- **`TrainJobWorkloadAwareScheduling`**: Enables `spec.scheduling` and `Workload`/`PodGroup` creation (`scheduling.k8s.io/v1beta1`). See [Workload-Aware Scheduling](workload-aware-scheduling).

### Feature Gates for Graduated or Deprecated Features

No Kubeflow Trainer feature gates have reached GA, been deprecated, or been removed yet. As feature gates graduate to GA (locked to `true` for at least two minor releases before removal) or are deprecated, their `GA` and `Deprecated` stage history will be tracked here.

## Next Steps

- How to [migrate from Kubeflow Training Operator v1](migration).
- Explore [the Kubeflow Trainer Runtime guide](runtime).
