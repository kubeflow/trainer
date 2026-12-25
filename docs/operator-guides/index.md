# Operator Guides

_Documentation for platform administrators deploying and managing Kubeflow Trainer in production._

This section contains guides for installing, configuring, and operating Kubeflow Trainer in Kubernetes clusters.

---

## Installation & Migration

:::::{grid} 1 1 2 2
:gutter: 3

::::{grid-item-card} Installation
:link: installation
:link-type: doc

Install Kubeflow Trainer using kubectl or Helm
::::

::::{grid-item-card} Migration from v1
:link: migration
:link-type: doc

Migrate from Kubeflow Training Operator v1 to Trainer v2
::::

::::{grid-item-card} Migration from Katib
:link: katib-migration
:link-type: doc

Migrate Katib Experiments to OptimizationJob
::::

:::::

## Configuration

:::::{grid} 1 1 2 2
:gutter: 3

::::{grid-item-card} Training Runtimes
:link: runtime
:link-type: doc

Configure TrainingRuntime and ClusterTrainingRuntime resources
::::

::::{grid-item-card} ML Policies
:link: ml-policy
:link-type: doc

Define ML-specific policies for training workloads
::::

::::{grid-item-card} Job Templates
:link: job-template
:link-type: doc

Customize job templates for different frameworks
::::

::::{grid-item-card} Runtime Patches
:link: runtime-patches
:link-type: doc

Customize training runtime configuration with RuntimePatches
::::

::::{grid-item-card} Dynamic Resource Allocation (DRA)
:link: dynamic-resource-allocation
:link-type: doc

Use Kubernetes DRA to allocate hardware resources for TrainJobs
::::

::::{grid-item-card} Workload-Aware Scheduling
:link: workload-aware-scheduling
:link-type: doc

Workload-Aware Scheduling for TrainJobs with the Kubernetes Workload and PodGroup APIs
::::

:::::

## Advanced Configuration

:::::{grid} 1 1 2 2
:gutter: 3

::::{grid-item-card} Extension Framework
:link: extension-framework
:link-type: doc

Understand the plugin-based extension architecture
::::

::::{grid-item-card} Job Scheduling
:link: job-scheduling/index
:link-type: doc

Integrate with Kueue, Slurm Bridge, KAI Scheduler, Coscheduling, and Volcano
::::

:::::

## Observability

:::::{grid} 1 1 2 2
:gutter: 3

::::{grid-item-card} Kubeflow Trainer Observability
:link: observability
:link-type: doc

Prometheus metrics for runtime inventory, TrainJob activity, and requested workload capacity
::::

:::::

---

```{toctree}
:hidden:
:maxdepth: 2

installation
migration
katib-migration
runtime
ml-policy
job-template
runtime-patches
dynamic-resource-allocation
workload-aware-scheduling
extension-framework
observability
job-scheduling/index
```
