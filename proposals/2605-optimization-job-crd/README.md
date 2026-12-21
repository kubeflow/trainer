# KEP-3562: OptimizationJob CRD for Hyperparameter Optimization

- **Authors:** Aniket Shaha (@aniket2405)
- **Phase 2 (SDK Integration) Author:** Sridhar Pillai (@Sridhar1030)

---

## Index

1. [Background & Motivation](#1-background--motivation)
2. [User Stories](#2-user-stories)
3. [Goals](#3-goals)
4. [Non-Goals / Future Iterations](#4-non-goals--future-iterations)
5. [Phase 1 API Design (v1alpha1)](#5-phase-1-api-design-v1alpha1)
6. [Sample YAML (Phase 1)](#6-sample-yaml-phase-1)
7. [Reconciliation & Architecture (Phase 1)](#7-reconciliation--architecture-phase-1)
8. [Design Decisions & Open Discussions](#8-design-decisions--open-discussions)
9. [Phase 2: Kubeflow SDK Integration](#9-phase-2-kubeflow-sdk-integration)
10. [Implementation History](#10-implementation-history)
11. [Alternatives](#11-alternatives)

---



## 1. Background & Motivation

Historically, Katib has served as Kubeflow’s general-purpose hyperparameter tuning and Neural Architecture Search (NAS) engine. It uses the generic `Experiment` CRD to orchestrate trials, supporting arbitrary Kubernetes workloads via unstructured YAML templates.

While highly flexible, its broad scope creates friction for standard ML workflows. It forces users to write verbose YAML and relies on brittle regex string substitution (e.g., `${searchSpace.lr}`) to inject parameters. With the introduction of the unified Kubeflow Python SDK [KEP-46](https://github.com/kramaranya/sdk/blob/a8d248d13019d9bab0af047770b9bf8e81ed7358/docs/proposals/46-hyperparameter-optimization/README.md), there is a strong need for a strongly-typed, iterative orchestration layer that integrates natively with `TrainJobs` and relies on push-based metrics.

## 2. User Stories

**Story 1: The ML Engineer (Simplified Orchestration)**

- **As an ML Engineer**, I want to define my hyperparameter tuning configurations directly alongside my `TrainJob` template.
- **Motivation:** To avoid managing two separate, loosely-coupled CRDs (Experiment and Trial) and ensure my training infrastructure and tuning parameters are version-controlled in a single file.

**Example input (OptimizationJob):**

```yaml
apiVersion: trainer.kubeflow.org/v1alpha1
kind: OptimizationJob
metadata:
  name: tuning-job
spec:
  searchAlgorithm:
    random:
      seed: 42
  parameters:
    - name: "lr"
      searchSpace:
        uniform:
          min: "0.01"
          max: "0.1"
  # ... trial config ...
  trainJobTemplate:
    spec:
	    runtimeRef:
        apiGroup: trainer.kubeflow.org
        kind: ClusterTrainingRuntime
        name: torch-distributed

      trainer:
        image: docker.io/my-org/model:latest
```

**Story 2: The Data Scientist (Immediate Observability)**

- **As a Data Scientist**, I want to see the "best trial" results directly in the `OptimizationJob` status.
- **Motivation:** To avoid executing manual `kubectl` queries across dozens of individual pods to figure out which combination of learning rate and batch size actually performed the best.

**Story 3: The Platform Operator (Stateless Infrastructure)**

- **As a Platform Operator**, I want the HPO orchestration service to be stateless and avoid deploying dedicated sidecars or persistent databases.
- **Motivation:** To eliminate the heavy cluster resource overhead required by legacy sidecar models and reduce the operational complexity of maintaining a persistent storage layer strictly for HPO experiments.

**Story 4: The ML Researcher (Native SDK Integration)**

- **As an ML Researcher**, I want to consume hyperparameter suggestions via standard environment variables rather than brittle YAML regex string substitution.
- **Motivation:** Using the `KUBEFLOW_TRAINER_OPT_<NAME>` pattern allows me to cleanly parse tuning suggestions inside my Python scripts using existing SDK helper functions without modifying my container's CLI argument parsing logic. [Separate KEP for this integration].



## 3. Goals

- **Tighter TrainJob Integration:** Introduce the `OptimizationJob` CRD focused exclusively on `TrainJobs`, using a structured `TrainJobTemplateSpec`.
- **Native Parameter Injection:** Replace legacy brittle regex YAML substitution with standard Kubernetes mechanisms: prefixed environment variables (e.g., `KUBEFLOW_TRAINER_OPT_LR` for a parameter named `lr`).
- **Dependency Reduction (No Katib DB or Trial CRD):** Rely strictly on the `TrainJob` spec (`spec.trainer.env`) for historical parameters and the Progress API for evaluating metrics.
- **Comprehensive Search Space API**: Define a robust API capable of supporting various parameter distributions to accurately model hyperparameter search spaces.
- **Single Canonical Provider (Optuna MVP):** Hard-scope the backend suggestion engine to Optuna to stabilize the orchestration loop before multi-tenant provider support is added in future interations.
- **Stateless Algorithm Execution**: Compute suggestions dynamically using a stateless gRPC provider model that reconstructs trial history directly from the Kubernetes API rather than relying on a Katib DB.
- **Native CEL Validation**: Replace legacy validating webhooks with native Kubernetes Common Expression Language (CEL) rule.
- **Phase 2 / Phase 3 Goals**:
  - Kubeflow SDK integrations
  - Advanced Search Spaces: Normal and LogNormal distributions
  - Refactor Katib gRPC service
  - Refactor Optuna algorithm service in Trainer repository
  - Secure Auth for gRPC service
  - Support for Multi-Objective Optimization
  - Integration w/ Kueue with `suspend` and `managedBy` APIs in OptimizationJob



## 4. Non-Goals / Future Iterations

To ensure a stable and reviewable initial release (Phase 1), the following features are explicitly out of scope for now and will be addressed in future iterations:

**Advanced/Custom Algorithms (Phase 2):**

- Custom algorithms, TPE (Tree-structured Parzen Estimator), Gaussian Process (GP) Bayesian optimization, and advanced trial pruning algorithms (e.g., ASHA, Hyperband) are deferred. Phase 1 supports only Random and Grid search.

**State & Storage (Phase 2):**

- **Trial Suspension & Storage Checkpointing:** `OptimizationStorage` and `status.Suspended` to allow pausing/resuming trials mid-flight.
- **Stateful Algorithms & Shared Initialization:** One-Shot Jobs for algorithms that persist mathematical state, and the `SharedInitializer` plugin.

**Deprecated Katib Features (Not Supported):**

- **Neural Architecture Search (NAS):** Requires a fundamentally different search space model.
- **Arbitrary CRD Support:** Dropped to enforce `TrainJob` stability.
- **Pull-Based Metrics:** Legacy sidecar metric collectors (Prometheus, stdout parsers) are omitted.
- Pause and Resume Experiments.
- Support for complex metric strategies.
- Support for multiple providers for the same algorithm.
- Integration with the legacy Katib UI.



## 5. Phase 1 API Design (v1alpha1)

The MVP API surface is strongly typed to ensure native API server validation via OpenAPI schemas and CEL rules. Mathematical parameters like standard deviations and interval boundaries utilize `string` types to prevent float precision rounding, protected by K8s CEL type-casting.

```go
package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// +kubebuilder:validation:Enum=Maximize;Minimize
type ObjectiveDirection string

const (
    ObjectiveDirectionMaximize ObjectiveDirection = "Maximize"
    ObjectiveDirectionMinimize ObjectiveDirection = "Minimize"
)

type Objective struct {
	// Metric specifies the name of the objective metric to track. Defaults to "loss".
        // +kubebuilder:default=loss
        // +kubebuilder:validation:MinLength=1
        // +kubebuilder:validation:MaxLength=64
        // +optional
	Metric *string `json:"metric,omitempty"`

	// Direction specifies the optimization goal. Defaults to "Minimize".
	// +kubebuilder:default=Minimize
	// +optional
	Direction *ObjectiveDirection `json:"direction,omitempty"`
}

// OptimizationJobSpec defines the desired state of OptimizationJob.
// +kubebuilder:validation:XValidation:rule="self.parallelTrials <= self.numTrials",message="parallelTrials cannot exceed numTrials"
type OptimizationJobSpec struct {
	// +listType=map
        // +listMapKey=metric
        // +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=1
        // +required
	Objectives []Objective `json:"objectives"`

        // +optional
	SearchAlgorithm *SearchAlgorithm `json:"searchAlgorithm,omitempty"`

	// +listType=map
        // +listMapKey=name
        // +kubebuilder:validation:MinItems=1
        // +kubebuilder:validation:MaxItems=100
        // +required
	Parameters []Parameter `json:"parameters"`

        // NumTrials is the total number of trials to run.
        // +kubebuilder:validation:Minimum=1
        // +kubebuilder:validation:Maximum=100
        // +optional
	NumTrials *int32 `json:"numTrials,omitempty"`

        // ParallelTrials is the number of trials to run in parallel. Defaults to 1.
        // +kubebuilder:default=1
        // +kubebuilder:validation:Minimum=1
        // +kubebuilder:validation:Maximum=100
        // +optional
	ParallelTrials *int32 `json:"parallelTrials,omitempty"`

        // +required
	TrainJobTemplate TrainJobTemplateSpec `json:"trainJobTemplate"`
}

// +kubebuilder:validation:XValidation:rule="[has(self.random), has(self.grid)].filter(x, x).size() == 1",message="Exactly one search algorithm configuration must be provided"
type SearchAlgorithm struct {
	// +optional
	Random *RandomAlgorithm `json:"random,omitempty"`
	// +optional
	Grid *GridAlgorithm `json:"grid,omitempty"`
}

type RandomAlgorithm struct {
	// +optional
	Seed *int64 `json:"seed,omitempty"`
}

type GridAlgorithm struct{}

// +kubebuilder:validation:Enum=Int;Float
type ParameterType string

const (
    ParameterTypeInt   ParameterType = "Int"
    ParameterTypeFloat ParameterType = "Float"
)

// SearchSpace acts as a Discriminated Union (OneOf) supporting flexible statistical distributions.
// +kubebuilder:validation:XValidation:rule="[has(self.uniform), has(self.logUniform), has(self.categorical)].filter(x, x).size() == 1",message="Exactly one search space distribution configuration must be provided"
type SearchSpace struct {
	// +optional
	Uniform *UniformSpace `json:"uniform,omitempty"`

	// +optional
	LogUniform *LogUniformSpace `json:"logUniform,omitempty"`

	// +optional
	Categorical *CategoricalSpace `json:"categorical,omitempty"`
}

// +kubebuilder:validation:XValidation:rule="self.matches('^-?(0|[1-9][0-9]*)(\\.[0-9]+)?([eE][+-]?[0-9]+)?$')",message="value must be a valid numeric value"
// +kubebuilder:validation:MaxLength=64
type Double string

// UniformSpace defines a continuous uniform distribution over [Min, Max].
// +kubebuilder:validation:XValidation:rule="double(self.min) < double(self.max)",message="min must be strictly less than max"
type UniformSpace struct {
        // +required
	Min Double `json:"min"`

        // +required
	Max Double `json:"max"`

	// Type specifies the underlying data type. Defaults to "Float".
        // +kubebuilder:default=Float
        // +required
        Type ParameterType `json:"type"`
}

// LogUniformSpace defines a continuous log-uniform distribution over [Min, Max].
// +kubebuilder:validation:XValidation:rule="double(self.min) > 0.0",message="min must be strictly greater than 0"
// +kubebuilder:validation:XValidation:rule="double(self.min) < double(self.max)",message="min must be strictly less than max"
type LogUniformSpace struct {
        // +required
	Min Double `json:"min"`

        // +required
	Max Double `json:"max"`

	// Type specifies the underlying data type. Defaults to "Float".
	// +kubebuilder:default=Float
        // +required
	Type ParameterType `json:"type"`
}

// CategoricalSpace defines a search space over a discrete set of unordered strings.
type CategoricalSpace struct {
	// Choices is the set of strings to sample from.
        // +kubebuilder:validation:MinItems=1
        // +kubebuilder:validation:MaxItems=100
        // +listType=set
        // +required
	Choices []string `json:"choices"`
}

type Parameter struct {
        // Name is the name of the hyperparameter.
	// +kubebuilder:validation:MinLength=1
        // +kubebuilder:validation:MaxLength=64
        // +required
	Name        string      `json:"name"`

        // +required
	SearchSpace SearchSpace `json:"searchSpace"`
}

// ParameterAssignment represents a single hyperparameter and its assigned value.
type ParameterAssignment struct {
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	// +required
	Name string `json:"name"`

	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	// +required
	Value string `json:"value"`
}

type TrainJobTemplateSpec struct {
	// +optional
	// +kubebuilder:validation:XValidation:rule="!has(self.name) && !has(self.namespace)", message="name and namespace cannot be set in a template."
	metav1.ObjectMeta `json:"metadata,omitempty"`

        // +required
	Spec TrainJobSpec `json:"spec,omitzero"`
}

type OptimizationJobStatus struct {
	// +listType=map
	// +listMapKey=type
        // +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

        // +optional
	Result *Result `json:"result,omitempty"`
}

// Result tracks the parameters of the highest performing trial.
type Result struct {
	// TrainJobName is the name of the underlying TrainJob that achieved this result.
        // +kubebuilder:validation:MinLength=1
        // +required
        TrainJobName string `json:"trainJobName"`

	// +listType=map
	// +listMapKey=name
        // +kubebuilder:validation:MaxItems=100
	// +optional
	Parameters []ParameterAssignment `json:"parameters,omitempty"`
}
```



## 6. Sample YAML (Phase 1)

The `TrainJobTemplate` utilizes a structured approach. Hyperparameters are dynamically injected by the controller directly into the Pod as prefixed environment variables (e.g., `KUBEFLOW_TRAINER_OPT_<PARAM_NAME>`, where `<PARAM_NAME>` is the parameter name uppercased).

```yaml
apiVersion: trainer.kubeflow.org/v1alpha1
kind: OptimizationJob
metadata:
  name: random-tuning-mvp
spec:
  objectives:
    - metric: "val_loss"
      direction: "minimize"

  searchAlgorithm:
    random: {}

  parameters:
    - name: "learning_rate"
      searchSpace:
        logUniform:
          min: "0.0001"
          max: "0.1"
    - name: "batch_size"
      searchSpace:
        categorical:
          choices: ["16", "32", "64"]

  numTrials: 20
  parallelTrials: 4

  trainJobTemplate:
    spec:
      runtimeRef:
        name: pytorch-distributed
        apiGroup: trainer.kubeflow.org
        kind: ClusterTrainingRuntime
      trainer:
        image: docker.io/my-org/bert-tuner:latest
        command:
          - "python"
          - "train.py"
        # The ML script reads KUBEFLOW_TRAINER_OPT_LEARNING_RATE and KUBEFLOW_TRAINER_OPT_BATCH_SIZE
        # either manually or via the Kubeflow Python SDK helper functions.

status:
  conditions:
    - type: "Complete"
      status: "True"
      reason: "MaxTrialsReached"
  result:
    trainJobName: "random-tuning-mvp-trial-ab12c"
    parameters:
      - name: "learning_rate"
        value: "0.0021"
      - name: "batch_size"
        value: "32"
```



## 7. Reconciliation & Architecture (Phase 1)


### 7.1 Feature Gate & Prerequisites

- **Feature Gate:** The `OptimizationJob` API is guarded by the `OptimizationJob` feature gate, which is alpha and disabled by default. When the gate is disabled, the `OptimizationJob` controller is not registered and the validating webhook rejects the creation of new `OptimizationJob` objects. Updates and deletions are still allowed, so existing `OptimizationJobs` can be removed after the gate is disabled. The CRD and RBAC are installed regardless of the gate.
- **TrainJobStatus (Hard Dependency):** The `OptimizationJob` feature gate requires the `TrainJobStatus` feature gate from [KEP-2779](https://github.com/kubeflow/trainer/tree/master/proposals/2779-trainjob-progress), because trials report their objective metrics through the TrainJob status server. The controller manager fails at startup when `OptimizationJob` is enabled while `TrainJobStatus` is disabled.



### 7.2. gRPC API Strategy & Adapter Pattern

To accelerate the MVP and reduce risk, the evolution of the gRPC contract between the Go controller and the Python suggestion engines is divided into two phases:

**Phase 1: Legacy API Adapter (Initial Release)**
For the initial v1alpha1 release, we will use the **existing Katib gRPC API design** (`api.v1.beta1`).

- The controller will act as a translation adapter. It will map the new, strictly typed `OptimizationJob` structs (e.g., `SearchSpace`, `RandomAlgorithm`) into the legacy `Experiment` and `Trial` protobuf messages.
- This allows us to natively reuse the existing, Python suggestion images (e.g., `ghcr.io/kubeflow/katib/suggestion-optuna:latest`) without requiring any immediate modifications to the Python microservices.
- The controller remains stateless: it reconstructs the trial history by reading the `KUBEFLOW_TRAINER_OPT_*` environment variables of the `TrainJob`s it owns and passes the full history via the `GetSuggestionsRequest` on demand.

**Phase 2: gRPC Contract Refactoring (Post-Release)**
After the core orchestration loop is stabilized in the first release, the gRPC contract will be refactored. The legacy `Experiment` protobuf dependency will be removed. The KEP will be updated at that time to align with the new structure.

### 7.3 The Suggestion Service Architecture

**Legacy Statefulness (Katib Today)**
Katib currently operates on a 1-to-1 mapping where every `Experiment` triggers a dedicated, stateful `Suggestion` sidecar. This model forces each experiment to maintain a local database connection and internal state, creating significant resource overhead and operational complexity for sidecar lifecycle management.

**The Stateless Evolution (OptimizationJob):**
Our model evolves this architecture into a stateless, provider-agnostic system:

**Deployment Pattern**
For Phase 1, we maintain isolation by deploying one dedicated `Suggestion` service container per `OptimizationJob`. This pod runs continuously for the duration of the job, but holds no persistent state or database volume; the `OptimizationJob` controller manages the complete lifecycle of this service, provisioning it upon job start and terminating it upon job completion.

**Stateless Orchestration**
Unlike Katib, our controller treats the service as an ephemeral provider. The controller orchestrates the experiment by gathering history from completed `TrainJob`s and passing this full, point-in-time snapshot to the `GetSuggestions` gRPC method.

**Independence**
The Provider calculates the next parameters and returns them, "forgetting" the interaction immediately. This keeps mathematical execution stateless and entirely independent of the Kubernetes cluster state, removing the need for a persistent database or stateful sidecars.

### 7.4. State Transition & Conditions

In this section, we define the `OptimizationJob` state transition (`.status.conditions`). The basic `OptimizationJob` state machine tracks the lifecycle of the hyperparameter tuning experiment. The terminal condition (`Failed` or `Complete`) is decided based on the aggregate status of the underlying `TrainJob` objects and the rules defined in the `TrialPolicy`.

In the state transition, a `Created=False` condition will occur in the following situations, identified by the condition reasons (`.status.conditions.[type="Created"].reason`):

- **AlgorithmServiceCreationFailed**: When the controller fails to construct or deploy the gRPC provider service required for generating hyperparameters.
- **TrainJobsCreationFailed**: When the controller successfully generates suggestions but fails to deploy the resulting `TrainJob` objects to the cluster.

The core successful conditions for the Phase 1 MVP are:

- **Created**: The `OptimizationJob` has been accepted, the suggestion service is running, and the controller is actively provisioning trial `TrainJobs`.
- **Complete**: The conditions of the `TrialPolicy` have been satisfied (e.g., the desired `NumTrials` have successfully finished) and the best result has been recorded.
- **Failed**: The `OptimizationJob` encountered a terminal error preventing further execution (e.g., the backend suggestion gRPC service crashed).



## 8. Design Decisions & Open Discussions



### 8.1. Decision: Decoupling the gRPC Contract

**Status: Deferred to Phase 2**
Initially, we considered creating a new, provider-agnostic gRPC protobuf schema for Phase 1 to prevent the schema from bloating. However, to ensure a faster and more stable initial release, we have decided to use the existing Katib `api.v1.beta1` protobufs via an adapter pattern in the Go controller. Once the first release is complete, this decision will be revisited, and the gRPC contract will be decoupled and refactored.

### 8.2. Decision: Parameter Propagation via Environment Variables

**Status: Resolved in v1alpha1**
We have deprecated string templating (`{{.param}}`). To pass parameters to the training container reliably, `OptimizationJob` leverages native Kubernetes downward API mechanisms:

- **The Design:** The controller injects `KUBEFLOW_TRAINER_OPT_<PARAM_NAME>` as environment variables directly into the `trainJob.spec.trainer.env` array, where `<PARAM_NAME>` is the parameter name uppercased (`learning_rate` becomes `KUBEFLOW_TRAINER_OPT_LEARNING_RATE`; names are restricted to `^[A-Za-z_][A-Za-z0-9_]*$` and names that differ only by case are rejected at admission, so the mapping is unambiguous — see [#4545](https://github.com/kubeflow/trainer/pull/4545)). Results and trial history keep the original parameter names. No annotations are written; the environment variables are the single source of truth for a trial's assignment.
- **The "Why":** This aligns well with the unified Kubeflow Python SDK (KEP-46). Data scientists can use SDK helper functions (e.g., `get_hyperparameters()`) to cleanly parse the environment variables inside their training scripts without modifying YAML command arguments. Because the assignments live in the `TrainJob` spec, the controller reconstructs trial history purely from the Kubernetes API (the `spec.trainer.env` of its owned `TrainJob`s) without requiring Katib DB, and the SDK reads the same environment variables inside the trial.



### 8.3. Decision: Explicit Separation of Search vs. Pruning

**Status: Resolved (Phase 2 Roadmap)**

We explicitly rename the core API block to `searchAlgorithm` and define a separate, future `pruneAlgorithm` block.
Search algorithms (TPE/BO) and Pruning algorithms (ASHA/Hyperband) represent different mathematical domains—sampling vs. evaluation. Separate API blocks allow us to evolve these domains independently without polluting the schema with heterogeneous parameters.

### 8.4. Decision: Deprecating the Trial CRD

**Status: Resolved in v1alpha1**
With the new unified TrainJob API exposing metrics directly, the `OptimizationJob` controller bypasses the Trial CRD entirely. The `OptimizationJob` directly creates TrainJobs and reconstructs historical state by reading their `spec.trainer.env`.

### 8.5. Decision: Search Space Concrete Types (OneOf Pattern)

**Status: Resolved in v1alpha1**
Instead of employing a single flat struct with a generic type string, the `SearchSpace` utilizes a discriminated union. This establishes strong typing at the Kubernetes API layer, permitting mathematical CEL validations (`double()`, `int()`) and the easy addition of future mathematical domains without heavy Webhook validation logic.

### 8.6. Open Discussion: Decoupling Metric Reporting from Termination Logic

**Status: Resolved (Phase 2 Roadmap)**
Metric reporting from the `TrainJob` is strictly asynchronous and relies entirely on the **TrainJobStatus** feature gate. As defined in [KEP-2779](https://github.com/kubeflow/trainer/tree/master/proposals/2779-trainjob-progress), the Optimization controller will consume metrics directly from the standardized `TrainJob` status fields rather than deploying custom sidecars.

Pruning decisions are computed controller-side based on this monotonic metric history. A "Stop Signal" is then propagated to the training runtime as a non-blocking annotation or status field, which the Kubeflow SDK periodically polls. Synchronous "kill" calls during metric reporting create tight coupling and latency bottlenecks; by separating reporting from termination, we ensure the controller remains performant under heavy trial loads.

## 9. Phase 2: Kubeflow SDK Integration

This section defines the Python SDK ([https://github.com/kubeflow/sdk](https://github.com/kubeflow/sdk)) client APIs for the
`OptimizationJob` CRD. It replaces the "[Separate KEP for this integration]" placeholder from
Story 4 and follows the direction agreed on the Kubeflow SDK & ML Experience calls
(2026-07-29 and 2026-12-02):

- **Keep the single** `TrainerClient()`**.** Data scientists should not switch between disparate
clients to train and to tune. Training and hyperparameter optimization are parts of the same
workflow. The shared lifecycle methods (`list_jobs()`, `get_job()`, `wait_for_job_status()`,
`delete_job()`, `get_job_events()`) take a job-type argument instead of growing an
optimization-specific twin for each method.
- **APIs must be easy to understand from the ML Engineer's point of view.** The same
`TrainJobTemplate` used for training is reused for optimization, and hyperparameter
consumption inside the training function requires no YAML or CLI argument changes.
- **Phase 1 covers `CustomTrainer` only.** `BuiltinTrainer` support follows in a later phase,
after the planned rename to `ConfigTrainer`
([kubeflow/sdk#308](https://github.com/kubeflow/sdk/pull/308)) and TRL support
([kubeflow/trainer#3930](https://github.com/kubeflow/trainer/pull/3930)); TRL trainers can
push metrics through the Transformers `KubeflowCallback`.



### 9.1. User-Facing API: `TrainerClient().optimize()`

The `optimize()` method is added to the existing `TrainerClient`, alongside `train()`. It
accepts the same trial template concepts that `train()` already uses, plus the optimization
configuration types that exist in the SDK today (`kubeflow.optimizer.types`).

All optimization types are importable from `kubeflow.trainer`, so the entire workflow —
training, tuning, and consuming suggestions — lives in one namespace (the types remain
defined in `kubeflow.optimizer` and are re-exported for backward compatibility).

The example below intentionally mirrors the Kubeflow SDK README: **one** `TrainJobTemplate`
is defined, used first to train, then reused unchanged to optimize. The training function
consumes hyperparameters through its ordinary function parameters — no function changes are
needed to move from training to tuning (see 9.2 for the mechanism):

```python
from kubeflow.trainer import (
    CustomTrainer,
    JobType,
    Objective,
    RandomSearch,
    Search,
    TrainerClient,
    TrainJobTemplate,
    TrialConfig,
)


def train_fn(learning_rate: str, batch_size: str):
    from kubeflow.trainer import update_trainjob_status

    lr = float(learning_rate)
    bs = int(batch_size)
    ...
    update_trainjob_status(metrics={"val_loss": val_loss})  # feeds the Objective below (see 9.3)


# The same template used by TrainerClient().train(**template).
template = TrainJobTemplate(
    runtime="torch-distributed",
    trainer=CustomTrainer(
        func=train_fn,
        func_args={"learning_rate": "0.01", "batch_size": "32"},
    ),
)

client = TrainerClient()

job_name = client.optimize(
    trial_template=template,
    search_space={
        "learning_rate": Search.loguniform(0.0001, 0.1),
        "batch_size": Search.choice([16, 32, 64]),
    },
    objectives=[Objective(metric="val_loss", direction="minimize")],
    trial_config=TrialConfig(num_trials=20, parallel_trials=4),
    algorithm=RandomSearch(random_state=42),
)

# Polls the OptimizationJob conditions itself, so no separate status read is needed first.
client.wait_for_job_status(job_name, job_type=JobType.OPTIMIZATION)
best = client.get_optimization_results(job_name)  # Result(parameters={...}, metrics=[...])
```

`optimize()` builds an `OptimizationJob` custom resource (group `trainer.kubeflow.org`,
version `v1alpha1`) and submits it via the Kubernetes API. The `trainJobTemplate` in the spec
is produced by the exact same internal spec builder that `train()` uses, so runtimes,
initializers, and custom trainers behave identically for training and for trials.

Per the 2026-12-02 call decision, the existing lifecycle methods gain a job-type argument
instead of optimization-specific twins. A `JobType` enum (`JobType.TRAINJOB`,
`JobType.OPTIMIZATION`) is added, defaulting to `JobType.TRAINJOB` everywhere so all existing
call sites keep working unchanged:


| Method                                                                                        | Behavior                                                                                       |
| --------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------- |
| `optimize(...) -> str`                                                                        | Create the OptimizationJob, return its generated name.                                         |
| `get_job(name, *, job_type=JobType.TRAINJOB)`                                                    | With `JobType.OPTIMIZATION`: read the CR, map `status.conditions` to `Created`/`Complete`/`Failed`. |
| `list_jobs(*, job_type=JobType.TRAINJOB)`                                                        | With `JobType.OPTIMIZATION`: list OptimizationJobs in the namespace.                           |
| `wait_for_job_status(name, status={...}, timeout, polling_interval, callbacks, *, job_type=JobType.TRAINJOB)` | Poll until a desired status; raise on unexpected `Failed`.                        |
| `delete_job(name, *, job_type=JobType.TRAINJOB)`                                                 | Delete the CR.                                                                                 |
| `get_job_events(name, *, job_type=JobType.TRAINJOB)`                                             | With `JobType.OPTIMIZATION`: events for the OptimizationJob and its TrainJobs.                 |
| `get_optimization_results(name)`                                                              | Read `status.result` (trainJobName + parameter assignments).                                   |


Because trials are plain `TrainJob` resources, every trial is individually accessible through
the same methods with the default `JobType.TRAINJOB` (`get_job()`, `get_job_logs()`,
`get_job_events()`) — no Trial-specific SDK surface is needed. `get_job_logs()` keeps its
TrainJob-only signature: logs always come from a trial's `TrainJob`, with the best trial's
name available from `get_optimization_results()`.

**Status semantics.** `get_job(name, job_type=JobType.OPTIMIZATION)` returns exactly the conditions defined in
Section 7.4 (`Created`, `Complete`, `Failed`). Unlike `TrainJob`, the CRD has no `Running`
condition, and the SDK does not synthesize one: a job that is `Created` with no terminal
condition is in progress, and per-trial state (including `Running`) is available through
`get_job()` on the individual `TrainJob`s.

**Failure semantics.** In Phase 1 the controller marks the `OptimizationJob` `Failed` (reason
`TrialFailed`) as soon as any single trial fails; a configurable `TrialPolicy` is tracked in
[kubeflow/trainer#3743](https://github.com/kubeflow/trainer/issues/3743).
`wait_for_job_status(job_type=JobType.OPTIMIZATION)` therefore fails fast: it raises on the
first poll that observes `Failed`, with the condition reason in the message, exactly as it
does for a `Failed` TrainJob. Once the job is terminal, the controller deletes the trial
`TrainJob`s that are still running (`cleanupActiveTrials`), so callers do not need to stop
them. `delete_job(name, job_type=JobType.OPTIMIZATION)` removes the OptimizationJob itself,
which cascades to the owned `TrainJob`s.

**Backend scope.** `optimize()` and the methods above are implemented for the Kubernetes
backend only (`KubernetesBackendConfig`, the default). `optimize()` on `LocalProcessBackendConfig` or `ContainerBackendConfig` raises
`NotImplementedError`. Local execution of optimization jobs needs a client-side search loop
and suggestion provider that do not exist today and is out of scope for this KEP (previously
tracked in [kubeflow/sdk#153](https://github.com/kubeflow/sdk/issues/153), closed as not
planned).

### 9.2. Consuming Suggestions in the Training Code

Per Section 8.2, the controller injects suggestions as `KUBEFLOW_TRAINER_OPT_<PARAM_NAME>`
environment variables. The SDK surfaces them to user code through two mechanisms:

**1. Automatic function-parameter binding (CustomTrainer).** The launcher script that the
SDK already generates to marshal arguments into the container gains one step: before
invoking the user function, it scans the environment for the `KUBEFLOW_TRAINER_OPT_` prefix
and binds each suggestion to the function parameter whose uppercased name matches the
variable (unambiguous, since names differing only by case are rejected at admission). This
preserves the SDK's core promise — the *same* training function and the *same*
`TrainJobTemplate` work for both `train()` and `optimize()`:

- At `optimize()` time the SDK validates client-side that every search-space parameter
exists in the `CustomTrainer` function's signature, so typos fail before submission.
- Under `train()`, `train_fn` receives the `func_args` values (`learning_rate="0.01"`).
- Under `optimize()` (Phase 1), `func_args` are ignored and every tuned parameter comes
from the search space: each trial's `train_fn` receives the per-trial suggestion
(`learning_rate="0.0021"`), with no `${trialParameters.*}`-style template substitution
involved.
- In a later phase, users can fix some arguments through `func_args` (say, a hard-coded
learning rate) and tune only the others (say, batch size); Phase 1 requires the search
space to drive all tuned parameters.

**2. Explicit helper (custom containers; later phases).** Where the SDK does not control the
entrypoint (`CustomTrainerContainer`, plain scripts, and `BuiltinTrainer` once it is in
scope after the `ConfigTrainer` rename), user code reads suggestions with the helper
promised in Section 8.2:

```python
def get_hyperparameters() -> dict[str, int | float | str]:
    """Read hyperparameter suggestions injected by the OptimizationJob controller."""
```

- Scans the environment for the `KUBEFLOW_TRAINER_OPT_` prefix and strips it; the remainder
is the uppercased parameter name as injected by the controller
([#4545](https://github.com/kubeflow/trainer/pull/4545)), so `learning_rate` is returned
under the key `LEARNING_RATE`. The original-case names appear in `status.result` and the
trial history; the case-insensitive uniqueness rule at admission keeps the mapping
unambiguous.
- Values from `uniform`/`logUniform` spaces are coerced with the CRD `type`
(`Int` -> `int`, `Float` -> `float`); `categorical` choices remain strings.
- Returns an empty dict when running outside an optimization trial, so the same training
code works unchanged under `train()`.



### 9.3. Reporting the Objective Metric: `update_trainjob_status()`

The suggestion flow above is one half of the trial contract; the objective metric flowing
back is the other. Per Section 8.6, the OptimizationJob controller consumes metrics from the
standardized `TrainJob` status fields defined in
[KEP-2779](https://github.com/kubeflow/trainer/tree/master/proposals/2779-trainjob-progress),
which are populated through the push endpoint whose credentials
(`KUBEFLOW_TRAINER_SERVER_URL` / `_CA_CERT` / `_TOKEN`) the control plane injects into
training pods.

The SDK already ships this wrapper as `kubeflow.trainer.update_trainjob_status(progress_percent,
estimated_remaining_seconds, metrics)`. No new `report_metrics()` function is introduced; trials
report the objective through the existing call:

```python
from kubeflow.trainer import update_trainjob_status

update_trainjob_status(metrics={"val_loss": val_loss})
```

- Reads the `KUBEFLOW_TRAINER_SERVER_*` environment variables and POSTs the payload to the
KEP-2779 endpoint; returns `False` silently when they are absent, so instrumented code runs
unchanged outside the cluster and under plain `train()` without the feature gate.
- The metric name used for the `Objective` (e.g. `val_loss`) must match a key reported here;
the controller scores a trial on the last reported value of that metric. `optimize()`
documentation makes this contract explicit.
- `update_trainjob_status()` throttles to one request per 5 seconds and silently drops calls
inside that window. For the objective this matters: a final report issued less than 5 seconds
after the previous one is lost and the trial is scored on the stale value. Proposed: add a
`force: bool = False` parameter so the final objective report bypasses the throttle; until it
exists, documentation tells users to report the objective once per epoch rather than per step.
- The Transformers `KubeflowCallback` (`transformers.integrations`) posts to the same
KEP-2779 endpoint with its own client, so callback-instrumented trials land in the same
`TrainJob` status fields and are scored identically to manually instrumented ones.

The transport, authentication, and status schema remain owned by KEP-2779; this section only
fixes which SDK call trials use.

### 9.4. Backend-Neutral Search Space Types & SDK-to-CRD Mapping

Today the `Search.uniform()`/`Search.loguniform()`/`Search.choice()` helpers return Katib
generated models (`kubeflow_katib_api.models.V1beta1ParameterSpec`). Reusing those for the
trainer-native path would keep a hard dependency on Katib API models in a flow whose purpose
is to remove Katib coupling.

Phase 2 therefore makes the `Search` helpers **backend-neutral**: they return the plain SDK
dataclasses that already exist in `kubeflow.optimizer.types.search_types`
(`ContinuousSearchSpace`, `CategoricalSearchSpace`), and each backend owns its own
translation:

- **Trainer-native backend:** SDK dataclass -> `OptimizationJob` `spec.parameters` entries.
- **Katib backend (during the transition):** SDK dataclass -> `V1beta1ParameterSpec`, i.e.
the conversion that lives inside `Search` today moves into the Katib backend.

User-facing call sites (`Search.uniform(0.01, 0.1)`) are unchanged; only the return type
becomes SDK-owned. This removes `kubeflow-katib-api` from the trainer-native import path
entirely and lets the Katib dependency drop out with the backend in the final migration step
(9.6). The same pattern applies to algorithms: `RandomSearch`/`GridSearch` dataclasses stay
backend-neutral, and the Katib `_to_katib_spec()` conversion moves behind the Katib backend.

Only the algorithms the controller supports are exposed. The advanced algorithms deferred in
Section 4 (custom algorithms, TPE, Gaussian Process, ASHA, Hyperband) get SDK types when the
CRD adds them. `GridSearch()` maps to `searchAlgorithm.grid {}`, but the controller
currently marks every non-random job `Failed` with `UnsupportedSearchAlgorithm`, so the SDK
rejects `GridSearch()` with a `ValueError` until controller support lands.

The trainer-native mapping — numeric bounds serialized as strings to satisfy the CRD
`Double` pattern:


| SDK type                                   | OptimizationJob CRD                                             |
| ------------------------------------------ | --------------------------------------------------------------- |
| `Search.uniform(min, max)`                 | `searchSpace.uniform {min: "...", max: "...", type: Float}`     |
| `Search.loguniform(min, max)`              | `searchSpace.logUniform {min: "...", max: "...", type: Float}`  |
| `Search.choice([...])`                     | `searchSpace.categorical {choices: [...]}` (values stringified) |
| `Objective(metric, direction="minimize")`  | `objectives[0] {metric, direction: Minimize}`                   |
| `RandomSearch(random_state=N)`             | `searchAlgorithm.random {seed: N}`                              |
| `GridSearch()`                             | `searchAlgorithm.grid {}`                                       |
| `TrialConfig(num_trials, parallel_trials)` | `numTrials`, `parallelTrials`                                   |


Constraints surfaced client-side as `ValueError` before submission, matching CRD validation:
exactly one objective (multi-objective is a Phase 2/3 CRD goal),
`TrialConfig.max_failed_trials` is rejected until a `TrialPolicy` exists in the CRD, and
`GridSearch()` is rejected until the controller supports grid search.

### 9.5. Results and Trial History

Phase 1 status exposes only `status.result` (best trial name + parameter assignments), so
`get_optimization_results()` returns those parameters, and metrics/trial listings are
limited until [KEP-3744](https://github.com/kubeflow/trainer/pull/3856) stores trial history
natively in the OptimizationJob status. Once KEP-3744 lands,
`get_job(name, job_type=JobType.OPTIMIZATION).trials` and the metrics in `Result` are
populated from status without additional API calls.

### 9.6. Migration from the Katib-Backed OptimizerClient

The existing `OptimizerClient` (KEP-46) maps the same Python types onto Katib `Experiment`
CRs. Transition plan:

1. **Introduce** `TrainerClient().optimize()` targeting `OptimizationJob` (this section).
  The Katib-backed `OptimizerClient` remains untouched and fully supported.
2. **Deprecate** `OptimizerClient` with a warning once the OptimizationJob controller is
  released and feature parity for random search (and grid search, once the controller
  supports it) is verified.
3. **Remove** the Katib backend in a future SDK major/minor release, per the standard
  Kubeflow deprecation policy.

Because both paths share the `Search`/`Objective`/`TrialConfig` types, the job definition
carries over, but a full workflow needs these changes:

- Swap `OptimizerClient().optimize(...)` for `TrainerClient().optimize(...)`.
- The existing lifecycle methods (`get_job()`, `list_jobs()`, `wait_for_job_status()`,
  `delete_job()`, `get_job_events()`) take a `job_type` argument; pass
  `job_type=JobType.OPTIMIZATION` for an OptimizationJob.
- `get_best_results()` is named `get_optimization_results()`.
- Limitations of the new path: exactly one objective, no `max_failed_trials`, and no
  `GridSearch()` until the controller supports it.

### 9.7. Implementation Notes & Open Questions

- A working prototype of the CR construction, status mapping, and unit-test approach exists
in [kubeflow/sdk#726](https://github.com/kubeflow/sdk/pull/726) (held pending this design).
It validates the type mappings above against a mocked Kubernetes API; E2E validation is
blocked until the OptimizationJob controller merges.
- **Open:** convergence with the proposed `TrainJobTemplate.train()`/`.optimize()`
convenience methods ([kubeflow/sdk#347](https://github.com/kubeflow/sdk/pull/347),
[kubeflow/sdk#366](https://github.com/kubeflow/sdk/pull/366)); those would delegate to the
`TrainerClient` APIs defined here, so the two efforts are complementary.
- **Open:** whether generated Python models for `trainer.kubeflow.org/v1alpha1` types are
published in `kubeflow-trainer-api` before the SDK integration merges, or the SDK builds
plain dictionaries in the interim.



## 10. Implementation History

- **2026-06-01:** Initial KEP draft creation for the `OptimizationJob` CRD.
- **2026-08-09:** Added Phase 2 Kubeflow SDK integration design (`TrainerClient().optimize()`).
- **2026-10-30:** Aligned Phase 1 text with the merged controller (env vars only, `seed`) and clarified Phase 2 status/failure/backend semantics, casing, and metric reporting via `update_trainjob_status()`.
- **2026-12-09:** Applied the 2026-12-02 SDK call decisions: `job_type` argument on shared lifecycle methods, `get_optimization_results()` rename, Phase 1 search-space validation against the `CustomTrainer` function signature (`func_args` ignored for tuning), `CustomTrainer`-only Phase 1 scope, and uppercase parameter environment variables per #4545.
- **2026-12-16:** Renamed `JobType.TRAIN` to `JobType.TRAINJOB`.



## 11. Alternatives



### Extend Existing Katib Experiment and Trial CRDs

Instead of introducing the `OptimizationJob` CRD, we could have updated the existing Katib `Experiment` and `Trial` CRDs to support `TrainJob` references.
Katib's current architecture is fundamentally built around unstructured YAML templates and arbitrary CRD support, relying heavily on brittle regex string substitution (e.g., `${searchSpace.lr}`). Fitting this legacy structure to support the strictly typed `TrainJob` v2 API would require massive breaking changes to Katib or result in a disjointed user experience. Introducing a purpose-built `OptimizationJob` ensures tight coupling with `TrainJob` and native Kubernetes validation.

### Standalone OptimizerClient Backend for OptimizationJob (SDK)

For Phase 2, instead of extending `TrainerClient`, the trainer-native backend could be added
as a second backend of the existing `OptimizerClient`, selected via a dedicated backend
config (prototyped in [kubeflow/sdk#726](https://github.com/kubeflow/sdk/pull/726)). This
was rejected on the SDK & ML Experience call (2026-07-29): it keeps training and tuning in
two separate clients, forces users to choose a backend for what is an implementation detail,
and contradicts the goal of a single, MLE-friendly entry point. The prototype's internals
(spec construction, status mapping, tests) carry over to the `TrainerClient().optimize()`
design unchanged.

### Stateful Sidecars with Persistent Storage

Katib currently deploys a stateful `Suggestion` sidecar and a persistent DB layer for every experiment. We could have replicated this architecture for `OptimizationJob`.
Deploying dedicated databases for every hyperparameter tuning job introduces severe cluster resource bloat and operational complexity. By reconstructing the trial history directly from completed `TrainJob` specs and passing it statelessly to the gRPC provider, we eliminate the need for persistent storage and sidecar lifecycle management.
