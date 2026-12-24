# Runtime Patches

This guide describes how to use the `RuntimePatches` API in the Kubeflow TrainJob to customize
the training runtime without modifying the underlying TrainingRuntime.

Before exploring this guide, make sure to follow [the Runtime guide](runtime)
to understand the basics of Kubeflow Trainer Runtimes.

## RuntimePatches Overview

The `RuntimePatches` API allows multiple controllers — the user, Kueue, and admission webhooks —
to each contribute configuration patches to a TrainJob's runtime spec. Each contributor owns a
single entry keyed by its `manager` name, which prevents conflicts when multiple systems need to
customize the same TrainJob.

This API replaces the previous `PodTemplateOverrides` API. The key difference is the multi-owner
model: rather than a single flat list of overrides, each controller writes to its own named entry
and the Trainer admission webhook merges all entries into the final JobSet before creation.

```yaml
apiVersion: trainer.kubeflow.org/v1alpha1
kind: TrainJob
metadata:
  name: pytorch-distributed
spec:
  runtimeRef:
    name: pytorch-distributed-gpu
  trainer:
    image: docker.io/custom-training
  runtimePatches:
    - manager: trainer.kubeflow.org/kubeflow-sdk
      trainingRuntimeSpec:
        template:
          spec:
            replicatedJobs:
              - name: node
                template:
                  spec:
                    template:
                      spec:
                        nodeSelector:
                          accelerator: nvidia-tesla-v100
```

## Migration from PodTemplateOverrides

The old `PodTemplateOverrides` API used a flat `targetJobs` list to specify which jobs to patch.
The new `RuntimePatches` API uses a `manager`-keyed list with a hierarchical spec structure.

**Before (PodTemplateOverrides):**

```yaml
spec:
  podTemplateOverrides:
    - targetJobs:
        - name: node
      spec:
        serviceAccountName: ml-training-sa
        nodeSelector:
          accelerator: nvidia-tesla-v100
        volumes:
          - name: training-data
            persistentVolumeClaim:
              claimName: ml-team-training-pvc
        containers:
          - name: node
            volumeMounts:
              - name: training-data
                mountPath: /workspace/data
```

**After (RuntimePatches):**

```yaml
spec:
  runtimePatches:
    - manager: trainer.kubeflow.org/kubeflow-sdk
      trainingRuntimeSpec:
        template:
          spec:
            replicatedJobs:
              - name: node
                template:
                  spec:
                    template:
                      spec:
                        serviceAccountName: ml-training-sa
                        nodeSelector:
                          accelerator: nvidia-tesla-v100
                        volumes:
                          - name: training-data
                            persistentVolumeClaim:
                              claimName: ml-team-training-pvc
                        containers:
                          - name: node
                            volumeMounts:
                              - name: training-data
                                mountPath: /workspace/data
```

## API Structure

A `RuntimePatch` entry is structured as a nested hierarchy that maps from the TrainJob down to
individual Pod containers. Each level lets you patch metadata (labels/annotations) or spec fields.

```yaml
runtimePatches:
  - manager: trainer.kubeflow.org/kubeflow-sdk  # who owns this entry (immutable)
    time: "2026-05-01T15:20:00Z"                # auto-stamped by the admission webhook
    trainingRuntimeSpec:                         # patches for ClusterTrainingRuntime-based jobs
      template:
        metadata:                                # JobSet-level labels/annotations
          labels:
            team: ml-platform
        spec:
          replicatedJobs:
            - name: node
              template:
                metadata:                        # Job-level labels/annotations
                  labels:
                    job-label: value
                spec:
                  template:                      # Pod template
                    metadata:                    # Pod-level labels/annotations
                      annotations:
                        monitoring: enabled
                    spec:                        # Pod spec patches
                      serviceAccountName: custom-sa
                      nodeSelector:
                        accelerator: nvidia-tesla-v100
                      containers:
                        - name: node             # matches container name in the Runtime
                          volumeMounts:
                            - name: workspace
                              mountPath: /workspace
                          resources:
                            claims:              # DRA, requires the TrainJobDynamicResourceAllocation gate
                              - name: gpu
                      volumes:
                        - name: workspace
                          persistentVolumeClaim:
                            claimName: user-pvc
                      resourceClaims:
                        - name: gpu
                          resourceClaimTemplateName: gpu-claim-template
```

## Ownership Model

### The manager field

