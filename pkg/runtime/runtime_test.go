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

package runtime

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/validation"
	batchv1ac "k8s.io/client-go/applyconfigurations/batch/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	"k8s.io/utils/ptr"
	jobsetv1alpha2 "sigs.k8s.io/jobset/api/jobset/v1alpha2"
	jobsetv1alpha2ac "sigs.k8s.io/jobset/client-go/applyconfiguration/jobset/v1alpha2"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	jobsetplgconsts "github.com/kubeflow/trainer/v2/pkg/runtime/framework/plugins/jobset/constants"
)

func TestNewInfo(t *testing.T) {
	cases := map[string]struct {
		infoOpts []InfoOption
		wantInfo *Info
	}{
		"all arguments are specified": {
			infoOpts: []InfoOption{
				WithLabels(map[string]string{
					"labelKey": "labelValue",
				}),
				WithAnnotations(map[string]string{
					"annotationKey": "annotationValue",
				}),
				WithPodSet(constants.DatasetInitializer, ptr.To(constants.DatasetInitializer), 1, corev1.PodSpec{
					Containers: []corev1.Container{{
						Name: constants.DatasetInitializer,
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("10"),
							},
						},
					}},
					InitContainers: []corev1.Container{{
						Name:          "setup-initializer",
						RestartPolicy: ptr.To(corev1.ContainerRestartPolicyAlways),
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("5"),
							},
						},
					}},
				}, corev1ac.PodSpec().
					WithContainers(
						corev1ac.Container().
							WithName(constants.DatasetInitializer).
							WithResources(corev1ac.ResourceRequirements().
								WithRequests(corev1.ResourceList{
									corev1.ResourceCPU: resource.MustParse("10"),
								})),
					).
					WithInitContainers(
						corev1ac.Container().
							WithName("setup-initializer").
							WithRestartPolicy(corev1.ContainerRestartPolicyAlways).
							WithResources(corev1ac.ResourceRequirements().
								WithRequests(corev1.ResourceList{
									corev1.ResourceCPU: resource.MustParse("5"),
								})),
					),
				),
				WithPodSet(constants.ModelInitializer, ptr.To(constants.ModelInitializer), 1, corev1.PodSpec{
					Containers: []corev1.Container{{
						Name: constants.ModelInitializer,
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("10"),
							},
						},
					}},
					InitContainers: []corev1.Container{{
						Name:          "setup-initializer",
						RestartPolicy: ptr.To(corev1.ContainerRestartPolicyAlways),
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("5"),
							},
						},
					}},
				}, corev1ac.PodSpec().
					WithContainers(
						corev1ac.Container().
							WithName(constants.ModelInitializer).
							WithResources(corev1ac.ResourceRequirements().
								WithRequests(corev1.ResourceList{
									corev1.ResourceCPU: resource.MustParse("10"),
								})),
					).
					WithInitContainers(
						corev1ac.Container().
							WithName("setup-initializer").
							WithRestartPolicy(corev1.ContainerRestartPolicyAlways).
							WithResources(corev1ac.ResourceRequirements().
								WithRequests(corev1.ResourceList{
									corev1.ResourceCPU: resource.MustParse("5"),
								})),
					),
				),
				WithPodSet(constants.Node, ptr.To(constants.AncestorTrainer), 10, corev1.PodSpec{
					Containers: []corev1.Container{{
						Name: constants.Node,
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("15"),
							},
						},
					}},
					InitContainers: []corev1.Container{{
						Name:          "preparation",
						RestartPolicy: ptr.To(corev1.ContainerRestartPolicyAlways),
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("25"),
							},
						},
					}},
				}, corev1ac.PodSpec().
					WithContainers(
						corev1ac.Container().
							WithName(constants.Node).
							WithResources(corev1ac.ResourceRequirements().
								WithRequests(corev1.ResourceList{
									corev1.ResourceCPU: resource.MustParse("25"),
								})).
							WithEnv(
								corev1ac.EnvVar().WithName("TEST").WithValue("TEST"),
							).
							WithPorts(corev1ac.ContainerPort().
								WithName("http").
								WithProtocol(corev1.ProtocolTCP).
								WithContainerPort(8080),
							).
							WithVolumeMounts(
								corev1ac.VolumeMount().
									WithName("TEST").
									WithMountPath("/var").
									WithReadOnly(true),
							),
					).
					WithInitContainers(corev1ac.Container().
						WithName("preparation").
						WithResources(corev1ac.ResourceRequirements().
							WithRequests(corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("15"),
							})).
						WithRestartPolicy(corev1.ContainerRestartPolicyAlways),
					)),
				WithTemplateSpecObjApply(
					jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.DatasetInitializer).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(nil).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithLabels(nil).
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().
														WithName(constants.DatasetInitializer).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.DatasetMountPath),
														).
														WithResources(corev1ac.ResourceRequirements()),
												).
												WithVolumes(corev1ac.Volume().
													WithName(jobsetplgconsts.VolumeNameInitializer).
													WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
														WithClaimName(jobsetplgconsts.VolumeNameInitializer),
													),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.ModelInitializer).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(nil).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithLabels(nil).
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().
														WithName(constants.ModelInitializer).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.ModelMountPath),
														).
														WithResources(corev1ac.ResourceRequirements()),
												).
												WithVolumes(corev1ac.Volume().
													WithName(jobsetplgconsts.VolumeNameInitializer).
													WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
														WithClaimName(jobsetplgconsts.VolumeNameInitializer),
													),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(nil).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithLabels(nil).
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().
														WithName(constants.Node).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.DatasetMountPath),
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.ModelMountPath),
														).
														WithResources(corev1ac.ResourceRequirements()),
												).
												WithVolumes(corev1ac.Volume().
													WithName(jobsetplgconsts.VolumeNameInitializer).
													WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
														WithClaimName(jobsetplgconsts.VolumeNameInitializer),
													),
												),
											),
										),
									),
								),
						),
				),
			},
			wantInfo: &Info{
				Labels: map[string]string{
					"labelKey": "labelValue",
				},
				Annotations: map[string]string{
					"annotationKey": "annotationValue",
				},
				Scheduler: &Scheduler{PodLabels: make(map[string]string)},
				TemplateSpec: TemplateSpec{
					PodSets: []PodSet{
						{
							Name:     constants.DatasetInitializer,
							Ancestor: ptr.To(constants.DatasetInitializer),
							Count:    ptr.To[int32](1),
							InitContainers: []Container{{
								Name: "setup-initializer",
							}},
							Containers: []Container{{
								Name: constants.DatasetInitializer,
							}},
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("15"),
							},
						},
						{
							Name:     constants.ModelInitializer,
							Ancestor: ptr.To(constants.ModelInitializer),
							Count:    ptr.To[int32](1),
							InitContainers: []Container{{
								Name: "setup-initializer",
							}},
							Containers: []Container{{
								Name: constants.ModelInitializer,
							}},
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("15"),
							},
						},
						{
							Name:     constants.Node,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](10),
							Containers: []Container{{
								Name: constants.Node,
								Env: []corev1ac.EnvVarApplyConfiguration{{
									Name:  ptr.To("TEST"),
									Value: ptr.To("TEST"),
								}},
								Ports: []corev1ac.ContainerPortApplyConfiguration{{
									Name:          ptr.To("http"),
									Protocol:      ptr.To(corev1.ProtocolTCP),
									ContainerPort: ptr.To[int32](8080),
								}},
								VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{{
									Name:      ptr.To("TEST"),
									ReadOnly:  ptr.To(true),
									MountPath: ptr.To("/var"),
								}},
							}},
							InitContainers: []Container{{
								Name: "preparation",
							}},
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("40"),
							},
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.DatasetInitializer).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(nil).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithLabels(nil).
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().
														WithName(constants.DatasetInitializer).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.DatasetMountPath),
														).
														WithResources(corev1ac.ResourceRequirements()),
												).
												WithVolumes(corev1ac.Volume().
													WithName(jobsetplgconsts.VolumeNameInitializer).
													WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
														WithClaimName(jobsetplgconsts.VolumeNameInitializer),
													),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.ModelInitializer).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(nil).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithLabels(nil).
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().
														WithName(constants.ModelInitializer).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.ModelMountPath),
														).
														WithResources(corev1ac.ResourceRequirements()),
												).
												WithVolumes(corev1ac.Volume().
													WithName(jobsetplgconsts.VolumeNameInitializer).
													WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
														WithClaimName(jobsetplgconsts.VolumeNameInitializer),
													),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(nil).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithLabels(nil).
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().
														WithName(constants.Node).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.DatasetMountPath),
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.ModelMountPath),
														).
														WithResources(corev1ac.ResourceRequirements()),
												).
												WithVolumes(corev1ac.Volume().
													WithName(jobsetplgconsts.VolumeNameInitializer).
													WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
														WithClaimName(jobsetplgconsts.VolumeNameInitializer),
													),
												),
											),
										),
									),
								),
						),
				},
			},
		},
		"all arguments are not specified": {
			wantInfo: &Info{
				Labels:      make(map[string]string),
				Annotations: make(map[string]string),
				Scheduler:   &Scheduler{PodLabels: make(map[string]string)},
			},
		},
		"podSet carries the scheduling group and resource claims of the Pod template": {
			infoOpts: []InfoOption{
				WithPodSet(constants.Node, ptr.To(constants.AncestorTrainer), 1, corev1.PodSpec{
					Containers: []corev1.Container{{
						Name: constants.Node,
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")},
							Claims:   []corev1.ResourceClaim{{Name: "gpu"}},
						},
					}},
				}, corev1ac.PodSpec().
					WithSchedulingGroup(corev1ac.PodSchedulingGroup().WithPodGroupName("pod-group")).
					WithResourceClaims(corev1ac.PodResourceClaim().WithName("gpu").WithResourceClaimTemplateName("gpu-template")).
					WithContainers(corev1ac.Container().
						WithName(constants.Node).
						WithResources(corev1ac.ResourceRequirements().
							WithRequests(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")}).
							WithClaims(corev1ac.ResourceClaim().WithName("gpu")))),
				),
			},
			wantInfo: &Info{
				Labels:      make(map[string]string),
				Annotations: make(map[string]string),
				Scheduler:   &Scheduler{PodLabels: make(map[string]string)},
				TemplateSpec: TemplateSpec{
					PodSets: []PodSet{{
						Name:            constants.Node,
						Ancestor:        ptr.To(constants.AncestorTrainer),
						Count:           ptr.To[int32](1),
						SchedulingGroup: corev1ac.PodSchedulingGroup().WithPodGroupName("pod-group"),
						ResourceClaims: []corev1ac.PodResourceClaimApplyConfiguration{
							*corev1ac.PodResourceClaim().WithName("gpu").WithResourceClaimTemplateName("gpu-template"),
						},
						Containers: []Container{{
							Name: constants.Node,
							ResourceClaims: []corev1ac.ResourceClaimApplyConfiguration{
								*corev1ac.ResourceClaim().WithName("gpu"),
							},
						}},
						SinglePodRequests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")},
					}},
				},
			},
		},
		"scheduling is specified": {
			infoOpts: []InfoOption{
				WithScheduling(&trainer.TrainingRuntimeScheduling{
					ReplicatedJobs: []trainer.ReplicatedJobScheduling{{TargetReplicatedJobs: []string{constants.Node}}},
				}),
			},
			wantInfo: &Info{
				Labels:      make(map[string]string),
				Annotations: make(map[string]string),
				RuntimePolicy: RuntimePolicy{
					Scheduling: &trainer.TrainingRuntimeScheduling{
						ReplicatedJobs: []trainer.ReplicatedJobScheduling{{TargetReplicatedJobs: []string{constants.Node}}},
					},
				},
				Scheduler: &Scheduler{PodLabels: make(map[string]string)},
			},
		},
		"image and command are extracted from containers and init containers": {
			infoOpts: []InfoOption{
				WithPodSet(constants.Node, ptr.To(constants.AncestorTrainer), 2, corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:    constants.Node,
						Image:   "train:latest",
						Command: []string{"python", "train.py"},
					}},
					InitContainers: []corev1.Container{{
						Name:    "flux-installer",
						Image:   "flux:v1",
						Command: []string{"/bin/bash", "/etc/flux-config/init.sh"},
					}},
				}, corev1ac.PodSpec().
					WithContainers(
						corev1ac.Container().
							WithName(constants.Node).
							WithImage("train:latest").
							WithCommand("python", "train.py"),
					).
					WithInitContainers(
						corev1ac.Container().
							WithName("flux-installer").
							WithImage("flux:v1").
							WithCommand("/bin/bash", "/etc/flux-config/init.sh"),
					),
				),
			},
			wantInfo: &Info{
				Labels:      make(map[string]string),
				Annotations: make(map[string]string),
				Scheduler:   &Scheduler{PodLabels: make(map[string]string)},
				TemplateSpec: TemplateSpec{
					PodSets: []PodSet{
						{
							Name:     constants.Node,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](2),
							Containers: []Container{{
								Name:    constants.Node,
								Image:   "train:latest",
								Command: []string{"python", "train.py"},
							}},
							InitContainers: []Container{{
								Name:    "flux-installer",
								Image:   "flux:v1",
								Command: []string{"/bin/bash", "/etc/flux-config/init.sh"},
							}},
							SinglePodRequests: corev1.ResourceList{},
						},
					},
				},
			},
		},
	}
	cmpOpts := []cmp.Option{
		cmpopts.SortMaps(func(a, b string) bool { return a < b }),
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			info := NewInfo(tc.infoOpts...)
			if diff := cmp.Diff(tc.wantInfo, info, cmpOpts...); len(diff) != 0 {
				t.Errorf("Unexpected runtime.Info (-want,+got):\n%s", diff)
			}
		})
	}
}

