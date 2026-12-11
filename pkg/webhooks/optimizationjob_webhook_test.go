/*
Copyright The Kubeflow Authors.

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
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	"k8s.io/klog/v2/ktesting"
	"k8s.io/utils/ptr"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	"github.com/kubeflow/trainer/v2/pkg/features"
	runtimecore "github.com/kubeflow/trainer/v2/pkg/runtime/core"
	testingutil "github.com/kubeflow/trainer/v2/pkg/util/testing"
)

func TestValidateCreateOptimizationJob(t *testing.T) {
	// draTemplate is valid while the DRA feature gate is enabled, so the gate cases differ only in the gate.
	draRuntime := testingutil.MakeClusterTrainingRuntimeWrapper("runtime").
		RuntimeSpec(trainer.TrainingRuntimeSpec{
			Template: trainer.JobSetTemplateSpec{
				Spec: testingutil.MakeJobSetWrapper("", "").Obj().Spec,
			},
		}).Obj()
	draTemplate := trainer.TrainJobTemplateSpec{
		Spec: trainer.TrainJobSpec{
			RuntimeRef: trainer.RuntimeRef{
				APIGroup: ptr.To(trainer.SchemeGroupVersion.Group),
				Kind:     ptr.To(trainer.ClusterTrainingRuntimeKind),
				Name:     "runtime",
			},
			Trainer: testingutil.MakeTrainJobTrainerWrapper().
				ResourceClaimsPerNode(trainer.TrainerResourceClaim{Name: "gpu", ResourceClaimTemplateName: "gpu-template"}).
				Obj(),
			RuntimePatches: []trainer.RuntimePatch{{
				Manager: "acme.io/manager",
				TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
					Template: &trainer.JobSetTemplatePatch{
						Spec: &trainer.JobSetSpecPatch{
							ReplicatedJobs: []trainer.ReplicatedJobPatch{{
								Name: constants.Node,
								Template: &trainer.JobTemplatePatch{
									Spec: &trainer.JobSpecPatch{
										Template: &trainer.PodTemplatePatch{
											Spec: &trainer.PodSpecPatch{
												ResourceClaims: []corev1.PodResourceClaim{{Name: "nic", ResourceClaimTemplateName: ptr.To("nic-template")}},
												Containers: []trainer.ContainerPatch{{
													Name: constants.Node,
													Resources: &corev1.ResourceRequirements{
														Claims: []corev1.ResourceClaim{{Name: "nic"}},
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
			}},
		},
	}
	cases := map[string]struct {
		featureGates           featuregatetesting.FeatureOverrides
		clusterTrainingRuntime *trainer.ClusterTrainingRuntime
		trainingRuntime        *trainer.TrainingRuntime
		optimizationJob        *trainer.OptimizationJob
		wantError              field.ErrorList
	}{
		"OptimizationJob feature gate is disabled": {
			featureGates: featuregatetesting.FeatureOverrides{features.OptimizationJob: false},
			wantError: field.ErrorList{
				field.Forbidden(field.NewPath("spec"), ""),
			},
		},
		"OptimizationJob with name within limit for ClusterTrainingRuntime passes": {
			featureGates: featuregatetesting.FeatureOverrides{features.TrainJobStatus: true, features.OptimizationJob: true},
			clusterTrainingRuntime: testingutil.MakeClusterTrainingRuntimeWrapper("runtime").
				RuntimeSpec(trainer.TrainingRuntimeSpec{
					Template: trainer.JobSetTemplateSpec{
						Spec: testingutil.MakeJobSetWrapper("", "").Obj().Spec,
					},
				}).Obj(),
			optimizationJob: testingutil.MakeOptimizationJobWrapper("default", strings.Repeat("a", 27)).
				TrainJobTemplate(trainer.TrainJobTemplateSpec{
					Spec: trainer.TrainJobSpec{
						RuntimeRef: trainer.RuntimeRef{
							APIGroup: ptr.To(trainer.SchemeGroupVersion.Group),
							Kind:     ptr.To(trainer.ClusterTrainingRuntimeKind),
							Name:     "runtime",
						},
					},
				}).
				Obj(),
		},
		"OptimizationJob with name within limit for namespaced TrainingRuntime passes": {
			featureGates: featuregatetesting.FeatureOverrides{features.TrainJobStatus: true, features.OptimizationJob: true},
			trainingRuntime: testingutil.MakeTrainingRuntimeWrapper("default", "runtime").
				RuntimeSpec(trainer.TrainingRuntimeSpec{
					Template: trainer.JobSetTemplateSpec{
						Spec: testingutil.MakeJobSetWrapper("", "").Obj().Spec,
					},
				}).Obj(),
			optimizationJob: testingutil.MakeOptimizationJobWrapper("default", strings.Repeat("a", 27)).
				TrainJobTemplate(trainer.TrainJobTemplateSpec{
					Spec: trainer.TrainJobSpec{
						RuntimeRef: trainer.RuntimeRef{
							APIGroup: ptr.To(trainer.SchemeGroupVersion.Group),
							Kind:     ptr.To(trainer.TrainingRuntimeKind),
							Name:     "runtime",
						},
					},
				}).
				Obj(),
		},
		"OptimizationJob with name exceeding limit for runtime fails": {
			featureGates: featuregatetesting.FeatureOverrides{features.TrainJobStatus: true, features.OptimizationJob: true},
			clusterTrainingRuntime: testingutil.MakeClusterTrainingRuntimeWrapper("runtime").
				RuntimeSpec(trainer.TrainingRuntimeSpec{
					Template: trainer.JobSetTemplateSpec{
						Spec: testingutil.MakeJobSetWrapper("", "").Obj().Spec,
					},
				}).Obj(),
			optimizationJob: testingutil.MakeOptimizationJobWrapper("default", strings.Repeat("a", 28)).
				TrainJobTemplate(trainer.TrainJobTemplateSpec{
					Spec: trainer.TrainJobSpec{
						RuntimeRef: trainer.RuntimeRef{
							APIGroup: ptr.To(trainer.SchemeGroupVersion.Group),
							Kind:     ptr.To(trainer.ClusterTrainingRuntimeKind),
							Name:     "runtime",
						},
					},
				}).
				Obj(),
			wantError: field.ErrorList{
				field.Invalid(field.NewPath("metadata", "name"), strings.Repeat("a", 28), ""),
			},
		},
		"OptimizationJob with numNodes override producing 2-digit index reduces allowed name length": {
			featureGates: featuregatetesting.FeatureOverrides{features.TrainJobStatus: true, features.OptimizationJob: true},
			clusterTrainingRuntime: testingutil.MakeClusterTrainingRuntimeWrapper("runtime").
				RuntimeSpec(trainer.TrainingRuntimeSpec{
					Template: trainer.JobSetTemplateSpec{
						Spec: testingutil.MakeJobSetWrapper("", "").Obj().Spec,
					},
				}).Obj(),
			// dataset-initializer has max TrainJob length 33, but with numNodes 11 on trainer,
			// node has completions 11, giving max TrainJob length 47. dataset-initializer (33) remains limiting.
			// 27 chars (27 + 6 = 33) passes; 28 chars (28 + 6 = 34) fails.
			optimizationJob: testingutil.MakeOptimizationJobWrapper("default", strings.Repeat("a", 28)).
				TrainJobTemplate(trainer.TrainJobTemplateSpec{
					Spec: trainer.TrainJobSpec{
						RuntimeRef: trainer.RuntimeRef{
							APIGroup: ptr.To(trainer.SchemeGroupVersion.Group),
							Kind:     ptr.To(trainer.ClusterTrainingRuntimeKind),
							Name:     "runtime",
						},
						Trainer: &trainer.Trainer{
							NumNodes: ptr.To[int32](11),
						},
					},
				}).
				Obj(),
			wantError: field.ErrorList{
				field.Invalid(field.NewPath("metadata", "name"), strings.Repeat("a", 28), ""),
			},
		},
		"OptimizationJob referencing missing runtime returns invalid error": {
			featureGates: featuregatetesting.FeatureOverrides{features.TrainJobStatus: true, features.OptimizationJob: true},
			optimizationJob: testingutil.MakeOptimizationJobWrapper("default", "valid-name").
				TrainJobTemplate(trainer.TrainJobTemplateSpec{
					Spec: trainer.TrainJobSpec{
						RuntimeRef: trainer.RuntimeRef{
							APIGroup: ptr.To(trainer.SchemeGroupVersion.Group),
							Kind:     ptr.To(trainer.ClusterTrainingRuntimeKind),
							Name:     "missing-runtime",
						},
					},
				}).
				Obj(),
			wantError: field.ErrorList{
				field.Invalid(field.NewPath("spec", "trainJobTemplate", "spec", "runtimeRef"), "", ""),
			},
		},
		"OptimizationJob with DRA fields in trainJobTemplate fails while the DRA feature gate is disabled": {
			featureGates: featuregatetesting.FeatureOverrides{
				features.TrainJobStatus:                    true,
				features.OptimizationJob:                   true,
				features.TrainJobDynamicResourceAllocation: false,
			},
			clusterTrainingRuntime: draRuntime,
			optimizationJob: testingutil.MakeOptimizationJobWrapper("default", "valid-name").
				TrainJobTemplate(draTemplate).
				Obj(),
			wantError: field.ErrorList{
				field.Forbidden(field.NewPath("spec", "trainJobTemplate", "spec", "trainer", "resourceClaimsPerNode"), ""),
				field.Forbidden(field.NewPath("spec", "trainJobTemplate", "spec", "runtimePatches").Index(0).
					Child("trainingRuntimeSpec", "template", "spec", "replicatedJobs").Index(0).
					Child("template", "spec", "template", "spec", "resourceClaims"), ""),
				field.Forbidden(field.NewPath("spec", "trainJobTemplate", "spec", "runtimePatches").Index(0).
					Child("trainingRuntimeSpec", "template", "spec", "replicatedJobs").Index(0).
					Child("template", "spec", "template", "spec", "containers").Index(0).
					Child("resources", "claims"), "")},
		},
		"OptimizationJob with DRA fields in trainJobTemplate passes while the DRA feature gate is enabled": {
			featureGates: featuregatetesting.FeatureOverrides{
				features.TrainJobStatus:                    true,
				features.OptimizationJob:                   true,
				features.TrainJobDynamicResourceAllocation: true,
			},
			clusterTrainingRuntime: draRuntime,
			optimizationJob: testingutil.MakeOptimizationJobWrapper("default", "valid-name").
				TrainJobTemplate(draTemplate).
				Obj(),
		},
		"OptimizationJob referencing an unsupported runtime kind returns invalid error": {
			featureGates: featuregatetesting.FeatureOverrides{features.TrainJobStatus: true, features.OptimizationJob: true},
			optimizationJob: testingutil.MakeOptimizationJobWrapper("default", "valid-name").
				TrainJobTemplate(trainer.TrainJobTemplateSpec{
					Spec: trainer.TrainJobSpec{
						RuntimeRef: trainer.RuntimeRef{
							APIGroup: ptr.To(trainer.SchemeGroupVersion.Group),
							Kind:     ptr.To("UnsupportedRuntime"),
							Name:     "runtime",
						},
					},
				}).
				Obj(),
			wantError: field.ErrorList{
				field.Invalid(field.NewPath("spec", "trainJobTemplate", "spec", "runtimeRef"), "", ""),
			},
		},
		"OptimizationJob with name exceeding 63 characters fails": {
			featureGates: featuregatetesting.FeatureOverrides{features.TrainJobStatus: true, features.OptimizationJob: true},
			optimizationJob: testingutil.MakeOptimizationJobWrapper("default", strings.Repeat("a", 64)).
				Obj(),
			wantError: field.ErrorList{
				field.Invalid(field.NewPath("metadata", "name"), strings.Repeat("a", 64),
					"must be no more than 63 characters"),
			},
		},
		"OptimizationJob with reserved env var prefix in trainJobTemplate trainer env fails": {
			featureGates: featuregatetesting.FeatureOverrides{features.TrainJobStatus: true, features.OptimizationJob: true},
			clusterTrainingRuntime: testingutil.MakeClusterTrainingRuntimeWrapper("runtime").
				RuntimeSpec(trainer.TrainingRuntimeSpec{
					Template: trainer.JobSetTemplateSpec{
						Spec: testingutil.MakeJobSetWrapper("", "").Obj().Spec,
					},
				}).Obj(),
			optimizationJob: testingutil.MakeOptimizationJobWrapper("default", "valid-name").
				TrainJobTemplate(trainer.TrainJobTemplateSpec{
					Spec: trainer.TrainJobSpec{
						RuntimeRef: trainer.RuntimeRef{
							APIGroup: ptr.To(trainer.SchemeGroupVersion.Group),
							Kind:     ptr.To(trainer.ClusterTrainingRuntimeKind),
							Name:     "runtime",
						},
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: constants.EnvVarPrefix + "lr", Value: "0.001"},
								{Name: "OTHER_ENV", Value: "foo"},
							},
						},
					},
				}).
				Obj(),
			wantError: field.ErrorList{
				field.Forbidden(
					field.NewPath("spec", "trainJobTemplate", "spec", "trainer", "env").Index(0).Child("name"),
					"",
				),
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			featuregatetesting.SetFeatureGatesDuringTest(t, utilfeature.DefaultFeatureGate, tc.featureGates)
			_, ctx := ktesting.NewTestContext(t)

			clientBuilder := testingutil.NewClientBuilder()
			if tc.clusterTrainingRuntime != nil {
				clientBuilder = clientBuilder.WithObjects(tc.clusterTrainingRuntime)
			}
			if tc.trainingRuntime != nil {
				clientBuilder = clientBuilder.WithObjects(tc.trainingRuntime)
			}

			runtimes, err := runtimecore.New(ctx, clientBuilder.Build(), testingutil.AsIndex(clientBuilder), nil)
			if err != nil {
				t.Fatal(err)
			}

			validator := &OptimizationJobValidator{runtimes: runtimes}
			optimizationJob := tc.optimizationJob
			if optimizationJob == nil {
				optimizationJob = testingutil.MakeOptimizationJobWrapper("default", "test").Obj()
			}
			_, err = validator.ValidateCreate(ctx, optimizationJob)
			if diff := cmp.Diff(tc.wantError.ToAggregate(), err, cmpopts.IgnoreFields(field.Error{}, "Detail", "BadValue")); len(diff) != 0 {
				t.Errorf("Unexpected error from ValidateCreate (-want, +got): %s", diff)
			}
		})
	}
}

func TestValidateUpdateOptimizationJob(t *testing.T) {
	cases := map[string]struct {
		oldObj    *trainer.OptimizationJob
		newObj    *trainer.OptimizationJob
		wantError field.ErrorList
	}{
		"OptimizationJob update with reserved env var prefix in trainJobTemplate trainer env fails": {
			oldObj: testingutil.MakeOptimizationJobWrapper("default", "valid-name").Obj(),
			newObj: testingutil.MakeOptimizationJobWrapper("default", "valid-name").
				TrainJobTemplate(trainer.TrainJobTemplateSpec{
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: constants.EnvVarPrefix + "lr", Value: "0.001"},
							},
						},
					},
				}).
				Obj(),
			wantError: field.ErrorList{
				field.Forbidden(
					field.NewPath("spec", "trainJobTemplate", "spec", "trainer", "env").Index(0).Child("name"),
					"",
				),
			},
		},
		"OptimizationJob update modifying pre-existing reserved env var fails": {
			oldObj: testingutil.MakeOptimizationJobWrapper("default", "valid-name").
				TrainJobTemplate(trainer.TrainJobTemplateSpec{
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: constants.EnvVarPrefix + "lr", Value: "0.001"},
							},
						},
					},
				}).
				Obj(),
			newObj: testingutil.MakeOptimizationJobWrapper("default", "valid-name").
				TrainJobTemplate(trainer.TrainJobTemplateSpec{
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: constants.EnvVarPrefix + "lr", Value: "0.002"},
							},
						},
					},
				}).
				Obj(),
			wantError: field.ErrorList{
				field.Forbidden(
					field.NewPath("spec", "trainJobTemplate", "spec", "trainer", "env").Index(0).Child("name"),
					"",
				),
			},
		},
		"OptimizationJob update preserving unchanged pre-existing reserved env var passes": {
			oldObj: testingutil.MakeOptimizationJobWrapper("default", "valid-name").
				TrainJobTemplate(trainer.TrainJobTemplateSpec{
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: constants.EnvVarPrefix + "lr", Value: "0.001"},
							},
						},
					},
				}).
				Obj(),
			newObj: func() *trainer.OptimizationJob {
				job := testingutil.MakeOptimizationJobWrapper("default", "valid-name").
					TrainJobTemplate(trainer.TrainJobTemplateSpec{
						Spec: trainer.TrainJobSpec{
							Trainer: &trainer.Trainer{
								Env: []corev1.EnvVar{
									{Name: constants.EnvVarPrefix + "lr", Value: "0.001"},
								},
							},
						},
					}).
					Obj()
				job.Labels = map[string]string{"updated-label": "true"}
				return job
			}(),
		},
		"OptimizationJob update removing pre-existing reserved env var passes": {
			oldObj: testingutil.MakeOptimizationJobWrapper("default", "valid-name").
				TrainJobTemplate(trainer.TrainJobTemplateSpec{
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: constants.EnvVarPrefix + "lr", Value: "0.001"},
							},
						},
					},
				}).
				Obj(),
			newObj: testingutil.MakeOptimizationJobWrapper("default", "valid-name").
				TrainJobTemplate(trainer.TrainJobTemplateSpec{
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{},
						},
					},
				}).
				Obj(),
		},
		"OptimizationJob update changing ValueFrom on pre-existing reserved env var fails": {
			oldObj: testingutil.MakeOptimizationJobWrapper("default", "valid-name").
				TrainJobTemplate(trainer.TrainJobTemplateSpec{
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: constants.EnvVarPrefix + "lr", Value: "0.001"},
							},
						},
					},
				}).
				Obj(),
			newObj: testingutil.MakeOptimizationJobWrapper("default", "valid-name").
				TrainJobTemplate(trainer.TrainJobTemplateSpec{
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{
									Name: constants.EnvVarPrefix + "lr",
									ValueFrom: &corev1.EnvVarSource{
										ConfigMapKeyRef: &corev1.ConfigMapKeySelector{
											LocalObjectReference: corev1.LocalObjectReference{Name: "cm"},
											Key:                  "lr",
										},
									},
								},
							},
						},
					},
				}).
				Obj(),
			wantError: field.ErrorList{
				field.Forbidden(
					field.NewPath("spec", "trainJobTemplate", "spec", "trainer", "env").Index(0).Child("name"),
					"",
				),
			},
		},
		"OptimizationJob update with trainer nil in new object passes": {
			oldObj: testingutil.MakeOptimizationJobWrapper("default", "valid-name").
				TrainJobTemplate(trainer.TrainJobTemplateSpec{
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: constants.EnvVarPrefix + "lr", Value: "0.001"},
							},
						},
					},
				}).
				Obj(),
			newObj: testingutil.MakeOptimizationJobWrapper("default", "valid-name").
				TrainJobTemplate(trainer.TrainJobTemplateSpec{
					Spec: trainer.TrainJobSpec{
						Trainer: nil,
					},
				}).
				Obj(),
		},
		"OptimizationJob update with valid trainer env passes": {
			oldObj: testingutil.MakeOptimizationJobWrapper("default", "valid-name").Obj(),
			newObj: testingutil.MakeOptimizationJobWrapper("default", "valid-name").
				TrainJobTemplate(trainer.TrainJobTemplateSpec{
					Spec: trainer.TrainJobSpec{
						Trainer: &trainer.Trainer{
							Env: []corev1.EnvVar{
								{Name: "CUSTOM_ENV", Value: "0.001"},
							},
						},
					},
				}).
				Obj(),
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			validator := &OptimizationJobValidator{}
			_, err := validator.ValidateUpdate(ctx, tc.oldObj, tc.newObj)
			if diff := cmp.Diff(tc.wantError.ToAggregate(), err, cmpopts.IgnoreFields(field.Error{}, "Detail", "BadValue")); len(diff) != 0 {
				t.Errorf("Unexpected error from ValidateUpdate (-want, +got): %s", diff)
			}
		})
	}
}
