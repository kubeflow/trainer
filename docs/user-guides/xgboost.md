# XGBoost Guide

This guide describes how to run distributed [XGBoost](https://xgboost.readthedocs.io/) training on
Kubernetes with TrainJob.

## Prerequisites

Before exploring this guide, make sure to follow
[the Getting Started guide](../getting-started/index)
to understand the basics of Kubeflow Trainer.

## XGBoost Overview

XGBoost supports distributed training through the
[Collective](https://xgboost.readthedocs.io/en/latest/tutorials/kubernetes.html)
communication protocol (historically known as Rabit). In a distributed setting,
multiple worker processes each operate on a shard of the data and synchronize
histogram bin statistics via AllReduce to agree on the best tree splits.

Kubeflow Trainer integrates with XGBoost by:

- Deploying worker pods as a [JobSet](https://github.com/kubernetes-sigs/jobset).
- Automatically injecting the `DMLC_*` environment variables required by XGBoost's
 Collective communication layer (`DMLC_TRACKER_URI`, `DMLC_TRACKER_PORT`,
 `DMLC_TASK_ID`, `DMLC_NUM_WORKER`).
- Providing the rank-0 pod with the tracker address so user code can start a
 `RabitTracker` for worker coordination.
- Supporting both CPU and GPU training workloads.

The built-in runtime is called `xgboost-distributed` and uses the container image
`ghcr.io/kubeflow/trainer/xgboost-runtime:latest`, which includes XGBoost with
CUDA 12 support, NumPy, and scikit-learn.

### Worker Count

The total number of XGBoost workers is calculated as:

```text
DMLC_NUM_WORKER = numNodes × workersPerNode
```

- **CPU training**: 1 worker per node. Each worker uses OpenMP to parallelize
 across all available CPU cores.
- **GPU training**: 1 worker per GPU. The GPU count is derived from
 `resourcesPerNode` limits in the TrainJob.

## Distributed Training Function

Your training function runs on every XGBoost worker. The Kubeflow XGBoost runtime
injects the `DMLC_*` environment variables automatically.

```python
from kubeflow.trainer import TrainerClient, CustomTrainer


def xgboost_train_classification():
    import os

    import xgboost as xgb
    from sklearn.datasets import make_classification
    from sklearn.metrics import accuracy_score
    from sklearn.model_selection import train_test_split
    from xgboost import collective as coll
    from xgboost.tracker import RabitTracker

    rank = int(os.environ["DMLC_TASK_ID"])
    world_size = int(os.environ["DMLC_NUM_WORKER"])
    tracker_uri = os.environ["DMLC_TRACKER_URI"]
    tracker_port = int(os.environ["DMLC_TRACKER_PORT"])

    tracker = None
    if rank == 0:
        tracker = RabitTracker(host_ip="0.0.0.0", n_workers=world_size, port=tracker_port)
        tracker.start()

    with coll.CommunicatorContext(
        dmlc_tracker_uri=tracker_uri,
        dmlc_tracker_port=tracker_port,
        dmlc_task_id=str(rank),
    ):
        X, y = make_classification(
            n_samples=10000,
            n_features=20,
            n_informative=10,
            n_classes=2,
            random_state=42 + rank,
        )
        X_train, X_valid, y_train, y_valid = train_test_split(
            X, y, test_size=0.2, random_state=42
        )

        dtrain = xgb.QuantileDMatrix(X_train, label=y_train)
        dvalid = xgb.QuantileDMatrix(X_valid, label=y_valid, ref=dtrain)

        params = {
            "objective": "binary:logistic",
            "tree_method": "hist",
            "max_depth": 6,
            "eta": 0.1,
            "eval_metric": "logloss",
        }

        model = xgb.train(
            params,
            dtrain,
            num_boost_round=50,
            evals=[(dvalid, "validation")],
            verbose_eval=10,
        )

        preds = model.predict(dvalid)
        predictions = [1 if p > 0.5 else 0 for p in preds]
        accuracy = accuracy_score(y_valid, predictions)
        print(f"Worker {rank} - Validation Accuracy: {accuracy:.4f}")

        if coll.get_rank() == 0:
            model.save_model("/workspace/xgboost_model.json")

    if tracker is not None:
        tracker.wait_for()


client = TrainerClient()
job_id = client.train(
    runtime=client.get_runtime("xgboost-distributed"),
    trainer=CustomTrainer(func=xgboost_train_classification, num_nodes=2),
)
client.wait_for_job_status(job_id)
print("\n".join(client.get_job_logs(name=job_id)))
```

## Overriding the Trainer Rendezvous Port

The XGBoost runtime injects `containerPort` 29500 on the trainer container and injects it as
`DMLC_TRACKER_PORT`. With `hostNetwork: true` pods, Kubernetes defaults `hostPort` to the
`containerPort`, so only one training pod per node can reserve port 29500.

Set the `trainer.kubeflow.org/trainer-port` annotation on the TrainJob to use a different port.
The same value drives the `containerPort` and `DMLC_TRACKER_PORT`:

```yaml
apiVersion: trainer.kubeflow.org/v1alpha1
kind: TrainJob
metadata:
  name: xgboost-job
  annotations:
    trainer.kubeflow.org/trainer-port: "auto" # or an explicit port, e.g. "29501"
spec:
  # ... runtimeRef, trainer, etc.
```

- An explicit port must be an integer in the range 1024-65535.
- `auto` derives a port from the TrainJob UID inside 20000-29999, so the same TrainJob always
  resolves to the same port. The mapping is best-effort: prefer an explicit port when you pack
  many TrainJobs onto one host-network node. If the hashed port collides with a port the runtime
  template declares next to a named default port, the TrainJob fails to reconcile with an
  explanatory event; recreate it or use an explicit port.
- A blank value is treated as unset; leave the annotation out rather than setting it to an empty value.
- Any other value is rejected when the TrainJob is admitted. The annotation is immutable after
  creation. The only exception is a malformed value that predates the admission check: it never
  resolved, so it can be repaired in place or removed; if such a TrainJob already runs on the default
  port, set the annotation to `29500` or remove it before suspending or resuming.
- Only the PyTorch, JAX and XGBoost runtimes consume the annotation; other runtimes ignore it.

## Next Steps

- Check out the [XGBoost example](https://github.com/kubeflow/trainer/blob/master/examples/xgboost/distributed-training/xgboost-distributed.ipynb)
- Learn more about `TrainerClient()` APIs in the [Kubeflow SDK](https://github.com/kubeflow/sdk/blob/main/kubeflow/trainer/api/trainer_client.py)
- Explore **[XGBoost documentation](https://xgboost.readthedocs.io/en/latest/tutorials/kubernetes.html)** for advanced configuration options
