---
name: triage-issue
description: Triages kubeflow/trainer GitHub issues by applying kind/ and area/ labels. Use when asked to triage, label, or organize issues, either one or more specific issues by number or URL, or the whole open backlog when none is given. Proposes all changes for approval before applying anything, and writes an undo script for each run.
argument-hint: "[issue-number | #number | issue-URL ...]"
allowed-tools: ["Bash", "Read", "Grep", "Glob"]
---

# Triage Issues

Usage:

```
/triage-issue            # triage every open issue missing a kind/ or area/ label
/triage-issue 4583       # triage one issue
/triage-issue 4583 4564  # triage several (numbers, #numbers, or issue URLs)
```

Triage means: read each issue, pick the right labels from the taxonomy below, and apply
them with `gh issue edit`. Never remove a label a human added, except `needs-triage` once the
issue has a `kind/` and an `area/` label. Never add `priority/` labels unless a maintainer comment
makes the priority explicit.

Two hard rules govern every run:

1. **Propose before applying.** Classify everything first and present all proposed changes
   for the user to validate. Apply nothing until the user approves.
2. **Record an undo.** While applying, build an undo script that reverses exactly what this
   run did, and give the user the command to run it.

Repo: `kubeflow/trainer`. Issue templates add `kind/bug` or `kind/feature` plus `needs-triage`
automatically, so many open issues already have a `kind/` but no `area/`.

## Label taxonomy

Every issue should end up with one `kind/` label and at least one `area/` label. This skill
never creates, renames, or deletes labels.

### `kind/` — what the issue is

| Label             | When to apply                                                                                                                   |
| ----------------- | ------------------------------------------------------------------------------------------------------------------------------- |
| `kind/bug`        | Current behavior is wrong: crash, incorrect result, failed reconcile, upgrade breakage. Security holes and data loss are bugs.  |
| `kind/feature`    | A capability that does not exist today, including enhancements and "support X" requests. Design is settled enough to implement. |
| `kind/discussion` | Open question, design debate, investigation, or announcement where a decision must happen before implementation.                |
| `kind/cleanup`    | Refactor, rename, dead-code removal, or consistency fix with no behavior change.                                                |
| `kind/docs`       | Documentation only: missing, outdated, or incorrect docs.                                                                       |
| `kind/plan-kep`   | The tracking issue for a KEP in `proposals/`. Apply only when the issue tracks a KEP; a plain feature request is not one.       |

### `area/` — which part of the project

Apply every area the issue is _about_ (usually one or two), not just where the fix lands.

| Label                | Scope                                                                                                                   |
| -------------------- | ----------------------------------------------------------------------------------------------------------------------- |
| `area/api`           | TrainJob, TrainingRuntime, ClusterTrainingRuntime, OptimizationJob types, validation, CEL (`pkg/apis/`)                 |
| `area/controller`    | Reconcile logic and the runtime framework (`pkg/controller/`, `pkg/runtime/`)                                           |
| `area/webhook`       | Validating/mutating webhooks (`pkg/webhooks/`)                                                                          |
| `area/runtimes`      | Built-in runtimes and plugins: DeepSpeed, MLX, XGBoost, Flux, TorchTune, etc.                                           |
| `area/pytorch`       | PyTorch specifics (`plugins/torch/`, torch runtimes)                                                                    |
| `area/mpi`           | MPI plugin and MPI-based runtimes (`plugins/mpi/`)                                                                      |
| `area/jax`           | JAX plugin and runtime (`plugins/jax/`)                                                                                 |
| `area/rl`            | Reinforcement-learning and post-training workloads (e.g. GRPO)                                                          |
| `area/hpo`           | Hyperparameter optimization: OptimizationJob and its controller                                                         |
| `area/sdk`           | Kubeflow SDK / Python client usage and APIs                                                                             |
| `area/storage`       | Storage and the dataset/model initializers, initializer config and behavior                                             |
| `area/data-cache`    | Distributed data cache (`cmd/data_cache/`, `pkg/data_cache/`, Rust)                                                     |
| `area/scheduling`    | Workload-aware scheduling, Volcano, Kueue, WAS plugins                                                                  |
| `area/devices`       | Accelerators and device support: GPU, TPU, DRA                                                                          |
| `area/scalability`   | Behavior at large scale                                                                                                 |
| `area/performance`   | Latency, throughput, resource-usage improvements                                                                        |
| `area/observability` | Metrics, logging, tracing, TrainJob status/progress reporting (`pkg/metrics/`, `pkg/statusserver/`)                     |
| `area/security`      | Auth, TLS, RBAC, supply chain, CVEs, secrets                                                                            |
| `area/deployment`    | Helm charts, kustomize manifests, installation (`charts/`, `manifests/`)                                                |
| `area/release`       | Release process, changelogs, image publishing                                                                           |
| `area/ci`            | CI/CD, GitHub Actions, linters, build tooling, `hack/`, pre-commit                                                      |
| `area/testing`       | Test code and test infrastructure: unit, integration, e2e, flaky tests                                                  |
| `area/examples`      | `examples/` notebooks and manifests                                                                                     |
| `area/graduation`    | API graduation (v1alpha1 → beta/GA) work                                                                                |
| `area/gsoc`          | Google Summer of Code tracking. A program tag, not a component: add it only if already present, never as the sole area. |

