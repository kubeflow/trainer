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

func TestWithPodSet(t *testing.T) {
	limits := corev1.ResourceList{
		corev1.ResourceCPU:              resource.MustParse("4"),
		corev1.ResourceMemory:           resource.MustParse("2Gi"),
		corev1.ResourceEphemeralStorage: resource.MustParse("1Gi"),
		"hugepages-2Mi":                 resource.MustParse("4Mi"),
		"nvidia.com/gpu":                resource.MustParse("2"),
	}
	cases := map[string]struct {
		podSpec corev1.PodSpec
		want    corev1.ResourceList
	}{
		"no resources": {
			podSpec: corev1.PodSpec{Containers: []corev1.Container{{Name: "node"}}},
			want:    corev1.ResourceList{},
		},
		"limits with nil requests": {
			podSpec: corev1.PodSpec{Containers: []corev1.Container{{Resources: corev1.ResourceRequirements{Limits: limits}}}},
			want:    limits,
		},
		"limits with empty requests": {
			podSpec: corev1.PodSpec{Containers: []corev1.Container{{Resources: corev1.ResourceRequirements{Limits: limits, Requests: corev1.ResourceList{}}}}},
			want:    limits,
		},
		"explicit request is preserved and missing keys use limits": {
			podSpec: corev1.PodSpec{Containers: []corev1.Container{{Resources: corev1.ResourceRequirements{
				Limits: limits, Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")},
			}}}},
			want: corev1.ResourceList{
				corev1.ResourceCPU:              resource.MustParse("1"),
				corev1.ResourceMemory:           resource.MustParse("2Gi"),
				corev1.ResourceEphemeralStorage: resource.MustParse("1Gi"),
				"hugepages-2Mi":                 resource.MustParse("4Mi"),
				"nvidia.com/gpu":                resource.MustParse("2"),
			},
		},
		"explicit zero request is preserved": {
			podSpec: corev1.PodSpec{Containers: []corev1.Container{{Resources: corev1.ResourceRequirements{
				Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("4")},
				Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("0")},
			}}}},
			want: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("0")},
		},
		"requests without limits are preserved": {
			podSpec: corev1.PodSpec{Containers: []corev1.Container{{Resources: corev1.ResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1500m")},
			}}}},
			want: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1500m")},
		},
		"regular containers use their own limits before summing": {
			podSpec: corev1.PodSpec{Containers: []corev1.Container{
				{Resources: corev1.ResourceRequirements{Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2")}}},
				{Resources: corev1.ResourceRequirements{
					Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("4"), corev1.ResourceMemory: resource.MustParse("512Mi")},
					Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")},
				}},
			}},
			want: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("3"), corev1.ResourceMemory: resource.MustParse("512Mi")},
		},
		"init containers take the maximum per resource": {
			podSpec: corev1.PodSpec{
				Containers: []corev1.Container{{Resources: corev1.ResourceRequirements{
					Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("2Gi")},
				}}},
				InitContainers: []corev1.Container{{Resources: corev1.ResourceRequirements{
					Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("4"), corev1.ResourceMemory: resource.MustParse("1Gi")},
				}}},
			},
			want: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("4"), corev1.ResourceMemory: resource.MustParse("2Gi")},
		},
		"restartable init container overlaps a later init container": {
			podSpec: corev1.PodSpec{
				Containers: []corev1.Container{{Resources: corev1.ResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")},
				}}},
				InitContainers: []corev1.Container{
					{RestartPolicy: ptr.To(corev1.ContainerRestartPolicyAlways), Resources: corev1.ResourceRequirements{
						Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2")},
					}},
					{Resources: corev1.ResourceRequirements{Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("4")}}},
				},
			},
			want: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("6")},
		},
		"restartable init container overlaps regular containers": {
			podSpec: corev1.PodSpec{
				Containers: []corev1.Container{{Resources: corev1.ResourceRequirements{
					Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("4")},
				}}},
				InitContainers: []corev1.Container{{RestartPolicy: ptr.To(corev1.ContainerRestartPolicyAlways), Resources: corev1.ResourceRequirements{
					Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2")},
				}}},
			},
			want: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("6")},
		},
		"pod overhead is added once": {
			podSpec: corev1.PodSpec{
				Containers: []corev1.Container{{Resources: corev1.ResourceRequirements{
					Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2"), corev1.ResourceMemory: resource.MustParse("1Gi")},
				}}},
				Overhead: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("250m"), corev1.ResourceMemory: resource.MustParse("128Mi")},
			},
			want: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2250m"), corev1.ResourceMemory: resource.MustParse("1152Mi")},
		},
		"explicit pod level requests still take precedence": {
			podSpec: corev1.PodSpec{
				Containers: []corev1.Container{{Resources: corev1.ResourceRequirements{Limits: limits}}},
				Resources: &corev1.ResourceRequirements{Requests: corev1.ResourceList{
					corev1.ResourceCPU: resource.MustParse("6"), corev1.ResourceMemory: resource.MustParse("3Gi"),
				}},
			},
			want: corev1.ResourceList{
				corev1.ResourceCPU:              resource.MustParse("6"),
				corev1.ResourceMemory:           resource.MustParse("3Gi"),
				corev1.ResourceEphemeralStorage: resource.MustParse("1Gi"),
				"hugepages-2Mi":                 resource.MustParse("4Mi"),
				"nvidia.com/gpu":                resource.MustParse("2"),
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			podSpec := tc.podSpec.DeepCopy()
			before := podSpec.DeepCopy()
			option := WithPodSet(constants.Node, ptr.To(constants.AncestorTrainer), 2, *podSpec, corev1ac.PodSpec())
			info := NewInfo(option)
			if diff := cmp.Diff(tc.want, info.TemplateSpec.PodSets[0].SinglePodRequests); diff != "" {
				t.Errorf("Unexpected per-Pod requests (-want,+got):\n%s", diff)
			}
			if diff := cmp.Diff(before, podSpec); diff != "" {
				t.Errorf("Resource accounting mutated the input PodSpec (-want,+got):\n%s", diff)
			}
			// Reusing an option must not accumulate requests or modify its captured input.
			again := NewInfo(option)
			if diff := cmp.Diff(tc.want, again.TemplateSpec.PodSets[0].SinglePodRequests); diff != "" {
				t.Errorf("Unexpected requests after reusing the option (-want,+got):\n%s", diff)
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
