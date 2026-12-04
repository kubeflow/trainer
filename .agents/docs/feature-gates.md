# Feature Gate Conventions

This guide defines the conventions for adding, promoting, locking, and removing feature gates in Kubeflow Trainer.

## Architecture & Key Files

- **Definitions, defaults, and dependencies**: `pkg/features/features.go` (`utilfeature.DefaultMutableFeatureGate` from `k8s.io/component-base/featuregate`)
- **Gate dependency unit tests**: `pkg/features/features_test.go`
- **Startup loading & precedence**: `cmd/trainer-controller-manager/main.go` loads `cfg.FeatureGates` (`SetFromMap`) first and applies `--feature-gates` (`Set`) second, so CLI flags override `controller_manager_config.yaml`. Unrecognized gate names or violated dependencies fail startup (`os.Exit(1)`).
- **Enforcement sites**: `cmd/trainer-controller-manager/main.go`, `pkg/controller/setup.go`, `pkg/runtime/framework/plugins/registry.go`, `pkg/runtime/core/trainingruntime.go`, and `pkg/webhooks/`
- **Operator documentation & stage table**: `docs/operator-guides/installation.md`

## Lifecycle & Compatibility Policy

| Stage | `FeatureSpec` | Stability & Rules |
| --- | --- | --- |
| **Alpha** | `Default: false, PreRelease: featuregate.Alpha` | Experimental, disabled by default. API fields and behavior may break or be removed across releases. Gated API fields must be **optional pointers** so they can be omitted when `nil` (unset), though pre-existing objects retain already-set values even when the gate is disabled. |
| **Beta** | `Default: true, PreRelease: featuregate.Beta` | Enabled by default; operators can still disable (`=false`). **Treated with GA-level compatibility expectations** — do not introduce breaking changes to Beta features or APIs. |
| **GA** | `Default: true, PreRelease: featuregate.GA, LockToDefault: true` | Permanently enabled; passing `=false` fails startup. Keep the gate locked in `pkg/features/features.go` for **at least 2 minor releases** after reaching GA before removing it. |

- **No pre-emptive GA opt-out flags**: Graduate features to GA without adding a separate enable/disable configuration field unless Beta feedback demonstrates that operators genuinely need an opt-out.

## Adding a Feature Gate

1. Declare a `featuregate.Feature` constant in `pkg/features/features.go` with `owner`, `kep`, and a doc comment describing what it gates and any Kubernetes cluster prerequisites.
2. Add it to `defaultFeatureGates` with `Default: false, PreRelease: featuregate.Alpha`, keeping blank lines between entries to minimize `gofmt` diffs.
3. If the gate requires another gate, declare it in `defaultFeatureGateDependencies`.
4. Guard every controller, webhook, runtime merge path, and plugin registration with `features.Enabled(...)`.
   - In webhooks (`pkg/webhooks/`), reject creates or updates that introduce gated fields while the gate is disabled, but allow updates/deletes on pre-existing objects that do not mutate the gated fields.
5. Add unit tests in `pkg/features/features_test.go` (using `utilfeature.DefaultMutableFeatureGate.DeepCopy()`) and feature-gate toggle tests in affected packages (using `featuregatetesting.SetFeatureGatesDuringTest`; avoid `t.Parallel()` when mutating global gate state).
6. Add a row (`Default: false`, `Stage: Alpha`, `Since: v<release>`, `Until: —`) to **Feature Gates for Alpha and Beta Features** in `docs/operator-guides/installation.md` and document prerequisites in the feature guide.

## Promoting a Feature Gate

### Alpha → Beta

1. Update `defaultFeatureGates` to `Default: true, PreRelease: featuregate.Beta`.
2. Ensure existing unit and integration tests pass with the gate enabled by default instead of disabling the gate across unrelated tests; keep explicit tests verifying opt-out (`=false`) and any gate dependencies.
3. In `docs/operator-guides/installation.md`, set `Until` on the `Alpha` row to the Beta release version and add a new `Beta` row (`Default: true`, `Since: v<release>`, `Until: —`). Update feature guides to distinguish older release defaults from the new Beta default.

### Beta → GA

1. Update `defaultFeatureGates` to `Default: true, PreRelease: featuregate.GA, LockToDefault: true` (verify `Set` / `SetFromMap` rejects `=false`).
2. Do not add a separate controller configuration opt-out field unless Beta feedback established an operational requirement for it.
3. In `docs/operator-guides/installation.md`, set `Until` on the `Beta` row in **Feature Gates for Alpha and Beta Features**, and add a `GA` row (`Default: true`, `Since: v<release>`, `Until: —`) under **Feature Gates for Graduated or Deprecated Features**.

## Removing a GA Feature Gate

1. Wait **at least 2 minor releases** after the release in which the gate reached GA (`LockToDefault: true`).
2. Remove the gate constant, `defaultFeatureGates` entry, `defaultFeatureGateDependencies` entry, and `features.Enabled(...)` checks so the gated behavior is unconditional, along with obsolete gate-disabled test cases.
3. Move/close the gate entry in `docs/operator-guides/installation.md` (`Until: v<removal-release>`) and clean up feature-specific docs while noting upgrade requirements (operators must remove explicit gate flags/config entries before upgrading).