func TestSetContainerImageFromTrainer(t *testing.T) {
	cases := map[string]struct {
		container     *Container
		jobTrainer    *trainer.Trainer
		wantContainer *Container
	}{
		"TrainJob image replaces the runtime image": {
			container:     &Container{Name: constants.Node, Image: "test:runtime"},
			jobTrainer:    &trainer.Trainer{Image: ptr.To("test:trainjob")},
			wantContainer: &Container{Name: constants.Node, Image: "test:trainjob"},
		},
		"TrainJob image is set when the runtime has no image": {
			container:     &Container{Name: constants.Node},
			jobTrainer:    &trainer.Trainer{Image: ptr.To("test:trainjob")},
			wantContainer: &Container{Name: constants.Node, Image: "test:trainjob"},
		},
		"runtime image is kept without a TrainJob image": {
			container:     &Container{Name: constants.Node, Image: "test:runtime"},
			jobTrainer:    &trainer.Trainer{},
			wantContainer: &Container{Name: constants.Node, Image: "test:runtime"},
		},
		"runtime image is kept without a TrainJob trainer": {
			container:     &Container{Name: constants.Node, Image: "test:runtime"},
			wantContainer: &Container{Name: constants.Node, Image: "test:runtime"},
		},
		"nil container is ignored": {
			jobTrainer: &trainer.Trainer{Image: ptr.To("test:trainjob")},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			SetContainerImageFromTrainer(tc.container, tc.jobTrainer)
			if diff := cmp.Diff(tc.wantContainer, tc.container); len(diff) != 0 {
				t.Errorf("Unexpected container (-want, +got): %s", diff)
			}
		})
	}
}

