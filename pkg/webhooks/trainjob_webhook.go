/*
Copyright 2024 The Kubeflow Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package webhooks

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	admissionv1 "k8s.io/api/admission/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/klog/v2"
	"k8s.io/utils/clock"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	"github.com/kubeflow/trainer/v2/pkg/features"
	"github.com/kubeflow/trainer/v2/pkg/runtime"
	"github.com/kubeflow/trainer/v2/pkg/util/trainjob"
)

// +kubebuilder:webhook:path=/mutate-trainer-kubeflow-org-v1alpha1-trainjob,mutating=true,failurePolicy=fail,sideEffects=None,groups=trainer.kubeflow.org,resources=trainjobs,verbs=create;update,versions=v1alpha1,name=defaulter.trainjob.trainer.kubeflow.org,admissionReviewVersions=v1

// TrainJobDefaulter defaults TrainJobs.
type TrainJobDefaulter struct {
	clock clock.PassiveClock
}

var _ admission.Defaulter[*trainer.TrainJob] = (*TrainJobDefaulter)(nil)

func (d *TrainJobDefaulter) Default(ctx context.Context, trainJob *trainer.TrainJob) error {
	log := ctrl.LoggerFrom(ctx).WithName("trainJob-webhook")
	log.V(5).Info("Defaulting", "TrainJob", klog.KObj(trainJob))

	now := metav1.NewTime(d.clock.Now())

	req, err := admission.RequestFromContext(ctx)
	if err != nil {
		return err
	}

	var oldObj *trainer.TrainJob
	if req.Operation == admissionv1.Update {
		oldObj = &trainer.TrainJob{}
		if err := json.Unmarshal(req.OldObject.Raw, oldObj); err != nil {
			return err
		}
	}

	if oldObj == nil {
		for i := range trainJob.Spec.RuntimePatches {
			if trainJob.Spec.RuntimePatches[i].Time == nil {
				trainJob.Spec.RuntimePatches[i].Time = &now
			}
		}
		return nil
	}

	oldByManager := make(map[string]trainer.RuntimePatch, len(oldObj.Spec.RuntimePatches))
	for _, p := range oldObj.Spec.RuntimePatches {
		oldByManager[p.Manager] = p
	}
	for i := range trainJob.Spec.RuntimePatches {
		patch := &trainJob.Spec.RuntimePatches[i]
		if old, ok := oldByManager[patch.Manager]; ok {
			oldCmp, newCmp := old, *patch
			oldCmp.Time, newCmp.Time = nil, nil
			if equality.Semantic.DeepEqual(oldCmp, newCmp) {
				patch.Time = old.Time
			} else {
				patch.Time = &now
			}
		} else if patch.Time == nil {
			patch.Time = &now
		}
	}
	return nil
}

// +kubebuilder:webhook:path=/validate-trainer-kubeflow-org-v1alpha1-trainjob,mutating=false,failurePolicy=fail,sideEffects=None,groups=trainer.kubeflow.org,resources=trainjobs,verbs=create;update,versions=v1alpha1,name=validator.trainjob.trainer.kubeflow.org,admissionReviewVersions=v1

// TrainJobValidator validates TrainJobs
type TrainJobValidator struct {
	runtimes map[string]runtime.Runtime
}

var _ admission.Validator[*trainer.TrainJob] = (*TrainJobValidator)(nil)

func setupWebhookForTrainJob(mgr ctrl.Manager, run map[string]runtime.Runtime) error {
	return ctrl.NewWebhookManagedBy(mgr, &trainer.TrainJob{}).
		WithDefaulter(&TrainJobDefaulter{clock: clock.RealClock{}}).
		WithValidator(&TrainJobValidator{runtimes: run}).
		Complete()
}

func (w *TrainJobValidator) ValidateCreate(ctx context.Context, obj *trainer.TrainJob) (admission.Warnings, error) {
	log := ctrl.LoggerFrom(ctx).WithName("trainJob-webhook")
	log.V(5).Info("Validating create", "TrainJob", klog.KObj(obj))

	if !features.Enabled(features.TrainJobDynamicResourceAllocation) && usesDRA(obj) {
		return nil, draFieldPaths(obj).ToAggregate()
	}

	// The trainer-port annotation is framework-agnostic: validate its format for every runtime, so
	// a typo is rejected at admission even when no framework plugin consumes the annotation.
	if errs := runtime.ValidateTrainerPort(obj); len(errs) > 0 {
		return nil, errs.ToAggregate()
	}

	runtimeRefGK := runtime.RuntimeRefToRuntimeRegistryKey(obj.Spec.RuntimeRef)
	runtime, ok := w.runtimes[runtimeRefGK]
	if !ok {
		return nil, fmt.Errorf("unsupported runtime: %s", runtimeRefGK)
	}
	warnings, errors := runtime.ValidateObjects(ctx, nil, obj)
	return warnings, errors.ToAggregate()
}

func (w *TrainJobValidator) ValidateUpdate(ctx context.Context, oldObj, newObj *trainer.TrainJob) (admission.Warnings, error) {
	log := ctrl.LoggerFrom(ctx).WithName("trainJob-webhook")
	log.V(5).Info("Validating update", "TrainJob", klog.KObj(newObj))

	// spec.trainer is immutable, but spec.runtimePatches entries can still be appended on update,
	// so only reject an update that introduces DRA fields; a TrainJob created with them while the
	// gate was enabled stays updatable (e.g. suspend) after the gate is disabled.
	if !features.Enabled(features.TrainJobDynamicResourceAllocation) && usesDRA(newObj) && !usesDRA(oldObj) {
		return nil, draFieldPaths(newObj).ToAggregate()
	}

	// The trainer-port annotation is resolved into the immutable JobSet replicatedJobs, so it is
	// immutable too, except that a malformed value never resolved and may be repaired. An unchanged
	// value is not re-checked, so suspend, labels and other updates stay possible for a TrainJob
	// that predates the admission check.
	if errs := validateTrainerPortUpdate(oldObj, newObj); len(errs) > 0 {
		return nil, errs.ToAggregate()
	}

	runtimeRefGK := runtime.RuntimeRefToRuntimeRegistryKey(newObj.Spec.RuntimeRef)
	runtime, ok := w.runtimes[runtimeRefGK]
	if !ok {
		return nil, fmt.Errorf("unsupported runtime: %s", runtimeRefGK)
	}
	warnings, errors := runtime.ValidateObjects(ctx, oldObj, newObj)
	return warnings, errors.ToAggregate()
}

// validateTrainerPortUpdate enforces the trainer-port annotation on update. The resolved port is
// baked into the immutable JobSet replicatedJobs when the TrainJob is created, so the annotation is
// immutable: adding, removing or changing a value that resolved is rejected. A malformed old value
// never resolved and no JobSet was created from it, so it may be repaired or removed; the new value
// is then validated like on creation.
func validateTrainerPortUpdate(oldObj, newObj *trainer.TrainJob) field.ErrorList {
	// A blank value resolves like an unset annotation, so it is treated as absent: adding or
	// removing a blank annotation is a no-op and must not be blocked.
	lookup := func(obj *trainer.TrainJob) (string, bool) {
		raw, found := obj.Annotations[constants.TrainerPortAnnotation]
		if !found || strings.TrimSpace(raw) == "" {
			return "", false
		}
		return raw, true
	}
	oldPort, hadOld := lookup(oldObj)
	newPort, hadNew := lookup(newObj)
	if hadOld == hadNew && oldPort == newPort {
		return nil
	}
	immutable := field.ErrorList{field.Invalid(
		field.NewPath("metadata", "annotations").Key(constants.TrainerPortAnnotation),
		newPort, "field is immutable",
	)}
	if !hadOld {
		return immutable
	}
	if _, err := runtime.TrainerPort(oldObj); err == nil {
		return immutable
	}
	return runtime.ValidateTrainerPort(newObj)
}

func (w *TrainJobValidator) ValidateDelete(ctx context.Context, obj *trainer.TrainJob) (admission.Warnings, error) {
	return nil, nil
}

// usesDRA reports whether the TrainJob references any DRA fields.
func usesDRA(trainJob *trainer.TrainJob) bool {
	return len(trainjob.ResourceClaimsPaths(trainJob)) > 0 || len(trainjob.ContainerResourceClaimsPaths(trainJob)) > 0
}

// draFieldPaths returns field.Forbidden errors for every DRA field set on the TrainJob.
func draFieldPaths(trainJob *trainer.TrainJob) field.ErrorList {
	var allErrs field.ErrorList
	msg := "TrainJobDynamicResourceAllocation feature gate is disabled"
	for _, path := range append(trainjob.ResourceClaimsPaths(trainJob), trainjob.ContainerResourceClaimsPaths(trainJob)...) {
		allErrs = append(allErrs, field.Forbidden(path, msg))
	}
	return allErrs
}
