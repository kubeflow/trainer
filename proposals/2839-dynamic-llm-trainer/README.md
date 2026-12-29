# KEP-2839: Kubeflow Dynamic LLM Trainer Framework

Authors:

- Yassin Nouh - [@YassinNouh21](https://github.com/YassinNouh21)
- Saad Zaher - [@szaher](https://github.com/szaher)

Creation date: 2026-02-11

## Summary

This document proposes adding [Hugging Face TRL](https://github.com/huggingface/trl) as the second
LLM framework supported by `BuiltinTrainer`, next to TorchTune. TRL adds support for DPO and GRPO,
and gives users a replacement for TorchTune, which is no longer actively developed.

In Kubeflow Trainer, we add a TRL image and a `trl-distributed` ClusterTrainingRuntime. The runtime
uses `torchrun`, so the CRDs, controller and torch plugin don't change.

In the Kubeflow SDK, `BuiltinTrainer` accepts three new configs: `SFTTrainer`, `DPOTrainer` and
`GRPOTrainer`.

## Motivation

`BuiltinTrainer` only supports TorchTune today, which is limiting for a few reasons:

* Users who want to run DPO or GRPO have to write their own training code or image
  (see [#3508](https://github.com/kubeflow/trainer/issues/3508)).
* TorchTune [stopped active development](https://github.com/meta-pytorch/torchtune/issues/2883) in
  July 2025, so SFT users need a maintained alternative.
* TorchTune is hardcoded in several places in the SDK, which makes it hard to add another framework.

We chose TRL because it is actively maintained and has a training script for each of these methods.
Other frameworks are discussed in [Alternatives](#alternatives).

### Goals

1. Add a TRL image and a runtime that supports SFT, DPO and GRPO.
2. Add `SFTTrainer`, `DPOTrainer` and `GRPOTrainer` configs to the SDK.
3. Add a common `FrameworkConfig` so that other frameworks are easier to add later.
4. Keep the existing SDK APIs backward compatible.

### Non-Goals

1. **Change the control plane.** The CRDs, controller and plugins stay the same.
2. **Support TRL on other SDK backends.** Only the Kubernetes backend is supported for now.
3. **Support dynamic registration of frameworks.** This can be added in a future iteration.
4. **Refactor the SDK trainers.** The `ConfigTrainer` design will be covered in the second phase.
   This Phase 2 work is out of scope and gets its own document.
5. **Add other frameworks**, such as Axolotl, LlamaFactory or Unsloth.

## Proposal

We propose the following:

1. Kubeflow Trainer ships a TRL image and a `trl-distributed` runtime.
2. The user picks a training method by passing its config to `BuiltinTrainer`.
3. The SDK converts the config into arguments for the matching TRL script.
4. `torchrun` runs the script on each node, using the settings the torch plugin already provides.

### User Stories

#### Story 1: Platform admin installs TRL

As a platform admin, I want the TRL runtime to be installed with Kubeflow Trainer, so that my users
can fine-tune models without me building a custom image.

#### Story 2: Data scientist runs supervised fine-tuning

As a data scientist, I want to fine-tune a model on examples from a Hugging Face dataset.
I use the same model and dataset initializers that I use for TorchTune.
I select supervised fine-tuning (SFT) and enable packing.

```python
from kubeflow.trainer import (
    BuiltinTrainer,
    HuggingFaceDatasetInitializer,
    HuggingFaceModelInitializer,
    Initializer,
    TrainerClient,
    trl,
)

TrainerClient().train(
    runtime="trl-distributed",
    initializer=Initializer(
        model=HuggingFaceModelInitializer(storage_uri="hf://Qwen/Qwen2.5-0.5B"),
        dataset=HuggingFaceDatasetInitializer(storage_uri="hf://trl-lib/Capybara"),
    ),
    trainer=BuiltinTrainer(config=trl.SFTTrainer(packing=True)),
)
```

#### Story 3: Data scientist runs GRPO

As a data scientist, I want to train a model with a reward function that I wrote.
I use group relative policy optimization (GRPO) with a dataset of conversational prompts.
I ask the model to generate eight answers per prompt and use two functions to score them.

```python
from kubeflow.trainer import (
    BuiltinTrainer,
    HuggingFaceDatasetInitializer,
    HuggingFaceModelInitializer,
    Initializer,
    TrainerClient,
    trl,
)

TrainerClient().train(
    runtime="trl-distributed",
    initializer=Initializer(
        model=HuggingFaceModelInitializer(storage_uri="hf://Qwen/Qwen2.5-0.5B"),
        dataset=HuggingFaceDatasetInitializer(
            storage_uri="hf://trl-lib/ultrafeedback-prompt",
        ),
    ),
    trainer=BuiltinTrainer(
        config=trl.GRPOTrainer(
            beta=0.04,
            num_generations=8,
            reward_funcs=["think_format_reward", "my_rewards.length_reward"],
        ),
    ),
)
```

The second entry in `reward_funcs` is a Python import path. The training image or working
directory must contain the `my_rewards` module.

### Risks and Mitigations

| Risk | Mitigation |
|---|---|
| TRL changes quickly, so the SDK configs can get out of date. | Pin the TRL version in the image and only expose fields that we test. A TRL upgrade may also need an SDK change. |
| TRL rejects unknown flags only after the job starts. | The SDK configs catch these errors before the job is submitted. Flags in `extra_args` are not checked. |
| A job can succeed even if its nodes never connect and each one trains alone. | The E2E test checks the world size. Reporting it in the TrainJob status is an [open question](#open-questions). |
| The SDK and the runtime are released separately and can get out of sync. | An integration test checks that they work together. |

## Design Details

### Server Side

#### How TRL uses the torch plugin

The torch plugin already sets these variables for any torchrun runtime that uses `mlPolicy.torch`:

| Variable | Value |
|---|---|
| `PET_NNODES` | Number of nodes |
| `PET_NPROC_PER_NODE` | Number of processes per node |
| `PET_NODE_RANK` | Index of the node |
| `PET_MASTER_ADDR` | Address of the first node |
| `PET_MASTER_PORT` | `29500` |

`torchrun` reads these variables directly, so the runtime uses it to run TRL's training scripts:

```yaml
command: [torchrun, -m, trl.scripts.sft]
```

We don't use the `trl` CLI because it doesn't always launch with `torchrun`. For example, with one
GPU per node it starts a single process, so each node trains on its own.

A [community reviewer][review] ran a two-node TRL 1.9.2 job on kind with an unmodified plugin,
and both nodes trained as one job.

#### Runtime and image

Kubeflow Trainer adds three artifacts.

1. The image in `cmd/trainers/trl` uses the same PyTorch base as the TorchTune image.
   It pins TRL to a release in the 1.20.x series and includes its dependencies.
2. The manifest in `manifests/base/runtimes/trl` defines the `trl-distributed` runtime.
   The runtime includes the dataset and model initializers from the TorchTune runtimes.
   Each TrainJob supplies the storage URIs for both initializers.
3. The Helm chart in `charts/kubeflow-trainer` includes an entry for the runtime and a chart test.

A user can submit a TrainJob in YAML without the SDK. The runtime runs SFT by default.
This excerpt shows the storage policy and the training container. The initializer jobs, the job
order and the job labels are the same as in the TorchTune runtimes.

```yaml
kind: ClusterTrainingRuntime
metadata:
  name: trl-distributed
  labels:
    trainer.kubeflow.org/framework: trl
spec:
  mlPolicy: {numNodes: 1, torch: {}}
  template:
    spec:
      volumeClaimPolicies:
        - templates:
            - metadata:
                name: initializer
              spec:
                accessModes: [ReadWriteOnce]
                resources:
                  requests:
                    storage: 20Gi
      replicatedJobs:
        - name: node
          template:
            spec:
              template:
                spec:
                  containers:
                    - name: node
                      image: ghcr.io/kubeflow/trainer/trl-trainer
                      command: [torchrun, -m, trl.scripts.sft]
                      args:
                        - --model_name_or_path=/workspace/model
                        - --dataset_name=/workspace/dataset
                        - --output_dir=/workspace/output
                      volumeMounts:
                        - {name: initializer, mountPath: /workspace}
```

#### Storage

As in the TorchTune runtimes, `volumeClaimPolicies` creates one PersistentVolumeClaim per TrainJob
from the `initializer` template. The dataset initializer, the model initializer and the training
pods mount this claim at `/workspace`. Training starts after both initializers complete.

| Directory | Contents |
|---|---|
| `/workspace/model` | Model from the model initializer |
| `/workspace/dataset` | Dataset from the dataset initializer |
| `/workspace/output` | Training output |

The default access mode, `ReadWriteOnce`, works when all pods run on one machine.
Training across machines requires a storage class that supports `ReadWriteMany`. The platform
admin sets the access mode in the runtime because a TrainJob cannot change it.

### Client Side

#### Choosing the config shape

Kubeflow defines one config per training method in the `trl` submodule. The submodule keeps
the SDK names separate from TRL's own classes. The SDK does not import TRL.

For example, a user with pairs of chosen and rejected answers can select DPO as follows.

```python
from kubeflow.trainer import BuiltinTrainer, trl

BuiltinTrainer(config=trl.DPOTrainer(beta=0.1))
```

The config determines which fields the editor suggests. For example, an editor can suggest
`num_generations` for GRPO. If a user supplies that field to the SFT config, the SDK raises
a `TypeError` when the user creates the config.

#### FrameworkConfig

```python
class FrameworkConfig:
    framework: str
    command: tuple[str, ...]

    def to_args(self) -> list[str]: ...
    def to_initializer_args(self, initializer: Optional["Initializer"]) -> list[str]: ...
```

Each config declares its framework label and command. `to_args()` converts training fields
to arguments. `to_initializer_args()` supplies the path arguments that the framework expects.
The model and dataset come only from the `Initializer`. If a TRL job lacks an `Initializer`,
the SDK raises a `ValueError` before it submits the job.

#### Training and placement fields

The first version uses TRL's field names. Each method accepts the shared fields and its own
fields.

| Config | Fields |
|---|---|
| Shared | `learning_rate`, `num_train_epochs`, `per_device_train_batch_size`, `gradient_accumulation_steps`, `extra_args` |
| `SFTTrainer` | `max_length`, `packing` |
| `DPOTrainer` | `beta`, `loss_type`, `max_length` |
| `GRPOTrainer` | `reward_funcs`, `num_generations`, `max_completion_length`, `beta`, `loss_type` |

These fields target TRL 1.20.x, the version in the image. An
[integration test](#integration-tests) parses the arguments from each config with that version.

The base class `TRLTrainerConfig` defines the shared training fields. They default to `None`.
The SDK omits these fields when they have that value so that each method can use its own defaults.
For example, TRL sets `learning_rate` to `2e-5` for SFT and `1e-6` for DPO and GRPO.

`BuiltinTrainer` adds two optional placement fields, `num_nodes` and `resources_per_node`.
`TorchTuneConfig` keeps both existing fields. The SDK raises an error if a user sets the same
field in both places. Placement fields control the resources for the job and never become TRL
arguments.

#### Runtime selection and arguments

The SDK uses the framework label on the selected runtime to identify a built-in trainer.
It recognizes both `trl` and `torchtune`. For TRL, the SDK supplies the command `torchrun -m`
and builds the argument list in this order.

1. The first argument selects the script, either `trl.scripts.sft`, `trl.scripts.dpo` or
   `trl.scripts.grpo`.
2. The SDK adds the shared flags and the flags for the method. It sends an explicit value
   for each boolean, such as `--packing=True`, because TRL enables some options by default.
   For a list, the values follow the flag.
3. Users can pass other flags through `extra_args`. These flags can override earlier training
   arguments. If a user supplies an unknown flag this way, TRL returns an error at run time.
4. The SDK adds `--model_name_or_path`, `--dataset_name` and `--output_dir` last.
   This prevents `extra_args` from changing the workspace paths. If the dataset URI points to
   a folder inside a dataset, `--dataset_name` includes that path, as for TorchTune.

TRL reads a local dataset directory as Parquet, JSON or CSV. For a dataset with several
configurations, the user also supplies `--dataset_config` through `extra_args`.

## Migration and Backward Compatibility

Existing TrainJobs continue to use their current runtimes and images. Platform admins can install
the TRL runtime alongside them. The default manifests keep all existing runtime names.

Existing calls to `BuiltinTrainer` with `TorchTuneConfig` produce the same TrainJob arguments
byte for byte. The SDK keeps the signatures of `TorchTuneConfig` and `TrainerClient.train()`.
Users of `CustomTrainer`, `CustomTrainerContainer` and `TrainJobTemplate` need no changes.

To migrate an SFT job, select `trl-distributed` and replace the TorchTune config with
`trl.SFTTrainer`. Keep the existing `Initializer`. TRL uses different LoRA options, so TorchTune's
`LoraConfig` is not reused. Pass options such as `--use_peft`, `--lora_r` and `--lora_alpha`
through `extra_args`.

## Test Plan

### Unit tests

- Check that the torch plugin supplies all five environment variables and preserves the TRL
  command. Check that the plugin still adjusts the TorchTune command.
- Check the framework label, torch policy, default script and workspace mount in the manifest.
  Check that the Helm chart includes the runtime.
- For each method, check the script name, flag order, explicit boolean values and lists.
  Check that the SDK omits unset fields and keeps placement settings separate from training flags.
- Test invalid fields, duplicate placement settings and a missing initializer.
  Check that extra arguments cannot override the paths for the model, dataset or output.
- Check that TorchTune keeps its dataset path overrides and nested LoRA settings. Check that
  the SDK handles all other runtime labels as it does today.

### Integration tests

Install the runtime and select it through the SDK. Check that the SDK recognizes the framework
label and produces the expected TrainJob command and arguments. Repeat the test for TorchTune
and compare the arguments with the current SDK output.

For each TRL config, render arguments for all supported fields. Parse them with the matching
TRL script in the training image. A renamed or removed flag must fail the test. Also check that
TRL rejects a flag from another method. Run this test whenever the image changes its TRL version.

### End-to-end tests

Run a two-node SFT job on CPU with one process per node. Check that the TrainJob reaches
`Complete`. Use the training logs to check the world size, the number of processes that train
together. The expected world size equals the number of nodes times the number of processes per
node. This check must fail if the nodes train independently. The test cluster runs both pods on
one machine or provides `ReadWriteMany` storage.

Repeat the test after each TRL upgrade. At beta, also run DPO and GRPO jobs end to end.

## Implementation Plan

Deliver the server changes first so the SDK integration tests can use an installed runtime.

1. Publish the image through the existing workflow. Release the image and manifest together
   so the runtime always refers to an available image.
2. Include the runtime in the default Kustomize installation and the Helm chart.
   Add a sample TrainJob under `examples/trl/` and run the server tests.
3. Move TorchTune to `FrameworkConfig` and check that existing jobs stay the same.
4. Add the TRL configs to the SDK and test them against the published image.
5. Document the SDK calls and the fields for each method.

## Graduation Criteria

### Alpha

- Kubeflow publishes the image and installs the runtime by default. A two-node job reaches
  the expected world size. The torch plugin passes its tests without changes.
- The SDK supports `FrameworkConfig` and runs SFT end to end. TorchTune produces identical
  arguments. All existing tests pass without changes.

### Beta

- DPO and GRPO pass the end-to-end tests.
- The SDK reference covers all three configs.

### GA

- The TRL configs remain stable for one release. Continuous integration checks each change
  to the pinned TRL version.
- A runtime can report its achieved world size in the TrainJob status. This criterion depends
  on the decision in [Open Questions](#open-questions).

## Deprecation

When TRL reaches alpha, Kubeflow marks the TorchTune runtimes and `TorchTuneConfig` as deprecated
under the [Runtime Deprecation Policy][policy]. The release notes list the change, and the
webhook warns users who deploy or use a deprecated runtime. The matching SDK warning is follow-up
work. Kubeflow can remove the runtimes
no earlier than two Trainer minor releases after deprecation. The SDK keeps `TorchTuneConfig`
until then. Its removal requires a separate SDK deprecation plan.

## Open Questions

1. Should a runtime report its achieved world size? The status channel in
   [KEP-2779](../2779-trainjob-progress/README.md) could carry this value.
2. Which TRL methods should come next? Consider only methods with a stable training script,
   such as `RewardTrainer` and `RLOOTrainer`.
3. Does GRPO need a second runtime for rollouts that use a vLLM server?
4. Which frameworks should Kubeflow support after TRL?

## Implementation History

- 2026-02-11: The authors drafted the SDK proposal.
- 2026-08-16: The authors moved the proposal to Kubeflow Trainer and added the server design.
- 2026-08-23: A proof of concept confirmed `torchrun` as the launcher.
- 2026-08-30: The authors compared config shapes and initially chose a typed trainer slot.
- 2026-09-02: The Trainer community agreed to separate the server and client designs.
- 2026-09-09: The authors chose the `Initializer` as the sole source of models and datasets.
- 2026-10: The Trainer community chose `BuiltinTrainer` and configs that Kubeflow maintains.
- 2026-12-16: The SDK community dropped the registry and the outer `TRLConfig`.
- 2026-12-28: The authors condensed the KEP after review. They added the storage design, the
  `trl` submodule and the location of the shared and placement fields.

## Alternatives

### Config shape

- **Flat config with a method enum.** Field types and meanings vary by method. DPO accepts
  a list for `loss_type`, while GRPO accepts a string. For DPO, `beta` controls deviation
  from the reference model. For GRPO, it sets the KL coefficient.
- **Outer `TRLConfig` with a typed trainer slot.** The user already selects a TRL runtime.
  Naming TRL again in an outer config adds a redundant step.
- **Shared model and dataset specs.** Frameworks use different arguments for the same inputs.
  TRL expects `--dataset_name`, LlamaFactory expects `--dataset` and TorchTune uses path
  overrides. Nested specs would add objects to each call without removing these differences.

### Other frameworks

The Kubeflow integration for TorchTune covers SFT only. LlamaFactory and Axolotl support
several methods, but both use config files. The SDK would need to make those files available
to the training pods. Axolotl already uses TRL for GRPO. Unsloth accelerates training and has
no training methods of its own. An image with Unsloth could still use the TRL runtime label.

### One trainer class per framework

A separate trainer class for each framework would repeat the same work. Each class would pass
a command and arguments to the backend. A new class would also add a public API for each
framework.

### One runtime per base model

TorchTune selects a recipe and a config file for each base model. TRL accepts the model as an
argument, so separate runtimes would differ only in a default value.

### A dedicated TRL plugin

A TRL plugin would duplicate the environment settings that the torch plugin supplies.
It would also tie TRL upgrades to controller releases.

## References

- [KEP-2170: Trainer V2 API](../2170-kubeflow-trainer-v2/README.md)
- [KEP-2401: LLM Trainer V2](../2401-llm-trainer-v2/README.md)
- [Tracking issue for KEP-2839](https://github.com/kubeflow/trainer/issues/2839)
- [Kubeflow Trainer design review](https://github.com/kubeflow/trainer/pull/3930)
- [Earlier SDK proposal](https://github.com/kubeflow/sdk/pull/627)

[review]: https://github.com/kubeflow/trainer/pull/3930#pullrequestreview-5339123857
[policy]: https://trainer.kubeflow.org/en/latest/operator-guides/runtime.html#runtime-deprecation-policy