func TestFindContainerByPodSetAncestorContainerName(t *testing.T) {
	cases := map[string]struct {
		info          *Info
		psAncestor    string
		containerName string
		wantContainer *Container
	}{
		"podSet and container exist": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					PodSets: []PodSet{
						{
							Ancestor: ptr.To("alpha"),
							Containers: []Container{
								{
									Name: "one",
								},
								{
									Name: "two",
								},
							},
						},
						{
							Ancestor:   ptr.To("beta"),
							Containers: []Container{{Name: "one"}},
						},
					},
				},
			},
			psAncestor:    "alpha",
			containerName: "one",
			wantContainer: &Container{
				Name: "one",
			},
		},
		"podSet exists, but container does not exist": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					PodSets: []PodSet{{
						Ancestor:   ptr.To("alpha"),
						Containers: []Container{{Name: "one"}},
					}},
				},
			},
			psAncestor:    "alpha",
			containerName: "two",
			wantContainer: nil,
		},
		"podSet does not exist": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					PodSets: []PodSet{{
						Ancestor:   ptr.To("alpha"),
						Containers: []Container{{Name: "one"}},
					}},
				},
			},
			psAncestor:    "beta",
			containerName: "one",
			wantContainer: nil,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := tc.info.FindContainerByPodSetAncestorContainerName(tc.psAncestor, tc.containerName)
			if diff := cmp.Diff(tc.wantContainer, got); len(diff) != 0 {
				t.Errorf("Unexpected Container (-want,+got):\n%s", diff)
			}
		})
	}
}

