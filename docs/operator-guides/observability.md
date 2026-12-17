# Kubeflow Trainer Observability

Kubeflow Trainer exposes controller-level Prometheus metrics for platform
administrators. The metrics describe installed runtimes, TrainJob activity,
and the workload capacity requested by TrainJobs.

Metrics are exposed by the controller metrics endpoint. TLS, authentication,
ServiceMonitor resources, and scrape configuration are provided by the platform
deployment; the controller does not create a Prometheus scrape target by
itself.

## How metrics are collected

Informer handlers observe runtime and TrainJob events independently of the
reconciliation loops. Runtime events maintain an in-memory snapshot; TrainJob
events update the lifecycle metrics. This keeps metric instrumentation separate
from reconciliation, and Prometheus scrapes read the local snapshot without
making Kubernetes API calls.

The runtime snapshot and TrainJob observer run only on the elected leader.
The metrics endpoint remains available on every replica, but Trainer metric
families are exposed only by the leader.

## Metrics

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `kubeflow_trainer_runtime_info` | Gauge, value `1` | `namespace`, `name`, `api_group`, `kind`, `ml_policy`, `pod_group_policy` | Current `TrainingRuntime` and `ClusterTrainingRuntime` inventory. The namespace is empty for cluster-scoped runtimes. |
| `kubeflow_trainer_trainjob_created_total` | Counter | `namespace`, `runtime_ref` | TrainJobs observed after the controller's initial informer listing. |
| `kubeflow_trainer_trainjob_complete_total` | Counter | `runtime_ref` | TrainJobs observed completing successfully. |
| `kubeflow_trainer_trainjob_failed_total` | Counter | `reason`, `runtime_ref` | TrainJobs observed failing. Known failure reasons are preserved; unknown reasons are reported as `other`. |
| `kubeflow_trainer_trainjob_lifetime_seconds` | Histogram | `result`, `runtime_ref` | Time from TrainJob creation to its terminal condition. |
| `kubeflow_trainer_trainjob_requested_training_nodes_per_job` | Histogram | `runtime_ref` | Logical training nodes requested by each TrainJob after runtime defaults are applied. |

`runtime_ref` is a normalized identifier in the form
`api-group/kind/namespace/name`. The namespace component is empty for a
`ClusterTrainingRuntime`.

The requested-node metric uses the TrainJob's explicit `numNodes` when set.
Otherwise, it uses the runtime's ML policy or trainer replicated-job parallelism.
If neither specifies a count, it defaults to one. The observation is skipped
when the runtime is unavailable or its configured count is invalid.

## Important limitations

- Creation, completion, and workload metrics are event-based and reset when
  the controller process restarts or leadership changes. Existing objects
  found during the initial informer listing are not counted as newly created.
  As a consequence, TrainJobs created while no leader replica is running
  (for example, during a leadership transition or controller downtime) are
  not counted by `kubeflow_trainer_trainjob_created_total`.
- TrainJob metrics are updated by event handlers on the same informer cache
  that drives reconciliation, so they are eventually consistent with the API
  server. Updates appear shortly after the corresponding object change,
  with a delay that is small relative to a typical scrape interval. Metric
  collection is best effort; events during downtime or observer startup may
  be missed.
- Runtime inventory reflects the current informer-backed snapshot, which is
  rebuilt after a restart. Scraping does not make Kubernetes API calls.
- A follower's metrics endpoint remains available, but Trainer metric families
  are exposed only by the elected leader.
- These metrics do not show scheduling wait time, actual resource use,
  checkpoint usage, training progress, or model quality. They also do not
  provide durable history or per-replicated-job runtime instrumentation.
- Labels use normalized identifiers and bounded categories, but total
  cardinality still grows with the number of runtimes and namespaces. Avoid
  adding job names, UIDs, raw errors, or other unbounded values.

## Example PromQL

Count successfully completed TrainJobs by runtime:

```promql
sum by (runtime_ref) (
  rate(kubeflow_trainer_trainjob_complete_total[15m])
)
```

Count failed TrainJobs by reason and runtime:

```text
sum by (reason, runtime_ref) (
  increase(kubeflow_trainer_trainjob_failed_total[$__range])
)
```

Calculate the observed failure percentage:

```text
100 *
sum(increase(kubeflow_trainer_trainjob_failed_total[$__range]))
/
(
  sum(increase(kubeflow_trainer_trainjob_complete_total[$__range]))
  +
  sum(increase(kubeflow_trainer_trainjob_failed_total[$__range]))
)
```

Inspect the distribution of requested training nodes:

```promql
histogram_quantile(
  0.95,
  sum by (le, runtime_ref) (
    rate(kubeflow_trainer_trainjob_requested_training_nodes_per_job_bucket[15m])
  )
)
```

The controller metrics are intended for cluster-local observability. Any
export, retention, filtering, or aggregation into an external telemetry
system should be reviewed and configured by the platform deployment.

## Metric stability

Metric names, labels, and semantics are part of the public observability
contract. Changes will follow the [Kubernetes metrics deprecation
policy](https://kubernetes.io/docs/reference/deprecation-policy/).
