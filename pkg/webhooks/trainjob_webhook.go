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

	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/klog/v2"
	"k8s.io/utils/clock"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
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

	// spec.trainer is immutable, but spec.runtimePatches entries can still be added or edited on
	// update while suspended, so reject any newly introduced or modified DRA fields while the gate
	// is disabled; existing unchanged DRA fields stay updatable (e.g. suspend).
	if !features.Enabled(features.TrainJobDynamicResourceAllocation) {
		if errs := addedOrModifiedDRAFieldPaths(oldObj, newObj); len(errs) > 0 {
			return nil, errs.ToAggregate()
		}
	}

	runtimeRefGK := runtime.RuntimeRefToRuntimeRegistryKey(newObj.Spec.RuntimeRef)
	runtime, ok := w.runtimes[runtimeRefGK]
	if !ok {
		return nil, fmt.Errorf("unsupported runtime: %s", runtimeRefGK)
	}
	warnings, errors := runtime.ValidateObjects(ctx, oldObj, newObj)
	return warnings, errors.ToAggregate()
}

func (w *TrainJobValidator) ValidateDelete(ctx context.Context, obj *trainer.TrainJob) (admission.Warnings, error) {
	return nil, nil
}

// usesDRA reports whether the TrainJob references any DRA fields.
func usesDRA(trainJob *trainer.TrainJob) bool {
	return len(trainjob.ResourceClaimsPaths(trainJob)) > 0 || len(trainjob.ContainerResourceClaimsPaths(trainJob)) > 0
}

const draGateDisabledMsg = "TrainJobDynamicResourceAllocation feature gate is disabled"

// draFieldPaths returns field.Forbidden errors for every DRA field set on the TrainJob.
func draFieldPaths(trainJob *trainer.TrainJob) field.ErrorList {
	var allErrs field.ErrorList
	for _, path := range append(trainjob.ResourceClaimsPaths(trainJob), trainjob.ContainerResourceClaimsPaths(trainJob)...) {
		allErrs = append(allErrs, field.Forbidden(path, draGateDisabledMsg))
	}
	return allErrs
}

type runtimePatchPodSpecKey struct {
	manager  string
	rJobName string
}

// addedOrModifiedDRAFieldPaths returns field.Forbidden errors for DRA fields on newObj that were
// not already present with the same value on oldObj.
func addedOrModifiedDRAFieldPaths(oldObj, newObj *trainer.TrainJob) field.ErrorList {
	var allErrs field.ErrorList

	if newObj.Spec.Trainer != nil && len(newObj.Spec.Trainer.ResourceClaimsPerNode) > 0 {
		if oldObj.Spec.Trainer == nil || !sameNamedClaims(oldObj.Spec.Trainer.ResourceClaimsPerNode, newObj.Spec.Trainer.ResourceClaimsPerNode, func(c trainer.TrainerResourceClaim) string { return c.Name }) {
			allErrs = append(allErrs, field.Forbidden(field.NewPath("spec", "trainer", "resourceClaimsPerNode"), draGateDisabledMsg))
		}
	}

	oldPodSpecs := make(map[runtimePatchPodSpecKey]*trainer.PodSpecPatch)
	trainjob.ForEachRuntimePatchPodSpec(oldObj, func(_ *field.Path, manager, rJobName string, podSpec *trainer.PodSpecPatch) {
		oldPodSpecs[runtimePatchPodSpecKey{manager: manager, rJobName: rJobName}] = podSpec
	})

	trainjob.ForEachRuntimePatchPodSpec(newObj, func(podSpecPath *field.Path, manager, rJobName string, podSpec *trainer.PodSpecPatch) {
		oldPodSpec := oldPodSpecs[runtimePatchPodSpecKey{manager: manager, rJobName: rJobName}]
		if len(podSpec.ResourceClaims) > 0 {
			if oldPodSpec == nil || !sameNamedClaims(oldPodSpec.ResourceClaims, podSpec.ResourceClaims, func(c corev1.PodResourceClaim) string { return c.Name }) {
				allErrs = append(allErrs, field.Forbidden(podSpecPath.Child("resourceClaims"), draGateDisabledMsg))
			}
		}
		var oldContainers, oldInitContainers []trainer.ContainerPatch
		if oldPodSpec != nil {
			oldContainers = oldPodSpec.Containers
			oldInitContainers = oldPodSpec.InitContainers
		}
		allErrs = append(allErrs, addedOrModifiedContainerDRAErrors(oldContainers, podSpec.Containers, podSpecPath.Child("containers"))...)
		allErrs = append(allErrs, addedOrModifiedContainerDRAErrors(oldInitContainers, podSpec.InitContainers, podSpecPath.Child("initContainers"))...)
	})

	return allErrs
}

func addedOrModifiedContainerDRAErrors(oldContainers, newContainers []trainer.ContainerPatch, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList
	oldByName := make(map[string]*trainer.ContainerPatch, len(oldContainers))
	for i := range oldContainers {
		oldByName[oldContainers[i].Name] = &oldContainers[i]
	}
	for i, c := range newContainers {
		if c.Resources == nil || len(c.Resources.Claims) == 0 {
			continue
		}
		oldC := oldByName[c.Name]
		if oldC == nil || oldC.Resources == nil || !sameNamedClaims(oldC.Resources.Claims, c.Resources.Claims, func(c corev1.ResourceClaim) string { return c.Name }) {
			allErrs = append(allErrs, field.Forbidden(fldPath.Index(i).Child("resources", "claims"), draGateDisabledMsg))
		}
	}
	return allErrs
}

// sameNamedClaims reports whether two DRA claim lists hold the same entries, matched by name.
// The lists are maps keyed by name, so their order carries no meaning.
func sameNamedClaims[T any](oldClaims, newClaims []T, name func(T) string) bool {
	if len(oldClaims) != len(newClaims) {
		return false
	}
	oldByName := make(map[string]T, len(oldClaims))
	for _, c := range oldClaims {
		oldByName[name(c)] = c
	}
	for _, c := range newClaims {
		old, ok := oldByName[name(c)]
		if !ok || !equality.Semantic.DeepEqual(old, c) {
			return false
		}
	}
	return true
}
