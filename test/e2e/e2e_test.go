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

package e2e

import (
	"time"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	jobsetv1alpha2 "sigs.k8s.io/jobset/api/jobset/v1alpha2"
	jobsetconsts "sigs.k8s.io/jobset/pkg/constants"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	optutil "github.com/kubeflow/trainer/v2/pkg/util/optimizationjob"
	testingutil "github.com/kubeflow/trainer/v2/pkg/util/testing"
	"github.com/kubeflow/trainer/v2/test/util"

	_ "embed"
)

const (
	torchRuntime     = "torch-distributed"
	deepSpeedRuntime = "deepspeed-distributed"
	jaxRuntime       = "jax-distributed"
	xgboostRuntime   = "xgboost-distributed"
	fluxRuntime      = "flux-distributed"

	intelMPIStubRuntime = "mpi-intel-stub"
	mpichStubRuntime    = "mpi-mpich-stub"

	openMPI4Image = "mpioperator/mpi-pi:v0.6.0-openmpi@sha256:ed7ece27c8e909fa96664d09f920781a399c7ae7074c2460b18775fa4262c6a8"
)

//go:embed testdata/status_update.py
var statusUpdateScript string

var _ = ginkgo.Describe("TrainJob e2e", func() {
	// Each test runs in a separate namespace.
	var ns *corev1.Namespace

	// Create test namespace before each test.
	ginkgo.BeforeEach(func() {
		ns = &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				GenerateName: "e2e-",
			},
		}
		gomega.Expect(k8sClient.Create(ctx, ns)).To(gomega.Succeed())

		// Wait for namespace to exist before proceeding with test.
		gomega.Eventually(func(g gomega.Gomega) {
			g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ns), ns)).Should(gomega.Succeed())
		}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
	})

	// Delete test namespace after each test.
	ginkgo.AfterEach(func() {
		// Delete test namespace after each test.
		gomega.Expect(k8sClient.Delete(ctx, ns)).To(gomega.Succeed())
	})

	// These tests create TrainJob that reference supported runtime without any additional changes.
	ginkgo.When("Creating TrainJob to perform the PyTorch workload", func() {
		// Verify the `torch-distributed` ClusterTrainingRuntime.
		ginkgo.It("should create TrainJob with PyTorch runtime reference", func() {
			// Create a TrainJob.
			trainJob := testingutil.MakeTrainJobWrapper(ns.Name, "e2e-test-torch").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), torchRuntime).
				Obj()

			ginkgo.By("Create a TrainJob with torch-distributed runtime reference", func() {
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())
			})

			// Wait for jobs to become active
			ginkgo.By("Wait for TrainJob jobs to become active", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.JobsStatus).Should(gomega.BeComparableTo([]trainer.JobStatus{
						{
							Name:      constants.Node,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(0)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(1)),
							Suspended: ptr.To(int32(0)),
						},
					}, util.SortJobsStatus))
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})

			// Wait for TrainJob to be in Succeeded status with all jobs succeeded.
			ginkgo.By("Wait for TrainJob to be in Succeeded status with all jobs succeeded", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobComplete,
							Status:  metav1.ConditionTrue,
							Reason:  jobsetconsts.AllJobsCompletedReason,
							Message: jobsetconsts.AllJobsCompletedMessage,
						},
					}, util.IgnoreConditions))
					g.Expect(gotTrainJob.Status.JobsStatus).Should(gomega.BeComparableTo([]trainer.JobStatus{
						{
							Name:      constants.Node,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(1)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
					}, util.SortJobsStatus))
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})
		})
	})

	ginkgo.When("Creating TrainJob to perform DeepSpeed workload", func() {
		// Verify the `deepspeed-distributed` ClusterTrainingRuntime.
		ginkgo.It("should create TrainJob with DeepSpeed runtime reference", func() {
			// Create a multi-node MPI TrainJob.
			trainJob := testingutil.MakeTrainJobWrapper(ns.Name, "e2e-test-deepspeed").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), deepSpeedRuntime).
				Trainer(&trainer.Trainer{
					NumNodes: ptr.To(int32(2)),
					// Verify MPI ranks run across both expected nodes.
					Command: []string{"sh", "-c", `test "$(mpirun hostname | sort -u | wc -l)" -eq 2`},
				}).
				Obj()

			ginkgo.By("Create a TrainJob with deepspeed-distributed runtime reference", func() {
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())
			})

			// Wait for jobs to become active
			ginkgo.By("Wait for TrainJob jobs to become active", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					nodeStatus, ok := jobStatusByName(gotTrainJob.Status.JobsStatus, constants.Node)
					g.Expect(ok).Should(gomega.BeTrue())
					g.Expect(nodeStatus.Active).Should(gomega.Equal(ptr.To(int32(1))))
					g.Expect(nodeStatus.Failed).Should(gomega.Equal(ptr.To(int32(0))))
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})

			// Wait for TrainJob to be in Succeeded status.
			ginkgo.By("Wait for TrainJob to be in Succeeded status", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobComplete,
							Status:  metav1.ConditionTrue,
							Reason:  jobsetconsts.AllJobsCompletedReason,
							Message: jobsetconsts.AllJobsCompletedMessage,
						},
					}, util.IgnoreConditions))
					launcherStatus, ok := jobStatusByName(gotTrainJob.Status.JobsStatus, constants.Launcher)
					g.Expect(ok).Should(gomega.BeTrue())
					g.Expect(launcherStatus.Succeeded).Should(gomega.Equal(ptr.To(int32(1))))
					g.Expect(launcherStatus.Failed).Should(gomega.Equal(ptr.To(int32(0))))

					nodeStatus, ok := jobStatusByName(gotTrainJob.Status.JobsStatus, constants.Node)
					g.Expect(ok).Should(gomega.BeTrue())
					g.Expect(nodeStatus.Failed).Should(gomega.Equal(ptr.To(int32(0))))
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})
		})
	})

	ginkgo.When("Creating TrainJob to perform OpenMPI 4.0 workload", func() {
		// Use the DeepSpeed runtime, but set the OpenMPI 4.0 image.
		ginkgo.It("should create TrainJob with DeepSpeed runtime reference and OpenMPI 4.0 image", func() {
			// Create a multi-node MPI TrainJob.
			trainJob := testingutil.MakeTrainJobWrapper(ns.Name, "e2e-test-openmpi4").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), deepSpeedRuntime).
				Trainer(&trainer.Trainer{
					Image:    ptr.To(openMPI4Image),
					NumNodes: ptr.To(int32(2)),
					// Verify MPI ranks run across both expected nodes.
					Command: []string{"sh", "-c", `test "$(mpirun hostname | sort -u | wc -l)" -eq 2`},
				}).
				Obj()

			ginkgo.By("Create a TrainJob with deepspeed-distributed runtime reference and the OpenMPI 4.0 image", func() {
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())
			})

			// Wait for jobs to become active
			ginkgo.By("Wait for TrainJob jobs to become active", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					nodeStatus, ok := jobStatusByName(gotTrainJob.Status.JobsStatus, constants.Node)
					g.Expect(ok).Should(gomega.BeTrue())
					g.Expect(nodeStatus.Active).Should(gomega.Equal(ptr.To(int32(1))))
					g.Expect(nodeStatus.Failed).Should(gomega.Equal(ptr.To(int32(0))))
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})

			// Wait for TrainJob to be in Succeeded status.
			ginkgo.By("Wait for TrainJob to be in Succeeded status", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobComplete,
							Status:  metav1.ConditionTrue,
							Reason:  jobsetconsts.AllJobsCompletedReason,
							Message: jobsetconsts.AllJobsCompletedMessage,
						},
					}, util.IgnoreConditions))
					launcherStatus, ok := jobStatusByName(gotTrainJob.Status.JobsStatus, constants.Launcher)
					g.Expect(ok).Should(gomega.BeTrue())
					g.Expect(launcherStatus.Succeeded).Should(gomega.Equal(ptr.To(int32(1))))
					g.Expect(launcherStatus.Failed).Should(gomega.Equal(ptr.To(int32(0))))

					nodeStatus, ok := jobStatusByName(gotTrainJob.Status.JobsStatus, constants.Node)
					g.Expect(ok).Should(gomega.BeTrue())
					g.Expect(nodeStatus.Failed).Should(gomega.Equal(ptr.To(int32(0))))
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})
		})
	})

	ginkgo.When("Creating TrainJob to perform Intel MPI workload", func() {
		ginkgo.It("should create TrainJob with Intel MPI stub runtime reference", func() {
			ginkgo.By("Create the mpi-intel-stub ClusterTrainingRuntime", func() {
				runtime := &trainer.ClusterTrainingRuntime{
					ObjectMeta: metav1.ObjectMeta{
						Name:   intelMPIStubRuntime,
						Labels: map[string]string{"trainer.kubeflow.org/framework": "mpi"},
					},
					Spec: trainer.TrainingRuntimeSpec{
						MLPolicy: &trainer.MLPolicy{
							NumNodes: ptr.To(int32(1)),
							MLPolicySource: trainer.MLPolicySource{
								MPI: &trainer.MPIMLPolicySource{
									NumProcPerNode:    ptr.To(int32(1)),
									MPIImplementation: ptr.To(trainer.MPIImplementationIntel),
									SSHAuthMountPath:  ptr.To("/root/.ssh"),
									RunLauncherAsNode: ptr.To(false),
								},
							},
						},
						Template: trainer.JobSetTemplateSpec{
							Spec: jobsetv1alpha2.JobSetSpec{
								Network: &jobsetv1alpha2.Network{
									PublishNotReadyAddresses: ptr.To(true),
								},
								SuccessPolicy: &jobsetv1alpha2.SuccessPolicy{
									Operator:             jobsetv1alpha2.OperatorAll,
									TargetReplicatedJobs: []string{constants.Launcher},
								},
								ReplicatedJobs: []jobsetv1alpha2.ReplicatedJob{
									{
										Name: constants.Launcher,
										Template: batchv1.JobTemplateSpec{
											ObjectMeta: metav1.ObjectMeta{
												Labels: map[string]string{
													"trainer.kubeflow.org/trainjob-ancestor-step": "trainer",
												},
											},
											Spec: batchv1.JobSpec{
												Template: corev1.PodTemplateSpec{
													Spec: corev1.PodSpec{
														Containers: []corev1.Container{{
															Name:    constants.Node,
															Image:   "busybox",
															Command: []string{"sh", "-c", "sleep 5"},
														}},
													},
												},
											},
										},
									},
									{
										Name: constants.Node,
										Template: batchv1.JobTemplateSpec{
											Spec: batchv1.JobSpec{
												Template: corev1.PodTemplateSpec{
													Spec: corev1.PodSpec{
														Containers: []corev1.Container{{
															Name:    constants.Node,
															Image:   "busybox",
															Command: []string{"sh", "-c", "sleep 120"},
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
				}
				gomega.Expect(k8sClient.Create(ctx, runtime)).Should(gomega.Succeed())
				ginkgo.DeferCleanup(k8sClient.Delete, runtime)
			})

			trainJob := testingutil.MakeTrainJobWrapper(ns.Name, "e2e-test-intel-mpi").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), intelMPIStubRuntime).
				Obj()

			ginkgo.By("Create a TrainJob with mpi-intel-stub runtime reference", func() {
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())
			})

			ginkgo.By("Wait for TrainJob jobs to become active", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.JobsStatus).Should(gomega.BeComparableTo([]trainer.JobStatus{
						{
							Name:      constants.Launcher,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(0)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(1)),
							Suspended: ptr.To(int32(0)),
						},
						{
							Name:      constants.Node,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(0)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(1)),
							Suspended: ptr.To(int32(0)),
						},
					}, util.SortJobsStatus))
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.By("Wait for TrainJob to be in Succeeded status", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobComplete,
							Status:  metav1.ConditionTrue,
							Reason:  jobsetconsts.AllJobsCompletedReason,
							Message: jobsetconsts.AllJobsCompletedMessage,
						},
					}, util.IgnoreConditions))
					g.Expect(gotTrainJob.Status.JobsStatus).Should(gomega.BeComparableTo([]trainer.JobStatus{
						{
							Name:      constants.Launcher,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(1)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
						{
							Name:      constants.Node,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(0)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
					}, util.SortJobsStatus))
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})
		})
	})

	ginkgo.When("Creating TrainJob to perform MPICH workload", func() {
		ginkgo.It("should create TrainJob with MPICH stub runtime reference", func() {
			ginkgo.By("Create the mpi-mpich-stub ClusterTrainingRuntime", func() {
				runtime := &trainer.ClusterTrainingRuntime{
					ObjectMeta: metav1.ObjectMeta{
						Name:   mpichStubRuntime,
						Labels: map[string]string{"trainer.kubeflow.org/framework": "mpi"},
					},
					Spec: trainer.TrainingRuntimeSpec{
						MLPolicy: &trainer.MLPolicy{
							NumNodes: ptr.To(int32(1)),
							MLPolicySource: trainer.MLPolicySource{
								MPI: &trainer.MPIMLPolicySource{
									NumProcPerNode:    ptr.To(int32(1)),
									MPIImplementation: ptr.To(trainer.MPIImplementationMPICH),
									SSHAuthMountPath:  ptr.To("/root/.ssh"),
									RunLauncherAsNode: ptr.To(false),
								},
							},
						},
						Template: trainer.JobSetTemplateSpec{
							Spec: jobsetv1alpha2.JobSetSpec{
								Network: &jobsetv1alpha2.Network{
									PublishNotReadyAddresses: ptr.To(true),
								},
								SuccessPolicy: &jobsetv1alpha2.SuccessPolicy{
									Operator:             jobsetv1alpha2.OperatorAll,
									TargetReplicatedJobs: []string{constants.Launcher},
								},
								ReplicatedJobs: []jobsetv1alpha2.ReplicatedJob{
									{
										Name: constants.Launcher,
										Template: batchv1.JobTemplateSpec{
											ObjectMeta: metav1.ObjectMeta{
												Labels: map[string]string{
													"trainer.kubeflow.org/trainjob-ancestor-step": "trainer",
												},
											},
											Spec: batchv1.JobSpec{
												Template: corev1.PodTemplateSpec{
													Spec: corev1.PodSpec{
														Containers: []corev1.Container{{
															Name:    constants.Node,
															Image:   "busybox",
															Command: []string{"sh", "-c", "sleep 5"},
														}},
													},
												},
											},
										},
									},
									{
										Name: constants.Node,
										Template: batchv1.JobTemplateSpec{
											Spec: batchv1.JobSpec{
												Template: corev1.PodTemplateSpec{
													Spec: corev1.PodSpec{
														Containers: []corev1.Container{{
															Name:    constants.Node,
															Image:   "busybox",
															Command: []string{"sh", "-c", "sleep 120"},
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
				}
				gomega.Expect(k8sClient.Create(ctx, runtime)).Should(gomega.Succeed())
				ginkgo.DeferCleanup(k8sClient.Delete, runtime)
			})

			trainJob := testingutil.MakeTrainJobWrapper(ns.Name, "e2e-test-mpich").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), mpichStubRuntime).
				Obj()

			ginkgo.By("Create a TrainJob with mpi-mpich-stub runtime reference", func() {
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())
			})

			ginkgo.By("Wait for TrainJob jobs to become active", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					nodeStatus, ok := jobStatusByName(gotTrainJob.Status.JobsStatus, constants.Node)
					g.Expect(ok).Should(gomega.BeTrue())
					g.Expect(nodeStatus.Active).Should(gomega.Equal(ptr.To(int32(1))))
					g.Expect(nodeStatus.Failed).Should(gomega.Equal(ptr.To(int32(0))))
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.By("Wait for TrainJob to be in Succeeded status", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobComplete,
							Status:  metav1.ConditionTrue,
							Reason:  jobsetconsts.AllJobsCompletedReason,
							Message: jobsetconsts.AllJobsCompletedMessage,
						},
					}, util.IgnoreConditions))
					launcherStatus, ok := jobStatusByName(gotTrainJob.Status.JobsStatus, constants.Launcher)
					g.Expect(ok).Should(gomega.BeTrue())
					g.Expect(launcherStatus.Succeeded).Should(gomega.Equal(ptr.To(int32(1))))
					g.Expect(launcherStatus.Failed).Should(gomega.Equal(ptr.To(int32(0))))

					nodeStatus, ok := jobStatusByName(gotTrainJob.Status.JobsStatus, constants.Node)
					g.Expect(ok).Should(gomega.BeTrue())
					g.Expect(nodeStatus.Failed).Should(gomega.Equal(ptr.To(int32(0))))
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})
		})
	})

	ginkgo.When("Creating TrainJob to perform JAX workload", func() {
		// Verify the `jax-distributed` ClusterTrainingRuntime.
		ginkgo.It("should create TrainJob with JAX runtime reference", func() {
			// Create a TrainJob.
			trainJob := testingutil.MakeTrainJobWrapper(ns.Name, "e2e-test-jax").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), jaxRuntime).
				Obj()

			ginkgo.By("Create a TrainJob with jax-distributed runtime reference", func() {
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())
			})

			// Wait for jobs to become active
			ginkgo.By("Wait for TrainJob jobs to become active", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.JobsStatus).Should(gomega.BeComparableTo([]trainer.JobStatus{
						{
							Name:      constants.Node,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(0)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(1)),
							Suspended: ptr.To(int32(0)),
						},
					}, util.SortJobsStatus))
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})

			// Wait for TrainJob to be in Succeeded status with all jobs succeeded.
			ginkgo.By("Wait for TrainJob to be in Succeeded status with all jobs succeeded", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobComplete,
							Status:  metav1.ConditionTrue,
							Reason:  jobsetconsts.AllJobsCompletedReason,
							Message: jobsetconsts.AllJobsCompletedMessage,
						},
					}, util.IgnoreConditions))
					g.Expect(gotTrainJob.Status.JobsStatus).Should(gomega.BeComparableTo([]trainer.JobStatus{
						{
							Name:      constants.Node,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(1)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
					}, util.SortJobsStatus))
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})
		})
	})

	ginkgo.When("Creating TrainJob to perform XGBoost workload", func() {
		// Verify the `xgboost-distributed` ClusterTrainingRuntime.
		ginkgo.It("should create TrainJob with XGBoost runtime reference", func() {
			// Create a TrainJob.
			trainJob := testingutil.MakeTrainJobWrapper(ns.Name, "e2e-test-xgboost").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), xgboostRuntime).
				Obj()

			ginkgo.By("Create a TrainJob with xgboost-distributed runtime reference", func() {
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())
			})

			// Wait for jobs to become active
			ginkgo.By("Wait for TrainJob jobs to become active", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.JobsStatus).Should(gomega.BeComparableTo([]trainer.JobStatus{
						{
							Name:      constants.Node,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(0)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(1)),
							Suspended: ptr.To(int32(0)),
						},
					}, util.SortJobsStatus))
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})

			// Wait for TrainJob to be in Succeeded status with all jobs succeeded.
			ginkgo.By("Wait for TrainJob to be in Succeeded status with all jobs succeeded", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobComplete,
							Status:  metav1.ConditionTrue,
							Reason:  jobsetconsts.AllJobsCompletedReason,
							Message: jobsetconsts.AllJobsCompletedMessage,
						},
					}, util.IgnoreConditions))
					g.Expect(gotTrainJob.Status.JobsStatus).Should(gomega.BeComparableTo([]trainer.JobStatus{
						{
							Name:      constants.Node,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(1)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
					}, util.SortJobsStatus))
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})
		})
	})

	ginkgo.When("Creating TrainJob to perform Flux workload", func() {
		ginkgo.It("should create TrainJob with Flux runtime reference", func() {
			trainJob := testingutil.MakeTrainJobWrapper(ns.Name, "e2e-test-flux").
				RuntimeRef(
					trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind),
					fluxRuntime,
				).
				Trainer(
					testingutil.MakeTrainJobTrainerWrapper().
						NumNodes(2).
						Container(
							"ubuntu:22.04",
							[]string{"flux", "getattr", "rank"},
							nil,
							corev1.ResourceList{},
						).
						Obj(),
				).
				Obj()

			ginkgo.By("Create a TrainJob with flux-distributed runtime reference", func() {
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())
			})

			ginkgo.By("Wait for TrainJob jobs to become active", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.JobsStatus).Should(gomega.BeComparableTo([]trainer.JobStatus{
						{
							Name:      constants.Node,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(0)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(1)),
							Suspended: ptr.To(int32(0)),
						},
					}, util.SortJobsStatus))
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.By("Wait for TrainJob to be in Succeeded status with all jobs succeeded", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobComplete,
							Status:  metav1.ConditionTrue,
							Reason:  jobsetconsts.AllJobsCompletedReason,
							Message: jobsetconsts.AllJobsCompletedMessage,
						},
					}, util.IgnoreConditions))
					g.Expect(gotTrainJob.Status.JobsStatus).Should(gomega.BeComparableTo([]trainer.JobStatus{
						{
							Name:      constants.Node,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(1)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
					}, util.SortJobsStatus))
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})
		})
	})

	ginkgo.When("Creating a TrainJob with RuntimePatches", func() {
		ginkgo.It("should preserve user-provided manager fields", func() {
			userTime := metav1.NewTime(time.Now().Add(-time.Hour).Truncate(time.Second))

			trainJob := testingutil.MakeTrainJobWrapper(ns.Name, "e2e-test").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), torchRuntime).
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/manager-one",
						Time:    &userTime,
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("test-sa-1"),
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
						Manager: "kueue.k8s.io/manager",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														ServiceAccountName: ptr.To("test-sa-2"),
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
				Obj()

			ginkgo.By("Create a TrainJob with RuntimePatches", func() {
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())
			})

			ginkgo.By("Verify user-provided Time is preserved for test.io/manager-one and Time is set for kueue.k8s.io/manager", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Spec.RuntimePatches).Should(gomega.HaveLen(2))
					g.Expect(gotTrainJob.Spec.RuntimePatches[0].Manager).To(gomega.Equal("test.io/manager-one"))
					g.Expect(gotTrainJob.Spec.RuntimePatches[0].Time).ShouldNot(gomega.BeNil())
					g.Expect(gotTrainJob.Spec.RuntimePatches[0].Time.Equal(&userTime)).To(gomega.BeTrue())
					g.Expect(gotTrainJob.Spec.RuntimePatches[1].Manager).To(gomega.Equal("kueue.k8s.io/manager"))
					g.Expect(gotTrainJob.Spec.RuntimePatches[1].Time).ShouldNot(gomega.BeNil())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})
		})

		ginkgo.It("should update Time only for the changed patch on update", func() {
			userTime := metav1.NewTime(time.Now().Add(-time.Hour).Truncate(time.Second))
			newPatchTime := metav1.NewTime(time.Now().Add(-30 * time.Minute).Truncate(time.Second))

			trainJob := testingutil.MakeTrainJobWrapper(ns.Name, "e2e-update-time").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), torchRuntime).
				Suspend(true).
				RuntimePatches([]trainer.RuntimePatch{
					{
						Manager: "test.io/unchanged",
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														NodeSelector: map[string]string{"zone": "keep"},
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
						Manager: "test.io/will-change",
						Time:    &userTime,
						TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
							Template: &trainer.JobSetTemplatePatch{
								Spec: &trainer.JobSetSpecPatch{
									ReplicatedJobs: []trainer.ReplicatedJobPatch{{
										Name: constants.Node,
										Template: &trainer.JobTemplatePatch{
											Spec: &trainer.JobSpecPatch{
												Template: &trainer.PodTemplatePatch{
													Spec: &trainer.PodSpecPatch{
														NodeSelector: map[string]string{"zone": "old"},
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
				Obj()

			ginkgo.By("Create a suspended TrainJob with two RuntimePatches", func() {
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())
			})

			var unchangedTime *metav1.Time
			ginkgo.By("Record the original Time values and verify user-provided Time is preserved", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Spec.RuntimePatches).Should(gomega.HaveLen(2))
					g.Expect(gotTrainJob.Spec.RuntimePatches[0].Time).ShouldNot(gomega.BeNil())
					// User-provided Time for test.io/will-change must be preserved on create.
					g.Expect(gotTrainJob.Spec.RuntimePatches[1].Time).ShouldNot(gomega.BeNil())
					g.Expect(gotTrainJob.Spec.RuntimePatches[1].Time.Equal(&userTime)).To(gomega.BeTrue())
					unchangedTime = gotTrainJob.Spec.RuntimePatches[0].Time.DeepCopy()
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			// metav1.Time serializes to second precision (RFC3339), so we must
			// wait at least one second to guarantee distinguishable timestamps.
			time.Sleep(time.Second)

			ginkgo.By("Update the second RuntimePatch and add two new patches", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					gotTrainJob.Spec.RuntimePatches[1].TrainingRuntimeSpec.Template.Spec.ReplicatedJobs[0].
						Template.Spec.Template.Spec.NodeSelector = map[string]string{"zone": "new"}
					// New patch without Time: webhook should stamp it.
					gotTrainJob.Spec.RuntimePatches = append(gotTrainJob.Spec.RuntimePatches, trainer.RuntimePatch{
						Manager: "test.io/new-no-time",
					})
					// New patch with user-provided Time: should be preserved.
					gotTrainJob.Spec.RuntimePatches = append(gotTrainJob.Spec.RuntimePatches, trainer.RuntimePatch{
						Manager: "test.io/new-with-time",
						Time:    &newPatchTime,
					})
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.By("Verify Time behaviour for all patches after update", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Spec.RuntimePatches).Should(gomega.HaveLen(4))
					// Unchanged pre-existing patch: Time must be preserved.
					g.Expect(gotTrainJob.Spec.RuntimePatches[0].Time).ShouldNot(gomega.BeNil())
					g.Expect(gotTrainJob.Spec.RuntimePatches[0].Time.Equal(unchangedTime)).To(gomega.BeTrue())
					// Changed pre-existing patch: user-provided Time must be replaced.
					g.Expect(gotTrainJob.Spec.RuntimePatches[1].Time).ShouldNot(gomega.BeNil())
					g.Expect(gotTrainJob.Spec.RuntimePatches[1].Time.Equal(&userTime)).To(gomega.BeFalse())
					// New patch without Time: webhook must stamp it.
					g.Expect(gotTrainJob.Spec.RuntimePatches[2].Time).ShouldNot(gomega.BeNil())
					// New patch with user-provided Time: must be preserved.
					g.Expect(gotTrainJob.Spec.RuntimePatches[3].Time).ShouldNot(gomega.BeNil())
					g.Expect(gotTrainJob.Spec.RuntimePatches[3].Time.Equal(&newPatchTime)).To(gomega.BeTrue())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})
		})
	})

	ginkgo.When("Creating a TrainJob managed by an external controller", func() {
		ginkgo.It("should not be reconciled by the built-in controller", func() {
			trainJob := testingutil.MakeTrainJobWrapper(ns.Name, "e2e-test-managed-by").
				ManagedBy("kueue.x-k8s.io/multikueue").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), torchRuntime).
				Obj()
			trainJobKey := client.ObjectKeyFromObject(trainJob)

			ginkgo.By("Create a TrainJob managed by MultiKueue", func() {
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())
			})

			ginkgo.By("Ensuring the built-in controller neither creates a JobSet nor sets any status", func() {
				gomega.Consistently(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &jobsetv1alpha2.JobSet{})).Should(testingutil.BeNotFoundError())
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeEmpty())
				}, 15*time.Second, util.Interval).Should(gomega.Succeed())
			})
		})
	})

	ginkgo.When("Creating a TrainJob with Resource Timeouts", func() {
		ginkgo.It("should fail the TrainJob with DeadlineExceeded when active timeout expires", func() {
			deadline := int64(10)
			trainJob := testingutil.MakeTrainJobWrapper(ns.Name, "e2e-deadline-job").
				RuntimeRef(trainer.GroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), torchRuntime).
				ActiveDeadlineSeconds(deadline).
				Obj()

			trainJob.Spec.Trainer = &trainer.Trainer{
				Image:   ptr.To("busybox"),
				Command: []string{"/bin/sh", "-c", "sleep 600"},
			}
			gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

			trainJobKey := client.ObjectKeyFromObject(trainJob)

			ginkgo.By("Waiting for TrainJob to fail due to deadline")
			gomega.Eventually(func(g gomega.Gomega) {
				gotTrainJob := &trainer.TrainJob{}
				g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
				g.Expect(gotTrainJob.Status.Conditions).Should(gomega.ContainElement(gomega.HaveField("Reason", trainer.TrainJobDeadlineExceededReason)))
			}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())

			ginkgo.By("Ensuring the underlying JobSet is deleted")
			gomega.Eventually(func(g gomega.Gomega) {
				g.Expect(k8sClient.Get(ctx, trainJobKey, &jobsetv1alpha2.JobSet{})).Should(testingutil.BeNotFoundError())
			}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
		})
	})

	ginkgo.When("Creating TrainJob with runtime status server instrumentation", func() {
		ginkgo.It("should inject runtime configuration which allows the runtime status endpoint to be called", func() {
			// Create a TrainJob that sends a single runtime status update and exits
			trainJob := testingutil.MakeTrainJobWrapper(ns.Name, "e2e-test-runtime-status").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), torchRuntime).
				Trainer(&trainer.Trainer{
					Command: []string{"python3", "-c"},
					Args:    []string{statusUpdateScript},
				}).
				Obj()

			ginkgo.By("Create a TrainJob that will call the runtime-status endpoint", func() {
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())
			})

			ginkgo.By("Verify trainerStatus is updated with runtime status information", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())

					// Verify trainerStatus is not nil
					g.Expect(gotTrainJob.Status.TrainerStatus).ShouldNot(gomega.BeNil())

					// Verify progress percentage
					g.Expect(gotTrainJob.Status.TrainerStatus.ProgressPercentage).ShouldNot(gomega.BeNil())
					g.Expect(*gotTrainJob.Status.TrainerStatus.ProgressPercentage).Should(gomega.Equal(int32(42)))

					// Verify estimated remaining seconds
					g.Expect(gotTrainJob.Status.TrainerStatus.EstimatedRemainingSeconds).ShouldNot(gomega.BeNil())
					g.Expect(*gotTrainJob.Status.TrainerStatus.EstimatedRemainingSeconds).Should(gomega.Equal(int32(120)))

					// Verify metrics
					g.Expect(gotTrainJob.Status.TrainerStatus.Metrics).Should(gomega.HaveLen(2))
					g.Expect(gotTrainJob.Status.TrainerStatus.Metrics[0].Name).Should(gomega.Equal("loss"))
					g.Expect(gotTrainJob.Status.TrainerStatus.Metrics[0].Value).Should(gomega.Equal("0.123"))
					g.Expect(gotTrainJob.Status.TrainerStatus.Metrics[1].Name).Should(gomega.Equal("accuracy"))
					g.Expect(gotTrainJob.Status.TrainerStatus.Metrics[1].Value).Should(gomega.Equal("0.95"))

					// Verify lastUpdatedTime is set
					g.Expect(gotTrainJob.Status.TrainerStatus.LastUpdatedTime.IsZero()).Should(gomega.BeFalse())
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.By("Wait for TrainJob to be in Succeeded status", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobComplete,
							Status:  metav1.ConditionTrue,
							Reason:  jobsetconsts.AllJobsCompletedReason,
							Message: jobsetconsts.AllJobsCompletedMessage,
						},
					}, util.IgnoreConditions))
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})
		})
	})

	ginkgo.When("Updating a runtime", func() {
		// These tests ensure that a TrainJob is using a "snapshot" of the runtime from creation time, rather than
		// the latest value of the runtime.
		// This is testing the "snapshot" mechanism from proposals/2599-mutable-runtimes/README.md.

		const (
			// These images are arbitrary, but are chosen to be small and to come from
			// the kubernetes registry to avoid Docker Hub rate limits in CI.
			initialImage = "registry.k8s.io/pause:3.9"
			updatedImage = "registry.k8s.io/pause:3.10"
		)

		initialRuntimeSpec := trainer.TrainingRuntimeSpec{
			Template: trainer.JobSetTemplateSpec{
				Spec: jobsetv1alpha2.JobSetSpec{
					ReplicatedJobs: []jobsetv1alpha2.ReplicatedJob{
						{
							Name: constants.Node,
							Template: batchv1.JobTemplateSpec{
								ObjectMeta: metav1.ObjectMeta{
									Labels: map[string]string{
										constants.LabelTrainJobAncestor: constants.AncestorTrainer,
									},
								},
								Spec: batchv1.JobSpec{
									Template: corev1.PodTemplateSpec{
										Spec: corev1.PodSpec{
											Containers: []corev1.Container{
												{
													Name:    constants.Node,
													Image:   initialImage,
													Command: []string{"/pause"},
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

		updateRuntimeImage := func(spec *trainer.TrainingRuntimeSpec, newImage string) {
			for i, rJob := range spec.Template.Spec.ReplicatedJobs {
				if rJob.Name == constants.Node {
					spec.Template.Spec.ReplicatedJobs[i].Template.Spec.Template.Spec.Containers[0].Image = newImage
				}
			}
		}

		ginkgo.DescribeTable("a suspended TrainJob should use the original runtime configuration and not pick up the new configuration",
			func(runtimeFactory func() client.Object, runtimeKind string) {
				runtime := runtimeFactory()

				ginkgo.By("Creating a "+runtimeKind, func() {
					gomega.Expect(k8sClient.Create(ctx, runtime)).Should(gomega.Succeed())
				})

				ginkgo.DeferCleanup(func() {
					_ = k8sClient.Delete(ctx, runtime)
				})

				// Create a TrainJob that references the runtime
				trainJob := testingutil.MakeTrainJobWrapper(ns.Name, "e2e-test-runtime-update").
					RuntimeRef(trainer.SchemeGroupVersion.WithKind(runtimeKind), runtime.GetName()).
					Obj()

				ginkgo.By("Creating a TrainJob that references the "+runtimeKind, func() {
					gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())
				})

				ginkgo.By("Waiting for TrainJob jobs to become active", func() {
					gomega.Eventually(func(g gomega.Gomega) {
						gotTrainJob := &trainer.TrainJob{}
						g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
						g.Expect(gotTrainJob.Status.JobsStatus).ShouldNot(gomega.BeEmpty())
						for _, jobStatus := range gotTrainJob.Status.JobsStatus {
							g.Expect(*jobStatus.Active).Should(gomega.BeNumerically(">", 0))
						}
					}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
				})

				ginkgo.By("Pausing the TrainJob", func() {
					gomega.Eventually(func(g gomega.Gomega) {
						gotTrainJob := &trainer.TrainJob{}
						g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
						gotTrainJob.Spec.Suspend = ptr.To(true)
						g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
					}, util.Timeout, util.Interval).Should(gomega.Succeed())
				})

				ginkgo.By("Waiting for TrainJob to be suspended", func() {
					gomega.Eventually(func(g gomega.Gomega) {
						gotTrainJob := &trainer.TrainJob{}
						g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
						g.Expect(gotTrainJob.Status.JobsStatus).ShouldNot(gomega.BeEmpty())
						for _, jobStatus := range gotTrainJob.Status.JobsStatus {
							g.Expect(*jobStatus.Suspended).Should(gomega.BeNumerically(">", 0))
						}
					}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
				})

				// Container image is NOT in JobSet's allowed mutable fields for suspended JobSets
				// (only annotations, labels, nodeSelector, tolerations, schedulingGates are allowed)
				ginkgo.By("Updating the runtime with a new container image", func() {
					gomega.Eventually(func(g gomega.Gomega) {
						// Get the runtime with the correct type based on the runtime object
						gotRuntime := runtime.DeepCopyObject().(client.Object)
						g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(runtime), gotRuntime)).Should(gomega.Succeed())

						switch runtimeKind {
						case trainer.TrainingRuntimeKind:
							r := gotRuntime.(*trainer.TrainingRuntime)
							updateRuntimeImage(&r.Spec, updatedImage)
						case trainer.ClusterTrainingRuntimeKind:
							r := gotRuntime.(*trainer.ClusterTrainingRuntime)
							updateRuntimeImage(&r.Spec, updatedImage)
						default:
							ginkgo.Fail("unexpected runtime kind: " + runtimeKind)
						}

						g.Expect(k8sClient.Update(ctx, gotRuntime)).Should(gomega.Succeed())
					}, util.Timeout, util.Interval).Should(gomega.Succeed())
				})

				ginkgo.By("Restarting the TrainJob by unpausing it", func() {
					gomega.Eventually(func(g gomega.Gomega) {
						gotTrainJob := &trainer.TrainJob{}
						g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
						gotTrainJob.Spec.Suspend = ptr.To(false)
						g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
					}, util.Timeout, util.Interval).Should(gomega.Succeed())
				})

				// This will fail if the TrainJob uses the updated runtime rather than the snapshot as the controller will
				// try to update the JobSet image which is immutable.
				ginkgo.By("Verifying the TrainJob jobs become active after resuming", func() {
					gomega.Eventually(func(g gomega.Gomega) {
						gotTrainJob := &trainer.TrainJob{}
						g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).Should(gomega.Succeed())
						g.Expect(gotTrainJob.Status.JobsStatus).ShouldNot(gomega.BeEmpty())
						// Expect jobs to be active (not suspended)
						for _, jobStatus := range gotTrainJob.Status.JobsStatus {
							g.Expect(*jobStatus.Active).Should(gomega.BeNumerically(">", 0))
						}
					}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
				})

				ginkgo.By("Verifying the Runtime snapshot is garbage collected", func() {
					snapshot := &corev1.ConfigMap{}
					snapshotKey := client.ObjectKey{Name: trainJob.Name + "-runtime-snapshot", Namespace: ns.Name}

					// check snapshot exists before deleting to avoid false-positive test result
					gomega.Expect(k8sClient.Get(ctx, snapshotKey, snapshot)).Should(gomega.Succeed())

					// delete the TrainJob and wait for GC
					gomega.Expect(k8sClient.Delete(ctx, trainJob)).Should(gomega.Succeed())
					gomega.Eventually(func(g gomega.Gomega) {
						g.Expect(k8sClient.Get(ctx, snapshotKey, snapshot)).Should(testingutil.BeNotFoundError())
					}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
				})
			},
			ginkgo.Entry("TrainingRuntime",
				func() client.Object {
					return &trainer.TrainingRuntime{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: ns.Name,
							Name:      "test-runtime",
						},
						Spec: *initialRuntimeSpec.DeepCopy(),
					}
				},
				trainer.TrainingRuntimeKind,
			),
			ginkgo.Entry("ClusterTrainingRuntime",
				func() client.Object {
					return &trainer.ClusterTrainingRuntime{
						ObjectMeta: metav1.ObjectMeta{
							Name: "cluster-runtime",
						},
						Spec: *initialRuntimeSpec.DeepCopy(),
					}
				},
				trainer.ClusterTrainingRuntimeKind,
			),
		)
	})
})

func jobStatusByName(statuses []trainer.JobStatus, name string) (trainer.JobStatus, bool) {
	for _, status := range statuses {
		if status.Name == name {
			return status, true
		}
	}
	return trainer.JobStatus{}, false
}

var _ = ginkgo.Describe("OptimizationJob e2e", func() {
	var ns *corev1.Namespace

	// Create test namespace before each test.
	ginkgo.BeforeEach(func() {
		ns = &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				GenerateName: "e2e-optjob-",
			},
		}
		gomega.Expect(k8sClient.Create(ctx, ns)).To(gomega.Succeed())

		// Wait for namespace to exist before proceeding with test.
		gomega.Eventually(func(g gomega.Gomega) {
			g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ns), ns)).Should(gomega.Succeed())
		}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
	})

	// Delete test namespace after each test.
	ginkgo.AfterEach(func() {
		gomega.Expect(k8sClient.Delete(ctx, ns)).To(gomega.Succeed())
	})

	ginkgo.When("Creating OptimizationJob with random search algorithm", func() {
		ginkgo.It("should provision algorithm service, run trials to completion, record best result, and perform cleanup", func() {
			optJob := testingutil.MakeOptimizationJobWrapper(ns.Name, "e2e-random-optjob").
				NumTrials(1).
				ParallelTrials(1).
				SearchAlgorithm(&trainer.SearchAlgorithm{Random: &trainer.RandomAlgorithm{}}).
				Objectives(trainer.Objective{
					Metric:    "accuracy",
					Direction: trainer.ObjectiveDirectionMaximize,
				}).
				Parameters(trainer.Parameter{
					Name: "learning_rate",
					SearchSpace: &trainer.SearchSpace{
						Uniform: trainer.UniformSpace{
							Min:  "0.001",
							Max:  "0.1",
							Type: trainer.ParameterTypeFloat,
						},
					},
				}).
				TrainJobTemplate(trainer.TrainJobTemplateSpec{
					Spec: trainer.TrainJobSpec{
						RuntimeRef: trainer.RuntimeRef{
							Name:     torchRuntime,
							APIGroup: ptr.To(trainer.GroupVersion.Group),
							Kind:     ptr.To(trainer.ClusterTrainingRuntimeKind),
						},
						Trainer: &trainer.Trainer{
							Command: []string{"python3", "-c"},
							Args:    []string{statusUpdateScript},
						},
					},
				}).
				Obj()

			ginkgo.By("Creating the OptimizationJob", func() {
				gomega.Expect(k8sClient.Create(ctx, optJob)).Should(gomega.Succeed())
			})

			deployKey := client.ObjectKey{
				Namespace: ns.Name,
				Name:      optutil.GetAlgorithmServiceName(optJob),
			}

			ginkgo.By("Verifying search algorithm Deployment and Service are created and gRPC ready", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					deploy := &appsv1.Deployment{}
					svc := &corev1.Service{}
					g.Expect(k8sClient.Get(ctx, deployKey, deploy)).Should(gomega.Succeed())
					g.Expect(k8sClient.Get(ctx, deployKey, svc)).Should(gomega.Succeed())
					g.Expect(svc.Spec.Selector[constants.OptimizationJobComponentLabel]).Should(gomega.Equal(constants.SearchAlgorithmComponent))
					g.Expect(deploy.Spec.Template.Spec.Containers).Should(gomega.HaveLen(1))
					g.Expect(deploy.Spec.Template.Labels[constants.OptimizationJobComponentLabel]).Should(gomega.Equal(constants.SearchAlgorithmComponent))
					probe := deploy.Spec.Template.Spec.Containers[0].ReadinessProbe
					g.Expect(probe).ShouldNot(gomega.BeNil())
					g.Expect(probe.GRPC).ShouldNot(gomega.BeNil())
					g.Expect(probe.GRPC.Port).Should(gomega.Equal(constants.SearchAlgorithmServicePort))
					g.Expect(probe.GRPC.Service).Should(gomega.Equal(ptr.To(constants.SearchAlgorithmServiceName)))
					g.Expect(probe.TCPSocket).Should(gomega.BeNil())
					var pods corev1.PodList
					g.Expect(k8sClient.List(ctx, &pods, client.InNamespace(ns.Name), client.MatchingLabels{
						constants.OptimizationJobNameLabel: optJob.Name,
					})).Should(gomega.Succeed())
					g.Expect(deploy.Status.AvailableReplicas).Should(gomega.BeNumerically(">=", 1),
						"deployment status: %+v; pod statuses: %+v", deploy.Status, pods.Items)
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.By("Verifying trial TrainJob is created", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					var trainJobs trainer.TrainJobList
					g.Expect(k8sClient.List(ctx, &trainJobs, client.InNamespace(ns.Name), client.MatchingLabels{
						constants.OptimizationJobNameLabel: optJob.Name,
					})).Should(gomega.Succeed())
					g.Expect(trainJobs.Items).Should(gomega.HaveLen(1))
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.By("Verifying OptimizationJob reaches Complete status", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotOptJob := &trainer.OptimizationJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(optJob), gotOptJob)).Should(gomega.Succeed())
					g.Expect(gotOptJob.Status).ShouldNot(gomega.BeNil())
					cond := meta.FindStatusCondition(gotOptJob.Status.Conditions, constants.OptimizationJobComplete)
					g.Expect(cond).ShouldNot(gomega.BeNil())
					g.Expect(cond.Status).Should(gomega.Equal(metav1.ConditionTrue))
					g.Expect(cond.Reason).Should(gomega.Equal("OptimizationJobCompleted"))
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.By("Verifying best result is populated in OptimizationJob status", func() {
				gotOptJob := &trainer.OptimizationJob{}
				gomega.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(optJob), gotOptJob)).Should(gomega.Succeed())
				gomega.Expect(gotOptJob.Status).ShouldNot(gomega.BeNil())
				gomega.Expect(gotOptJob.Status.Result.TrainJobName).ShouldNot(gomega.BeEmpty())
				gomega.Expect(gotOptJob.Status.Result.Parameters).Should(gomega.ContainElement(
					gomega.HaveField("Name", "learning_rate"),
				))
			})

			ginkgo.By("Verifying automated cleanup deletes algorithm Deployment and Service", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, deployKey, &appsv1.Deployment{})).Should(testingutil.BeNotFoundError())
					g.Expect(k8sClient.Get(ctx, deployKey, &corev1.Service{})).Should(testingutil.BeNotFoundError())
				}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
			})
		})

		ginkgo.It("should fail if unsupported search algorithm is configured", func() {
			optJob := testingutil.MakeOptimizationJobWrapper(ns.Name, "e2e-unsupported-optjob").
				NumTrials(1).
				ParallelTrials(1).
				SearchAlgorithm(&trainer.SearchAlgorithm{Grid: &trainer.GridAlgorithm{}}).
				Objectives(trainer.Objective{
					Metric:    "accuracy",
					Direction: trainer.ObjectiveDirectionMaximize,
				}).
				Parameters(trainer.Parameter{
					Name: "batch_size",
					SearchSpace: &trainer.SearchSpace{
						Categorical: trainer.CategoricalSpace{Choices: []string{"16", "32"}},
					},
				}).
				TrainJobTemplate(trainer.TrainJobTemplateSpec{
					Spec: trainer.TrainJobSpec{
						RuntimeRef: trainer.RuntimeRef{
							Name:     torchRuntime,
							APIGroup: ptr.To(trainer.GroupVersion.Group),
							Kind:     ptr.To(trainer.ClusterTrainingRuntimeKind),
						},
					},
				}).
				Obj()

			ginkgo.By("Creating the OptimizationJob with unsupported Grid algorithm", func() {
				gomega.Expect(k8sClient.Create(ctx, optJob)).Should(gomega.Succeed())
			})

			ginkgo.By("Verifying OptimizationJob transitions to Failed condition", func() {
				gomega.Eventually(func(g gomega.Gomega) {
					gotOptJob := &trainer.OptimizationJob{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(optJob), gotOptJob)).Should(gomega.Succeed())
					g.Expect(gotOptJob.Status).ShouldNot(gomega.BeNil())
					cond := meta.FindStatusCondition(gotOptJob.Status.Conditions, constants.OptimizationJobFailed)
					g.Expect(cond).ShouldNot(gomega.BeNil())
					g.Expect(cond.Status).Should(gomega.Equal(metav1.ConditionTrue))
					g.Expect(cond.Reason).Should(gomega.Equal("UnsupportedSearchAlgorithm"))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})
		})
	})
})
