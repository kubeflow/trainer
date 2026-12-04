# Feature Gate Conventions

Implementation guidelines for adding, promoting, locking, and removing feature gates in Kubeflow Trainer.

For stage definitions, defaults, compatibility expectations, and the GA retention policy, see [Feature Gate Lifecycle and Compatibility](../../docs/operator-guides/installation.md#feature-gate-lifecycle-and-compatibility).

## Architecture & Key Files

- **Definitions, defaults, and dependencies**: `pkg/features/features.go` (`utilfeature.DefaultMutableFeatureGate` from `k8s.io/component-base/featuregate`)
- **Gate dependency unit tests**: `pkg/features/features_test.go`
- **Startup loading & precedence**: `cmd/trainer-controller-manager/main.go` loads and validates `cfg.FeatureGates` (`SetFromMap`) before applying `--feature-gates` (`Set`); unrecognized gate names or unsatisfied dependencies fail startup (`os.Exit(1)`).
- **Enforcement sites**: `cmd/trainer-controller-manager/main.go`, `pkg/controller/setup.go`, `pkg/runtime/framework/plugins/registry.go`, `pkg/runtime/core/trainingruntime.go`, and `pkg/webhooks/`
- **Operator documentation & stage table**: `docs/operator-guides/installation.md`

## Adding a Feature Gate

1. Declare a `featuregate.Feature` constant in `pkg/features/features.go` with `owner`, `kep`, and a doc comment describing what it gates and any Kubernetes cluster prerequisites.
2. Add it to `defaultFeatureGates` with `Default: false, PreRelease: featuregate.Alpha`, keeping blank lines between entries to minimize `gofmt` diffs.
3. Gated API fields must be **optional pointers** so they can be omitted when `nil` (unset), though pre-existing objects retain already-set values even when the gate is disabled.
4. If the gate requires another gate, declare it in `defaultFeatureGateDependencies`.
5. Guard every controller, webhook, runtime merge path, and plugin registration with `features.Enabled(...)`.
   - In webhooks (`pkg/webhooks/`), reject creates or updates that introduce gated fields while the gate is disabled, while allowing updates or deletes on pre-existing objects that do not mutate the gated fields.
6. Add unit tests in `pkg/features/features_test.go` (using `utilfeature.DefaultMutableFeatureGate.DeepCopy()`) and toggle tests in affected packages (using `featuregatetesting.SetFeatureGatesDuringTest`; avoid `t.Parallel()` when mutating global gate state).
7. Add a row (`Default: false`, `Stage: Alpha`, `Since: v<release>`, `Until: —`, and `Dependencies`) to **Feature Gates for Alpha and Beta Features** in `docs/operator-guides/installation.md`, plus prerequisites in the relevant feature guide.

## Promoting a Feature Gate

### Alpha → Beta

1. Before promoting a gate with entries in `defaultFeatureGateDependencies`:
   - Confirm all prerequisite gates are already enabled by default (`Beta` or `GA`), so an empty configuration does not fail dependency validation at startup.
   - Define an explicit migration or compatibility path for operators who opt out of a Beta prerequisite (`<Prerequisite>=false`) before enabling the dependent gate by default (and before graduating the prerequisite to `GA`, since `LockToDefault: true` causes startup to reject `=false`).
2. Update `defaultFeatureGates` to `Default: true, PreRelease: featuregate.Beta` (following GA-level compatibility expectations per the lifecycle policy).
3. Ensure existing unit and integration tests pass with the gate enabled by default instead of disabling it across unrelated tests; keep explicit tests for opt-out (`=false`) and any gate dependencies.
4. In `docs/operator-guides/installation.md`, set `Until` on the `Alpha` row to the Beta release version and add a new `Beta` row (`Default: true`, `Since: v<release>`, `Until: —`). Update feature guides to distinguish older release defaults from the new Beta default.

### Beta → GA

1. Update `defaultFeatureGates` to `Default: true, PreRelease: featuregate.GA, LockToDefault: true` (verify `Set` / `SetFromMap` rejects `=false`).
2. Do not add a separate controller configuration opt-out field unless Beta feedback established an operational requirement for it.
3. In `docs/operator-guides/installation.md`, set `Until` on the `Beta` row in **Feature Gates for Alpha and Beta Features**, and add a `GA` row (`Default: true`, `Since: v<release>`, `Until: —`) under **Feature Gates for Graduated or Deprecated Features**.

## Removing a GA Feature Gate

1. Wait until the GA gate has remained locked (`LockToDefault: true`) across the required retention period in the lifecycle policy before removing it.
2. Remove the gate constant, `defaultFeatureGates` entry, `defaultFeatureGateDependencies` entry, and `features.Enabled(...)` checks so the gated behavior is unconditional, along with obsolete gate-disabled test cases.
3. Update `docs/operator-guides/installation.md` (`Until: v<removal-release>`) and clean up feature-specific docs so operators know to remove explicit gate flags and config entries before upgrading.