### `priority/` and helper labels

| Label                      | Rule                                                                                                                   |
| -------------------------- | ---------------------------------------------------------------------------------------------------------------------- |
| `priority/critical-urgent` | Only when a maintainer states it, or the issue is a release or security blocker.                                       |
| `priority/backlog`         | Only when a maintainer states it.                                                                                      |
| `good first issue`         | Small, well-scoped, no deep controller or API knowledge needed, and `kind/` is clear.                                  |
| `help wanted`              | Maintainers would welcome an external contributor. Apply with `good first issue`, or when a maintainer asked for help. |

The priority labels are rarely used today but are kept for future use. Never infer a priority
from tone or severity alone.

### Labels this skill never touches

`triage/accepted`, `lifecycle/*`, `lgtm`, `approved`, `ok-to-test`, `needs-ok-to-test`,
`do-not-merge/*`, `status/blocked`, `size/*`, `dependencies`, `go`, `python`, `python:uv`,
`rust`, `docker`. Maintainers (for example `/triage accepted`) or bots own these.

The one exception is `needs-triage`, which this skill removes under the rule below. Never add it.

### Removing `needs-triage`

`needs-triage` marks an issue nobody has labeled yet. Once triage gives the issue both a
`kind/` and an `area/` label, remove it with the Prow command, not `gh issue edit`:

```bash
gh issue comment <number> --repo kubeflow/trainer --body "/remove-label needs-triage"
```

Remove it only when all of these hold:

- The issue currently has `needs-triage`.
- After this run's approved additions, it has at least one `kind/` and one `area/` label.
- The issue is not in the proposal's "Uncertain" list. A guessed classification is not triaged.

Do not post `/triage accepted` or any other Prow command. Accepting an issue stays a maintainer decision.

## Classification guide

Work through in order:

1. **Is something broken?** → `kind/bug`.
2. **Does it ask for a new capability?** → `kind/feature`.
3. **Does a decision or investigation come first** (comparing approaches, "should we…",
   announcements like end-of-life notices)? → `kind/discussion`. Test: could someone implement
   it as written once approved? Yes → `kind/feature`; no → `kind/discussion`.
4. **No behavior change, code quality only?** → `kind/cleanup`.
5. **Docs only?** → `kind/docs`.
6. **Tracks a KEP?** → also `kind/plan-kep`.

When the area is unclear, match file paths, error messages, and runtime or plugin names in the
issue against the scope column above.

## Process

Steps 1–3 are read-only. Nothing is written to GitHub until the user approves in Step 3.

### Step 1 — Verify labels

```bash
gh label list --repo kubeflow/trainer --limit 200 --json name,description
```

If a taxonomy label is missing, drop it from the plan and say so. If the repo has labels not
listed here (including any pending ones now created), tell the user so this file can be updated.

### Step 2 — Fetch and classify

**If the user passed issue references**, fetch exactly those issues and nothing else. Accept
`4583`, `#4583`, or a `https://github.com/kubeflow/trainer/issues/4583` URL; reduce each to its
number. Reject a pull request URL or number (check with `gh issue view`; a PR has no triage
labels here) and tell the user.

```bash
gh issue view <number> --repo kubeflow/trainer \
  --json number,title,state,labels,body,author,comments
```

For an explicitly requested issue, always read the comments. Still follow the rules below: propose
only missing labels, and report any existing labels that look wrong without removing them. If the issue is closed, `lifecycle/frozen`, or about the legacy v1 Training Operator,
do not silently skip it: say why you would not label it and ask whether to continue. If it
already has a `kind/` and an `area/` label, say there is nothing to add (and whether
`needs-triage` can be removed).

**If no issues were passed**, start with open issues missing a `kind/` or `area/` label:

```bash
gh issue list --repo kubeflow/trainer --state open --limit 500 \
  --json number,title,labels,body,author \
  --jq '[.[] | select(
      ([.labels[].name | select(startswith("kind/"))] | length == 0)
      or ([.labels[].name | select(startswith("area/"))] | length == 0))]'
```