func TestFindPodSetByName(t *testing.T) {
	cases := map[string]struct {
		info       *Info
		psName     string
		wantPodSet *PodSet
	}{
		"PodSet exists": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					PodSets: []PodSet{
						{
							Name: "alpha",
						},
						{
							Name: "beta",
						},
					},
				},
			},
			psName: "alpha",
			wantPodSet: &PodSet{
				Name: "alpha",
			},
		},
		"PodSet does not exist": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					PodSets: []PodSet{
						{
							Name: "alpha",
						},
					},
				},
			},
			psName:     "beta",
			wantPodSet: nil,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := tc.info.FindPodSetByName(tc.psName)
			if diff := cmp.Diff(tc.wantPodSet, got); len(diff) != 0 {
				t.Errorf("Unexpected PodSet (-want,+got):\n%s", diff)
			}
		})
	}
}

func TestTrainerReplicas(t *testing.T) {
	cases := map[string]struct {
		info         *Info
		wantReplicas int32
	}{
		"template spec is not JobSet": {
			info:         &Info{},
			wantReplicas: 1,
		},
		"trainer replicatedJob does not exist": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.DatasetInitializer).
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{constants.LabelTrainJobAncestor: constants.DatasetInitializer}),
								),
						),
				},
			},
			wantReplicas: 1,
		},
		"trainer replicatedJob without replicas": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{constants.LabelTrainJobAncestor: constants.AncestorTrainer}),
								),
						),
				},
			},
			wantReplicas: 1,
		},
		"trainer replicatedJob with multiple replicas": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.DatasetInitializer).
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{constants.LabelTrainJobAncestor: constants.DatasetInitializer}),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithReplicas(4).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{constants.LabelTrainJobAncestor: constants.AncestorTrainer}),
								),
						),
				},
			},
			wantReplicas: 4,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := TrainerReplicas(tc.info); got != tc.wantReplicas {
				t.Errorf("Unexpected trainer replicas, want: %d, got: %d", tc.wantReplicas, got)
			}
		})
	}
}