The `manager` field identifies who owns a patch entry. It must be a non-empty string of up to
253 characters (typically a domain-prefixed name such as `kueue.x-k8s.io/manager`). Kubeflow SDK
automatically sets `manager: trainer.kubeflow.org/kubeflow-sdk` when user sets
[options](https://sdk.kubeflow.org/en/latest/train/options.html). The `manager` field is **immutable** after creation.

Each `manager` value maps to exactly one entry in the `runtimePatches` list. When a controller
updates its entry, the previous content is replaced in full. This means controllers cannot
accidentally overwrite each other's patches.

### The time field

The `time` field records when the patch entry was last written. It is automatically set by the
Trainer admission webhook on every create or update — you do not need to set it manually. Its
purpose is observability only: it is not used as a list key.

### Mutability Constraints

Some fields in `runtimePatches` can be modified when the TrainJob is **suspended**. This prevents
runtime modifications that could cause inconsistency between running Pods and the declared spec.

## Common Use Cases

### Custom Scheduler

Override `schedulerName` for the training Pods without creating a separate runtime:

```yaml
spec:
  runtimePatches:
    - manager: example.com/training-platform
      trainingRuntimeSpec:
        template:
          spec:
            replicatedJobs:
              - name: node
                template:
                  spec:
                    template:
                      spec:
                        schedulerName: volcano
```

The scheduler name must be a non-empty DNS subdomain of at most 253 characters.
If omitted, the runtime's scheduler configuration is preserved. Only the named
ReplicatedJob is patched; initializer and other jobs keep their existing configuration.
The selected scheduler must be installed and configured in the cluster.

Changing `schedulerName` selects the scheduler; it does not enable gang scheduling
or configure a queue. Configure the scheduler's grouping and queue integration separately;
for example, see the [Volcano guide](job-scheduling/volcano).
If the runtime sets `podGroupPolicy`, the patched scheduler must match it; otherwise the
PodGroup is ignored and gang scheduling is lost.
`schedulerName` is immutable once set.

### Priority Class

Override `priorityClassName` for the training Pods without creating a separate runtime:

```yaml
spec:
  runtimePatches:
    - manager: example.com/training-platform
      trainingRuntimeSpec:
        template:
          spec:
            replicatedJobs:
              - name: node
                template:
                  spec:
                    template:
                      spec:
                        priorityClassName: high-priority
```

The priority class name must be a non-empty DNS subdomain of at most 253 characters, and the
referenced `PriorityClass` must exist in the cluster. If omitted, the runtime's
`priorityClassName` is preserved. Only the named ReplicatedJob is patched; initializer and other
jobs keep their existing configuration.

When the runtime configures a Volcano `podGroupPolicy` or Workload-Aware Scheduling
(`spec.scheduling`), the patched `priorityClassName` is read from the merged Pod template and
propagated to the PodGroup or Workload. ReplicatedJobs that share a PodGroup should use the same
`priorityClassName`. `priorityClassName` is immutable once set.

### Custom Service Account and Node Selection

Override the service account and pin training Pods to specific GPU nodes:

```yaml
runtimePatches:
  - manager: trainer.kubeflow.org/kubeflow-sdk
    trainingRuntimeSpec:
      template:
        spec:
          replicatedJobs:
            - name: node
              template:
                spec:
                  template:
                    spec:
                      serviceAccountName: ml-training-sa
                      nodeSelector:
                        accelerator: nvidia-tesla-v100
                        node-pool: gpu-training
```

### Adding Persistent Storage

Mount a PersistentVolumeClaim into the trainer container:

```yaml
runtimePatches:
  - manager: trainer.kubeflow.org/kubeflow-sdk
    trainingRuntimeSpec:
      template:
        spec:
          replicatedJobs:
            - name: node
              template:
                spec:
                  template:
                    spec:
                      volumes:
                        - name: training-data
                          persistentVolumeClaim:
                            claimName: ml-team-training-pvc
                      containers:
                        - name: node
                          volumeMounts:
                            - name: training-data
                              mountPath: /workspace/data
```

### Tolerations for Specialized Hardware

Allow Pods to schedule on nodes with GPU and priority taints:

```yaml
runtimePatches:
  - manager: trainer.kubeflow.org/kubeflow-sdk
    trainingRuntimeSpec:
      template:
        spec:
          replicatedJobs:
            - name: node
              template:
                spec:
                  template:
                    spec:
                      tolerations:
                        - key: nvidia.com/gpu
                          operator: Exists
                          effect: NoSchedule
                        - key: training-workload
                          operator: Equal
                          value: high-priority
                          effect: NoSchedule
```

## Restrictions

### Environment Variables for Special Containers

You cannot set environment variables for the following containers via `RuntimePatches`:

- `node` —
  use the [`Trainer` API](https://pkg.go.dev/github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1#Trainer) instead
- `dataset-initializer` and `model-initializer` -
  use the [`Initializer` API](https://pkg.go.dev/github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1#Initializer) instead

For these containers, the dedicated APIs in the TrainJob `spec` take precedence and are the correct
way to pass environment variables.

### Trainer Container Fields

You cannot override `command`, `args`, or `image` for the `node` container in the
`node` replicatedJob using `RuntimePatches`. Use the `Trainer` API fields in the TrainJob spec for
those.

Container `resources` can be patched, but for the `node` container `spec.trainer.resourcesPerNode`
is merged on top of the patched requests and limits, and `spec.trainer.resourceClaimsPerNode` is
merged on top of the patched claims. See the
[Dynamic Resource Allocation guide](dynamic-resource-allocation) for details.

### Pod-Level Resource Claims

You can add DRA `resourceClaims` to the Pod spec and reference them from any container's
`resources.claims`. This requires the `TrainJobDynamicResourceAllocation` feature gate. Pod-level
`resourceClaims` merge with the runtime's entries by `name`, while a patched container
`resources.claims` list replaces the runtime's list for that container. Every referenced claim
must exist in the Pod's `resourceClaims`, otherwise the TrainJob is rejected. Like `volumes`,
`resourceClaims` is immutable after creation.

```yaml
runtimePatches:
  - manager: trainer.kubeflow.org/kubeflow-sdk
    trainingRuntimeSpec:
      template:
        spec:
          replicatedJobs:
            - name: node
              template:
                spec:
                  template:
                    spec:
                      resourceClaims:
                        - name: gpu
                          resourceClaimTemplateName: gpu-claim-template
                      containers:
                        - name: node
                          resources:
                            claims:
                              - name: gpu
```
