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
		"update appends a new runtimePatch with DRA claims on a TrainJob that already uses DRA while the gate is disabled: forbidden": {
			wantError: field.ErrorList{
				field.Forbidden(
					field.NewPath("spec", "runtimePatches").Index(0).
						Child("trainingRuntimeSpec", "template", "spec", "replicatedJobs").Index(0).
						Child("template", "spec", "template", "spec", "resourceClaims"),
					"",
				),
				field.Forbidden(
					field.NewPath("spec", "runtimePatches").Index(0).
						Child("trainingRuntimeSpec", "template", "spec", "replicatedJobs").Index(0).
						Child("template", "spec", "template", "spec", "containers").Index(0).
						Child("resources", "claims"),
					"",
				),
			},
			oldObj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Suspend(true).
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
				Suspend(true).
				Trainer(
					testingutil.MakeTrainJobTrainerWrapper().
						ResourceClaimsPerNode(trainer.TrainerResourceClaim{
							Name:                      "gpu",
							ResourceClaimTemplateName: "gpu-template",
						}).
						Obj(),
				).
				RuntimePatches([]trainer.RuntimePatch{{
					Manager: "acme.io/new-dra",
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
														Name: "extra-gpu",
													}},
													Containers: []trainer.ContainerPatch{{
														Name: "node",
														Resources: &corev1.ResourceRequirements{
															Claims: []corev1.ResourceClaim{{Name: "extra-gpu"}},
														},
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
		},
		"update modifies existing runtimePatch DRA claims while the gate is disabled: forbidden": {
			wantError: field.ErrorList{
				field.Forbidden(
					field.NewPath("spec", "runtimePatches").Index(0).
						Child("trainingRuntimeSpec", "template", "spec", "replicatedJobs").Index(0).
						Child("template", "spec", "template", "spec", "resourceClaims"),
					"",
				),
			},
			oldObj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Suspend(true).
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
													ResourceClaims: []corev1.PodResourceClaim{{Name: "gpu"}},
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
			newObj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Suspend(true).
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
													ResourceClaims: []corev1.PodResourceClaim{{Name: "gpu"}, {Name: "extra-gpu"}},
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
		},
		"update adds non-DRA runtimePatch while keeping existing DRA runtimePatch unchanged and gate disabled: passes": {
			oldObj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Suspend(true).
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
													ResourceClaims: []corev1.PodResourceClaim{{Name: "gpu"}},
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
			newObj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Suspend(true).
				RuntimePatches([]trainer.RuntimePatch{
					{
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
														ResourceClaims: []corev1.PodResourceClaim{{Name: "gpu"}},
													},
												},
											},
										},
									}},
								},
							},
						},
					},
					{
						Manager: "acme.io/other",
					},
				}).
				Obj(),
		},
		"update appends a new runtimePatch with DRA claims while the gate is enabled: passes": {
			enableFeatureGates: []featuregate.Feature{features.TrainJobDynamicResourceAllocation},
			oldObj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Suspend(true).
				Obj(),
			newObj: testingutil.MakeTrainJobWrapper("default", "test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Suspend(true).
				RuntimePatches([]trainer.RuntimePatch{{
					Manager: "acme.io/new-dra",
					TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
						Template: &trainer.JobSetTemplatePatch{
							Spec: &trainer.JobSetSpecPatch{
								ReplicatedJobs: []trainer.ReplicatedJobPatch{{
									Name: "node",
									Template: &trainer.JobTemplatePatch{
										Spec: &trainer.JobSpecPatch{
											Template: &trainer.PodTemplatePatch{
												Spec: &trainer.PodSpecPatch{
													ResourceClaims: []corev1.PodResourceClaim{{Name: "gpu"}},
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

func TestAddedOrModifiedDRAFieldPaths(t *testing.T) {
	podSpecPath := field.NewPath("spec", "runtimePatches").Index(0).
		Child("trainingRuntimeSpec", "template", "spec", "replicatedJobs").Index(0).
		Child("template", "spec", "template", "spec")

	withPatch := func(podSpec *trainer.PodSpecPatch) *trainer.TrainJob {
		return testingutil.MakeTrainJobWrapper("default", "test").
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
										Template: &trainer.PodTemplatePatch{Spec: podSpec},
									},
								},
							}},
						},
					},
				},
			}}).
			Obj()
	}
	withTrainerClaims := func(claims ...trainer.TrainerResourceClaim) *trainer.TrainJob {
		return testingutil.MakeTrainJobWrapper("default", "test").
			RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
			Trainer(testingutil.MakeTrainJobTrainerWrapper().ResourceClaimsPerNode(claims...).Obj()).
			Obj()
	}
	gpu := trainer.TrainerResourceClaim{Name: "gpu", ResourceClaimTemplateName: "gpu-template"}
	cpu := trainer.TrainerResourceClaim{Name: "cpu", ResourceClaimTemplateName: "cpu-template"}
	noPatch := testingutil.MakeTrainJobWrapper("default", "test").
		RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
		Obj()

	cases := map[string]struct {
		oldObj    *trainer.TrainJob
		newObj    *trainer.TrainJob
		wantError field.ErrorList
	}{
		"trainer claims added": {
			oldObj: noPatch,
			newObj: withTrainerClaims(gpu),
			wantError: field.ErrorList{
				field.Forbidden(field.NewPath("spec", "trainer", "resourceClaimsPerNode"), ""),
			},
		},
		"trainer claims unchanged but listed in a different order": {
			oldObj: withTrainerClaims(gpu, cpu),
			newObj: withTrainerClaims(cpu, gpu),
		},
		"pod resource claims unchanged but listed in a different order": {
			oldObj: withPatch(&trainer.PodSpecPatch{ResourceClaims: []corev1.PodResourceClaim{{Name: "gpu"}, {Name: "cpu"}}}),
			newObj: withPatch(&trainer.PodSpecPatch{ResourceClaims: []corev1.PodResourceClaim{{Name: "cpu"}, {Name: "gpu"}}}),
		},
		"pod resource claim changed": {
			oldObj: withPatch(&trainer.PodSpecPatch{ResourceClaims: []corev1.PodResourceClaim{{Name: "gpu"}}}),
			newObj: withPatch(&trainer.PodSpecPatch{ResourceClaims: []corev1.PodResourceClaim{{Name: "gpu"}, {Name: "extra-gpu"}}}),
			wantError: field.ErrorList{
				field.Forbidden(podSpecPath.Child("resourceClaims"), ""),
			},
		},
		"init container claim added": {
			oldObj: withPatch(&trainer.PodSpecPatch{}),
			newObj: withPatch(&trainer.PodSpecPatch{InitContainers: []trainer.ContainerPatch{{
				Name:      "init",
				Resources: &corev1.ResourceRequirements{Claims: []corev1.ResourceClaim{{Name: "gpu"}}},
			}}}),
			wantError: field.ErrorList{
				field.Forbidden(podSpecPath.Child("initContainers").Index(0).Child("resources", "claims"), ""),
			},
		},
		"container claims unchanged": {
			oldObj: withPatch(&trainer.PodSpecPatch{Containers: []trainer.ContainerPatch{{
				Name:      "node",
				Resources: &corev1.ResourceRequirements{Claims: []corev1.ResourceClaim{{Name: "gpu"}}},
			}}}),
			newObj: withPatch(&trainer.PodSpecPatch{Containers: []trainer.ContainerPatch{{
				Name:      "node",
				Resources: &corev1.ResourceRequirements{Claims: []corev1.ResourceClaim{{Name: "gpu"}}},
			}}}),
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			errs := addedOrModifiedDRAFieldPaths(tc.oldObj, tc.newObj)
			if diff := cmp.Diff(tc.wantError.ToAggregate(), errs.ToAggregate(), cmpopts.IgnoreFields(field.Error{}, "Detail")); len(diff) != 0 {
				t.Errorf("unexpected errors (-want,+got):\n%s", diff)
			}
		})
	}
}

func TestAddedOrModifiedContainerDRAErrors(t *testing.T) {
	fldPath := field.NewPath("containers")
	container := func(name string, claims ...string) trainer.ContainerPatch {
		c := trainer.ContainerPatch{Name: name}
		if len(claims) > 0 {
			c.Resources = &corev1.ResourceRequirements{}
			for _, claim := range claims {
				c.Resources.Claims = append(c.Resources.Claims, corev1.ResourceClaim{Name: claim})
			}
		}
		return c
	}

	cases := map[string]struct {
		oldContainers []trainer.ContainerPatch
		newContainers []trainer.ContainerPatch
		wantError     field.ErrorList
	}{
		"claim added to an existing container": {
			oldContainers: []trainer.ContainerPatch{container("node")},
			newContainers: []trainer.ContainerPatch{container("node", "gpu")},
			wantError: field.ErrorList{
				field.Forbidden(fldPath.Index(0).Child("resources", "claims"), ""),
			},
		},
		"claim changed on an existing container": {
			oldContainers: []trainer.ContainerPatch{container("node", "gpu")},
			newContainers: []trainer.ContainerPatch{container("node", "other-gpu")},
			wantError: field.ErrorList{
				field.Forbidden(fldPath.Index(0).Child("resources", "claims"), ""),
			},
		},
		"unchanged claims matched by name after containers are reordered": {
			oldContainers: []trainer.ContainerPatch{container("sidecar"), container("node", "gpu")},
			newContainers: []trainer.ContainerPatch{container("node", "gpu"), container("sidecar")},
		},
		"unchanged claims listed in a different order": {
			oldContainers: []trainer.ContainerPatch{container("node", "gpu", "cpu")},
			newContainers: []trainer.ContainerPatch{container("node", "cpu", "gpu")},
		},
		"new container without claims": {
			oldContainers: nil,
			newContainers: []trainer.ContainerPatch{container("sidecar")},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			errs := addedOrModifiedContainerDRAErrors(tc.oldContainers, tc.newContainers, fldPath)
			if diff := cmp.Diff(tc.wantError.ToAggregate(), errs.ToAggregate(), cmpopts.IgnoreFields(field.Error{}, "Detail")); len(diff) != 0 {
				t.Errorf("unexpected errors (-want,+got):\n%s", diff)
			}
		})
	}
}

func TestSameNamedClaims(t *testing.T) {
	trainerClaim := func(name, template string) trainer.TrainerResourceClaim {
		return trainer.TrainerResourceClaim{Name: name, ResourceClaimTemplateName: template}
	}
	t.Run("trainer claims", func(t *testing.T) {
		name := func(c trainer.TrainerResourceClaim) string { return c.Name }
		cases := map[string]struct {
			oldClaims []trainer.TrainerResourceClaim
			newClaims []trainer.TrainerResourceClaim
			want      bool
		}{
			"same claims in a different order": {
				oldClaims: []trainer.TrainerResourceClaim{trainerClaim("gpu", "gpu-template"), trainerClaim("cpu", "cpu-template")},
				newClaims: []trainer.TrainerResourceClaim{trainerClaim("cpu", "cpu-template"), trainerClaim("gpu", "gpu-template")},
				want:      true,
			},
			"same name with a different template": {
				oldClaims: []trainer.TrainerResourceClaim{trainerClaim("gpu", "gpu-template")},
				newClaims: []trainer.TrainerResourceClaim{trainerClaim("gpu", "other-template")},
			},
			"same length with a different name": {
				oldClaims: []trainer.TrainerResourceClaim{trainerClaim("gpu", "gpu-template")},
				newClaims: []trainer.TrainerResourceClaim{trainerClaim("other-gpu", "gpu-template")},
			},
			"different length": {
				oldClaims: []trainer.TrainerResourceClaim{trainerClaim("gpu", "gpu-template")},
				newClaims: []trainer.TrainerResourceClaim{trainerClaim("gpu", "gpu-template"), trainerClaim("cpu", "cpu-template")},
			},
		}
		for name_, tc := range cases {
			t.Run(name_, func(t *testing.T) {
				if got := sameNamedClaims(tc.oldClaims, tc.newClaims, name); got != tc.want {
					t.Errorf("sameNamedClaims() = %v, want %v", got, tc.want)
				}
			})
		}
	})

	t.Run("pod resource claims", func(t *testing.T) {
		name := func(c corev1.PodResourceClaim) string { return c.Name }
		oldClaims := []corev1.PodResourceClaim{{Name: "gpu", ResourceClaimName: ptr.To("claim-a")}}
		if !sameNamedClaims(oldClaims, []corev1.PodResourceClaim{{Name: "gpu", ResourceClaimName: ptr.To("claim-a")}}, name) {
			t.Error("sameNamedClaims() = false for identical pod claims")
		}
		if sameNamedClaims(oldClaims, []corev1.PodResourceClaim{{Name: "gpu", ResourceClaimName: ptr.To("claim-b")}}, name) {
			t.Error("sameNamedClaims() = true after the claim source changed")
		}
	})

	t.Run("container resource claims", func(t *testing.T) {
		name := func(c corev1.ResourceClaim) string { return c.Name }
		oldClaims := []corev1.ResourceClaim{{Name: "gpu", Request: "whole"}}
		if !sameNamedClaims(oldClaims, []corev1.ResourceClaim{{Name: "gpu", Request: "whole"}}, name) {
			t.Error("sameNamedClaims() = false for identical container claims")
		}
		if sameNamedClaims(oldClaims, []corev1.ResourceClaim{{Name: "gpu", Request: "share"}}, name) {
			t.Error("sameNamedClaims() = true after the request changed")
		}
	})
}