func TestReplicatedJobReplicas(t *testing.T) {
	cases := map[string]struct {
		info         *Info
		rJobName     string
		wantReplicas int32
	}{
		"template spec is not JobSet": {
			info:         &Info{},
			rJobName:     constants.Node,
			wantReplicas: 1,
		},
		"replicatedJob does not exist": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Launcher).
								WithReplicas(2),
						),
				},
			},
			rJobName:     constants.Node,
			wantReplicas: 1,
		},
		"replicatedJob without replicas": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node),
						),
				},
			},
			rJobName:     constants.Node,
			wantReplicas: 1,
		},
		"replicatedJob with multiple replicas": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Launcher).
								WithReplicas(1),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithReplicas(3),
						),
				},
			},
			rJobName:     constants.Node,
			wantReplicas: 3,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := ReplicatedJobReplicas(tc.info, tc.rJobName); got != tc.wantReplicas {
				t.Errorf("Unexpected replicatedJob replicas, want: %d, got: %d", tc.wantReplicas, got)
			}
		})
	}
}

func TestMaxTrainJobNameLength(t *testing.T) {
	cases := map[string]struct {
		info       *Info
		trainJob   *trainer.TrainJob
		wantMaxLen int
	}{
		"nil info": {
			info:       nil,
			wantMaxLen: validation.DNS1035LabelMaxLength,
		},
		"empty PodSets": {
			info:       &Info{},
			wantMaxLen: validation.DNS1035LabelMaxLength,
		},
		"single node PodSet": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					PodSets: []PodSet{
						{
							Name:     constants.Node,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](1),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithReplicas(1),
						),
				},
			},
			wantMaxLen: 48,
		},
		"single node PodSet with numNodes: 11 producing 2-digit index": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					PodSets: []PodSet{
						{
							Name:     constants.Node,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](1),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithReplicas(1),
						),
				},
			},
			trainJob: &trainer.TrainJob{
				Spec: trainer.TrainJobSpec{
					Trainer: &trainer.Trainer{
						NumNodes: ptr.To[int32](11),
					},
				},
			},
			wantMaxLen: 47,
		},
		"multiple PodSets where dataset-initializer is limiting": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					PodSets: []PodSet{
						{
							Name:     constants.Node,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](1),
						},
						{
							Name:  "dataset-initializer",
							Count: ptr.To[int32](1),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithReplicas(1),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName("dataset-initializer").
								WithReplicas(1),
						),
				},
			},
			wantMaxLen: 33,
		},
		"dataset-initializer with completions greater than parallelism producing 2-digit index": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					PodSets: []PodSet{
						{
							Name:  "dataset-initializer",
							Count: ptr.To[int32](2),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName("dataset-initializer").
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(2).
										WithCompletions(16),
									),
								),
						),
				},
			},
			wantMaxLen: 32,
		},
		"dataset-initializer completions are ignored when the JobSet restarts in place": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					PodSets: []PodSet{
						{
							Name:  "dataset-initializer",
							Count: ptr.To[int32](2),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithFailurePolicy(jobsetv1alpha2ac.FailurePolicy().WithRestartStrategy(jobsetv1alpha2.InPlaceRestart)).
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName("dataset-initializer").
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(2).
										WithCompletions(16),
									),
								),
						),
				},
			},
			wantMaxLen: 33,
		},
		"trainer node completions in the template do not change the limit": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					PodSets: []PodSet{
						{
							Name:     constants.Node,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](1),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithCompletions(16),
									),
								),
						),
				},
			},
			wantMaxLen: 48,
		},
		"MPI runtime with launcher and node and numNodes: 11": {
			info: &Info{
				RuntimePolicy: RuntimePolicy{
					MLPolicySource: &trainer.MLPolicySource{
						MPI: &trainer.MPIMLPolicySource{},
					},
				},
				TemplateSpec: TemplateSpec{
					PodSets: []PodSet{
						{
							Name:     constants.Launcher,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](1),
						},
						{
							Name:  constants.Node,
							Count: ptr.To[int32](1),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Launcher).
								WithReplicas(1),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithReplicas(1),
						),
				},
			},
			trainJob: &trainer.TrainJob{
				Spec: trainer.TrainJobSpec{
					Trainer: &trainer.Trainer{
						NumNodes: ptr.To[int32](11),
					},
				},
			},
			wantMaxLen: 44,
		},
		"node of an MPI runtime without the trainer label keeps no template completions": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					PodSets: []PodSet{
						{
							Name:  constants.Node,
							Count: ptr.To[int32](1),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithCompletions(16),
									),
								),
						),
				},
			},
			wantMaxLen: 48,
		},
		"dataset-initializer whose Pod count differs from the template parallelism ignores its completions": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					PodSets: []PodSet{
						{
							Name:  "dataset-initializer",
							Count: ptr.To[int32](4),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName("dataset-initializer").
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(2).
										WithCompletions(16),
									),
								),
						),
				},
			},
			wantMaxLen: 33,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			gotMaxLen := MaxTrainJobNameLength(tc.info, tc.trainJob)
			if gotMaxLen != tc.wantMaxLen {
				t.Errorf("MaxTrainJobNameLength() = %d, want %d", gotMaxLen, tc.wantMaxLen)
			}
		})
	}
}

