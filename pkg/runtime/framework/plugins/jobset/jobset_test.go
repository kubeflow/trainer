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

package jobset

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	apiruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
	batchv1ac "k8s.io/client-go/applyconfigurations/batch/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	"k8s.io/klog/v2/ktesting"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
	jobsetv1alpha2 "sigs.k8s.io/jobset/api/jobset/v1alpha2"
	jobsetv1alpha2ac "sigs.k8s.io/jobset/client-go/applyconfiguration/jobset/v1alpha2"
	jobsetconsts "sigs.k8s.io/jobset/pkg/constants"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	"github.com/kubeflow/trainer/v2/pkg/runtime"
	"github.com/kubeflow/trainer/v2/pkg/runtime/framework"
	jobsetplgconsts "github.com/kubeflow/trainer/v2/pkg/runtime/framework/plugins/jobset/constants"
	utiltesting "github.com/kubeflow/trainer/v2/pkg/util/testing"
)

func TestPreBuildSync(t *testing.T) {
	cases := map[string]struct {
		trainJob  *trainer.TrainJob
		info      *runtime.Info
		wantInfo  *runtime.Info
		wantError error
	}{
		"no action when info is nil": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "trainJob").
				Obj(),
		},
		"no action when trainJob is nil": {
			info: &runtime.Info{
				Labels: map[string]string{"key": "value"},
			},
			wantInfo: &runtime.Info{
				Labels: map[string]string{"key": "value"},
			},
		},
		"no action when template.spec is not JobSet": {
			info: &runtime.Info{
				Labels: map[string]string{"key": "value"},
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: batchv1ac.JobSpec(),
				},
			},
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "trainJob").
				Obj(),
			wantInfo: &runtime.Info{
				Labels: map[string]string{"key": "value"},
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: batchv1ac.JobSpec(),
				},
			},
		},
		"trainer numNodes is respected rather than parallelism when replicatedJob name is node": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "trainJob").
				Obj(),
			info: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					MLPolicySource: utiltesting.MakeMLPolicySourceWrapper().
						MPIPolicy(nil, trainer.MPIImplementationOpenMPI, nil, nil).
						Obj(),
				},
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:       constants.Launcher,
							Containers: make([]runtime.Container, 1),
						},
						{
							Name:       constants.Node,
							Count:      ptr.To[int32](2),
							Containers: make([]runtime.Container, 1),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Launcher).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName("sidecar"),
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(2).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
			wantInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					MLPolicySource: utiltesting.MakeMLPolicySourceWrapper().
						MPIPolicy(nil, trainer.MPIImplementationOpenMPI, nil, nil).
						Obj(),
				},
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:       constants.Launcher,
							Containers: make([]runtime.Container, 1),
							Endpoints: func(yield func(string) bool) {
								yield("trainJob-launcher-0-0.trainJob")
							},
						},
						{
							Name:       constants.Node,
							Count:      ptr.To[int32](2),
							Containers: make([]runtime.Container, 1),
							Endpoints: func(yield func(string) bool) {
								yield("trainJob-node-0-0.trainJob")
								yield("trainJob-node-0-1.trainJob")
							},
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Launcher).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName("sidecar"),
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(2).
										WithCompletions(2).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
		},
		"subDomain in jobSetSpec is used to endpoint": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "trainJob").
				Obj(),
			info: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					MLPolicySource: utiltesting.MakeMLPolicySourceWrapper().Obj(),
				},
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:       constants.Launcher,
							Containers: make([]runtime.Container, 1),
						},
						{
							Name:       constants.Node,
							Containers: make([]runtime.Container, 1),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithNetwork(jobsetv1alpha2ac.Network().
							WithSubdomain("kubeflow.org")).
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Launcher).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
			wantInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					MLPolicySource: utiltesting.MakeMLPolicySourceWrapper().Obj(),
				},
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:       constants.Launcher,
							Containers: make([]runtime.Container, 1),
							Endpoints: func(yield func(string) bool) {
								yield("trainJob-launcher-0-0.kubeflow.org")
							},
						},
						{
							Name:       constants.Node,
							Containers: make([]runtime.Container, 1),
							Endpoints: func(yield func(string) bool) {
								yield("trainJob-node-0-0.kubeflow.org")
							},
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithNetwork(jobsetv1alpha2ac.Network().
							WithSubdomain("kubeflow.org")).
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Launcher).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
		},
		"parallelism and completions are synced for multiple podSets matched by replicatedJob name": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "trainJob").
				Obj(),
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  constants.Launcher,
							Count: ptr.To[int32](1),
						},
						{
							Name:  constants.Node,
							Count: ptr.To[int32](5),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Launcher).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithCompletions(1).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(2).
										WithCompletions(2).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
			wantInfo: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  constants.Launcher,
							Count: ptr.To[int32](1),
							Endpoints: func(yield func(string) bool) {
								yield("trainJob-launcher-0-0.trainJob")
							},
						},
						{
							Name:  constants.Node,
							Count: ptr.To[int32](5),
							Endpoints: func(yield func(string) bool) {
								yield("trainJob-node-0-0.trainJob")
								yield("trainJob-node-0-1.trainJob")
								yield("trainJob-node-0-2.trainJob")
								yield("trainJob-node-0-3.trainJob")
								yield("trainJob-node-0-4.trainJob")
							},
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Launcher).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithCompletions(1).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(5).
										WithCompletions(5).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
		},
		"completions of a non-trainer Job are kept unless its Pod count is changed": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "trainJob").
				Obj(),
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  constants.DatasetInitializer,
							Count: ptr.To[int32](2),
						},
						{
							Name:  constants.Node,
							Count: ptr.To[int32](4),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.DatasetInitializer).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(2).
										WithCompletions(8).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.DatasetInitializer),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithCompletions(3).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
			wantInfo: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  constants.DatasetInitializer,
							Count: ptr.To[int32](2),
							Endpoints: func(yield func(string) bool) {
								yield("trainJob-dataset-initializer-0-0.trainJob")
								yield("trainJob-dataset-initializer-0-1.trainJob")
							},
						},
						{
							Name:  constants.Node,
							Count: ptr.To[int32](4),
							Endpoints: func(yield func(string) bool) {
								yield("trainJob-node-0-0.trainJob")
								yield("trainJob-node-0-1.trainJob")
								yield("trainJob-node-0-2.trainJob")
								yield("trainJob-node-0-3.trainJob")
							},
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.DatasetInitializer).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(2).
										WithCompletions(8).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.DatasetInitializer),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(4).
										WithCompletions(4).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
		},
		"completions of every Job follow its Pod count when the JobSet restarts in place": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "trainJob").
				Obj(),
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  constants.DatasetInitializer,
							Count: ptr.To[int32](2),
						},
						{
							Name:  constants.Node,
							Count: ptr.To[int32](4),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithFailurePolicy(jobsetv1alpha2ac.FailurePolicy().WithRestartStrategy(jobsetv1alpha2.InPlaceRestart)).
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.DatasetInitializer).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(2).
										WithCompletions(8).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.DatasetInitializer),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithCompletions(3).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
			wantInfo: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  constants.DatasetInitializer,
							Count: ptr.To[int32](2),
							Endpoints: func(yield func(string) bool) {
								yield("trainJob-dataset-initializer-0-0.trainJob")
								yield("trainJob-dataset-initializer-0-1.trainJob")
							},
						},
						{
							Name:  constants.Node,
							Count: ptr.To[int32](4),
							Endpoints: func(yield func(string) bool) {
								yield("trainJob-node-0-0.trainJob")
								yield("trainJob-node-0-1.trainJob")
								yield("trainJob-node-0-2.trainJob")
								yield("trainJob-node-0-3.trainJob")
							},
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithFailurePolicy(jobsetv1alpha2ac.FailurePolicy().WithRestartStrategy(jobsetv1alpha2.InPlaceRestart)).
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.DatasetInitializer).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(2).
										WithCompletions(2).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.DatasetInitializer),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(4).
										WithCompletions(4).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
		},
		"completions of the trainer node always follow its Pod count": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "trainJob").
				Obj(),
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     constants.Node,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](4),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(4).
										WithCompletions(8).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
			wantInfo: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     constants.Node,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](4),
							Endpoints: func(yield func(string) bool) {
								yield("trainJob-node-0-0.trainJob")
								yield("trainJob-node-0-1.trainJob")
								yield("trainJob-node-0-2.trainJob")
								yield("trainJob-node-0-3.trainJob")
							},
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(4).
										WithCompletions(4).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
		},
		"completions of the node of an MPI runtime without the trainer label follow its Pod count": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "trainJob").
				Obj(),
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  constants.Node,
							Count: ptr.To[int32](4),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(4).
										WithCompletions(8).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
			wantInfo: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  constants.Node,
							Count: ptr.To[int32](4),
							Endpoints: func(yield func(string) bool) {
								yield("trainJob-node-0-0.trainJob")
								yield("trainJob-node-0-1.trainJob")
								yield("trainJob-node-0-2.trainJob")
								yield("trainJob-node-0-3.trainJob")
							},
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(4).
										WithCompletions(4).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
		},
		"parallelism, completions, and endpoints are computed per replica for replicatedJob with multiple replicas": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "trainJob").
				Obj(),
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  constants.Node,
							Count: ptr.To[int32](4),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithReplicas(2).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
			wantInfo: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  constants.Node,
							Count: ptr.To[int32](4),
							Endpoints: func(yield func(string) bool) {
								yield("trainJob-node-0-0.trainJob")
								yield("trainJob-node-0-1.trainJob")
								yield("trainJob-node-1-0.trainJob")
								yield("trainJob-node-1-1.trainJob")
							},
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithReplicas(2).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(2).
										WithCompletions(2).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
		},
		"podSet count that is not divisible by replicatedJob replicas fails": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "trainJob").
				Obj(),
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  constants.Node,
							Count: ptr.To[int32](5),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithReplicas(2).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1),
									),
								),
						),
				},
			},
			wantInfo: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  constants.Node,
							Count: ptr.To[int32](5),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithReplicas(2).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1),
									),
								),
						),
				},
			},
			wantError: errorPodCountNotDivisibleByReplicas,
		},
		"podSet with no matching replicatedJob name is skipped": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  "non-existent",
							Count: ptr.To[int32](3),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithCompletions(1).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
			wantInfo: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  "non-existent",
							Count: ptr.To[int32](3),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithCompletions(1).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
		},
		"default replicas and pod count are used for endpoints when unset": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "trainJob").
				Obj(),
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name: constants.Node,
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(2).
										WithCompletions(2).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
			wantInfo: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name: constants.Node,
							Endpoints: func(yield func(string) bool) {
								yield("trainJob-node-0-0.trainJob")
							},
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(2).
										WithCompletions(2).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			var cancel func()
			ctx, cancel = context.WithCancel(ctx)
			t.Cleanup(cancel)
			cli := utiltesting.NewClientBuilder().Build()
			p, err := New(ctx, cli, nil, nil)
			if err != nil {
				t.Fatalf("Failed to initialize JobSet plugin: %v", err)
			}
			err = p.(framework.PreComponentBuilderPlugin).PreBuildSync(tc.info, tc.trainJob)
			if diff := cmp.Diff(tc.wantError, err, cmpopts.EquateErrors()); len(diff) != 0 {
				t.Errorf("Unexpected error (-want,+got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.wantInfo, tc.info,
				cmpopts.SortSlices(func(a, b string) bool { return a < b }),
				cmpopts.SortMaps(func(a, b string) bool { return a < b }),
				utiltesting.PodSetEndpointsCmpOpts,
			); len(diff) != 0 {
				t.Errorf("Unexpected Info from PreBuildSync (-want,+got):\n%s", diff)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	cases := map[string]struct {
		info         *runtime.Info
		oldObj       *trainer.TrainJob
		newObj       *trainer.TrainJob
		jobSet       *jobsetv1alpha2.JobSet
		clientErr    error
		wantError    field.ErrorList
		wantWarnings admission.Warnings
	}{
		"no initializer job": {
			info: &runtime.Info{TemplateSpec: runtime.TemplateSpec{
				ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{},
			}},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").Initializer(nil).
				Obj(),
		},
		"no dataset initializer job": {
			info: &runtime.Info{TemplateSpec: runtime.TemplateSpec{
				ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{},
			}},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Initializer(&trainer.Initializer{Dataset: nil}).
				Obj(),
		},
		"trainer numNodes divisible by trainer replicas passes": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     constants.Node,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](4),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithReplicas(4).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{constants.LabelTrainJobAncestor: constants.AncestorTrainer}).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec()),
										),
									),
								),
						),
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Trainer(utiltesting.MakeTrainJobTrainerWrapper().NumNodes(8).Obj()).
				Obj(),
		},
		"trainer numNodes not divisible by trainer replicas fails": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     constants.Node,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](4),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithReplicas(4).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{constants.LabelTrainJobAncestor: constants.AncestorTrainer}).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec()),
										),
									),
								),
						),
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Trainer(utiltesting.MakeTrainJobTrainerWrapper().NumNodes(6).Obj()).
				Obj(),
			wantError: field.ErrorList{
				field.Invalid(field.NewPath("spec", "trainer", "numNodes"), int32(6),
					"must be divisible by the trainer replicatedJob replicas: 4"),
			},
		},
		"trainjob name within limit for node replicatedJob passes": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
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
									WithLabels(map[string]string{constants.LabelTrainJobAncestor: constants.AncestorTrainer}).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec()),
										),
									),
								),
						),
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, strings.Repeat("a", 48)).
				Trainer(utiltesting.MakeTrainJobTrainerWrapper().NumNodes(1).Obj()).
				Obj(),
		},
		"trainjob name exceeding limit for node replicatedJob fails": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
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
									WithLabels(map[string]string{constants.LabelTrainJobAncestor: constants.AncestorTrainer}).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec()),
										),
									),
								),
						),
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, strings.Repeat("a", 49)).
				Trainer(utiltesting.MakeTrainJobTrainerWrapper().NumNodes(1).Obj()).
				Obj(),
			wantError: field.ErrorList{
				field.Invalid(field.NewPath("metadata", "name"), strings.Repeat("a", 49),
					"TrainJob name is too long, pod names generated for this JobSet will exceed 63 characters (maximum length is 48)"),
			},
		},
		"trainjob name within limit for dataset-initializer passes": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     constants.DatasetInitializer,
							Ancestor: ptr.To(constants.DatasetInitializer),
							Count:    ptr.To[int32](1),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.DatasetInitializer).
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec()),
										),
									),
								),
						),
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, strings.Repeat("a", 33)).
				Obj(),
		},
		"trainjob name exceeding limit for dataset-initializer fails": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     constants.DatasetInitializer,
							Ancestor: ptr.To(constants.DatasetInitializer),
							Count:    ptr.To[int32](1),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.DatasetInitializer).
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec()),
										),
									),
								),
						),
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, strings.Repeat("a", 34)).
				Obj(),
			wantError: field.ErrorList{
				field.Invalid(field.NewPath("metadata", "name"), strings.Repeat("a", 34),
					"TrainJob name is too long, pod names generated for this JobSet will exceed 63 characters (maximum length is 33)"),
			},
		},
		"trainjob name with 11 nodes (two pod index digits) exceeding 47 chars fails": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     constants.Node,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](11),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{constants.LabelTrainJobAncestor: constants.AncestorTrainer}).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec()),
										),
									),
								),
						),
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, strings.Repeat("a", 48)).
				Trainer(utiltesting.MakeTrainJobTrainerWrapper().NumNodes(11).Obj()).
				Obj(),
			wantError: field.ErrorList{
				field.Invalid(field.NewPath("metadata", "name"), strings.Repeat("a", 48),
					"TrainJob name is too long, pod names generated for this JobSet will exceed 63 characters (maximum length is 47)"),
			},
		},
		"trainjob with long name is not rejected on update": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     constants.DatasetInitializer,
							Ancestor: ptr.To(constants.DatasetInitializer),
							Count:    ptr.To[int32](1),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.DatasetInitializer).
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec()),
										),
									),
								),
						),
				},
			},
			oldObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, strings.Repeat("a", 50)).Obj(),
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, strings.Repeat("a", 50)).Obj(),
		},
		"multiple replicatedJobs where non-first is limiting": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     constants.Node,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](1),
						},
						{
							Name:  constants.DatasetInitializer,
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
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec()),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.DatasetInitializer).
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec()),
										),
									),
								),
						),
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, strings.Repeat("a", 34)).Obj(),
			wantError: field.ErrorList{
				field.Invalid(field.NewPath("metadata", "name"), strings.Repeat("a", 34),
					"TrainJob name is too long, pod names generated for this JobSet will exceed 63 characters (maximum length is 33)"),
			},
		},
		"trainer with replicas > 1 reduces allowed name length": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     constants.Node,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](11),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithReplicas(11).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{constants.LabelTrainJobAncestor: constants.AncestorTrainer}).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec()),
										),
									),
								),
						),
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, strings.Repeat("a", 48)).
				Trainer(utiltesting.MakeTrainJobTrainerWrapper().NumNodes(11).Obj()).
				Obj(),
			wantError: field.ErrorList{
				field.Invalid(field.NewPath("metadata", "name"), strings.Repeat("a", 48),
					"TrainJob name is too long, pod names generated for this JobSet will exceed 63 characters (maximum length is 47)"),
			},
		},
		"MPI runtime with launcher and node and numNodes: 11 allows 44 chars": {
			info: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					MLPolicySource: &trainer.MLPolicySource{
						MPI: &trainer.MPIMLPolicySource{},
					},
				},
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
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
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec()),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec()),
										),
									),
								),
						),
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, strings.Repeat("a", 44)).
				Trainer(utiltesting.MakeTrainJobTrainerWrapper().NumNodes(11).Obj()).
				Obj(),
		},
		"MPI runtime with launcher and node and numNodes: 11 rejects 45 chars": {
			info: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					MLPolicySource: &trainer.MLPolicySource{
						MPI: &trainer.MPIMLPolicySource{},
					},
				},
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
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
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec()),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec()),
										),
									),
								),
						),
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, strings.Repeat("a", 45)).
				Trainer(utiltesting.MakeTrainJobTrainerWrapper().NumNodes(11).Obj()).
				Obj(),
			wantError: field.ErrorList{
				field.Invalid(field.NewPath("metadata", "name"), strings.Repeat("a", 45),
					"TrainJob name is too long, pod names generated for this JobSet will exceed 63 characters (maximum length is 44)"),
			},
		},
		"must have dataset initializer job when trainJob is configured with input datasetConfig": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To("random"),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To("random"),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper("default", "test").
				Initializer(&trainer.Initializer{
					Dataset: &trainer.DatasetInitializer{},
				}).Obj(),
			wantError: field.ErrorList{
				field.Invalid(runtimeRefPath,
					utiltesting.MakeTrainJobWrapper("default", "test").Obj().Spec.RuntimeRef,
					fmt.Sprintf("must have %s job when trainJob is configured with input datasetConfig", constants.DatasetInitializer)),
			},
		},
		"must have container with name - dataset initializer in the dataset initializer job": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.DatasetInitializer),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper("default", "test").
				Initializer(&trainer.Initializer{
					Dataset: &trainer.DatasetInitializer{},
				}).Obj(),
			wantError: field.ErrorList{
				field.Invalid(runtimeRefPath,
					utiltesting.MakeTrainJobWrapper("default", "test").Obj().Spec.RuntimeRef,
					fmt.Sprintf("must have container with name - %s in the %s job", constants.DatasetInitializer, constants.DatasetInitializer)),
			},
		},
		"no model initializer job": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.DatasetInitializer),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.DatasetInitializer),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Initializer(&trainer.Initializer{Dataset: nil}).
				Obj(),
		},
		"must have model initializer job when trainJob is configured with input modelConfig": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To("random"),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To("random"),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper("default", "test").
				Initializer(&trainer.Initializer{
					Model: &trainer.ModelInitializer{},
				}).Obj(),
			wantError: field.ErrorList{
				field.Invalid(runtimeRefPath,
					utiltesting.MakeTrainJobWrapper("default", "test").Obj().Spec.RuntimeRef,
					fmt.Sprintf("must have %s job when trainJob is configured with input modelConfig", constants.ModelInitializer)),
			},
		},
		"must have container with name - model initializer in the model initializer job": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.ModelInitializer),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper("default", "test").
				Initializer(&trainer.Initializer{
					Model: &trainer.ModelInitializer{},
				}).Obj(),
			wantError: field.ErrorList{
				field.Invalid(runtimeRefPath,
					utiltesting.MakeTrainJobWrapper("default", "test").Obj().Spec.RuntimeRef,
					fmt.Sprintf("must have container with name - %s in the %s job", constants.ModelInitializer, constants.ModelInitializer)),
			},
		},
		"valid dataset initializer with volumeClaimPolicies and volumeMount passes": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						VolumeClaimPolicies: []jobsetv1alpha2ac.VolumeClaimPolicyApplyConfiguration{
							{
								Templates: []corev1.PersistentVolumeClaim{
									{
										ObjectMeta: metav1.ObjectMeta{
											Name: jobsetplgconsts.VolumeNameInitializer,
										},
									},
								},
							},
						},
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.DatasetInitializer),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													*corev1ac.Container().
														WithName(constants.DatasetInitializer).
														WithVolumeMounts(corev1ac.VolumeMount().
															WithName(jobsetplgconsts.VolumeNameInitializer)),
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper("default", "test").
				Initializer(&trainer.Initializer{
					Dataset: &trainer.DatasetInitializer{},
				}).Obj(),
		},
		"valid model initializer with volumeClaimPolicies and volumeMount passes": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						VolumeClaimPolicies: []jobsetv1alpha2ac.VolumeClaimPolicyApplyConfiguration{
							{
								Templates: []corev1.PersistentVolumeClaim{
									{
										ObjectMeta: metav1.ObjectMeta{
											Name: jobsetplgconsts.VolumeNameInitializer,
										},
									},
								},
							},
						},
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.ModelInitializer),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													*corev1ac.Container().
														WithName(constants.ModelInitializer).
														WithVolumeMounts(corev1ac.VolumeMount().
															WithName(jobsetplgconsts.VolumeNameInitializer)),
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper("default", "test").
				Initializer(&trainer.Initializer{
					Model: &trainer.ModelInitializer{},
				}).Obj(),
		},
		"valid dataset and model initializers together pass": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						VolumeClaimPolicies: []jobsetv1alpha2ac.VolumeClaimPolicyApplyConfiguration{
							{
								Templates: []corev1.PersistentVolumeClaim{
									{
										ObjectMeta: metav1.ObjectMeta{
											Name: jobsetplgconsts.VolumeNameInitializer,
										},
									},
								},
							},
						},
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.DatasetInitializer),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													*corev1ac.Container().
														WithName(constants.DatasetInitializer).
														WithVolumeMounts(corev1ac.VolumeMount().
															WithName(jobsetplgconsts.VolumeNameInitializer)),
												},
											},
										},
									},
								},
							},
							{
								Name: ptr.To(constants.ModelInitializer),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													*corev1ac.Container().
														WithName(constants.ModelInitializer).
														WithVolumeMounts(corev1ac.VolumeMount().
															WithName(jobsetplgconsts.VolumeNameInitializer)),
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper("default", "test").
				Initializer(&trainer.Initializer{
					Dataset: &trainer.DatasetInitializer{},
					Model:   &trainer.ModelInitializer{},
				}).Obj(),
		},
		"must have volumeMount with name - initializer in the dataset initializer container": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.DatasetInitializer),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.DatasetInitializer),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper("default", "test").
				Initializer(&trainer.Initializer{
					Dataset: &trainer.DatasetInitializer{},
				}).Obj(),
			wantError: field.ErrorList{
				field.Invalid(runtimeRefPath,
					utiltesting.MakeTrainJobWrapper("default", "test").Obj().Spec.RuntimeRef,
					fmt.Sprintf("must have volumeMount with name - %s in container %s of the %s job", jobsetplgconsts.VolumeNameInitializer, constants.DatasetInitializer, constants.DatasetInitializer)),
			},
		},
		"must have volumeMount with name - initializer in the model initializer container": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.ModelInitializer),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.ModelInitializer),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper("default", "test").
				Initializer(&trainer.Initializer{
					Model: &trainer.ModelInitializer{},
				}).Obj(),
			wantError: field.ErrorList{
				field.Invalid(runtimeRefPath,
					utiltesting.MakeTrainJobWrapper("default", "test").Obj().Spec.RuntimeRef,
					fmt.Sprintf("must have volumeMount with name - %s in container %s of the %s job", jobsetplgconsts.VolumeNameInitializer, constants.ModelInitializer, constants.ModelInitializer)),
			},
		},
		"runtimePatches contain invalid replicated job": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper("default", "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{Name: "invalid"}},
								},
							},
						},
					},
				}).Obj(),
			wantError: field.ErrorList{
				field.Invalid(runtimePatchesPath,
					[]trainer.RuntimePatch{
						{
							Manager: "test.io/manager",
							TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
								Template: &trainer.JobSetTemplatePatch{
									Spec: &trainer.JobSetSpecPatch{
										ReplicatedJobs: []trainer.ReplicatedJobPatch{{Name: "invalid"}},
									},
								},
							},
						},
					},
					"must not have replicated job that doesn't exist in the runtime job template"),
			},
		},
		"runtimePatches contain invalid initContainer": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												InitContainers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To("custom-init"),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper("default", "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														InitContainers: []trainer.ContainerPatch{
															{Name: "invalid"},
														},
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
			wantError: field.ErrorList{
				field.Invalid(runtimePatchesPath,
					[]trainer.RuntimePatch{
						{
							Manager: "test.io/manager",
							TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
								Template: &trainer.JobSetTemplatePatch{
									Spec: &trainer.JobSetSpecPatch{
										ReplicatedJobs: []trainer.ReplicatedJobPatch{{
											Name: constants.Node,
											Template: &trainer.JobTemplatePatch{
												Spec: &trainer.JobSpecPatch{
													Template: &trainer.PodTemplatePatch{
														Spec: &trainer.PodSpecPatch{
															InitContainers: []trainer.ContainerPatch{
																{Name: "invalid"},
															},
														},
													},
												},
											},
										}},
									},
								},
							},
						},
					},
					fmt.Sprintf("must not have initContainer that doesn't exist in the runtime job %s", constants.Node)),
			},
		},
		"runtimePatches contain invalid container": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper("default", "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														Containers: []trainer.ContainerPatch{
															{Name: "invalid"},
														},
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
			wantError: field.ErrorList{
				field.Invalid(runtimePatchesPath,
					[]trainer.RuntimePatch{
						{
							Manager: "test.io/manager",
							TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
								Template: &trainer.JobSetTemplatePatch{
									Spec: &trainer.JobSetSpecPatch{
										ReplicatedJobs: []trainer.ReplicatedJobPatch{{
											Name: constants.Node,
											Template: &trainer.JobTemplatePatch{
												Spec: &trainer.JobSpecPatch{
													Template: &trainer.PodTemplatePatch{
														Spec: &trainer.PodSpecPatch{
															Containers: []trainer.ContainerPatch{
																{Name: "invalid"},
															},
														},
													},
												},
											},
										}},
									},
								},
							},
						},
					},
					fmt.Sprintf("must not have container that doesn't exist in the runtime job %s", constants.Node)),
			},
		},
		"runtimePatches contain envs for reserved container": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper("default", "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														Containers: []trainer.ContainerPatch{
															{
																Name: constants.Node,
																Env: []corev1.EnvVar{
																	{
																		Name:  "ENV_NAME",
																		Value: "OVERRIDE",
																	},
																},
															},
														},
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
			wantError: field.ErrorList{
				field.Invalid(runtimePatchesPath,
					[]trainer.RuntimePatch{
						{
							Manager: "test.io/manager",
							TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
								Template: &trainer.JobSetTemplatePatch{
									Spec: &trainer.JobSetSpecPatch{
										ReplicatedJobs: []trainer.ReplicatedJobPatch{{
											Name: constants.Node,
											Template: &trainer.JobTemplatePatch{
												Spec: &trainer.JobSpecPatch{
													Template: &trainer.PodTemplatePatch{
														Spec: &trainer.PodSpecPatch{
															Containers: []trainer.ContainerPatch{
																{
																	Name: constants.Node,
																	Env: []corev1.EnvVar{
																		{
																			Name:  "ENV_NAME",
																			Value: "OVERRIDE",
																		},
																	},
																},
															},
														},
													},
												},
											},
										}},
									},
								},
							},
						},
					},
					fmt.Sprintf("must not have envs for the %s, %s, %s containers", constants.DatasetInitializer, constants.ModelInitializer, constants.Node)),
			},
		},
		"allow runtimePatches when creating a new trainJob": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			oldObj: nil,
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("service-account"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			wantError: nil,
		},
		"allow updates to trainJob with no changes to runtimePatches": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			oldObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("service-account"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("service-account"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			wantError: nil,
		},
		"forbid changes to runtimePatches when trainJob is not suspended": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			oldObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Suspend(false).
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("service-account"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Suspend(false).
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("service-account-updated"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			wantError: field.ErrorList{
				field.Forbidden(runtimePatchesPath, "RuntimePatches can only be modified when the TrainJob is suspended before or after the update"),
			},
		},
		"allow changes to runtimePatches when trainJob is suspended and jobSet does not exist": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			oldObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Suspend(true).
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("service-account"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Suspend(true).
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("service-account-updated"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			clientErr: apierrors.NewNotFound(jobsetv1alpha2.Resource("jobset"), ""),
			wantError: nil,
		},
		"allow atomic update: modify runtimePatches and unsuspend trainJob in a single request": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			oldObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Suspend(true).
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("service-account"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Suspend(false).
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														NodeSelector: map[string]string{"injected": "by-kueue"},
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			clientErr: apierrors.NewNotFound(jobsetv1alpha2.Resource("jobset"), ""),
			wantError: nil,
		},
		"allow atomic update: modify runtimePatches and suspend trainJob in a single request": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			oldObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Suspend(false).
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("service-account"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Suspend(true).
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("service-account-updated"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			clientErr: apierrors.NewNotFound(jobsetv1alpha2.Resource("jobset"), ""),
			wantError: nil,
		},
		"allow changes to runtimePatches when trainJob is suspended and jobSet exists but is inactive": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.DatasetInitializer),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.DatasetInitializer),
													},
												},
											},
										},
									},
								},
							},
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			oldObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Suspend(true).
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("service-account"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Suspend(true).
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("service-account-updated"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			jobSet: &jobsetv1alpha2.JobSet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test",
					Namespace: metav1.NamespaceDefault,
				},
				Status: jobsetv1alpha2.JobSetStatus{
					ReplicatedJobsStatus: []jobsetv1alpha2.ReplicatedJobStatus{
						{
							Name:   constants.DatasetInitializer,
							Active: 0,
						},
						{
							Name:   constants.Node,
							Active: 0,
						},
					},
				},
			},
			wantError: nil,
		},
		"forbid changes to runtimePatches when trainJob is suspended but jobSet has an active replicatedJob": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.DatasetInitializer),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.DatasetInitializer),
													},
												},
											},
										},
									},
								},
							},
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			oldObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Suspend(true).
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("service-account"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Suspend(true).
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("service-account-updated"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			jobSet: &jobsetv1alpha2.JobSet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test",
					Namespace: metav1.NamespaceDefault,
				},
				Status: jobsetv1alpha2.JobSetStatus{
					ReplicatedJobsStatus: []jobsetv1alpha2.ReplicatedJobStatus{
						{
							Name:   constants.DatasetInitializer,
							Active: 0,
						},
						{
							Name:   constants.Node,
							Active: 2,
						},
					},
				},
			},
			wantError: field.ErrorList{
				field.Forbidden(runtimePatchesPath, "RuntimePatches cannot be modified when the JobSet's ReplicatedJob node is still active"),
			},
		},
		"forbid atomic update: suspending trainJob with runtimePatches change is rejected when jobSet has an active replicatedJob": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			oldObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Suspend(false).
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("service-account"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Suspend(true).
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("service-account-updated"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			jobSet: &jobsetv1alpha2.JobSet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test",
					Namespace: metav1.NamespaceDefault,
				},
				Status: jobsetv1alpha2.JobSetStatus{
					ReplicatedJobsStatus: []jobsetv1alpha2.ReplicatedJobStatus{
						{
							Name:   constants.Node,
							Active: 2,
						},
					},
				},
			},
			wantError: field.ErrorList{
				field.Forbidden(runtimePatchesPath, "RuntimePatches cannot be modified when the JobSet's ReplicatedJob node is still active"),
			},
		},
		"forbid changes to runtimePatches when trainJob is suspended but has multiple active replicatedJobs": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.DatasetInitializer),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.DatasetInitializer),
													},
												},
											},
										},
									},
								},
							},
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			oldObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Suspend(true).
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("service-account"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Suspend(true).
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("service-account-updated"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			jobSet: &jobsetv1alpha2.JobSet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test",
					Namespace: metav1.NamespaceDefault,
				},
				Status: jobsetv1alpha2.JobSetStatus{
					ReplicatedJobsStatus: []jobsetv1alpha2.ReplicatedJobStatus{
						{
							Name:   constants.DatasetInitializer,
							Active: 1,
						},
						{
							Name:   constants.Node,
							Active: 2,
						},
					},
				},
			},
			wantError: field.ErrorList{
				field.Forbidden(runtimePatchesPath, "RuntimePatches cannot be modified when the JobSet's ReplicatedJob dataset-initializer is still active"),
				field.Forbidden(runtimePatchesPath, "RuntimePatches cannot be modified when the JobSet's ReplicatedJob node is still active"),
			},
		},
		"forbid changes to runtimePatches when trainJob is suspended but jobSet cannot be checked due to a client error": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			oldObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Suspend(true).
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("service-account"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Suspend(true).
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("service-account-updated"),
													},
												},
											},
										},
									}},
								},
							},
						},
					},
				}).
				Obj(),
			clientErr: fmt.Errorf("client error"),
			wantError: field.ErrorList{
				field.InternalError(runtimePatchesPath, fmt.Errorf("client error")),
			},
		},
		"dangling container claim via runtimePatches is rejected": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
														Resources: &corev1ac.ResourceRequirementsApplyConfiguration{
															Claims: []corev1ac.ResourceClaimApplyConfiguration{
																{Name: ptr.To("gpu")},
															},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														Containers: []trainer.ContainerPatch{{
															Name: constants.Node,
															Resources: &corev1.ResourceRequirements{
																Claims: []corev1.ResourceClaim{{Name: "gpu"}},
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
					},
				}).
				Obj(),
			wantError: field.ErrorList{
				field.Invalid(runtimePatchesPath, "gpu",
					fmt.Sprintf("container %q in job %q references resourceClaim %q which is not defined in the Pod's resourceClaims", constants.Node, constants.Node, "gpu")),
			},
		},
		"dangling init container claim is rejected": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												InitContainers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.ModelInitializer),
														Resources: &corev1ac.ResourceRequirementsApplyConfiguration{
															Claims: []corev1ac.ResourceClaimApplyConfiguration{
																{Name: ptr.To("gpu")},
															},
														},
													},
												},
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").Obj(),
			wantError: field.ErrorList{
				field.Invalid(runtimePatchesPath, "gpu",
					fmt.Sprintf("container %q in job %q references resourceClaim %q which is not defined in the Pod's resourceClaims", constants.ModelInitializer, constants.Node, "gpu")),
			},
		},
		"container claim referencing a defined pod resourceClaim is accepted": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												ResourceClaims: []corev1ac.PodResourceClaimApplyConfiguration{
													{
														Name:                      ptr.To("gpu"),
														ResourceClaimTemplateName: ptr.To("tmpl"),
													},
												},
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
														Resources: &corev1ac.ResourceRequirementsApplyConfiguration{
															Claims: []corev1ac.ResourceClaimApplyConfiguration{
																{Name: ptr.To("gpu")},
															},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").Obj(),
		},
		"one of two container claims is dangling": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												ResourceClaims: []corev1ac.PodResourceClaimApplyConfiguration{
													{
														Name:                      ptr.To("gpu"),
														ResourceClaimTemplateName: ptr.To("tmpl"),
													},
												},
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
														Resources: &corev1ac.ResourceRequirementsApplyConfiguration{
															Claims: []corev1ac.ResourceClaimApplyConfiguration{
																{Name: ptr.To("gpu")},
																{Name: ptr.To("nic")},
															},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").Obj(),
			wantError: field.ErrorList{
				field.Invalid(runtimePatchesPath, "nic",
					fmt.Sprintf("container %q in job %q references resourceClaim %q which is not defined in the Pod's resourceClaims", constants.Node, constants.Node, "nic")),
			},
		},
		"runtimePatches can mount plugin-managed volumes like mpi-ssh-auth": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Volumes: []corev1ac.VolumeApplyConfiguration{
													{Name: ptr.To("existing-volume")},
												},
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														Containers: []trainer.ContainerPatch{{
															Name: constants.Node,
															VolumeMounts: []corev1.VolumeMount{
																{Name: "mpi-ssh-auth", MountPath: "/etc/mpi/ssh"},
																{Name: "mpi-hostfile", MountPath: "/etc/mpi/hostfile"},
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
					},
				}).Obj(),
		},
		"runtimePatches with empty mountPath is rejected": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Volumes: []corev1ac.VolumeApplyConfiguration{
													{Name: ptr.To("data-vol")},
												},
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
														VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
															{Name: ptr.To("data-vol"), MountPath: ptr.To("")},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														Containers: []trainer.ContainerPatch{{
															Name: constants.Node,
															VolumeMounts: []corev1.VolumeMount{
																{Name: "data-vol", MountPath: ""},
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
					},
				}).Obj(),
			wantError: field.ErrorList{
				field.Required(runtimePatchesPath.Index(0).Child("trainingRuntimeSpec", "template", "spec", "replicatedJobs").Index(0).Child("template", "spec", "template", "spec", "containers").Index(0).Child("volumeMounts").Index(0).Child("mountPath"), ""),
			},
		},
		"runtimePatches with duplicate mountPath in same container is rejected": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Volumes: []corev1ac.VolumeApplyConfiguration{
													{Name: ptr.To("vol1")},
													{Name: ptr.To("vol2")},
												},
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
														VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
															{Name: ptr.To("vol1"), MountPath: ptr.To("/data")},
															{Name: ptr.To("vol2"), MountPath: ptr.To("/data")},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														Containers: []trainer.ContainerPatch{{
															Name: constants.Node,
															VolumeMounts: []corev1.VolumeMount{
																{Name: "vol1", MountPath: "/data"},
																{Name: "vol2", MountPath: "/data"},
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
					},
				}).Obj(),
			wantError: field.ErrorList{
				field.Duplicate(runtimePatchesPath.Index(0).Child("trainingRuntimeSpec", "template", "spec", "replicatedJobs").Index(0).Child("template", "spec", "template", "spec", "containers").Index(0).Child("volumeMounts").Index(1).Child("mountPath"), "/data"),
			},
		},
		"runtimePatches with duplicate mountPath in initContainer is rejected": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Volumes: []corev1ac.VolumeApplyConfiguration{
													{Name: ptr.To("vol1")},
													{Name: ptr.To("vol2")},
												},
												InitContainers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To("init"),
														VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
															{Name: ptr.To("vol1"), MountPath: ptr.To("/init")},
															{Name: ptr.To("vol2"), MountPath: ptr.To("/init")},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														InitContainers: []trainer.ContainerPatch{{
															Name: "init",
															VolumeMounts: []corev1.VolumeMount{
																{Name: "vol1", MountPath: "/init"},
																{Name: "vol2", MountPath: "/init"},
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
					},
				}).Obj(),
			wantError: field.ErrorList{
				field.Duplicate(runtimePatchesPath.Index(0).Child("trainingRuntimeSpec", "template", "spec", "replicatedJobs").Index(0).Child("template", "spec", "template", "spec", "initContainers").Index(0).Child("volumeMounts").Index(1).Child("mountPath"), "/init"),
			},
		},
		"runtimePatches with valid volumeMounts passes": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Volumes: []corev1ac.VolumeApplyConfiguration{
													{Name: ptr.To("vol1")},
													{Name: ptr.To("vol2")},
												},
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														Containers: []trainer.ContainerPatch{{
															Name: constants.Node,
															VolumeMounts: []corev1.VolumeMount{
																{Name: "vol1", MountPath: "/data1"},
																{Name: "vol2", MountPath: "/data2"},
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
					},
				}).Obj(),
		},
		"runtimePatches with toleration having invalid effect is rejected": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
												Tolerations: []corev1ac.TolerationApplyConfiguration{
													{
														Key:      ptr.To("gpu"),
														Operator: ptr.To(corev1.TolerationOpEqual),
														Value:    ptr.To("true"),
														Effect:   ptr.To(corev1.TaintEffect("InvalidEffect")),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														Tolerations: []corev1.Toleration{
															{
																Key:      "gpu",
																Operator: corev1.TolerationOpEqual,
																Value:    "true",
																Effect:   corev1.TaintEffect("InvalidEffect"),
															},
														},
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
			wantError: field.ErrorList{
				field.NotSupported(runtimePatchesPath.Index(0).Child("trainingRuntimeSpec", "template", "spec", "replicatedJobs").Index(0).Child("template", "spec", "template", "spec", "tolerations").Index(0).Child("effect"), "InvalidEffect", []string{string(corev1.TaintEffectNoSchedule), string(corev1.TaintEffectPreferNoSchedule), string(corev1.TaintEffectNoExecute), ""}),
			},
		},
		"runtimePatches with toleration having invalid operator is rejected": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
												Tolerations: []corev1ac.TolerationApplyConfiguration{
													{
														Key:      ptr.To("gpu"),
														Operator: ptr.To(corev1.TolerationOperator("BadOperator")),
														Effect:   ptr.To(corev1.TaintEffectNoSchedule),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														Tolerations: []corev1.Toleration{
															{
																Key:      "gpu",
																Operator: corev1.TolerationOperator("BadOperator"),
																Effect:   corev1.TaintEffectNoSchedule,
															},
														},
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
			wantError: field.ErrorList{
				field.NotSupported(runtimePatchesPath.Index(0).Child("trainingRuntimeSpec", "template", "spec", "replicatedJobs").Index(0).Child("template", "spec", "template", "spec", "tolerations").Index(0).Child("operator"), "BadOperator", []string{string(corev1.TolerationOpEqual), string(corev1.TolerationOpExists), string(corev1.TolerationOpLt), string(corev1.TolerationOpGt)}),
			},
		},
		"runtimePatches with toleration having empty value with Equal operator passes": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														Tolerations: []corev1.Toleration{
															{
																Key:      "gpu",
																Operator: corev1.TolerationOpEqual,
																Value:    "",
																Effect:   corev1.TaintEffectNoSchedule,
															},
														},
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
		},
		"runtimePatches with toleration having empty effect passes": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														Tolerations: []corev1.Toleration{
															{
																Key:      "gpu",
																Operator: corev1.TolerationOpEqual,
																Value:    "true",
																Effect:   corev1.TaintEffect(""),
															},
														},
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
		},
		"runtimePatches with valid tolerations passes": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{
														Name: ptr.To(constants.Node),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														Tolerations: []corev1.Toleration{
															{
																Key:      "gpu",
																Operator: corev1.TolerationOpEqual,
																Value:    "true",
																Effect:   corev1.TaintEffectNoSchedule,
															},
															{
																Key:      "special",
																Operator: corev1.TolerationOpExists,
																Effect:   corev1.TaintEffectPreferNoSchedule,
															},
														},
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
		},
		"runtimePatches with valid patch[0] and invalid patch[1] reports error at Index(1)": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Volumes: []corev1ac.VolumeApplyConfiguration{
													{Name: ptr.To("vol1")},
												},
												Containers: []corev1ac.ContainerApplyConfiguration{
													{Name: ptr.To(constants.Node)},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager-1",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														Containers: []trainer.ContainerPatch{{
															Name: constants.Node,
															VolumeMounts: []corev1.VolumeMount{
																{Name: "vol1", MountPath: "/data"},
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
					},
					{
						Manager: "test.io/manager-2",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														Containers: []trainer.ContainerPatch{{
															Name: constants.Node,
															VolumeMounts: []corev1.VolumeMount{
																{Name: "vol1", MountPath: ""},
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
					},
				}).Obj(),
			wantError: field.ErrorList{
				field.Required(runtimePatchesPath.Index(1).Child("trainingRuntimeSpec", "template", "spec", "replicatedJobs").Index(0).Child("template", "spec", "template", "spec", "containers").Index(0).Child("volumeMounts").Index(0).Child("mountPath"), ""),
			},
		},
		"runtimePatches with toleration having NoExecute effect passes": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{Name: ptr.To(constants.Node)},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														Tolerations: []corev1.Toleration{
															{
																Key:               "gpu",
																Operator:          corev1.TolerationOpEqual,
																Value:             "true",
																Effect:            corev1.TaintEffectNoExecute,
																TolerationSeconds: ptr.To[int64](300),
															},
														},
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
		},
		"runtimePatches with toleration having empty operator defaults to Equal and passes": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: &jobsetv1alpha2ac.JobSetSpecApplyConfiguration{
						ReplicatedJobs: []jobsetv1alpha2ac.ReplicatedJobApplyConfiguration{
							{
								Name: ptr.To(constants.Node),
								Template: &batchv1ac.JobTemplateSpecApplyConfiguration{
									Spec: &batchv1ac.JobSpecApplyConfiguration{
										Template: &corev1ac.PodTemplateSpecApplyConfiguration{
											Spec: &corev1ac.PodSpecApplyConfiguration{
												Containers: []corev1ac.ContainerApplyConfiguration{
													{Name: ptr.To(constants.Node)},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														Tolerations: []corev1.Toleration{
															{
																Key:      "gpu",
																Operator: "",
																Value:    "true",
																Effect:   corev1.TaintEffectNoSchedule,
															},
														},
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
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			var cancel func()
			ctx, cancel = context.WithCancel(ctx)
			t.Cleanup(cancel)

			clientBuilder := utiltesting.NewClientBuilder()
			if tc.jobSet != nil {
				clientBuilder = clientBuilder.WithObjects(tc.jobSet)
			}
			if tc.clientErr != nil {
				clientBuilder = clientBuilder.WithInterceptorFuncs(interceptor.Funcs{
					Get: func(ctx context.Context, cli client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						if _, ok := obj.(*jobsetv1alpha2.JobSet); ok {
							return tc.clientErr
						}
						return cli.Get(ctx, key, obj, opts...)
					},
				})
			}
			cli := clientBuilder.Build()

			p, err := New(ctx, cli, nil, nil)
			if err != nil {
				t.Fatalf("Failed to initialize JobSet plugin: %v", err)
			}

			warnings, errs := p.(framework.CustomValidationPlugin).Validate(ctx, tc.info, tc.oldObj, tc.newObj)
			if diff := cmp.Diff(tc.wantError, errs, cmpopts.IgnoreFields(field.Error{}, "BadValue")); len(diff) != 0 {
				t.Errorf("Unexpected error from Validate (-want, +got): %s", diff)
			}
			if diff := cmp.Diff(tc.wantWarnings, warnings); len(diff) != 0 {
				t.Errorf("Unexpected warnings from Validate (-want, +got): %s", diff)
			}
		})
	}
}

func TestBuild(t *testing.T) {
	cases := map[string]struct {
		info      *runtime.Info
		trainJob  *trainer.TrainJob
		oldJobSet *jobsetv1alpha2.JobSet
		wantObjs  []apiruntime.Object
		wantError error
	}{
		"completions of an existing replicated Job are kept when they follow the template": {
			info: &runtime.Info{
				Labels:      make(map[string]string),
				Annotations: make(map[string]string),
				Scheduler:   &runtime.Scheduler{PodLabels: make(map[string]string)},
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  constants.DatasetInitializer,
							Count: ptr.To[int32](2),
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.DatasetInitializer).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(2).
										WithCompletions(8).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.DatasetInitializer),
												),
											),
										),
									),
								),
						),
				},
			},
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				Obj(),
			oldJobSet: &jobsetv1alpha2.JobSet{
				ObjectMeta: metav1.ObjectMeta{Name: "test-job", Namespace: metav1.NamespaceDefault},
				Spec: jobsetv1alpha2.JobSetSpec{
					Suspend: ptr.To(true),
					ReplicatedJobs: []jobsetv1alpha2.ReplicatedJob{{
						Name: constants.DatasetInitializer,
						Template: batchv1.JobTemplateSpec{
							Spec: batchv1.JobSpec{
								Parallelism: ptr.To[int32](2),
								Completions: ptr.To[int32](2),
							},
						},
					}},
				},
			},
			wantObjs: []apiruntime.Object{
				&jobsetv1alpha2.JobSet{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-job",
						Namespace: metav1.NamespaceDefault,
						OwnerReferences: []metav1.OwnerReference{
							{APIVersion: trainer.GroupVersion.String(), Kind: trainer.TrainJobKind, Name: "test-job", Controller: ptr.To(true)},
						},
					},
					Spec: jobsetv1alpha2.JobSetSpec{
						ReplicatedJobs: []jobsetv1alpha2.ReplicatedJob{
							{
								Name: constants.DatasetInitializer,
								Template: batchv1.JobTemplateSpec{
									Spec: batchv1.JobSpec{
										Parallelism: ptr.To[int32](2),
										Completions: ptr.To[int32](2),
										Template: corev1.PodTemplateSpec{
											Spec: corev1.PodSpec{
												Containers: []corev1.Container{{Name: constants.DatasetInitializer}},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
		"init containers synced to JobSet replicated jobs": {
			info: &runtime.Info{
				Labels:      make(map[string]string),
				Annotations: make(map[string]string),
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  constants.Node,
							Count: ptr.To[int32](2),
							InitContainers: []runtime.Container{
								{
									Name:    "preflight-check",
									Image:   "preflight:latest",
									Command: []string{"/bin/sh", "-c"},
									Env: []corev1ac.EnvVarApplyConfiguration{
										{Name: ptr.To("PET_NNODES"), Value: ptr.To("2")},
										{Name: ptr.To("PET_MASTER_ADDR"), Value: ptr.To("test-job-node-0-0.test-job")},
									},
								},
							},
							Containers: []runtime.Container{
								{Name: constants.Node, Image: "pytorch:latest"},
							},
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithInitContainers(
													corev1ac.Container().WithName("preflight-check"),
												).
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
				Scheduler: &runtime.Scheduler{PodLabels: make(map[string]string)},
			},
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				Obj(),
			wantObjs: []apiruntime.Object{
				&jobsetv1alpha2.JobSet{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-job",
						Namespace: metav1.NamespaceDefault,
						OwnerReferences: []metav1.OwnerReference{
							{APIVersion: trainer.GroupVersion.String(), Kind: trainer.TrainJobKind, Name: "test-job", Controller: ptr.To(true)},
						},
					},
					Spec: jobsetv1alpha2.JobSetSpec{
						ReplicatedJobs: []jobsetv1alpha2.ReplicatedJob{
							{
								Name:     constants.Node,
								Replicas: 0,
								Template: batchv1.JobTemplateSpec{
									Spec: batchv1.JobSpec{
										Template: corev1.PodTemplateSpec{
											Spec: corev1.PodSpec{
												InitContainers: []corev1.Container{
													{
														Name:    "preflight-check",
														Image:   "preflight:latest",
														Command: []string{"/bin/sh", "-c"},
														Env: []corev1.EnvVar{
															{Name: "PET_NNODES", Value: "2"},
															{Name: "PET_MASTER_ADDR", Value: "test-job-node-0-0.test-job"},
														},
													},
												},
												Containers: []corev1.Container{
													{Name: constants.Node, Image: "pytorch:latest"},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
		"scheduling group and resource claims synced to JobSet replicated jobs": {
			info: &runtime.Info{
				Labels:      make(map[string]string),
				Annotations: make(map[string]string),
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:            constants.Node,
							Count:           ptr.To[int32](1),
							SchedulingGroup: corev1ac.PodSchedulingGroup().WithPodGroupName("pod-group"),
							ResourceClaims: []corev1ac.PodResourceClaimApplyConfiguration{
								*corev1ac.PodResourceClaim().WithName("tpu-slice").WithResourceClaimTemplateName("tpu-slice-template"),
							},
							InitContainers: []runtime.Container{{
								Name: "preflight-check",
								ResourceClaims: []corev1ac.ResourceClaimApplyConfiguration{
									*corev1ac.ResourceClaim().WithName("tpu-slice"),
								},
							}},
							Containers: []runtime.Container{{
								Name: constants.Node,
								ResourceClaims: []corev1ac.ResourceClaimApplyConfiguration{
									*corev1ac.ResourceClaim().WithName("tpu-slice"),
								},
							}},
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithResourceClaims(
													corev1ac.PodResourceClaim().WithName("gpu").WithResourceClaimTemplateName("gpu-template"),
												).
												WithInitContainers(
													corev1ac.Container().WithName("preflight-check"),
												).
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
				Scheduler: &runtime.Scheduler{PodLabels: make(map[string]string)},
			},
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				Obj(),
			wantObjs: []apiruntime.Object{
				&jobsetv1alpha2.JobSet{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-job",
						Namespace: metav1.NamespaceDefault,
						OwnerReferences: []metav1.OwnerReference{
							{APIVersion: trainer.GroupVersion.String(), Kind: trainer.TrainJobKind, Name: "test-job", Controller: ptr.To(true)},
						},
					},
					Spec: jobsetv1alpha2.JobSetSpec{
						ReplicatedJobs: []jobsetv1alpha2.ReplicatedJob{
							{
								Name: constants.Node,
								Template: batchv1.JobTemplateSpec{
									Spec: batchv1.JobSpec{
										Template: corev1.PodTemplateSpec{
											Spec: corev1.PodSpec{
												SchedulingGroup: &corev1.PodSchedulingGroup{PodGroupName: ptr.To("pod-group")},
												ResourceClaims: []corev1.PodResourceClaim{
													{Name: "gpu", ResourceClaimTemplateName: ptr.To("gpu-template")},
													{Name: "tpu-slice", ResourceClaimTemplateName: ptr.To("tpu-slice-template")},
												},
												InitContainers: []corev1.Container{{
													Name:      "preflight-check",
													Resources: corev1.ResourceRequirements{Claims: []corev1.ResourceClaim{{Name: "tpu-slice"}}},
												}},
												Containers: []corev1.Container{{
													Name:      constants.Node,
													Resources: corev1.ResourceRequirements{Claims: []corev1.ResourceClaim{{Name: "tpu-slice"}}},
												}},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
		"init container with ports and volume mounts synced": {
			info: &runtime.Info{
				Labels:      make(map[string]string),
				Annotations: make(map[string]string),
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  constants.Node,
							Count: ptr.To[int32](1),
							InitContainers: []runtime.Container{
								{
									Name:    "nccl-check",
									Image:   "nccl-test:latest",
									Command: []string{"/nccl-test"},
									Ports: []corev1ac.ContainerPortApplyConfiguration{
										{ContainerPort: ptr.To[int32](8080), Name: ptr.To("http")},
									},
									VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
										{Name: ptr.To("mount"), MountPath: ptr.To("/data")},
									},
								},
							},
							Containers: []runtime.Container{
								{Name: constants.Node, Image: "train:latest"},
							},
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithInitContainers(
													corev1ac.Container().WithName("nccl-check"),
												).
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
				Scheduler: &runtime.Scheduler{PodLabels: make(map[string]string)},
			},
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				Obj(),
			wantObjs: []apiruntime.Object{
				&jobsetv1alpha2.JobSet{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-job",
						Namespace: metav1.NamespaceDefault,
						OwnerReferences: []metav1.OwnerReference{
							{APIVersion: trainer.GroupVersion.String(), Kind: trainer.TrainJobKind, Name: "test-job", Controller: ptr.To(true)},
						},
					},
					Spec: jobsetv1alpha2.JobSetSpec{
						ReplicatedJobs: []jobsetv1alpha2.ReplicatedJob{
							{
								Name:     constants.Node,
								Replicas: 0,
								Template: batchv1.JobTemplateSpec{
									Spec: batchv1.JobSpec{
										Template: corev1.PodTemplateSpec{
											Spec: corev1.PodSpec{
												InitContainers: []corev1.Container{
													{
														Name:    "nccl-check",
														Image:   "nccl-test:latest",
														Command: []string{"/nccl-test"},
														Ports:   []corev1.ContainerPort{{Name: "http", ContainerPort: 8080}},
														VolumeMounts: []corev1.VolumeMount{
															{Name: "mount", MountPath: "/data"},
														},
													},
												},
												Containers: []corev1.Container{
													{Name: constants.Node, Image: "train:latest"},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
		"multiple init containers synced": {
			info: &runtime.Info{
				Labels:      make(map[string]string),
				Annotations: make(map[string]string),
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  constants.Node,
							Count: ptr.To[int32](3),
							InitContainers: []runtime.Container{
								{Name: "driver-check", Image: "driver:latest", Command: []string{"/check-driver"}},
								{Name: "nccl-check", Image: "nccl:latest", Command: []string{"/check-nccl"}},
							},
							Containers: []runtime.Container{
								{Name: constants.Node, Image: "train:latest"},
							},
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithInitContainers(
													corev1ac.Container().WithName("driver-check"),
													corev1ac.Container().WithName("nccl-check"),
												).
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
				Scheduler: &runtime.Scheduler{PodLabels: make(map[string]string)},
			},
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				Obj(),
			wantObjs: []apiruntime.Object{
				&jobsetv1alpha2.JobSet{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-job",
						Namespace: metav1.NamespaceDefault,
						OwnerReferences: []metav1.OwnerReference{
							{APIVersion: trainer.GroupVersion.String(), Kind: trainer.TrainJobKind, Name: "test-job", Controller: ptr.To(true)},
						},
					},
					Spec: jobsetv1alpha2.JobSetSpec{
						ReplicatedJobs: []jobsetv1alpha2.ReplicatedJob{
							{
								Name:     constants.Node,
								Replicas: 0,
								Template: batchv1.JobTemplateSpec{
									Spec: batchv1.JobSpec{
										Template: corev1.PodTemplateSpec{
											Spec: corev1.PodSpec{
												InitContainers: []corev1.Container{
													{Name: "driver-check", Image: "driver:latest", Command: []string{"/check-driver"}},
													{Name: "nccl-check", Image: "nccl:latest", Command: []string{"/check-nccl"}},
												},
												Containers: []corev1.Container{
													{Name: constants.Node, Image: "train:latest"},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
		"auto-append initContainers from podSet when missing from apply configuration": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{{
						Name:           constants.Node,
						InitContainers: []runtime.Container{{Name: "preflight-check", Image: "check:latest", Command: []string{"/run-check"}}},
						Containers:     []runtime.Container{{Name: constants.Node}},
					}},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(jobsetv1alpha2ac.ReplicatedJob().
							WithName(constants.Node).
							WithTemplate(batchv1ac.JobTemplateSpec().
								WithSpec(batchv1ac.JobSpec().
									WithTemplate(corev1ac.PodTemplateSpec().
										WithSpec(corev1ac.PodSpec().
											WithContainers(corev1ac.Container().WithName(constants.Node)),
										),
									),
								),
							),
						),
				},
				Scheduler: &runtime.Scheduler{PodLabels: make(map[string]string)},
			},
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "trainJob").
				Obj(),
			wantObjs: []apiruntime.Object{
				&jobsetv1alpha2.JobSet{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "trainJob",
						Namespace: metav1.NamespaceDefault,
						OwnerReferences: []metav1.OwnerReference{
							{APIVersion: trainer.GroupVersion.String(), Kind: trainer.TrainJobKind, Name: "trainJob", Controller: ptr.To(true)},
						},
					},
					Spec: jobsetv1alpha2.JobSetSpec{
						ReplicatedJobs: []jobsetv1alpha2.ReplicatedJob{
							{
								Name: constants.Node,
								Template: batchv1.JobTemplateSpec{
									Spec: batchv1.JobSpec{
										Template: corev1.PodTemplateSpec{
											Spec: corev1.PodSpec{
												InitContainers: []corev1.Container{
													{Name: "preflight-check", Image: "check:latest", Command: []string{"/run-check"}},
												},
												Containers: []corev1.Container{
													{Name: constants.Node},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			var cancel func()
			ctx, cancel = context.WithCancel(ctx)
			t.Cleanup(cancel)
			clientBuilder := utiltesting.NewClientBuilder()
			if tc.oldJobSet != nil {
				clientBuilder = clientBuilder.WithObjects(tc.oldJobSet)
			}
			cli := clientBuilder.Build()
			p, err := New(ctx, cli, nil, nil)
			if err != nil {
				t.Fatalf("Failed to initialize JobSet plugin: %v", err)
			}
			objs, err := p.(framework.ComponentBuilderPlugin).Build(ctx, tc.info, tc.trainJob)
			if diff := cmp.Diff(tc.wantError, err, cmp.Comparer(func(x, y error) bool {
				if x == nil || y == nil {
					return x == y
				}
				return x.Error() == y.Error()
			})); len(diff) != 0 {
				t.Errorf("Unexpected error from Build (-want,+got):\n%s", diff)
			}
			if tc.wantError != nil {
				return
			}
			typedObjs, err := utiltesting.ToObject(cli.Scheme(), objs...)
			if err != nil {
				t.Fatalf("Failed to convert objects: %v", err)
			}
			if diff := cmp.Diff(tc.wantObjs, typedObjs,
				cmpopts.SortSlices(func(a, b string) bool { return a < b }),
				cmpopts.SortMaps(func(a, b string) bool { return a < b }),
				cmp.Transformer("", func(in jobsetv1alpha2.JobSet) jobsetv1alpha2.JobSet {
					in.Kind = ""
					in.APIVersion = ""
					for i := range in.OwnerReferences {
						in.OwnerReferences[i].BlockOwnerDeletion = nil
					}
					return in
				}),
			); len(diff) != 0 {
				t.Errorf("Unexpected objects from Build (-want, +got): %s", diff)
			}
		})
	}
}

func TestReconcilerBuilders(t *testing.T) {
	cases := map[string]struct {
		wantBuilders int
	}{
		"jobset plugin returns a reconciler builder to watch JobSets": {
			wantBuilders: 1,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			var cancel func()
			ctx, cancel = context.WithCancel(ctx)
			t.Cleanup(cancel)
			cli := utiltesting.NewClientBuilder().Build()
			p, err := New(ctx, cli, nil, nil)
			if err != nil {
				t.Fatalf("Failed to initialize JobSet plugin: %v", err)
			}
			builders := p.(framework.WatchExtensionPlugin).ReconcilerBuilders()
			if len(builders) != tc.wantBuilders {
				t.Errorf("Unexpected number of reconciler builders: want %d, got %d", tc.wantBuilders, len(builders))
			}
			for i, b := range builders {
				if b == nil {
					t.Errorf("Reconciler builder at index %d is nil", i)
				}
			}
		})
	}
}

func TestStatus(t *testing.T) {
	lastTransitionTime := metav1.Now().Rfc3339Copy()
	errorGetJobSetFromAPI := fmt.Errorf("failed to get JobSet from API during Status")
	errorJobSetNotFound := apierrors.NewNotFound(
		schema.GroupResource{Group: jobsetv1alpha2.GroupVersion.Group, Resource: "jobsets"}, "testing")
	cases := map[string]struct {
		trainJob   *trainer.TrainJob
		jobSet     *jobsetv1alpha2.JobSet
		clientErr  error
		wantStatus *trainer.TrainJobStatus
		wantError  error
	}{
		"error when getting JobSet fails": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "testing").
				Obj(),
			clientErr: errorGetJobSetFromAPI,
			wantError: errorGetJobSetFromAPI,
		},
		"nil status when JobSet is not found and TrainJob is finished": {
			trainJob: func() *trainer.TrainJob {
				trainJob := utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "testing").Obj()
				trainJob.Status.Conditions = []metav1.Condition{{
					Type:               trainer.TrainJobComplete,
					Status:             metav1.ConditionTrue,
					LastTransitionTime: lastTransitionTime,
					Reason:             jobsetconsts.AllJobsCompletedReason,
					Message:            jobsetconsts.AllJobsCompletedMessage,
				}}
				return trainJob
			}(),
		},
		"error when JobSet is not found and TrainJob is not finished": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "testing").
				Obj(),
			clientErr: errorJobSetNotFound,
			wantError: errorJobSetNotFound,
		},
		"empty status when JobSet has no terminal condition": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "testing").
				Obj(),
			jobSet: utiltesting.MakeJobSetWrapper(metav1.NamespaceDefault, "testing").
				Conditions(metav1.Condition{
					Type:    string(jobsetv1alpha2.JobSetSuspended),
					Reason:  jobsetconsts.JobSetSuspendedReason,
					Message: jobsetconsts.JobSetSuspendedMessage,
					Status:  metav1.ConditionFalse,
				}).
				Obj(),
			wantStatus: &trainer.TrainJobStatus{},
		},
		"empty status when JobSet completed condition is not true": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "testing").
				Obj(),
			jobSet: utiltesting.MakeJobSetWrapper(metav1.NamespaceDefault, "testing").
				Conditions(metav1.Condition{
					Type:               string(jobsetv1alpha2.JobSetCompleted),
					LastTransitionTime: lastTransitionTime,
					Message:            jobsetconsts.AllJobsCompletedMessage,
					Reason:             jobsetconsts.AllJobsCompletedReason,
					Status:             metav1.ConditionFalse,
				}).
				Obj(),
			wantStatus: &trainer.TrainJobStatus{},
		},
		"empty status when JobSet failed condition is not true": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "testing").
				Obj(),
			jobSet: utiltesting.MakeJobSetWrapper(metav1.NamespaceDefault, "testing").
				Conditions(metav1.Condition{
					Type:               string(jobsetv1alpha2.JobSetFailed),
					LastTransitionTime: lastTransitionTime,
					Message:            jobsetconsts.FailedJobsMessage,
					Reason:             jobsetconsts.FailedJobsReason,
					Status:             metav1.ConditionFalse,
				}).
				Obj(),
			wantStatus: &trainer.TrainJobStatus{},
		},
		"complete condition is mapped from the JobSet completed condition": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "testing").
				Obj(),
			jobSet: utiltesting.MakeJobSetWrapper(metav1.NamespaceDefault, "testing").
				Conditions(metav1.Condition{
					Type:               string(jobsetv1alpha2.JobSetCompleted),
					LastTransitionTime: lastTransitionTime,
					Message:            jobsetconsts.AllJobsCompletedMessage,
					Reason:             jobsetconsts.AllJobsCompletedReason,
					Status:             metav1.ConditionTrue,
				}).
				Obj(),
			wantStatus: &trainer.TrainJobStatus{
				Conditions: []metav1.Condition{
					{
						Type:               trainer.TrainJobComplete,
						LastTransitionTime: lastTransitionTime,
						Message:            jobsetconsts.AllJobsCompletedMessage,
						Reason:             jobsetconsts.AllJobsCompletedReason,
						Status:             metav1.ConditionTrue,
					},
				},
			},
		},
		"failed condition is mapped from the JobSet failed condition": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "testing").
				Obj(),
			jobSet: utiltesting.MakeJobSetWrapper(metav1.NamespaceDefault, "testing").
				Conditions(metav1.Condition{
					Type:               string(jobsetv1alpha2.JobSetFailed),
					LastTransitionTime: lastTransitionTime,
					Message:            jobsetconsts.FailedJobsMessage,
					Reason:             jobsetconsts.FailedJobsReason,
					Status:             metav1.ConditionTrue,
				}).
				Obj(),
			wantStatus: &trainer.TrainJobStatus{
				Conditions: []metav1.Condition{
					{
						Type:               trainer.TrainJobFailed,
						LastTransitionTime: lastTransitionTime,
						Message:            jobsetconsts.FailedJobsMessage,
						Reason:             jobsetconsts.FailedJobsReason,
						Status:             metav1.ConditionTrue,
					},
				},
			},
		},
		"jobs status is mapped from multiple replicated jobs statuses": {
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "testing").
				Obj(),
			jobSet: utiltesting.MakeJobSetWrapper(metav1.NamespaceDefault, "testing").
				ReplicatedJobsStatuses([]jobsetv1alpha2.ReplicatedJobStatus{
					{
						Name:      constants.DatasetInitializer,
						Ready:     1,
						Succeeded: 1,
						Failed:    0,
						Active:    0,
						Suspended: 0,
					},
					{
						Name:      constants.Node,
						Ready:     2,
						Succeeded: 0,
						Failed:    1,
						Active:    2,
						Suspended: 1,
					},
				}).
				Obj(),
			wantStatus: &trainer.TrainJobStatus{
				JobsStatus: []trainer.JobStatus{
					{
						Name:      constants.DatasetInitializer,
						Ready:     ptr.To[int32](1),
						Succeeded: ptr.To[int32](1),
						Failed:    ptr.To[int32](0),
						Active:    ptr.To[int32](0),
						Suspended: ptr.To[int32](0),
					},
					{
						Name:      constants.Node,
						Ready:     ptr.To[int32](2),
						Succeeded: ptr.To[int32](0),
						Failed:    ptr.To[int32](1),
						Active:    ptr.To[int32](2),
						Suspended: ptr.To[int32](1),
					},
				},
			},
		},
		"stale TrainJob jobs status is replaced by the JobSet replicated jobs status": {
			trainJob: func() *trainer.TrainJob {
				trainJob := utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "testing").Obj()
				trainJob.Status.JobsStatus = []trainer.JobStatus{{
					Name:      "stale-job",
					Ready:     ptr.To[int32](0),
					Succeeded: ptr.To[int32](0),
					Failed:    ptr.To[int32](0),
					Active:    ptr.To[int32](5),
					Suspended: ptr.To[int32](0),
				}}
				return trainJob
			}(),
			jobSet: utiltesting.MakeJobSetWrapper(metav1.NamespaceDefault, "testing").
				ReplicatedJobsStatuses([]jobsetv1alpha2.ReplicatedJobStatus{
					{
						Name:      constants.Node,
						Ready:     1,
						Succeeded: 0,
						Failed:    0,
						Active:    1,
						Suspended: 0,
					},
				}).
				Obj(),
			wantStatus: &trainer.TrainJobStatus{
				JobsStatus: []trainer.JobStatus{
					{
						Name:      constants.Node,
						Ready:     ptr.To[int32](1),
						Succeeded: ptr.To[int32](0),
						Failed:    ptr.To[int32](0),
						Active:    ptr.To[int32](1),
						Suspended: ptr.To[int32](0),
					},
				},
			},
		},
		"existing TrainJob status conditions are preserved": {
			trainJob: func() *trainer.TrainJob {
				trainJob := utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "testing").Obj()
				trainJob.Status.Conditions = []metav1.Condition{{
					Type:               trainer.TrainJobSuspended,
					Status:             metav1.ConditionFalse,
					LastTransitionTime: lastTransitionTime,
					Reason:             trainer.TrainJobResumedReason,
					Message:            "TrainJob is resumed",
				}}
				return trainJob
			}(),
			jobSet: utiltesting.MakeJobSetWrapper(metav1.NamespaceDefault, "testing").
				Conditions(metav1.Condition{
					Type:               string(jobsetv1alpha2.JobSetCompleted),
					LastTransitionTime: lastTransitionTime,
					Message:            jobsetconsts.AllJobsCompletedMessage,
					Reason:             jobsetconsts.AllJobsCompletedReason,
					Status:             metav1.ConditionTrue,
				}).
				Obj(),
			wantStatus: &trainer.TrainJobStatus{
				Conditions: []metav1.Condition{
					{
						Type:               trainer.TrainJobSuspended,
						Status:             metav1.ConditionFalse,
						LastTransitionTime: lastTransitionTime,
						Reason:             trainer.TrainJobResumedReason,
						Message:            "TrainJob is resumed",
					},
					{
						Type:               trainer.TrainJobComplete,
						LastTransitionTime: lastTransitionTime,
						Message:            jobsetconsts.AllJobsCompletedMessage,
						Reason:             jobsetconsts.AllJobsCompletedReason,
						Status:             metav1.ConditionTrue,
					},
				},
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			var cancel func()
			ctx, cancel = context.WithCancel(ctx)
			t.Cleanup(cancel)

			clientBuilder := utiltesting.NewClientBuilder()
			if tc.jobSet != nil {
				clientBuilder = clientBuilder.WithObjects(tc.jobSet)
			}
			if tc.clientErr != nil {
				clientBuilder = clientBuilder.WithInterceptorFuncs(interceptor.Funcs{
					Get: func(ctx context.Context, cli client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						if _, ok := obj.(*jobsetv1alpha2.JobSet); ok {
							return tc.clientErr
						}
						return cli.Get(ctx, key, obj, opts...)
					},
				})
			}
			cli := clientBuilder.Build()

			p, err := New(ctx, cli, nil, nil)
			if err != nil {
				t.Fatalf("Failed to initialize JobSet plugin: %v", err)
			}
			gotStatus, gotErr := p.(framework.TrainJobStatusPlugin).Status(ctx, tc.trainJob)
			if diff := cmp.Diff(tc.wantError, gotErr, cmpopts.EquateErrors()); len(diff) != 0 {
				t.Errorf("Unexpected error from Status (-want,+got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.wantStatus, gotStatus); len(diff) != 0 {
				t.Errorf("Unexpected status from Status (-want,+got):\n%s", diff)
			}
		})
	}
}
