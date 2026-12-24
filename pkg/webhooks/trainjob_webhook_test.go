/*
Copyright 2025 The Kubeflow Authors.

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
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	apiruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	"k8s.io/component-base/featuregate"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	"k8s.io/klog/v2/ktesting"
	clocktesting "k8s.io/utils/clock/testing"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	"github.com/kubeflow/trainer/v2/pkg/features"
	runtimecore "github.com/kubeflow/trainer/v2/pkg/runtime/core"
	testingutil "github.com/kubeflow/trainer/v2/pkg/util/testing"
)

func TestDefault(t *testing.T) {
	fakeNow := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
	fakeClock := clocktesting.NewFakeClock(fakeNow)
	expectedTime := metav1.NewTime(fakeNow)
	oldTime := metav1.NewTime(time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC))

	cases := map[string]struct {
		oldObj   *trainer.TrainJob
		newObj   *trainer.TrainJob
		wantTime func(patches []trainer.RuntimePatch)
	}{
		"CREATE: all patches get timestamped": {
			newObj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				RuntimePatches([]trainer.RuntimePatch{
					{Manager: "acme.io/one"},
					{Manager: "acme.io/two"},
				}).Obj(),
			wantTime: func(patches []trainer.RuntimePatch) {
				for _, p := range patches {
					if !p.Time.Equal(&expectedTime) {
						t.Errorf("patch %q: expected Time %v, got %v", p.Manager, expectedTime, p.Time)
					}
				}
			},
		},
		"UPDATE, patch unchanged: Time preserved": {
			oldObj: func() *trainer.TrainJob {
				obj := testingutil.MakeTrainJobWrapper("default", "test").
					RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
					RuntimePatches([]trainer.RuntimePatch{
						{
							Manager: "acme.io/one",
							Time:    &oldTime,
							TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
								Template: &trainer.JobSetTemplatePatch{
									Spec: &trainer.JobSetSpecPatch{
										ReplicatedJobs: []trainer.ReplicatedJobPatch{{
											Name: "node",
											Template: &trainer.JobTemplatePatch{
												Spec: &trainer.JobSpecPatch{
													Template: &trainer.PodTemplatePatch{
														Spec: &trainer.PodSpecPatch{
															ServiceAccountName: ptr.To("sa"),
														},
													},
												},
											},
										}},
									},
								},
							},
						},
					}).Obj()
				return obj
			}(),
			newObj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "acme.io/one",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: "node",
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("sa"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).Obj(),
			wantTime: func(patches []trainer.RuntimePatch) {
				if !patches[0].Time.Equal(&oldTime) {
					t.Errorf("expected Time to be preserved as %v, got %v", oldTime, patches[0].Time)
				}
			},
		},
		"UPDATE, patch changed: Time updated": {
			oldObj: func() *trainer.TrainJob {
				obj := testingutil.MakeTrainJobWrapper("default", "test").
					RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
					RuntimePatches([]trainer.RuntimePatch{
						{
							Manager: "acme.io/one",
							Time:    &oldTime,
							TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
								Template: &trainer.JobSetTemplatePatch{
									Spec: &trainer.JobSetSpecPatch{
										ReplicatedJobs: []trainer.ReplicatedJobPatch{{
											Name: "node",
											Template: &trainer.JobTemplatePatch{
												Spec: &trainer.JobSpecPatch{
													Template: &trainer.PodTemplatePatch{
														Spec: &trainer.PodSpecPatch{
															ServiceAccountName: ptr.To("old-sa"),
														},
													},
												},
											},
										}},
									},
								},
							},
						},
					}).Obj()
				return obj
			}(),
			newObj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "acme.io/one",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: "node",
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("new-sa"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).Obj(),
			wantTime: func(patches []trainer.RuntimePatch) {
				if !patches[0].Time.Equal(&expectedTime) {
					t.Errorf("expected Time to be updated to %v, got %v", expectedTime, patches[0].Time)
				}
			},
		},
		"CREATE: externally-set Time is preserved": {
			newObj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				RuntimePatches([]trainer.RuntimePatch{
					{Manager: "acme.io/one", Time: &oldTime},
					{Manager: "acme.io/two"},
				}).Obj(),
			wantTime: func(patches []trainer.RuntimePatch) {
				if !patches[0].Time.Equal(&oldTime) {
					t.Errorf("patch %q: expected externally-set Time %v preserved, got %v", patches[0].Manager, oldTime, patches[0].Time)
				}
				if !patches[1].Time.Equal(&expectedTime) {
					t.Errorf("patch %q: expected Time %v, got %v", patches[1].Manager, expectedTime, patches[1].Time)
				}
			},
		},
		"UPDATE, patch changed with pre-existing Time: Time updated": {
			oldObj: func() *trainer.TrainJob {
				obj := testingutil.MakeTrainJobWrapper("default", "test").
					RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
					RuntimePatches([]trainer.RuntimePatch{
						{Manager: "acme.io/one", Time: &oldTime},
					}).Obj()
				return obj
			}(),
			newObj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "acme.io/one",
						Time:    &oldTime,
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: "node",
									}},
								},
							},
						},
					},
				}).Obj(),
			wantTime: func(patches []trainer.RuntimePatch) {
				if !patches[0].Time.Equal(&expectedTime) {
					t.Errorf("expected Time to be updated to %v, got %v", expectedTime, patches[0].Time)
				}
			},
		},
		"UPDATE, new patch added alongside unchanged patch": {
			oldObj: func() *trainer.TrainJob {
				obj := testingutil.MakeTrainJobWrapper("default", "test").
					RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
					RuntimePatches([]trainer.RuntimePatch{
						{Manager: "acme.io/existing", Time: &oldTime},
					}).Obj()
				return obj
			}(),
			newObj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				RuntimePatches([]trainer.RuntimePatch{
					{Manager: "acme.io/existing"},
					{Manager: "acme.io/new"},
				}).Obj(),
			wantTime: func(patches []trainer.RuntimePatch) {
				if !patches[0].Time.Equal(&oldTime) {
					t.Errorf("existing patch: expected Time preserved as %v, got %v", oldTime, patches[0].Time)
				}
				if !patches[1].Time.Equal(&expectedTime) {
					t.Errorf("new patch: expected Time %v, got %v", expectedTime, patches[1].Time)
				}
			},
		},
		"UPDATE, new patch added with externally-set Time: Time preserved": {
			oldObj: func() *trainer.TrainJob {
				obj := testingutil.MakeTrainJobWrapper("default", "test").
					RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
					RuntimePatches([]trainer.RuntimePatch{
						{Manager: "acme.io/existing", Time: &oldTime},
					}).Obj()
				return obj
			}(),
			newObj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				RuntimePatches([]trainer.RuntimePatch{
					{Manager: "acme.io/existing"},
					{Manager: "acme.io/new", Time: &oldTime},
				}).Obj(),
			wantTime: func(patches []trainer.RuntimePatch) {
				if !patches[0].Time.Equal(&oldTime) {
					t.Errorf("existing patch: expected Time preserved as %v, got %v", oldTime, patches[0].Time)
				}
				if !patches[1].Time.Equal(&oldTime) {
					t.Errorf("new patch: expected externally-set Time %v preserved, got %v", oldTime, patches[1].Time)
				}
			},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)

			operation := admissionv1.Create
			req := admissionv1.AdmissionRequest{}
			if tc.oldObj != nil {
				operation = admissionv1.Update
				raw, err := json.Marshal(tc.oldObj)
				if err != nil {
					t.Fatal(err)
				}
				req.OldObject = apiruntime.RawExtension{Raw: raw}
			}
			req.Operation = operation
			ctx = admission.NewContextWithRequest(ctx, admission.Request{AdmissionRequest: req})

			defaulter := &TrainJobDefaulter{clock: fakeClock}
			if err := defaulter.Default(ctx, tc.newObj); err != nil {
				t.Fatalf("Default returned unexpected error: %v", err)
			}
			tc.wantTime(tc.newObj.Spec.RuntimePatches)
		})
	}
}

func TestValidateCreate(t *testing.T) {
	cases := map[string]struct {
		obj                    *trainer.TrainJob
		clusterTrainingRuntime *trainer.ClusterTrainingRuntime
		trainingRuntime        *trainer.TrainingRuntime
		wantError              field.ErrorList
		wantWarnings           admission.Warnings
		enableFeatureGates     []featuregate.Feature
	}{
		// The trainer-port annotation is validated for every runtime, including runtimes whose
		// plugins do not consume it: this runtime has no framework policy at all.
		"malformed trainer-port annotation is rejected": {
			obj: withTrainerPort(testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Obj(), "abc"),
			clusterTrainingRuntime: testingutil.MakeClusterTrainingRuntimeWrapper("test-runtime").
				RuntimeSpec(trainer.TrainingRuntimeSpec{
					Template: trainer.JobSetTemplateSpec{
						Spec: testingutil.MakeJobSetWrapper("", "").Obj().Spec,
					},
				}).Obj(),
			wantError: field.ErrorList{
				field.Invalid(field.NewPath("metadata", "annotations").Key(constants.TrainerPortAnnotation), "abc",
					`must be "auto" or an integer in [1024, 65535]`),
			},
		},
		"valid trainer-port annotation is accepted": {
			obj: withTrainerPort(testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Obj(), constants.TrainerPortAuto),
			clusterTrainingRuntime: testingutil.MakeClusterTrainingRuntimeWrapper("test-runtime").
				RuntimeSpec(trainer.TrainingRuntimeSpec{
					Template: trainer.JobSetTemplateSpec{
						Spec: testingutil.MakeJobSetWrapper("", "").Obj().Spec,
					},
				}).Obj(),
		},
		"DRA fields are accepted with the TrainJobDynamicResourceAllocation gate enabled": {
			obj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Trainer(
					testingutil.MakeTrainJobTrainerWrapper().
						ResourceClaimsPerNode(trainer.TrainerResourceClaim{
							Name:                      "gpu",
							ResourceClaimTemplateName: "gpu-template",
						}).
						Obj(),
				).
				Obj(),
			clusterTrainingRuntime: testingutil.MakeClusterTrainingRuntimeWrapper("test-runtime").
				RuntimeSpec(trainer.TrainingRuntimeSpec{
					Template: trainer.JobSetTemplateSpec{
						Spec: testingutil.MakeJobSetWrapper("", "").Obj().Spec,
					},
				}).Obj(),
			enableFeatureGates: []featuregate.Feature{features.TrainJobDynamicResourceAllocation},
		},
		"valid trainjob name compliant with RFC 1035": {
			obj: testingutil.MakeTrainJobWrapper("default", "valid-job-name").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Obj(),
			clusterTrainingRuntime: testingutil.MakeClusterTrainingRuntimeWrapper("test-runtime").
				RuntimeSpec(trainer.TrainingRuntimeSpec{
					Template: trainer.JobSetTemplateSpec{
						Spec: testingutil.MakeJobSetWrapper("", "").Obj().Spec,
					},
				}).Obj(),
			wantError:    nil,
			wantWarnings: nil,
		},
		"unsupported runtime": {
			obj: testingutil.MakeTrainJobWrapper("default", "valid-job-name").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "unsupported-runtime").
				Obj(),
			// clusterTrainingRuntime: nil (no such runtime exists)
			wantError: field.ErrorList{
				&field.Error{
					Type:  field.ErrorTypeInvalid,
					Field: "spec.runtimeRef",
					BadValue: trainer.RuntimeRef{
						Name:     "unsupported-runtime",
						APIGroup: ptr.To(trainer.SchemeGroupVersion.Group),
						Kind:     ptr.To(trainer.ClusterTrainingRuntimeKind),
					},
				},
			},
			wantWarnings: nil,
		},
		"deprecated runtime referenced": {
			obj: testingutil.MakeTrainJobWrapper("default", "valid-job-name").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Obj(),
			clusterTrainingRuntime: func() *trainer.ClusterTrainingRuntime {
				rt := testingutil.MakeClusterTrainingRuntimeWrapper("test-runtime").
					RuntimeSpec(trainer.TrainingRuntimeSpec{
						Template: trainer.JobSetTemplateSpec{
							Spec: testingutil.MakeJobSetWrapper("", "").Obj().Spec,
						},
					}).Obj()
				if rt.Labels == nil {
					rt.Labels = map[string]string{}
				}
				rt.Labels[constants.LabelSupport] = constants.SupportDeprecated
				return rt
			}(),
			wantError:    nil,
			wantWarnings: admission.Warnings{"Referenced ClusterTrainingRuntime \"test-runtime\" is deprecated and will be removed in a future release of Kubeflow Trainer. See runtime deprecation policy: " + constants.RuntimeDeprecationPolicyURL},
		},
		"deprecated namespaced TrainingRuntime referenced": {
			obj: testingutil.MakeTrainJobWrapper("default", "valid-job-name").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.TrainingRuntimeKind), "test-runtime").
				Obj(),
			trainingRuntime: testingutil.MakeTrainingRuntimeWrapper("default", "test-runtime").
				Label(constants.LabelSupport, constants.SupportDeprecated).
				Obj(),
			wantError:    nil,
			wantWarnings: admission.Warnings{"Referenced TrainingRuntime \"test-runtime\" is deprecated and will be removed in a future release of Kubeflow Trainer. See runtime deprecation policy: " + constants.RuntimeDeprecationPolicyURL},
		},
		"non-deprecated namespaced TrainingRuntime referenced": {
			obj: testingutil.MakeTrainJobWrapper("default", "valid-job-name").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.TrainingRuntimeKind), "test-runtime").
				Obj(),
			trainingRuntime: testingutil.MakeTrainingRuntimeWrapper("default", "test-runtime").
				Label(constants.LabelSupport, "stable").
				Obj(),
			wantError:    nil,
			wantWarnings: nil,
		},
		"gate disabled with trainer resourceClaimsPerNode is forbidden": {
			obj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Trainer(
					testingutil.MakeTrainJobTrainerWrapper().
						ResourceClaimsPerNode(trainer.TrainerResourceClaim{
							Name:                      "gpu",
							ResourceClaimTemplateName: "gpu-template",
						}).
						Obj(),
				).
				Obj(),
			wantError: field.ErrorList{
				field.Forbidden(field.NewPath("spec", "trainer", "resourceClaimsPerNode"), ""),
			},
		},
		"gate disabled with runtimePatch resourceClaims is forbidden": {
			obj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				RuntimePatches([]trainer.RuntimePatch{{
					Manager: "acme.io/mgr",
					TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
						Template: &trainer.JobSetTemplatePatch{
							Spec: &trainer.JobSetSpecPatch{
								ReplicatedJobs: []trainer.ReplicatedJobPatch{{
									Name: "node",
									Template: &trainer.JobTemplatePatch{
										Spec: &trainer.JobSpecPatch{
											Template: &trainer.PodTemplatePatch{
												Spec: &trainer.PodSpecPatch{
													ResourceClaims: []corev1.PodResourceClaim{{
														Name: "gpu",
													}},
												},
											},
										},
									},
								}},
							},
						},
					},
				}}).
				Obj(),
			wantError: field.ErrorList{
				field.Forbidden(
					field.NewPath("spec", "runtimePatches").Index(0).
						Child("trainingRuntimeSpec", "template", "spec", "replicatedJobs").Index(0).
						Child("template", "spec", "template", "spec", "resourceClaims"),
					"",
				),
			},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Do not use t.Parallel() — SetFeatureGateDuringTest mutates global state.
			for _, gate := range tc.enableFeatureGates {
				featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, gate, true)
			}
			_, ctx := ktesting.NewTestContext(t)

			var cancel func()
			ctx, cancel = context.WithCancel(ctx)
			t.Cleanup(cancel)

			clientBuilder := testingutil.NewClientBuilder()
			if tc.clusterTrainingRuntime != nil {
				clientBuilder = clientBuilder.WithObjects(tc.clusterTrainingRuntime)
			}
			if tc.trainingRuntime != nil {
				clientBuilder = clientBuilder.WithObjects(tc.trainingRuntime)
			}

			runtimes, err := runtimecore.New(context.Background(), clientBuilder.Build(), testingutil.AsIndex(clientBuilder), nil)
			if err != nil {
				t.Fatal(err)
			}

			validator := &TrainJobValidator{
				runtimes: runtimes,
			}

			warnings, err := validator.ValidateCreate(ctx, tc.obj)
			if diff := cmp.Diff(tc.wantWarnings, warnings); len(diff) != 0 {
				t.Errorf("Unexpected warnings from ValidateCreate (-want, +got): %s", diff)
			}
			if diff := cmp.Diff(tc.wantError.ToAggregate(), err, cmpopts.IgnoreFields(field.Error{}, "Detail")); len(diff) != 0 {
				t.Errorf("Unexpected error from ValidateCreate (-want, +got): %s", diff)
			}
		})
	}
}

// withTrainerPort sets the trainer-port annotation on a TrainJob for admission tests, keeping any
// other annotation the object already carries.
func withTrainerPort(obj *trainer.TrainJob, port string) *trainer.TrainJob {
	if obj.Annotations == nil {
		obj.Annotations = map[string]string{}
	}
	obj.Annotations[constants.TrainerPortAnnotation] = port
	return obj
}

func TestValidateUpdate(t *testing.T) {
	clusterRuntime := testingutil.MakeClusterTrainingRuntimeWrapper("test-runtime").
		RuntimeSpec(trainer.TrainingRuntimeSpec{
			Template: trainer.JobSetTemplateSpec{
				Spec: testingutil.MakeJobSetWrapper("", "").Obj().Spec,
			},
		}).Obj()

	// Feature-gated fields are rejected on create while their gate is disabled. On update they are
	// rejected only when the update introduces them, so a TrainJob created while the gate was
	// enabled stays updatable (for example, suspend) after the gate is disabled. The cases below
	// use TrainJobDynamicResourceAllocation fields; the same shape works for any gated field.
	cases := map[string]struct {
		oldObj             *trainer.TrainJob
		newObj             *trainer.TrainJob
		wantError          field.ErrorList
		wantWarnings       admission.Warnings
		enableFeatureGates []featuregate.Feature
	}{
		"update adds a feature-gated field while the gate is disabled: forbidden": {
			wantError: field.ErrorList{
				field.Forbidden(field.NewPath("spec", "trainer", "resourceClaimsPerNode"), ""),
			},
			oldObj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Obj(),
			newObj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Trainer(
					testingutil.MakeTrainJobTrainerWrapper().
						ResourceClaimsPerNode(trainer.TrainerResourceClaim{
							Name:                      "gpu",
							ResourceClaimTemplateName: "gpu-template",
						}).
						Obj(),
				).
				Obj(),
		},
		"update of a TrainJob that already uses a feature-gated field while the gate is disabled: passes": {
			oldObj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Trainer(
					testingutil.MakeTrainJobTrainerWrapper().
						ResourceClaimsPerNode(trainer.TrainerResourceClaim{
							Name:                      "gpu",
							ResourceClaimTemplateName: "gpu-template",
						}).
						Obj(),
				).
				Obj(),
			newObj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Trainer(
					testingutil.MakeTrainJobTrainerWrapper().
						ResourceClaimsPerNode(trainer.TrainerResourceClaim{
							Name:                      "gpu",
							ResourceClaimTemplateName: "gpu-template",
						}).
						Obj(),
				).
				Suspend(true).
				Obj(),
		},
		// The trainer-port annotation is resolved into the immutable JobSet replicatedJobs, so a value
		// that resolved can neither be changed, added nor removed after creation, while keeping it as
		// is must stay updatable.
		"update changes the trainer-port annotation: rejected": {
			wantError: field.ErrorList{
				field.Invalid(field.NewPath("metadata", "annotations").Key(constants.TrainerPortAnnotation), "29501", "field is immutable"),
			},
			oldObj: withTrainerPort(testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Obj(), constants.TrainerPortAuto),
			newObj: withTrainerPort(testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Obj(), "29501"),
		},
		"update adds the trainer-port annotation: rejected": {
			wantError: field.ErrorList{
				field.Invalid(field.NewPath("metadata", "annotations").Key(constants.TrainerPortAnnotation), constants.TrainerPortAuto, "field is immutable"),
			},
			oldObj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Obj(),
			newObj: withTrainerPort(testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Obj(), constants.TrainerPortAuto),
		},
		"update removes the trainer-port annotation: rejected": {
			wantError: field.ErrorList{
				field.Invalid(field.NewPath("metadata", "annotations").Key(constants.TrainerPortAnnotation), "", "field is immutable"),
			},
			oldObj: withTrainerPort(testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Obj(), constants.TrainerPortAuto),
			newObj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Obj(),
		},
		"update keeps the trainer-port annotation: passes": {
			oldObj: withTrainerPort(testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Obj(), constants.TrainerPortAuto),
			newObj: withTrainerPort(testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Suspend(true).
				Obj(), constants.TrainerPortAuto),
		},
		// A malformed value never resolved, so no JobSet was created from it: it may be repaired or
		// removed, and an unchanged one is not re-checked so suspend, labels and other updates stay
		// possible for a TrainJob that predates the admission check.
		"update repairs a malformed trainer-port annotation: passes": {
			oldObj: withTrainerPort(testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Obj(), "abc"),
			newObj: withTrainerPort(testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Obj(), constants.TrainerPortAuto),
		},
		"update changes a malformed trainer-port annotation to another malformed value: rejected": {
			wantError: field.ErrorList{
				field.Invalid(field.NewPath("metadata", "annotations").Key(constants.TrainerPortAnnotation), "80",
					`must be "auto" or an integer in [1024, 65535]`),
			},
			oldObj: withTrainerPort(testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Obj(), "abc"),
			newObj: withTrainerPort(testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Obj(), "80"),
		},
		"update keeps a malformed trainer-port annotation: passes so the TrainJob stays suspendable": {
			oldObj: withTrainerPort(testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Obj(), "abc"),
			newObj: withTrainerPort(testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Suspend(true).
				Obj(), "abc"),
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Do not use t.Parallel() — SetFeatureGateDuringTest mutates global state.
			for _, gate := range tc.enableFeatureGates {
				featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, gate, true)
			}
			_, ctx := ktesting.NewTestContext(t)
			var cancel func()
			ctx, cancel = context.WithCancel(ctx)
			t.Cleanup(cancel)

			clientBuilder := testingutil.NewClientBuilder().WithObjects(clusterRuntime)
			runtimes, err := runtimecore.New(context.Background(), clientBuilder.Build(), testingutil.AsIndex(clientBuilder), nil)
			if err != nil {
				t.Fatal(err)
			}
			validator := &TrainJobValidator{runtimes: runtimes}

			warnings, err := validator.ValidateUpdate(ctx, tc.oldObj, tc.newObj)
			if diff := cmp.Diff(tc.wantWarnings, warnings); len(diff) != 0 {
				t.Errorf("Unexpected warnings from ValidateUpdate (-want, +got): %s", diff)
			}
			if diff := cmp.Diff(tc.wantError.ToAggregate(), err, cmpopts.IgnoreFields(field.Error{}, "Detail")); len(diff) != 0 {
				t.Errorf("Unexpected error from ValidateUpdate (-want, +got): %s", diff)
			}
		})
	}
}

// TestValidateTrainerPortUpdate pins validateTrainerPortUpdate including the error detail text,
// which TestValidateUpdate ignores on purpose.
func TestValidateTrainerPortUpdate(t *testing.T) {
	annotationPath := field.NewPath("metadata", "annotations").Key(constants.TrainerPortAnnotation)
	value := func(port string) *string { return &port }
	trainJob := func(port *string, suspend bool) *trainer.TrainJob {
		wrapper := testingutil.MakeTrainJobWrapper("default", "test")
		if suspend {
			wrapper = wrapper.Suspend(true)
		}
		obj := wrapper.Obj()
		if port != nil {
			obj.Annotations = map[string]string{constants.TrainerPortAnnotation: *port}
		}
		return obj
	}
	cases := map[string]struct {
		oldPort  *string
		newPort  *string
		suspend  bool
		wantErrs field.ErrorList
	}{
		"unchanged valid value is accepted": {
			oldPort: value("auto"), newPort: value("auto"), suspend: true,
		},
		"unchanged malformed value is accepted": {
			oldPort: value("abc"), newPort: value("abc"), suspend: true,
		},
		"changing a resolved value is rejected": {
			oldPort: value("auto"), newPort: value("29501"),
			wantErrs: field.ErrorList{field.Invalid(annotationPath, "29501", "field is immutable")},
		},
		"adding the annotation is rejected": {
			newPort:  value(constants.TrainerPortAuto),
			wantErrs: field.ErrorList{field.Invalid(annotationPath, constants.TrainerPortAuto, "field is immutable")},
		},
		"removing a resolved value is rejected": {
			oldPort:  value("29501"),
			wantErrs: field.ErrorList{field.Invalid(annotationPath, "", "field is immutable")},
		},
		"repairing a malformed value is accepted": {
			oldPort: value("abc"), newPort: value("29501"),
		},
		"removing a malformed value is accepted": {
			oldPort: value("abc"),
		},
		"removing a blank annotation is accepted": {
			oldPort: value("  "),
		},
		"adding a blank annotation is accepted": {
			newPort: value("  "),
		},
		"replacing a blank annotation with a resolved value is rejected": {
			oldPort: value("  "), newPort: value("29501"),
			wantErrs: field.ErrorList{field.Invalid(annotationPath, "29501", "field is immutable")},
		},
		"replacing a resolved value with a blank annotation is rejected": {
			oldPort: value("29501"), newPort: value("  "),
			wantErrs: field.ErrorList{field.Invalid(annotationPath, "", "field is immutable")},
		},
		"replacing a malformed value with another malformed value is rejected": {
			oldPort: value("abc"), newPort: value("80"),
			wantErrs: field.ErrorList{field.Invalid(annotationPath, "80", `must be "auto" or an integer in [1024, 65535]`)},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if diff := cmp.Diff(tc.wantErrs, validateTrainerPortUpdate(trainJob(tc.oldPort, false), trainJob(tc.newPort, tc.suspend))); diff != "" {
				t.Errorf("unexpected errors from validateTrainerPortUpdate (-want, +got): %s", diff)
			}
		})
	}
}