func TestFindContainerByPodSetName(t *testing.T) {
	cases := map[string]struct {
		info          *Info
		psName        string
		containerName string
		wantContainer *Container
	}{
		"regular container exists": {
			info: &Info{TemplateSpec: TemplateSpec{PodSets: []PodSet{
				{
					Name:       "node",
					Containers: []Container{{Name: "trainer"}},
				},
			}}},
			psName:        "node",
			containerName: "trainer",
			wantContainer: &Container{Name: "trainer"},
		},
		"init container exists": {
			info: &Info{TemplateSpec: TemplateSpec{PodSets: []PodSet{
				{
					Name:           "node",
					InitContainers: []Container{{Name: "preflight"}},
					Containers:     []Container{{Name: "trainer"}},
				},
			}}},
			psName:        "node",
			containerName: "preflight",
			wantContainer: &Container{Name: "preflight"},
		},
		"regular container wins name collision": {
			info: &Info{TemplateSpec: TemplateSpec{PodSets: []PodSet{
				{
					Name:           "node",
					InitContainers: []Container{{Name: "shared", Image: "init"}},
					Containers:     []Container{{Name: "shared", Image: "main"}},
				},
			}}},
			psName:        "node",
			containerName: "shared",
			wantContainer: &Container{Name: "shared", Image: "main"},
		},
		"podSet does not exist": {
			info: &Info{TemplateSpec: TemplateSpec{PodSets: []PodSet{
				{Name: "node", Containers: []Container{{Name: "trainer"}}},
			}}},
			psName:        "worker",
			containerName: "trainer",
			wantContainer: nil,
		},
		"container does not exist": {
			info: &Info{TemplateSpec: TemplateSpec{PodSets: []PodSet{
				{Name: "node", Containers: []Container{{Name: "trainer"}}},
			}}},
			psName:        "node",
			containerName: "preflight",
			wantContainer: nil,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := tc.info.FindContainerByPodSetName(tc.psName, tc.containerName)
			if diff := cmp.Diff(tc.wantContainer, got); len(diff) != 0 {
				t.Errorf("Unexpected Container (-want,+got):\n%s", diff)
			}
		})
	}
}

