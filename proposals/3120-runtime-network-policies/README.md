# KEP-3120: Phase 1 per-TrainJob ingress isolation

Author: Dan Ehrlich (@danvau7)

Status: provisional. This proposal records the Phase 1 design for review.

Tracking issue: [#3120](https://github.com/kubeflow/trainer/issues/3120)
Implementation: [#4308](https://github.com/kubeflow/trainer/pull/4308)

## Summary

Add opt-in ingress isolation for each TrainJob and its private cache behind the
`TrainJobNetworkPolicy` feature gate. The gate starts at alpha, disabled by default.
Trainer creates and repairs namespaced NetworkPolicies allowing ingress only from
pods belonging to that job. It does not restrict egress. Phase 1 adds no TrainJob,
TrainingRuntime or SDK fields.

## Motivation

Training jobs sharing a namespace can otherwise connect to each other's workers
and private caches unless platform owners maintain policies themselves. Trainer
already knows the workload identity and lifecycle, so it can automate this inbound
protection without requiring changes to ML engineer workflows.

The working-group discussion on December 9 selected a simple first phase with a
feature gate. Runtime and role-specific rules are outside this proposal.

### Goals

- Restrict ingress to a job's workload and private cache to same-job pods.
- Preserve communication among that job's workers, initializers and private cache.
- Reconcile policies before creating workload objects, and repair modified or deleted policies.
- Use Trainer's existing feature-gate lifecycle to track experimental rollout.

### Non-Goals

- Egress restrictions, runtime-specific rules or role-specific networking.
- New TrainingRuntime fields, tenant overrides or SDK configuration.
- Service/EndpointSlice discovery or special DNS, status, API or storage allowances.
- A general workload-label API, authentication, encryption or isolation from namespace administrators.

## Proposal

A platform owner enables the alpha gate in the controller Configuration:

```yaml
featureGates:
  TrainJobNetworkPolicy: true
```

With Helm, use `manager.config.featureGates.TrainJobNetworkPolicy=true`.
The existing `--feature-gates=TrainJobNetworkPolicy=true` option is also supported;
command-line settings override Configuration values. Restart the controller after
changing its Configuration. There is no separate `networkPolicy.enabled` switch.

Jobs using the same runtime remain isolated from each other. Additional ingress,
such as monitoring, can be granted through separate administrator-managed
NetworkPolicies. Egress remains subject to existing platform policies, including
access to DNS, Trainer status, Kubernetes APIs, storage and unprotected services.

### Risks and Mitigations

Require a CNI that enforces Kubernetes NetworkPolicies. Creating a policy object
does not guarantee immediate dataplane enforcement; propagation and existing
connections are CNI-dependent. Test the desired connectivity on each platform.

Policies are additive: another applicable policy can broaden ingress. Prevent
tenants from spoofing controller-provided labels or installing bypass policies.
This feature does not provide a security boundary against namespace administrators,
privileged/host-networked workloads, or traffic outside the CNI's enforcement scope.

The manager needs NetworkPolicy create, get, list, watch and update permissions.
Cache ownership checks also require read/watch access to LWS, StatefulSet and Pod
metadata, plus Pod patch permission for the cache identity label.
Static RBAC is installed independently of the feature gate; gate disablement is
not a permission revocation mechanism. Foreign policies must never be adopted or
modified, including when another writer creates or replaces one concurrently.

## Design Details

### Policy scope

Create `trainjob-<TrainJob UID>` selecting JobSet pods by
`jobset.sigs.k8s.io/jobset-name`, and `trainjob-cache-<TrainJob UID>` selecting
private-cache pods by `trainer.kubeflow.org/cache-trainjob-uid: <TrainJob UID>`.
Both policies use `policyTypes: [Ingress]` and allow the same two namespace-local
pod selectors as sources. No egress rules are generated.

The cache policy is omitted when the generated LWS cache name exceeds the
Kubernetes label-value limit. Shared caches remain independently managed. The
cache-only identity does not depend on the broader stable workload-label API.

### Reconciliation and ownership

Use the existing ComponentBuilder plugin. Reconcile policies inside its Build
call, before the controller applies any returned workload objects. A policy error
aborts object building, preventing new workload creation. No generic plugin-ordering
interface is needed.

Use an atomic create for a missing policy. If a concurrent writer creates that
name first, return the conflict rather than applying over it. For an existing
policy, verify the TrainJob controller reference and use its UID and resource
version for updates. Concurrent replacement or modification must fail the write
and be retried through normal reconciliation. Preserve unrelated metadata and
skip writes when the policy already matches.

The cache initializer places the TrainJob UID label on both LWS Pod templates.
For existing caches, verify that the LWS is controlled by the TrainJob and follow
controller references through the StatefulSets and leader Pod, checking every UID.
Only verified private-cache Pods receive the identity label; do not infer trust
from an LWS name. Patch running Pod metadata with resource-version checks, without
restarting caches, and remove this job's stale identity from unowned candidates.
When LWS is installed before controller startup, metadata watches on LWS,
StatefulSets and Pods trigger backfill and label repair. These additional watches
and label writes are active only while the feature gate is enabled.
Legacy LWS templates are left unchanged to avoid rolling running caches. Their
replacement Pods depend on enabled-controller backfill; migrate those caches to
UID-labeled templates before disabling or downgrading if the Pods may restart.

Watch NetworkPolicy changes to repair active-job policies. Each policy is owned
by its namespaced TrainJob, including when the job uses a ClusterTrainingRuntime.
Retain protection for completed jobs while their pods or cache remain; Kubernetes
garbage-collects owned policies when the TrainJob is deleted. Finished jobs do not
receive new policies solely because the gate is enabled later.

### Disablement and rollback

When the gate is disabled, the policy plugin is not registered: no policies are
created, updated or watched by it. Existing policies remain in place, including
on controller downgrade. This avoids silently removing protection. Administrators
who need to restore unrestricted ingress must explicitly remove the appropriate
Trainer-owned policies after reviewing affected jobs. TrainJob deletion still
triggers normal owner-reference garbage collection.

### Test Plan

- **Unit:** gate defaults and registration, worker/cache selectors, exact ingress-only
  specs, ownership rejection, concurrent creation/replacement, update conflicts,
  metadata preservation, no-op reconciliation and API error propagation. Include
  unrelated same-name caches, stale owner UIDs and cache-label write conflicts.
- **Integration:** use a real API server to prove create/update race safeguards,
  and verify policies exist before workload application; policy errors block workloads.
- **E2E:** enforcing-CNI checks for same-job and private-cache communication,
  cross-job and cross-namespace denial, outsider denial, native LWS cache backfill
  without Pod restarts, unrelated cache name collisions, DNS and outbound access to
  an unprotected service, repair, recreation and garbage collection. Compare repaired
  rule contents and verify denied traffic before testing policy recreation separately.
- Verify disabled-gate behavior and retained policies, plus Helm/config rendering,
  generation, lint and existing controller tests.

### Graduation Criteria

Alpha requires maintainer agreement on this design, a disabled-by-default gate,
ownership/concurrency regression tests, enforcing-CNI coverage and documented
operator limitations. Beta requires operational feedback and validation of the
supported CNI, workload and cache configurations. Graduation follows Trainer's
[feature-gate lifecycle](https://trainer.kubeflow.org/en/latest/operator-guides/installation.html#feature-gate-lifecycle-and-compatibility).
No release or graduation date is committed by this proposal.

## Implementation History

- 2026-12-09: Reworked the fork draft into the working group's ingress-only Phase 1
  proposal with the `TrainJobNetworkPolicy` alpha gate; submitted for upstream review.

## Drawbacks

Trainer gains policy-management responsibilities and cluster-wide NetworkPolicy
RBAC. Strict ingress can interrupt monitoring, shared services or mesh traffic
without additional administrator policies. Disablement and downgrade require an
explicit cleanup decision for surviving policies.

## Alternatives

- **Manual policies:** avoid controller changes but leave workload identity and
  lifecycle coordination to platform owners.
- **Standalone config boolean:** provides an opt-in but does not track maturity
  through Trainer's standard alpha/beta/GA gate lifecycle.
- **Egress and runtime APIs:** outside Phase 1, as agreed in the working-group discussion.
