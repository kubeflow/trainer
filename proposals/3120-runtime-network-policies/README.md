# KEP-3120: Network policies for training runtimes

**Deferred working draft.** The runtime API below is reserved for a future phase,
not part of the current implementation.

Author: Dan Ehrlich (@danvau7)

Tracking issue: [kubeflow/trainer#3120](https://github.com/kubeflow/trainer/issues/3120)

## Current direction: ingress-only isolation

Following [Robert Bell's December 4 review](https://github.com/kubeflow/trainer/pull/4308#discussion_r4802933520),
[PR #4308](https://github.com/kubeflow/trainer/pull/4308) starts with ingress-only
isolation. No current runtime has been identified that needs different egress
rules per role, so the runtime API and feature gate proposed below are deferred.
This first phase does not require a KEP or changes to `TrainingRuntimeSpec`.

Platform owners opt in with one controller setting:

```yaml
networkPolicy:
  enabled: true
```

Trainer creates `policyTypes: [Ingress]` policies for each TrainJob's workload
pods and private cache, allowing ingress only from pods belonging to that job.
Policies are owned by the TrainJob, applied before workload creation and repaired
when modified or deleted. Disabling the setting removes Trainer-owned policies.
An enforcing CNI is required; creating a policy does not guarantee immediate
network enforcement.

Trainer does not restrict egress in this phase. DNS, status, API and storage
connections remain subject to existing platform policies, without Trainer-specific
egress allowances, Service watches or EndpointSlice discovery. Additional ingress
access, such as monitoring, can be granted through administrator-managed
NetworkPolicies. Kubernetes policies are additive, so other ingress policies may
broaden access. This provides inbound job/cache isolation, not outbound containment.

Tests cover same-job and private-cache access, denial across jobs and namespaces,
unrestricted egress to an unprotected destination, policy repair and cleanup.
Egress restrictions from issue #3120 remain deferred. Revisit the candidate design
below when a concrete runtime or role-specific egress requirement is established.

## Deferred proposal

The remaining sections describe a possible later phase, not the behavior of PR #4308.

### Summary

Add optional network policy rules to `TrainingRuntimeSpec`, shared by
`TrainingRuntime` and `ClusterTrainingRuntime`. Trainer creates separate
NetworkPolicies for each TrainJob and its private cache, isolating jobs that
use the same runtime.

The proposed `TrainJobNetworkPolicy` feature gate starts disabled at alpha.
Job submitters continue selecting an approved runtime through TrainJob or the SDK.

## Motivation

Initializers may need model or dataset access that trainer pods do not need.
Different runtimes may require different storage destinations. Runtime authors
should describe those requirements without granting every training job the
same exceptions.

### Goals

- Define approved access per runtime, with optional initializer-specific rules.
- Maintain per-job isolation across pod replacement, retries and cleanup.
- Provide selector-based DNS/status access behind an opt-in feature gate.

### Non-Goals

Automatic API-server destination discovery, generic resource templates, PVC
provisioning, Gateway management, authentication and encryption are outside scope. TrainJob and `runtimePatches` will not expose
arbitrary policy overrides.

## Proposal

A runtime opts in with `spec.networkPolicy` when the feature gate is enabled.
An empty object requests baseline isolation; omitting the field preserves existing
behavior. Common rules apply to the job and its private cache. Optional rules
target named ReplicatedJobs, such as a dataset initializer.

Trainer renders policies from the TrainJob's runtime snapshot, applies them before
creating workloads, and repairs modified or deleted policies. Policy errors block
new workloads. Policy-object creation does not guarantee immediate CNI enforcement.

```mermaid
flowchart TD
    R["TrainingRuntime or ClusterTrainingRuntime<br/>networkPolicy rules"] -->|runtime snapshot| C["Trainer controller<br/>feature gate enabled"]
    J["TrainJob"] -->|reconcile| C
    A["Platform author"] -->|explicit selectors and static IP rules| R
    C -->|1. Apply| N["NetworkPolicies owned by this TrainJob"]
    C -->|2. Create workloads| P["Initializer, trainer and private-cache pods"]
    N -.->|select job and role| P
```

Each TrainJob receives its own policies and selectors, even when jobs reference
the same runtime. The diagram shows controller ordering, not a guarantee that
traffic is isolated before every pod starts.

### Risks and Mitigations

NetworkPolicies combine allowances: a narrower runtime rule cannot cancel another
policy's broad access. Runtime authors must be trusted, identity labels protected,
and tenant permissions constrained. Access to unprotected runtimes remains part
of that trust boundary. Namespace administrators and tenants allowed to spoof
labels or install bypass policies can defeat this isolation.

Require an enforcing CNI. Shared services may also need ingress policies from
their owner. Reject unsupported cases rather than silently leaving pods unprotected.

## Design Details

### Candidate API

Reuse native Kubernetes ingress and egress rule types. Trainer supplies policy
names, namespace, selectors, policy types and TrainJob ownership.

This proposed `TrainingRuntime.spec` fragment grants storage access only to a
separate initializer ReplicatedJob already defined in the runtime's JobSet template:

```yaml
spec:
  networkPolicy:
    ingress: []
    egress: []
    replicatedJobs:
      - name: dataset-initializer
        egress:
          - to:
              - namespaceSelector:
                  matchLabels:
                    kubernetes.io/metadata.name: storage
                podSelector:
                  matchLabels:
                    app: minio
            ports:
              - protocol: TCP
                port: 9000
```

The namespace and pod selectors must both match. Targeted rules add to common
allowances; they do not replace them. Kubernetes cannot assign different
NetworkPolicy access to containers sharing one pod.

Validate unique, existing ReplicatedJob names, rule semantics, CIDRs, ports,
protocols and list limits, using CEL where appropriate. Field names and whether
alpha includes role targeting remain open.

### Baseline and Infrastructure

Baseline allows same-job and private-cache communication, plus selector-based DNS
and Trainer status access when applicable.

- **DNS:** scoped pod/namespace selectors, with documented configuration for custom
  DNS and NodeLocal paths.
- **Status service:** use its pod selector and named or numeric target port. Watch
  that Service for changes; EndpointSlice discovery is unnecessary.
- **Kubernetes API:** no automatic allowance, destination discovery or control-plane
  special cases. Runtime authors add standard pod/namespace selectors or static
  IP/CIDR rules and ports when their workloads need API access.

For selectorless managed control planes, administrators must identify suitable
API destinations for their platform. Kubernetes does not specify whether Service
address translation precedes NetworkPolicy evaluation. Discovering backend IPs
from EndpointSlices therefore cannot guarantee portable enforcement. Explicit IP
rules have the same CNI caveat and must be validated on the target cluster.

Without an applicable allowance, API access may be blocked by egress isolation.
Do not replace discovery with unrestricted outbound HTTPS. Platform owners maintain
any static destinations as infrastructure changes. Status Service lookup errors
block new workloads with incomplete policies; existing policies remain in place.

### Ownership and Lifecycle

- Require both the gate and runtime field. Reject new policy configuration while
  disabled rather than silently accepting unenforced settings. Preserve cleanup and
  status updates for existing objects.
- Create namespaced policies owned by the TrainJob, including for cluster-scoped
  runtimes. Never adopt foreign objects; use conditional writes and deletion
  preconditions to handle concurrent replacement.
- Snapshot runtime intent so later edits do not change running jobs. Do not retrofit
  snapshots lacking policy configuration. Status Service updates remain separate.
- Retain policies while completed or suspended jobs retain pods or private caches.
  Garbage-collect with the TrainJob; PVCs and shared caches keep separate ownership.
- Disabling the gate or downgrading must retain existing policies. Document explicit
  administrator cleanup, permissions and rollback behavior.
- Protect reserved labels, including through runtime patches. Operator-wide settings
  should cover infrastructure and feature enablement; runtime rules describe workload
  exceptions.

### Test Plan

Planned implementation checks:

Cross-job denial must be checked even for jobs using the same runtime, so shared
templates never imply shared workload network identity.

- **Unit:** omitted/empty fields, gate and rule validation, role targeting, cache
  selection, identity protection, explicit API exceptions and status lookup errors.
- **Integration:** policy-before-workload ordering, status Service watches, ownership races,
  repair, snapshots, retries, suspension, completion, cleanup and rollback.
- **E2E:** enforcing-CNI checks across nodes and namespaces for same-job access,
  cross-job denial, initializer-only storage, DNS/status, recreated pods, native
  LWS caches and garbage collection. Test explicit API exceptions on supported
  platforms, including selectorless destinations and IP families. Verify no API
  destination discovery occurs. Existing-connection behavior depends on the CNI.

### Graduation Criteria

Alpha requires an agreed API, disabled-by-default gate, schema/webhook and controller
coverage, enforcing-CNI tests, and documented trust, RBAC and rollback requirements.
Beta requires runtime-author feedback, a supported platform/CNI matrix, measured
overhead and validated standard-rule behavior. No release target is assigned.

## Drawbacks

Trainer gains policy-management responsibilities and status-service dependencies.
Platform owners must maintain and validate explicit API-access rules. Role targeting expands the API and requires reliable workload labels.

## Alternatives and Prior Art

- **Global exceptions:** simple, but grant every job the same additional access.
- **Manual policies or an external controller:** keep Trainer smaller but require
  coordination of per-job identity, ordering and cleanup.
- **Argo Workflows:** resource templates declaratively create Kubernetes resources
  with optional ownership for cleanup; PVC templates provide another precedent.
  This proposal adopts that pattern, not an Argo-standard NetworkPolicy API.
- **Kueue:** component policies protect Kueue itself, rather than isolating individual
  training jobs. AdmissionChecks could coordinate prerequisites, but Trainer should
  not require Kueue for basic isolation.
- **Automatic API discovery:** rejected because backend IP discovery cannot remove
  CNI-dependent Service translation behavior. Platform-specific CNI identities may
  be managed externally.

## Open Questions

1. Should alpha include ReplicatedJob targeting or start with common runtime rules?
2. Which DNS/status configurations need documented administrator exceptions?
3. Which stable labels cover initializers, private caches, long names and recreation?
   What are the support boundaries for stateful workloads, host networking, meshes
   and secondary interfaces?

## References

- [Kubeflow KEP process](https://github.com/kubeflow/community/blob/master/proposals/README.md)
- [Trainer runtime guide](https://trainer.kubeflow.org/en/latest/operator-guides/runtime.html)
- [Kubernetes NetworkPolicy semantics](https://kubernetes.io/docs/concepts/services-networking/network-policies/)
- [Argo resource templates](https://argo-workflows.readthedocs.io/en/latest/walk-through/kubernetes-resources/)
- [Argo PVC templates](https://argo-workflows.readthedocs.io/en/latest/walk-through/volumes/)
- [Kueue AdmissionChecks](https://kueue.sigs.k8s.io/docs/concepts/admission_check/)
- [Kueue component policies](https://github.com/kubernetes-sigs/kueue/blob/e1c47e65421b2688c808dfdb9e10c625c7df4571/site/content/en/docs/tasks/manage/productization/network_policies.md)
