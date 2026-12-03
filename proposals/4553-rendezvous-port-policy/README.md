# KEP-4553: Rendezvous port selection for host-network TrainJobs

Discussion draft · [Tracking issue #4553](https://github.com/kubeflow/trainer/issues/4553) · Baseline: Trainer v2.4.0

## Summary

Let independent TrainJobs share a host-network training runtime without all requesting port `29500`.
The proposed configuration surface is the Torch, JAX, or XGBoost MLPolicy in a `ClusterTrainingRuntime`.
The administrator can override the default port with a fixed number or select `auto` for per-TrainJob selection.
Leaving the policy unset preserves v2.4.0 behavior.

## Motivation

Distributed training does not require host networking. Some clusters use it because workloads need a
training interface on the node that is not accessible through their ordinary Pod network. With ordinary
Pod networking and no explicit `hostPort`, two Pods can each listen on `29500` in their own network
namespace. This KEP addresses clusters that already use `hostNetwork: true`.

In v2.4.0, Trainer declares `containerPort: 29500` by default. For a host-network Pod, Kubernetes defaults
an unspecified `hostPort` to the declared `containerPort`. Changing only a launcher argument leaves the
scheduler's host-port reservation unchanged; changing only the declaration can leave the process
listening on a different port.

### Goals

- Support both a fixed port override and automatic per-job selection. All workers of one job must agree.
- Keep the selected port stable across retries, reconciliation, and controller restarts for that job.
- Keep Trainer-generated rendezvous settings consistent with the declared port, without changing existing jobs by default.

### Non-Goals

- Require host networking, change scheduling, or guarantee a free port on a particular node.
- Interpret user-supplied commands or allocate separate ports to workers of the same job on one host.
- Introduce both an MLPolicy field and a TrainJob annotation or define precedence between them.

## Proposal

Provide one optional rendezvous port setting in the framework MLPolicy. It has three behaviors:

| Setting | Behavior |
|---|---|
| Unset | Keep the v2.4.0 default of `29500` and existing launcher behavior. |
| Fixed port (e.g. `29501`) | Use this TCP port instead of `29500` for every TrainJob using this runtime. |
| `auto` | Select a stable port per TrainJob; all workers of that job use it. Different jobs may select different ports. |

Fixed and automatic selection are mutually exclusive values of the same policy, not separate API surfaces.

### User Stories

#### Story 1: Override a known port conflict

A node service already uses `29500`. The administrator configures the runtime to use `29501`, so job
submitters do not need to edit their launch commands. This avoids that specific conflict; two jobs
using the same fixed port still compete for it if placed on the same host network.

#### Story 2: Share a GPU node without assigning ports by hand

A node has two free GPUs. Two independent TrainJobs each request one GPU through the same host-network
runtime. The administrator selects `auto` so the jobs need not both request `29500/TCP`. When their
selected ports differ, that reservation no longer blocks placement. The jobs could also be trials of
one OptimizationJob: the trials need not communicate with each other for their host ports to conflict.

### Notes/Constraints/Caveats

A stable selection is not a reservation. If deployments require guaranteed availability, the design
would need coordination with node placement or allocation rather than a hash alone.

### Risks and Mitigations

- **Collisions:** two jobs can select the same port; a host process may already be using it. Document the
  best-effort guarantee and distinguish scheduling conflicts from application bind failures.
- **Upgrade drift:** changing the selection algorithm or range can re-port running jobs. Pin any adopted
  mapping with compatibility tests and preserve it for existing jobs.
- **Template references:** leaving the old trainer port declared defeats the feature; deleting a named
  entry can break a probe or Service. Preserve the name when migrating it, or report a conflict if unsafe.

## Design Details

Trainer already snapshots the referenced runtime when it first builds a TrainJob's workload. We
propose using the port policy from that snapshot rather than reading the live runtime policy on
every reconcile. For example, if job A's snapshot specifies `29501` and an administrator later
changes the runtime to `29502`, job A continues to use `29501`; a job whose snapshot is first
created after the change uses `29502`.

For a fixed setting, use the configured number directly. For `auto`, the snapshot retains the
policy, not the selected port number. Under the proposed UID-based approach, Trainer derives the
port from the TrainJob's immutable UID using the same mapping on every retry and reconcile,
including after a controller restart. One candidate maps the UID into `20000–29999`. This does not
require a separate port field in TrainJob status. Any future change to the mapping must preserve the
result for existing jobs.

Use the result for the trainer container's TCP port and for the framework settings Trainer
generates: PyTorch's `PET_MASTER_PORT` or a generated torchtune endpoint, JAX's
`JAX_COORDINATOR_ADDRESS` where injected, and XGBoost's `DMLC_TRACKER_PORT`. A custom launcher that
supplies its own endpoint remains responsible for using that port. With the policy unset, preserve
both the default port and existing custom runtime commands.

### Test Plan

- [ ] Author acknowledgment: component owners may require additional tests before implementation merges.

#### Prerequisite testing updates

Capture v2.4.0 default behavior for a built-in runtime and a custom runtime with an existing endpoint.
Record baseline coverage for the affected runtime and framework plugin packages before implementation.

#### Unit Tests

Cover defaulting, valid and invalid fixed ports, deterministic `auto` selection, range bounds, and named-port migration. If UID hashing
is adopted, use fixed UID-to-port examples to detect accidental mapping changes.

#### E2E tests

Run two independent host-network jobs constrained to one node with sufficient resources and different
selected ports. Verify that both schedule and establish their own rendezvous. This is not a uniqueness test.

#### Integration tests

For each supported framework, exercise both fixed and `auto` settings and inspect the generated JobSet: the port declaration and Trainer-generated
settings must agree, the old trainer reservation must not linger, and repeated reconciliation must not
change the port. Verify that unsafe template conflicts produce a useful error. Also create job A and
wait for its runtime snapshot, change the live runtime policy, reconcile A again, and create job B;
verify that A retains the original policy while B follows the updated policy. Cover a fixed-port change
(for example, `29501` to `29502`) and a switch from `auto` to a fixed port.

### Graduation Criteria

Proposed acceptance criteria: default compatibility, stable selection, and the integration and E2E
scenarios above pass; user documentation states the collision limits. No release or graduation is claimed.

## Implementation History

- [Issue #4553](https://github.com/kubeflow/trainer/issues/4553) tracks the use case and design discussion.
- [PR #4554](https://github.com/kubeflow/trainer/pull/4554) explores the annotation alternative; it is not an implementation of the proposed MLPolicy API.

## Drawbacks

An MLPolicy change adds API and maintenance work across three frameworks. A submitter cannot select an
individual port on an administrator-owned runtime. A best-effort policy reduces, but cannot eliminate,
collisions.

## Alternatives

- **TrainJob annotation instead of MLPolicy:** give submitters or an external submission system control
  over port selection. Prefer this if the submitter, not the runtime administrator, knows which port to
  use. Choose one API surface, not both.

**Questions for reviewers:** Who should own port selection? For `auto`, is best-effort selection sufficient?