func TestFindContainerByName(t *testing.T) {
	cases := map[string]struct {
		info       *Info
		psAncestor string
		want       *PodSet
	}{
		"PodSet exists": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					PodSets: []PodSet{
						{
							Ancestor: ptr.To("alpha"),
						},
						{
							Ancestor: ptr.To("beta"),
						},
					},
				},
			},
			psAncestor: "alpha",
			want: &PodSet{
				Ancestor: ptr.To("alpha"),
			},
		},
		"PodSet does not exist": {
			info: &Info{
				TemplateSpec: TemplateSpec{
					PodSets: []PodSet{{
						Name: "alpha",
					}},
				},
			},
			psAncestor: "beta",
			want:       nil,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := tc.info.FindPodSetByAncestor(tc.psAncestor)
			if diff := cmp.Diff(tc.want, got); len(diff) != 0 {
				t.Errorf("Unexpected PodSet (-want,+got):\n%s", diff)
			}
		})
	}
}

func TestFindByName(t *testing.T) {
	podSets := PodSets{
		{Name: constants.DatasetInitializer, Count: ptr.To[int32](1)},
		{Name: constants.Node, Count: ptr.To[int32](4)},
	}
	cases := map[string]struct {
		name       string
		wantPodSet *PodSet
	}{
		"PodSet exists": {
			name:       constants.Node,
			wantPodSet: &PodSet{Name: constants.Node, Count: ptr.To[int32](4)},
		},
		"PodSet does not exist": {
			name: constants.Launcher,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if diff := cmp.Diff(tc.wantPodSet, podSets.FindByName(tc.name)); len(diff) != 0 {
				t.Errorf("Unexpected PodSet (-want,+got):\n%s", diff)
			}
		})
	}
}