The limit applies before the jq filter. Check the open issue count first (for example with
`gh issue list --state open --limit 1000 --json number --jq length`). If it is 500 or more,
raise `--limit` so no issue is silently dropped.

Read titles and bodies; use `gh issue view <n> --comments` only when the body is ambiguous. Then
scan already-labeled issues for clear mismatches: a crash filed as `kind/feature`, a KEP tracker
without `kind/plan-kep`, or `kind/plan-kep` on a non-KEP. Propose adding a missing
`kind/plan-kep`. Report every other mismatch under "Flagged, not changed" and never remove a
label, so the undo script stays a pure reversal of additions.

In backlog mode, skip `lifecycle/frozen` issues and legacy v1 issues, and label
`lifecycle/stale` issues only when the kind and area are obvious. In both modes, only propose
labels an issue does not already have, so the undo removes exactly what this run added.

### Step 3 — Present the proposal and wait

Output the full proposal, then **stop and wait**. Apply nothing in the same turn.

```
## Proposed changes

| Issue | Title (truncated) | Labels to add | Remove needs-triage |
|---|---|---|---|
| #4583 | fix(initializers): get_config_from_env sets… | area/storage | yes |
| #4564 | Flux runtime ignores the TrainJob numNodes… | kind/bug, area/runtimes | yes |
| #4576 | TrainJobStatus omits MPI node PodSets… | kind/bug, area/api | no (uncertain) |

### Uncertain (best guess included above, please confirm)
- #4576 — kind/bug or kind/feature: unclear if the missing PodSets are intended.

### Flagged, not changed (existing labels that look wrong)
- #4553 — has kind/plan-kep but does not track a KEP.

### Skipped
- #4582 — legacy v1 / already labeled.

Reply to approve all, or list issue numbers to change or skip.
```

Include every uncertain issue with the question you could not resolve. If the user requests
corrections, update the proposal and confirm again. Apply only what was approved.

### Step 4 — Apply and record the undo

Use `--add-label`, never a form that replaces labels:

```bash
gh issue edit <number> --repo kubeflow/trainer --add-label "kind/bug,area/runtimes"
```

After the labels are applied, post the `/remove-label needs-triage` comment (see "Removing
`needs-triage`") only for approved issues that meet every removal condition and whose label
additions all succeeded. `gh issue comment` prints the comment URL; keep the
numeric id after `#issuecomment-`, since the undo needs it. Prow processes the command
asynchronously, so the label may disappear a few seconds later.

Build `/tmp/triage-issue-undo-<YYYYMMDD-HHMMSS>.sh` as you go:

```bash
#!/usr/bin/env bash
# Undo record for triage-issue run on 2026-12-04 14:03 UTC.
# Removes only the labels this run added; labels applied by humans are untouched.
set -euo pipefail
gh issue edit 4564 --repo kubeflow/trainer --remove-label "kind/bug,area/runtimes"
# Restore needs-triage and delete the command comment this run posted.
gh issue edit 4564 --repo kubeflow/trainer --add-label "needs-triage"
gh api -X DELETE repos/kubeflow/trainer/issues/comments/1234567890
```

Record only changes that actually succeeded, one block per issue listing exactly the labels this
run added, and `chmod +x` the script. Add the `needs-triage` and comment-deletion lines only for
issues where the comment was actually posted. Tell the user the undo script should run after Prow
has processed the command, otherwise the label may be removed again.

### Step 5 — Report

Output a table of what was applied (including which issues had `needs-triage` removed), note any
approved changes that failed, and print:

```
To undo everything this run changed:
  bash /tmp/triage-issue-undo-20261204-140312.sh
```

## Classification examples

| Title pattern                                      | `kind/`    | `area/`                     |
| -------------------------------------------------- | ---------- | --------------------------- |
| "X panics / returns wrong value / reconcile loops" | bug        | affected component          |
| "Add support for X / Implement Y"                  | feature    | affected component          |
| "Should we do X or Y?" / "End of Life: …"          | discussion | affected component, if any  |
| "Add Kaggle storage provider"                      | feature    | storage                     |
| "Initializer ignores config value"                 | bug        | storage                     |
| "Remove configurable health probe names"           | cleanup    | controller, deployment      |
| "Add an operator guide for feature gates"          | docs       | (omit unless specific)      |
| "E2E test flaky: TestFoo"                          | bug        | testing, affected component |
| "CI workflow fails on lockfile validation"         | bug        | engprod                     |
| "KEP-NNNN: …" tracking issue                       | plan-kep   | affected component          |

## Notes

- Multiple `area/` labels are normal; a single `kind/` label is the norm.
- Unlabeled priority beats a wrong priority label.
- If you think a human-applied label is wrong, say so in the report and leave it.
