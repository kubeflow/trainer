# kubeflow-trainer

![Version: 2.4.0](https://img.shields.io/badge/Version-2.4.0-informational?style=flat-square) ![Type: application](https://img.shields.io/badge/Type-application-informational?style=flat-square)

A Helm chart for deploying Kubeflow Trainer on Kubernetes.

**Homepage:** <https://github.com/kubeflow/trainer>

## Introduction

This chart bootstraps a [Kubernetes Trainer](https://github.com/kubeflow/trainer) deployment using the [Helm](https://helm.sh) package manager.

## Prerequisites

- Helm >= 3
- Kubernetes >= 1.31

## Usage

### Install the Helm Chart

Install the released version:

```bash
export VERSION=v2.1.0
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

> [!NOTE]
> The Trainer CRDs (`TrainJob`, `TrainingRuntime`, `ClusterTrainingRuntime`) are installed by the chart by default.
> If you manage the CRDs out-of-band (previously via Helm's `--skip-crds` flag), set `--set crds.enabled=false` to skip
> installing them with the chart.

> [!NOTE]
> Setting `dataCache.enabled=true` also installs LeaderWorkerSet as a chart dependency.
> If LeaderWorkerSet is already installed in the cluster, add `--set dataCache.lws.install=false`.

### Install with ClusterTrainingRuntimes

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

### Uninstall the chart

```shell
helm uninstall [RELEASE_NAME]
```

This removes all the Kubernetes resources associated with the chart and deletes the release, except for the `crds`, those will have to be removed manually.
The CRDs are kept through the `helm.sh/resource-policy: keep` annotation (`crds.keep`, enabled by default), because deleting
them would also delete every TrainJob and runtime in the cluster. To remove them with the release instead, set `crds.keep=false`
on the release (for example with `helm upgrade --reuse-values --set crds.keep=false`) before uninstalling.

Reinstalling the chart with the same release name and namespace adopts the kept CRDs, so they do not have to be removed first.
Installing it under a different release name or namespace fails Helm's ownership check on the kept CRDs; either pass
`--take-ownership` to `helm install` (Helm 3.17+), or point the CRDs at the new release before installing:

```shell
kubectl annotate crd trainjobs.trainer.kubeflow.org trainingruntimes.trainer.kubeflow.org \
  clustertrainingruntimes.trainer.kubeflow.org optimizationjobs.trainer.kubeflow.org \
  meta.helm.sh/release-name=[RELEASE_NAME] meta.helm.sh/release-namespace=[NAMESPACE] --overwrite
```

See [helm uninstall](https://helm.sh/docs/helm/helm_uninstall) for command documentation.

### Istio sidecar configuration

If you are running Istio and need to exclude the manager webhook port from sidecar interception, configure the annotation via `manager.podAnnotations`:

```yaml
manager:
  podAnnotations:
    traffic.sidecar.istio.io/excludeInboundPorts: "9443"
```

### High availability

Running more than one manager replica keeps `TrainJob`/`TrainingRuntime` admission available
through routine disruptions such as node drains, autoscaler scale-down, or preemption. Since
the webhooks default to `failurePolicy: Fail`, any moment with no Ready manager pod rejects all
TrainJob and TrainingRuntime creates and updates, so the following settings matter once you run
more than one replica:

- `manager.affinity` is empty by default. To spread replicas across nodes, set a soft
  (preferred) pod anti-affinity. It is a scheduling preference only, so it never blocks a pod
  from being scheduled, including on a single-node cluster:

```yaml
  manager:
    replicas: 2
    affinity:
      podAntiAffinity:
        preferredDuringSchedulingIgnoredDuringExecution:
          - weight: 100
            podAffinityTerm:
              topologyKey: kubernetes.io/hostname
              labelSelector:
                matchLabels:
                  app.kubernetes.io/name: kubeflow-trainer
                  app.kubernetes.io/instance: <release-name>
                  app.kubernetes.io/component: manager
```

  Replace `<release-name>` with your Helm release name, so the rule only matches this
  release's manager pods.

- `manager.topologySpreadConstraints` is empty by default. Use it for stricter control over how
  replicas spread across nodes or zones, for example:

  ```yaml
  manager:
    replicas: 2
    topologySpreadConstraints:
      - maxSkew: 1
        topologyKey: kubernetes.io/hostname
        whenUnsatisfiable: ScheduleAnyway
        labelSelector:
          matchLabels:
            app.kubernetes.io/name: kubeflow-trainer
            app.kubernetes.io/instance: <release-name>
            app.kubernetes.io/component: manager
  ```

- `manager.podDisruptionBudget` is disabled by default. Use it with `manager.replicas` of 2 or
  more, since a PodDisruptionBudget on a single replica blocks voluntary node drains:

  ```yaml
  manager:
    replicas: 2
    podDisruptionBudget:
      enabled: true
      minAvailable: 1
  ```

- `manager.priorityClassName` is empty by default. Set it to an existing `PriorityClass` to
  protect the manager from preemption, for example on clusters where it would otherwise run
  at default priority alongside higher-priority GPU training workloads. The chart does not
  create the `PriorityClass` itself.

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| nameOverride | string | `""` | String to partially override release name. |
| fullnameOverride | string | `""` | String to fully override release name. |
| crds.enabled | bool | `true` | Whether to install the Trainer CRDs (TrainJob, TrainingRuntime, ClusterTrainingRuntime) with the chart. Set to `false` if you manage the CRDs outside of the chart (for example, applying them separately). This replaces Helm's built-in `--skip-crds` flag, which no longer applies now that the CRDs are chart templates. |
| crds.keep | bool | `true` | Keep the CRDs on `helm uninstall` via the `helm.sh/resource-policy: keep` annotation. Deleting a CRD deletes every TrainJob, TrainingRuntime, ClusterTrainingRuntime and OptimizationJob in the cluster, so this is on by default; set to `false` to remove the CRDs with the release. |
| jobset.install | bool | `true` | Whether to install jobset as a dependency managed by trainer. This must be set to `false` if jobset controller/webhook has already been installed into the cluster. |
| jobset.fullnameOverride | string | `"jobset"` | String to fully override jobset release name. |
| commonLabels | object | `{}` | Common labels to add to the resources. |
| image.registry | string | `"ghcr.io"` | Image registry. |
| image.repository | string | `"kubeflow/trainer/trainer-controller-manager"` | Image repository. |
| image.tag | string | `""` | Image tag. Defaults to the chart version formatted for the appropriate image tag. |
| image.pullPolicy | string | `"IfNotPresent"` | Image pull policy. |
| image.pullSecrets | list | `[]` | Image pull secrets for private image registry. |
| manager.replicas | int | `1` | Number of replicas of manager. |
| manager.selectorLabels | object | `{}` | Selector labels for the manager Deployment and pods. These labels are used for both `spec.selector.matchLabels` and `spec.template.metadata.labels`. NOTE: Deployment selectors are immutable once created. |
| manager.podAnnotations | object | `{}` | Pod annotations applied to manager pods. |
| manager.labels | object | `{}` | Extra labels for manager resources (including the Deployment and pods). |
| manager.volumes | list | `[]` | Volumes for manager pods. |
| manager.nodeSelector | object | `{}` | Node selector for manager pods. |
| manager.affinity | object | `{}` | Affinity for manager pods. See the chart README for a recommended anti-affinity when running multiple replicas. |
| manager.topologySpreadConstraints | list | `[]` | Topology spread constraints for manager pods. Empty by default (no behavior change). See the chart README for an example. |
| manager.tolerations | list | `[]` | List of node taints to tolerate for manager pods. |
| manager.priorityClassName | string | `""` | Priority class name for manager pods. Empty by default: no PriorityClass is created by this chart, so the named class must already exist in the cluster. |
| manager.env | list | `[]` | Environment variables for manager containers. |
| manager.envFrom | list | `[]` | Environment variable sources for manager containers. |
| manager.volumeMounts | list | `[]` | Volume mounts for manager containers. |
| manager.resources | object | `{}` | Pod resource requests and limits for manager containers. |
| manager.securityContext | object | `{"allowPrivilegeEscalation":false,"capabilities":{"drop":["ALL"]},"runAsNonRoot":true,"seccompProfile":{"type":"RuntimeDefault"}}` | Security context for manager containers. |
| manager.config | object | `{"certManagement":{"enable":true,"secretName":"","serviceName":""},"clientConnection":{"burst":100,"qps":50},"controller":{"groupKindConcurrency":{"clusterTrainingRuntime":1,"trainJob":5,"trainingRuntime":1}},"featureGates":{},"health":{"healthProbeBindAddress":":8081","livenessEndpointName":"healthz","readinessEndpointName":"readyz"},"leaderElection":{"leaderElect":true,"leaseDuration":"15s","renewDeadline":"10s","resourceName":"trainer.kubeflow.org","resourceNamespace":"","retryPeriod":"2s"},"metrics":{"auth":{"enabled":false},"bindAddress":":8443","secureServing":true},"networkPolicy":{"egress":[],"enabled":false,"ingress":[]},"statusServer":{"burst":10,"port":10443,"qps":5},"webhook":{"host":"","port":9443}}` | Controller manager configuration. This configuration is used to generate the ConfigMap for the controller manager. |
| manager.config.networkPolicy.enabled | bool | `false` | Isolate each TrainJob and its data cache with ingress and egress NetworkPolicies. |
| manager.config.networkPolicy.ingress | list | `[]` | Additional standard NetworkPolicy ingress rules, applied to jobs and caches. |
| manager.config.networkPolicy.egress | list | `[]` | Additional standard NetworkPolicy egress rules for approved storage and custom infrastructure. DNS and Trainer status access are automatic; API-server access requires explicit rules. |
| manager.config.metrics.auth.enabled | bool | `false` | Whether to require Kubernetes RBAC authentication for /metrics. |
| manager.config.certManagement.enable | bool | `true` | Enable automatic TLS certificate management. |
| manager.config.certManagement.serviceName | string | `""` | Service name for TLS certificate DNS SAN. Defaults to controller manager service name if empty. |
| manager.config.certManagement.secretName | string | `""` | Secret name for storing TLS certificates. Defaults to "kubeflow-trainer-webhook-cert" if empty. |
| manager.config.clientConnection.qps | int | `50` | QPS rate limit for the manager's Kubernetes API client. Accepts fractional values (e.g. 0.5). |
| manager.config.clientConnection.burst | int | `100` | Burst rate limit for the manager's Kubernetes API client |
| manager.config.statusServer.port | int | `10443` | Port that the TrainJob status server serves on. |
| manager.config.statusServer.qps | int | `5` | QPS rate limit for the TrainJob status server API client, used for both token reviews and status updates |
| manager.config.statusServer.burst | int | `10` | Burst rate limit for the TrainJob status server API client, used for both token reviews and status updates |
| manager.podDisruptionBudget | object | `{"enabled":false,"minAvailable":1}` | PodDisruptionBudget for manager pods. Disabled by default (no behavior change). Use it with `manager.replicas` of 2 or more, since a PDB on a single replica blocks node drains. |
| manager.podDisruptionBudget.enabled | bool | `false` | Whether to create a PodDisruptionBudget for manager pods. |
| manager.podDisruptionBudget.minAvailable | int | `1` | Minimum number of manager pods that must remain available during a voluntary disruption. |
| prometheus.enabled | bool | `false` | Whether to create a Prometheus Operator ServiceMonitor. |
| prometheus.labels | object | `{}` | Additional labels for selecting this ServiceMonitor from Prometheus. |
| prometheus.authorization | object | `{"credentials":{"key":"token","name":""}}` | Secret-based authorization for authenticated metrics scraping. Required when metrics authentication is enabled. The Secret must be available in the ServiceMonitor namespace and readable by Prometheus. |
| prometheus.tlsConfig | object | `{"ca":{"secret":{"key":"ca.crt","name":""}},"serverName":""}` | TLS settings for the ServiceMonitor. Empty values use the Trainer defaults. |
| webhook.failurePolicy | string | `"Fail"` | Specifies how unrecognized errors are handled. Available options are `Ignore` or `Fail`. |
| dataCache.enabled | bool | `false` | Enable/disable data cache support (LWS dependency, ClusterRole). Set to `true` to install data cache components. |
| dataCache.lws.fullnameOverride | string | `"lws"` | String to fully override LeaderWorkerSet release name. |
| dataCache.cacheImage.registry | string | `"ghcr.io"` | Data cache image registry |
| dataCache.cacheImage.repository | string | `"kubeflow/trainer/data-cache"` | Data cache image repository |
| dataCache.cacheImage.tag | string | `""` | Data cache image tag. Defaults to chart version if empty. |
| dataCache.runtimes.torchDistributedWithCache | object | `{"enabled":false}` | PyTorch distributed training with data cache support |
| dataCache.runtimes.torchDistributedWithCache.enabled | bool | `false` | Enable deployment of torch-distributed-with-cache runtime |
| runtimes | object | `{"commonLabels":{"trainer.kubeflow.org/webhook-validation":"disabled"},"deepspeedDistributed":{"enabled":false,"image":{"registry":"ghcr.io","repository":"kubeflow/trainer/deepspeed-runtime","tag":""}},"defaultEnabled":false,"installer":{"affinity":{},"image":{"registry":"docker.io","repository":"alpine","tag":"3.21"},"imagePullSecrets":[],"nodeSelector":{},"resources":{},"tolerations":[]},"jaxDistributed":{"enabled":false},"mlxDistributed":{"enabled":false,"image":{"registry":"ghcr.io","repository":"kubeflow/trainer/mlx-runtime","tag":""}},"torchDistributed":{"enabled":false},"torchtuneDistributed":{"image":{"registry":"ghcr.io","repository":"kubeflow/trainer/torchtune-trainer","tag":""},"llama3_2_1B":{"enabled":false},"llama3_2_3B":{"enabled":false},"qwen2_5_1_5B":{"enabled":false}},"xgboostDistributed":{"enabled":false,"image":{"registry":"ghcr.io","repository":"kubeflow/trainer/xgboost-runtime","tag":""}}}` | ClusterTrainingRuntimes configuration These are optional runtime templates that can be deployed with the Helm chart. Each runtime provides a blueprint for different ML frameworks and configurations. |
| runtimes.defaultEnabled | bool | `false` | Enable all default runtimes (torch, deepspeed, mlx, jax, torchtune) when set to true. Individual runtime settings will be ignored if this is enabled. |
| runtimes.commonLabels | object | `{"trainer.kubeflow.org/webhook-validation":"disabled"}` | Common labels applied to every built-in runtime. The built-in ClusterTrainingRuntime are validated ahead of time. |
| runtimes.installer | object | `{"affinity":{},"image":{"registry":"docker.io","repository":"alpine","tag":"3.21"},"imagePullSecrets":[],"nodeSelector":{},"resources":{},"tolerations":[]}` | Configuration for the runtimes installer. The built-in runtimes are applied by a post-install/post-upgrade Helm hook Job so that the ClusterTrainingRuntime CRD is registered before the runtimes are created. The same Job re-applies (server-side) the runtimes on `helm upgrade`. |
| runtimes.installer.image.registry | string | `"docker.io"` | Installer image registry. The image only needs a shell and a package manager; `kubectl` is installed by the Job at runtime. |
| runtimes.installer.image.repository | string | `"alpine"` | Installer image repository. |
| runtimes.installer.image.tag | string | `"3.21"` | Installer image tag. |
| runtimes.installer.imagePullSecrets | list | `[]` | Image pull secrets for the installer Job. |
| runtimes.installer.resources | object | `{}` | Pod resource requests and limits for the installer Job. |
| runtimes.installer.nodeSelector | object | `{}` | Node selector for the installer Job pods. |
| runtimes.installer.affinity | object | `{}` | Affinity for the installer Job pods. |
| runtimes.installer.tolerations | list | `[]` | Tolerations for the installer Job pods. |
| runtimes.torchDistributed | object | `{"enabled":false}` | PyTorch distributed training runtime (no custom images required) |
| runtimes.torchDistributed.enabled | bool | `false` | Enable deployment of torch-distributed runtime |
| runtimes.deepspeedDistributed | object | `{"enabled":false,"image":{"registry":"ghcr.io","repository":"kubeflow/trainer/deepspeed-runtime","tag":""}}` | DeepSpeed distributed training runtime |
| runtimes.deepspeedDistributed.enabled | bool | `false` | Enable deployment of deepspeed-distributed runtime |
| runtimes.deepspeedDistributed.image.registry | string | `"ghcr.io"` | DeepSpeed runtime image registry |
| runtimes.deepspeedDistributed.image.repository | string | `"kubeflow/trainer/deepspeed-runtime"` | DeepSpeed runtime image repository |
| runtimes.deepspeedDistributed.image.tag | string | `""` | DeepSpeed runtime image tag. Defaults to chart version if empty. |
| runtimes.mlxDistributed | object | `{"enabled":false,"image":{"registry":"ghcr.io","repository":"kubeflow/trainer/mlx-runtime","tag":""}}` | MLX distributed training runtime |
| runtimes.mlxDistributed.enabled | bool | `false` | Enable deployment of mlx-distributed runtime |
| runtimes.mlxDistributed.image.registry | string | `"ghcr.io"` | MLX runtime image registry |
| runtimes.mlxDistributed.image.repository | string | `"kubeflow/trainer/mlx-runtime"` | MLX runtime image repository |
| runtimes.mlxDistributed.image.tag | string | `""` | MLX runtime image tag. Defaults to chart version if empty. |
| runtimes.jaxDistributed | object | `{"enabled":false}` | JAX distributed training runtime (no custom images required) |
| runtimes.jaxDistributed.enabled | bool | `false` | Enable deployment of jax-distributed runtime |
| runtimes.xgboostDistributed | object | `{"enabled":false,"image":{"registry":"ghcr.io","repository":"kubeflow/trainer/xgboost-runtime","tag":""}}` | XGBoost distributed training runtime |
| runtimes.xgboostDistributed.enabled | bool | `false` | Enable deployment of xgboost-distributed runtime |
| runtimes.xgboostDistributed.image.registry | string | `"ghcr.io"` | XGBoost runtime image registry |
| runtimes.xgboostDistributed.image.repository | string | `"kubeflow/trainer/xgboost-runtime"` | XGBoost runtime image repository |
| runtimes.xgboostDistributed.image.tag | string | `""` | XGBoost runtime image tag. Defaults to chart version if empty. |
| runtimes.torchtuneDistributed | object | `{"image":{"registry":"ghcr.io","repository":"kubeflow/trainer/torchtune-trainer","tag":""},"llama3_2_1B":{"enabled":false},"llama3_2_3B":{"enabled":false},"qwen2_5_1_5B":{"enabled":false}}` | TorchTune distributed training runtime |
| runtimes.torchtuneDistributed.image.registry | string | `"ghcr.io"` | TorchTune runtime image registry |
| runtimes.torchtuneDistributed.image.repository | string | `"kubeflow/trainer/torchtune-trainer"` | TorchTune runtime image repository |
| runtimes.torchtuneDistributed.image.tag | string | `""` | TorchTune runtime image tag. Defaults to chart version if empty. |
| runtimes.torchtuneDistributed.llama3_2_1B | object | `{"enabled":false}` | Llama 3.2 1B model configuration |
| runtimes.torchtuneDistributed.llama3_2_1B.enabled | bool | `false` | Enable deployment of Llama 3.2 1B runtime |
| runtimes.torchtuneDistributed.llama3_2_3B | object | `{"enabled":false}` | Llama 3.2 3B model configuration |
| runtimes.torchtuneDistributed.llama3_2_3B.enabled | bool | `false` | Enable deployment of Llama 3.2 3B runtime |
| runtimes.torchtuneDistributed.qwen2_5_1_5B | object | `{"enabled":false}` | Qwen 2.5 1.5B model configuration |
| runtimes.torchtuneDistributed.qwen2_5_1_5B.enabled | bool | `false` | Enable deployment of Qwen 2.5 1.5B runtime |

## Maintainers

| Name | Url |
| ---- | --- |
| andreyvelich | <https://github.com/andreyvelich> |
| ChenYi015 | <https://github.com/ChenYi015> |
| gaocegege | <https://github.com/gaocegege> |
| Jeffwan | <https://github.com/Jeffwan> |
| johnugeorge | <https://github.com/johnugeorge> |
| tenzen-y | <https://github.com/tenzen-y> |
| terrytangyuan | <https://github.com/terrytangyuan> |