func TestEffectiveCompletions(t *testing.T) {
	cases := map[string]struct {
		followsPodCount     bool
		podsPerReplica      int32
		templateParallelism *int32
		templateCompletions *int32
		want                int32
	}{
		"non-trainer with unchanged Pod count keeps template completions": {
			podsPerReplica:      2,
			templateParallelism: ptr.To[int32](2),
			templateCompletions: ptr.To[int32](8),
			want:                8,
		},
		"non-trainer with changed Pod count follows the count": {
			podsPerReplica:      4,
			templateParallelism: ptr.To[int32](2),
			templateCompletions: ptr.To[int32](8),
			want:                4,
		},
		"non-trainer without template completions follows the count": {
			podsPerReplica:      2,
			templateParallelism: ptr.To[int32](2),
			want:                2,
		},
		"non-trainer without template parallelism defaults it to one": {
			podsPerReplica:      1,
			templateCompletions: ptr.To[int32](3),
			want:                3,
		},
		"a Job that follows the Pod count ignores template completions": {
			followsPodCount:     true,
			podsPerReplica:      2,
			templateParallelism: ptr.To[int32](2),
			templateCompletions: ptr.To[int32](8),
			want:                2,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := EffectiveCompletions(tc.followsPodCount, tc.podsPerReplica, tc.templateParallelism, tc.templateCompletions)
			if got != tc.want {
				t.Errorf("EffectiveCompletions() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestIsTrainerPodSet(t *testing.T) {
	cases := map[string]struct {
		podSet PodSet
		want   bool
	}{
		"PodSet with the trainer ancestor": {
			podSet: PodSet{Name: constants.Launcher, Ancestor: ptr.To(constants.AncestorTrainer)},
			want:   true,
		},
		"PodSet named node without an ancestor": {
			podSet: PodSet{Name: constants.Node},
			want:   true,
		},
		"initializer": {
			podSet: PodSet{Name: constants.DatasetInitializer},
			want:   false,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := IsTrainerPodSet(tc.podSet); got != tc.want {
				t.Errorf("IsTrainerPodSet() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCompletionsFollowPodCount(t *testing.T) {
	inPlaceRestart := jobsetv1alpha2ac.JobSetSpec().
		WithFailurePolicy(jobsetv1alpha2ac.FailurePolicy().WithRestartStrategy(jobsetv1alpha2.InPlaceRestart))
	recreate := jobsetv1alpha2ac.JobSetSpec().
		WithFailurePolicy(jobsetv1alpha2ac.FailurePolicy().WithRestartStrategy(jobsetv1alpha2.Recreate))
	cases := map[string]struct {
		objApply any
		podSet   PodSet
		want     bool
	}{
		"trainer": {
			objApply: recreate,
			podSet:   PodSet{Name: constants.Node},
			want:     true,
		},
		"initializer of a JobSet that recreates": {
			objApply: recreate,
			podSet:   PodSet{Name: constants.DatasetInitializer},
			want:     false,
		},
		"initializer of a JobSet without a failure policy": {
			objApply: jobsetv1alpha2ac.JobSetSpec(),
			podSet:   PodSet{Name: constants.DatasetInitializer},
			want:     false,
		},
		"initializer of a JobSet that restarts in place": {
			objApply: inPlaceRestart,
			podSet:   PodSet{Name: constants.DatasetInitializer},
			want:     true,
		},
		"initializer without a JobSet": {
			podSet: PodSet{Name: constants.DatasetInitializer},
			want:   false,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			info := &Info{TemplateSpec: TemplateSpec{ObjApply: tc.objApply}}
			if got := CompletionsFollowPodCount(info, tc.podSet); got != tc.want {
				t.Errorf("CompletionsFollowPodCount() = %v, want %v", got, tc.want)
			}
		})
	}
}
