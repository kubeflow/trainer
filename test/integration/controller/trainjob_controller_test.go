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

package controller

import (
	"fmt"
	"slices"

	"github.com/google/go-cmp/cmp"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	schedulingv1alpha3 "k8s.io/api/scheduling/v1alpha3"
	schedulingv1beta1 "k8s.io/api/scheduling/v1beta1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	jobsetv1alpha2 "sigs.k8s.io/jobset/api/jobset/v1alpha2"
	jobsetconsts "sigs.k8s.io/jobset/pkg/constants"
	schedulerpluginsv1alpha1 "sigs.k8s.io/scheduler-plugins/apis/scheduling/v1alpha1"
	volcanov1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	jobsetplgconsts "github.com/kubeflow/trainer/v2/pkg/runtime/framework/plugins/jobset/constants"
	testingutil "github.com/kubeflow/trainer/v2/pkg/util/testing"
	"github.com/kubeflow/trainer/v2/test/integration/framework"
	"github.com/kubeflow/trainer/v2/test/util"
)

var _ = ginkgo.Describe("TrainJob controller", ginkgo.Ordered, func() {
	var ns *corev1.Namespace

	resRequests := corev1.ResourceList{
		corev1.ResourceCPU:    resource.MustParse("1"),
		corev1.ResourceMemory: resource.MustParse("4Gi"),
	}

	ginkgo.BeforeAll(func() {
		fwk = &framework.Framework{}
		cfg = fwk.Init()
		ctx, k8sClient = fwk.RunManager(cfg, true)
	})
	ginkgo.AfterAll(func() {
		fwk.Teardown()
	})

	ginkgo.BeforeEach(func() {
		ns = &corev1.Namespace{
			TypeMeta: metav1.TypeMeta{
				APIVersion: corev1.SchemeGroupVersion.String(),
				Kind:       "Namespace",
			},
			ObjectMeta: metav1.ObjectMeta{
				GenerateName: "trainjob-",
			},
		}
		gomega.Expect(k8sClient.Create(ctx, ns)).To(gomega.Succeed())
	})

	ginkgo.When("Reconciling TrainJob", func() {
		var (
			trainJob        *trainer.TrainJob
			trainJobKey     client.ObjectKey
			trainingRuntime *trainer.TrainingRuntime
		)

		ginkgo.AfterEach(func() {
			gomega.Expect(k8sClient.DeleteAllOf(ctx, &trainer.TrainJob{}, client.InNamespace(ns.Name))).Should(gomega.Succeed())
			// ClusterTrainingRuntimes are cluster-scoped, so they must be cleaned up explicitly
			// to avoid leaking between tests.
			gomega.Expect(k8sClient.DeleteAllOf(ctx, &trainer.ClusterTrainingRuntime{})).Should(gomega.Succeed())
		})

		ginkgo.BeforeEach(func() {
			trainJob = testingutil.MakeTrainJobWrapper(ns.Name, "alpha").
				Suspend(true).
				RuntimeRef(trainer.GroupVersion.WithKind(trainer.TrainingRuntimeKind), "alpha").
				RuntimePatches([]trainer.RuntimePatch{{
					Manager: "test.io/manager",
					TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
						Template: &trainer.JobSetTemplatePatch{
							Metadata: &metav1.ObjectMeta{
								Labels:      map[string]string{"testingKey": "testingVal"},
								Annotations: map[string]string{"testingKey": "testingVal"},
							},
						},
					},
				}}).
				Trainer(
					testingutil.MakeTrainJobTrainerWrapper().
						Container("test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
						Obj()).
				Initializer(
					testingutil.MakeTrainJobInitializerWrapper().
						DatasetInitializer(
							testingutil.MakeTrainJobDatasetInitializerWrapper().
								StorageUri("hf://trainjob-dataset").
								Obj(),
						).
						ModelInitializer(
							testingutil.MakeTrainJobModelInitializerWrapper().
								StorageUri("hf://trainjob-model").
								Obj(),
						).
						Obj(),
				).
				Obj()
			trainJobKey = client.ObjectKeyFromObject(trainJob)

			trainingRuntime = testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").
				RuntimeSpec(
					testingutil.MakeTrainingRuntimeSpecWrapper(testingutil.MakeTrainingRuntimeWrapper(metav1.NamespaceDefault, "alpha").Spec).
						WithMLPolicy(
							testingutil.MakeMLPolicyWrapper().
								WithNumNodes(100).
								Obj(),
						).
						PodGroupPolicyCoscheduling(&trainer.CoschedulingPodGroupPolicySource{ScheduleTimeoutSeconds: ptr.To[int32](100)}).
						Container(constants.ModelInitializer, constants.ModelInitializer, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
						Container(constants.DatasetInitializer, constants.DatasetInitializer, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
						Container(constants.Node, constants.Node, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
						Obj()).
				Obj()
		})

		ginkgo.Context("Integration tests for the PlainML Runtime", func() {
			ginkgo.It("Should succeed to create TrainJob with TrainingRuntime", func() {
				ginkgo.By("Creating TrainingRuntime and TrainJob")
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if the appropriate JobSet and PodGroup are created")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					g.Expect(jobSet).Should(gomega.BeComparableTo(
						testingutil.MakeJobSetWrapper(ns.Name, trainJobKey.Name).
							ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), trainJobKey.Name, string(trainJob.UID)).
							Suspend(true).
							Label("testingKey", "testingVal").
							Annotation("testingKey", "testingVal").
							PodLabel(schedulerpluginsv1alpha1.PodGroupLabel, trainJobKey.Name).
							Replicas(1, constants.Node, constants.DatasetInitializer, constants.ModelInitializer).
							Parallelism(1, constants.DatasetInitializer, constants.ModelInitializer).
							Completions(1, constants.DatasetInitializer, constants.ModelInitializer).
							NumNodes(100).
							Container(constants.DatasetInitializer, constants.DatasetInitializer, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
							Env(constants.DatasetInitializer, constants.DatasetInitializer,
								[]corev1.EnvVar{
									{
										Name:  jobsetplgconsts.InitializerEnvStorageUri,
										Value: "hf://trainjob-dataset",
									},
								}...,
							).
							Container(constants.ModelInitializer, constants.ModelInitializer, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
							Env(constants.ModelInitializer, constants.ModelInitializer,
								[]corev1.EnvVar{
									{
										Name:  jobsetplgconsts.InitializerEnvStorageUri,
										Value: "hf://trainjob-model",
									},
								}...,
							).
							Container(constants.Node, constants.Node, "test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							TrainJobStatus(constants.Node, ns.Name, trainJobKey.Name).
							Obj(),
						util.IgnoreObjectMetadata))
					pg := &schedulerpluginsv1alpha1.PodGroup{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, pg)).Should(gomega.Succeed())
					g.Expect(pg).Should(gomega.BeComparableTo(
						testingutil.MakeSchedulerPluginsPodGroup(ns.Name, trainJobKey.Name).
							MinMember(102). // 102 replicas = 100 Trainer nodes + 2 Initializers.
							MinResources(corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("102"), // 100 CPUs for Trainer + 2 CPUs for Initializer.
								corev1.ResourceMemory: resource.MustParse("408Gi"),
							}).
							SchedulingTimeout(100).
							ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), trainJobKey.Name, string(trainJob.UID)).
							Obj(),
						util.IgnoreObjectMetadata))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should not reconcile TrainJob managed by an external controller", func() {
				ginkgo.By("Creating TrainingRuntime and a TrainJob managed by MultiKueue")
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				trainJob.Spec.ManagedBy = ptr.To("kueue.x-k8s.io/multikueue")
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking that the built-in controller does not create a JobSet nor set any status")
				gomega.Consistently(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &jobsetv1alpha2.JobSet{})).Should(testingutil.BeNotFoundError())
					g.Expect(k8sClient.Get(ctx, trainJobKey, trainJob)).Should(gomega.Succeed())
					g.Expect(trainJob.Status.Conditions).Should(gomega.BeEmpty())
				}, util.ConsistentDuration, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should succeeded to update JobSet when TrainJob is suspended", func() {
				ginkgo.By("Creating TrainingRuntime and suspended TrainJob")
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if JobSet and PodGroup are created")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &jobsetv1alpha2.JobSet{})).Should(gomega.Succeed())
					g.Expect(k8sClient.Get(ctx, trainJobKey, &schedulerpluginsv1alpha1.PodGroup{})).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Updating suspended TrainJob node selector")
				updatedSelector := map[string]string{"updated": "selector"}
				runtimePatches := []trainer.RuntimePatch{{
					Manager: "test.io/manager",
					TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
						Template: &trainer.JobSetTemplatePatch{
							Metadata: &metav1.ObjectMeta{
								Labels:      map[string]string{"testingKey": "testingVal"},
								Annotations: map[string]string{"testingKey": "testingVal"},
							},
							Spec: &trainer.JobSetSpecPatch{
								ReplicatedJobs: []trainer.ReplicatedJobPatch{{
									Name: "node",
									Template: &trainer.JobTemplatePatch{
										Spec: &trainer.JobSpecPatch{
											Template: &trainer.PodTemplatePatch{
												Spec: &trainer.PodSpecPatch{
													NodeSelector: updatedSelector,
												},
											},
										},
									},
								}},
							},
						},
					},
				}}

				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, trainJob)).Should(gomega.Succeed())
					trainJob.Spec.RuntimePatches = runtimePatches
					g.Expect(k8sClient.Update(ctx, trainJob)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Trainer node selector should be updated")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					g.Expect(jobSet).Should(gomega.BeComparableTo(
						testingutil.MakeJobSetWrapper(ns.Name, trainJobKey.Name).
							ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), trainJobKey.Name, string(trainJob.UID)).
							Suspend(true).
							Label("testingKey", "testingVal").
							Annotation("testingKey", "testingVal").
							PodLabel(schedulerpluginsv1alpha1.PodGroupLabel, trainJobKey.Name).
							Replicas(1, constants.Node, constants.DatasetInitializer, constants.ModelInitializer).
							Parallelism(1, constants.DatasetInitializer, constants.ModelInitializer).
							Completions(1, constants.DatasetInitializer, constants.ModelInitializer).
							NumNodes(100).
							Container(constants.DatasetInitializer, constants.DatasetInitializer, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
							Env(constants.DatasetInitializer, constants.DatasetInitializer,
								[]corev1.EnvVar{
									{
										Name:  jobsetplgconsts.InitializerEnvStorageUri,
										Value: "hf://trainjob-dataset",
									},
								}...,
							).
							Container(constants.ModelInitializer, constants.ModelInitializer, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
							Env(constants.ModelInitializer, constants.ModelInitializer,
								[]corev1.EnvVar{
									{
										Name:  jobsetplgconsts.InitializerEnvStorageUri,
										Value: "hf://trainjob-model",
									},
								}...,
							).
							Container(constants.Node, constants.Node, "test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							NodeSelector(constants.Node, updatedSelector).
							TrainJobStatus(constants.Node, ns.Name, trainJobKey.Name).
							Obj(),
						util.IgnoreObjectMetadata))
					pg := &schedulerpluginsv1alpha1.PodGroup{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, pg)).Should(gomega.Succeed())
					g.Expect(pg).Should(gomega.BeComparableTo(
						testingutil.MakeSchedulerPluginsPodGroup(ns.Name, trainJobKey.Name).
							MinMember(102).
							MinResources(corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("102"), // 100 CPUs for Trainer + 2 CPUs for Initializer.
								corev1.ResourceMemory: resource.MustParse("408Gi"),
							}).
							SchedulingTimeout(100).
							ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), trainJobKey.Name, string(trainJob.UID)).
							Obj(),
						util.IgnoreObjectMetadata))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Should fail to update TrainJob image")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, trainJob)).Should(gomega.Succeed())
					trainJob.Spec.Trainer.Image = ptr.To("new-image")
					g.Expect(k8sClient.Update(ctx, trainJob)).Should(testingutil.BeInvalidError())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})
			ginkgo.It("Should propagate terminationGracePeriodSeconds from RuntimePatches to JobSet pods", func() {
				ginkgo.By("Creating a TrainingRuntime and TrainJob with terminationGracePeriodSeconds patch")
				gracePeriodRuntime := testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha-grace").
					RuntimeSpec(
						testingutil.MakeTrainingRuntimeSpecWrapper(testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha-grace").Spec).
							WithMLPolicy(
								testingutil.MakeMLPolicyWrapper().
									WithNumNodes(1).
									Obj(),
							).
							Container(constants.DatasetInitializer, constants.DatasetInitializer, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
							Container(constants.ModelInitializer, constants.ModelInitializer, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
							Container(constants.Node, constants.Node, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
							Obj()).
					Obj()
				gomega.Expect(k8sClient.Create(ctx, gracePeriodRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(gracePeriodRuntime), gracePeriodRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				gracePeriod := int64(300)
				graceJob := testingutil.MakeTrainJobWrapper(ns.Name, "grace-period-job").
					Suspend(true).
					RuntimeRef(trainer.GroupVersion.WithKind(trainer.TrainingRuntimeKind), "alpha-grace").
					RuntimePatches([]trainer.RuntimePatch{{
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
														TerminationGracePeriodSeconds: &gracePeriod,
													},
												},
											},
										},
									}},
								},
							},
						},
					}}).
					Trainer(
						testingutil.MakeTrainJobTrainerWrapper().
							Container("test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							Obj()).
					Obj()
				graceJobKey := client.ObjectKeyFromObject(graceJob)
				gomega.Expect(k8sClient.Create(ctx, graceJob)).Should(gomega.Succeed())

				ginkgo.By("Checking that JobSet node pods have terminationGracePeriodSeconds set to 300")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, graceJobKey, jobSet)).Should(gomega.Succeed())
					g.Expect(jobSet).Should(gomega.BeComparableTo(
						testingutil.MakeJobSetWrapper(ns.Name, graceJobKey.Name).
							ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), graceJobKey.Name, string(graceJob.UID)).
							Suspend(true).
							Replicas(1, constants.Node, constants.DatasetInitializer, constants.ModelInitializer).
							Parallelism(1, constants.DatasetInitializer, constants.ModelInitializer).
							Completions(1, constants.DatasetInitializer, constants.ModelInitializer).
							NumNodes(1).
							Container(constants.DatasetInitializer, constants.DatasetInitializer, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
							Container(constants.ModelInitializer, constants.ModelInitializer, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
							Container(constants.Node, constants.Node, "test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							TerminationGracePeriodSeconds(constants.Node, gracePeriod).
							TrainJobStatus(constants.Node, ns.Name, graceJobKey.Name).
							Obj(),
						util.IgnoreObjectMetadata))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})
		})

		ginkgo.Context("Integration tests for the Torch Runtime", func() {
			ginkgo.It("Should succeed to create TrainJob with Torch TrainingRuntime", func() {
				ginkgo.By("Creating Torch TrainingRuntime and TrainJob")
				trainJob = testingutil.MakeTrainJobWrapper(ns.Name, "alpha").
					RuntimeRef(trainer.GroupVersion.WithKind(trainer.TrainingRuntimeKind), "alpha").
					Trainer(
						testingutil.MakeTrainJobTrainerWrapper().
							Container("test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							Env([]corev1.EnvVar{{Name: "TRAIN_JOB", Value: "value"}}...).
							Obj()).
					Obj()
				trainJobKey = client.ObjectKeyFromObject(trainJob)

				trainingRuntime = testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").
					RuntimeSpec(
						testingutil.MakeTrainingRuntimeSpecWrapper(testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").Spec).
							WithMLPolicy(
								testingutil.MakeMLPolicyWrapper().
									WithNumNodes(100).
									WithMLPolicySource(*testingutil.MakeMLPolicySourceWrapper().
										TorchPolicy().
										Obj(),
									).
									Obj(),
							).
							Container(constants.Node, constants.Node, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
							Obj()).
					Obj()
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if the appropriate JobSet is created")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					g.Expect(jobSet).Should(gomega.BeComparableTo(
						testingutil.MakeJobSetWrapper(ns.Name, trainJobKey.Name).
							ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), trainJobKey.Name, string(trainJob.UID)).
							Suspend(false).
							Replicas(1, constants.Node, constants.DatasetInitializer, constants.ModelInitializer).
							Parallelism(1, constants.DatasetInitializer, constants.ModelInitializer).
							Completions(1, constants.DatasetInitializer, constants.ModelInitializer).
							NumNodes(100).
							Container(constants.Node, constants.Node, "test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							ContainerTrainerPorts([]corev1.ContainerPort{{ContainerPort: constants.ContainerTrainerPort, Protocol: "TCP"}}).
							Env(constants.Node, constants.Node,
								[]corev1.EnvVar{
									{
										Name:  "TRAIN_JOB",
										Value: "value",
									},
									{
										Name:  constants.TorchEnvNumNodes,
										Value: "100",
									},
									{
										Name:  constants.TorchEnvNumProcPerNode,
										Value: "1",
									},
									{
										Name: constants.TorchEnvNodeRank,
										ValueFrom: &corev1.EnvVarSource{
											FieldRef: &corev1.ObjectFieldSelector{
												FieldPath: constants.JobCompletionIndexFieldPath,
											},
										},
									},
									{
										Name:  constants.TorchEnvMasterAddr,
										Value: fmt.Sprintf("alpha-%s-0-0.alpha", constants.Node),
									},
									{
										Name:  constants.TorchEnvMasterPort,
										Value: fmt.Sprintf("%d", constants.ContainerTrainerPort),
									},
								}...,
							).
							TrainJobStatus(constants.Node, ns.Name, trainJobKey.Name).
							Obj(),
						util.IgnoreObjectMetadata))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should succeeded to reconcile TrainJob conditions with Complete condition", func() {
				ginkgo.By("Creating TrainingRuntime and suspended TrainJob")
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if JobSet and PodGroup are created")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &jobsetv1alpha2.JobSet{})).Should(gomega.Succeed())
					g.Expect(k8sClient.Get(ctx, trainJobKey, &schedulerpluginsv1alpha1.PodGroup{})).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if TrainJob has Suspended=True condition")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobSuspended,
							Status:  metav1.ConditionTrue,
							Reason:  trainer.TrainJobSuspendedReason,
							Message: constants.TrainJobSuspendedMessage,
						},
					}, util.IgnoreConditions))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if the TrainJob has Suspended=False [Resumed] condition after unsuspended")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					gotTrainJob.Spec.Suspend = ptr.To(false)
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobSuspended,
							Status:  metav1.ConditionFalse,
							Reason:  trainer.TrainJobResumedReason,
							Message: constants.TrainJobResumedMessage,
						},
					}, util.IgnoreConditions))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Updating the JobSet conditions and ReplicatedJobsStatus with successful completion")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					meta.SetStatusCondition(&jobSet.Status.Conditions, metav1.Condition{
						Type:    string(jobsetv1alpha2.JobSetCompleted),
						Reason:  jobsetconsts.AllJobsCompletedReason,
						Message: jobsetconsts.AllJobsCompletedMessage,
						Status:  metav1.ConditionTrue,
					})
					jobSet.Status.ReplicatedJobsStatus = []jobsetv1alpha2.ReplicatedJobStatus{
						{
							Name:      constants.DatasetInitializer,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.ModelInitializer,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.Node,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
					}

					g.Expect(k8sClient.Status().Update(ctx, jobSet)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if the TranJob has Suspended and Complete conditions as well as Succeeded JobsStatus")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobSuspended,
							Status:  metav1.ConditionFalse,
							Reason:  trainer.TrainJobResumedReason,
							Message: constants.TrainJobResumedMessage,
						},
						{
							Type:    trainer.TrainJobComplete,
							Status:  metav1.ConditionTrue,
							Reason:  jobsetconsts.AllJobsCompletedReason,
							Message: jobsetconsts.AllJobsCompletedMessage,
						},
					}, util.IgnoreConditions))
					g.Expect(gotTrainJob.Status.JobsStatus).Should(gomega.BeComparableTo([]trainer.JobStatus{
						{
							Name:      constants.DatasetInitializer,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(1)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
						{
							Name:      constants.ModelInitializer,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(1)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
						{
							Name:      constants.Node,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(1)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
					}))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should succeeded to reconcile TrainJob conditions with Failed condition", func() {
				ginkgo.By("Creating TrainingRuntime and suspended TrainJob")
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if JobSet and PodGroup are created")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &jobsetv1alpha2.JobSet{})).Should(gomega.Succeed())
					g.Expect(k8sClient.Get(ctx, trainJobKey, &schedulerpluginsv1alpha1.PodGroup{})).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Unsuspending the TrainJob")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					gotTrainJob.Spec.Suspend = ptr.To(false)
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Waiting for TrainJob Suspended=False condition")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobSuspended,
							Status:  metav1.ConditionFalse,
							Reason:  trainer.TrainJobResumedReason,
							Message: constants.TrainJobResumedMessage,
						},
					}, util.IgnoreConditions))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Updating the JobSet conditions and ReplicatedJobsStatus with failed jobs")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					meta.SetStatusCondition(&jobSet.Status.Conditions, metav1.Condition{
						Type:    string(jobsetv1alpha2.JobSetFailed),
						Reason:  jobsetconsts.FailedJobsReason,
						Message: jobsetconsts.FailedJobsMessage,
						Status:  metav1.ConditionTrue,
					})
					jobSet.Status.ReplicatedJobsStatus = []jobsetv1alpha2.ReplicatedJobStatus{
						{
							Name:      constants.DatasetInitializer,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.ModelInitializer,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.Node,
							Ready:     0,
							Succeeded: 0,
							Failed:    1,
							Active:    0,
							Suspended: 0,
						},
					}
					g.Expect(k8sClient.Status().Update(ctx, jobSet)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if the TranJob has Suspended and Failed conditions as well as failed JobsStatus")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobSuspended,
							Status:  metav1.ConditionFalse,
							Reason:  trainer.TrainJobResumedReason,
							Message: constants.TrainJobResumedMessage,
						},
						{
							Type:    trainer.TrainJobFailed,
							Status:  metav1.ConditionTrue,
							Reason:  jobsetconsts.FailedJobsReason,
							Message: jobsetconsts.FailedJobsMessage,
						},
					}, util.IgnoreConditions))
					g.Expect(gotTrainJob.Status.JobsStatus).Should(gomega.BeComparableTo([]trainer.JobStatus{
						{
							Name:      constants.DatasetInitializer,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(1)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
						{
							Name:      constants.ModelInitializer,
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
							Failed:    ptr.To(int32(1)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
					}))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should synchronize JobsStatus from JobSet ReplicatedJobsStatus", func() {
				ginkgo.By("Creating TrainingRuntime and suspended TrainJob")
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if JobSet and PodGroup are created")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &jobsetv1alpha2.JobSet{})).Should(gomega.Succeed())
					g.Expect(k8sClient.Get(ctx, trainJobKey, &schedulerpluginsv1alpha1.PodGroup{})).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Unsuspending the TrainJob")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					gotTrainJob.Spec.Suspend = ptr.To(false)
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Updating JobSet ReplicatedJobsStatus to simulate running jobs")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					jobSet.Status.ReplicatedJobsStatus = []jobsetv1alpha2.ReplicatedJobStatus{
						{
							Name:      constants.DatasetInitializer,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.ModelInitializer,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.Node,
							Ready:     1,
							Succeeded: 0,
							Failed:    0,
							Active:    1,
							Suspended: 0,
						},
					}
					g.Expect(k8sClient.Status().Update(ctx, jobSet)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Verifying JobsStatus synchronization in TrainJob")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.JobsStatus).Should(gomega.BeComparableTo([]trainer.JobStatus{
						{
							Name:      constants.DatasetInitializer,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(1)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
						{
							Name:      constants.ModelInitializer,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(1)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
						{
							Name:      constants.Node,
							Ready:     ptr.To(int32(1)),
							Succeeded: ptr.To(int32(0)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(1)),
							Suspended: ptr.To(int32(0)),
						},
					}))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Updating JobSet ReplicatedJobsStatus to simulate some failed jobs")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					jobSet.Status.ReplicatedJobsStatus = []jobsetv1alpha2.ReplicatedJobStatus{
						{
							Name:      constants.DatasetInitializer,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.ModelInitializer,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.Node,
							Ready:     0,
							Succeeded: 0,
							Failed:    1,
							Active:    0,
							Suspended: 0,
						},
					}
					g.Expect(k8sClient.Status().Update(ctx, jobSet)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Verifying updated JobsStatus reflects failed jobs")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.JobsStatus).Should(gomega.BeComparableTo([]trainer.JobStatus{
						{
							Name:      constants.DatasetInitializer,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(1)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
						{
							Name:      constants.ModelInitializer,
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
							Failed:    ptr.To(int32(1)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
					}))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should succeed to create TrainJob with RuntimePatches", func() {
				ginkgo.By("Creating Torch TrainingRuntime and TrainJob")
				trainJob = testingutil.MakeTrainJobWrapper(ns.Name, "alpha").
					RuntimeRef(trainer.GroupVersion.WithKind(trainer.TrainingRuntimeKind), "alpha").
					Trainer(
						testingutil.MakeTrainJobTrainerWrapper().
							Container("test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							Env([]corev1.EnvVar{{Name: "TRAIN_JOB", Value: "value"}}...).
							Obj()).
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
														Metadata: &metav1.ObjectMeta{
															Labels: map[string]string{
																"override-label-key": "override-label-value",
																"custom-label":       "custom-value",
															},
															Annotations: map[string]string{
																"override-annotation-key": "override-annotation-value",
																"custom-annotation":       "custom-annotation-value",
															},
														},
														Spec: &trainer.PodSpecPatch{
															ServiceAccountName: ptr.To("override-sa"),
															InitContainers: []trainer.ContainerPatch{
																{
																	Name: "override-init-container",
																	Env: []corev1.EnvVar{
																		{
																			Name:  "INIT_ENV",
																			Value: "override_init",
																		},
																		{
																			Name:  "NEW_VALUE",
																			Value: "from_overrides",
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
					}).
					Obj()
				trainJobKey = client.ObjectKeyFromObject(trainJob)

				trainingRuntime = testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").
					RuntimeSpec(
						testingutil.MakeTrainingRuntimeSpecWrapper(testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").Spec).
							WithMLPolicy(
								testingutil.MakeMLPolicyWrapper().
									WithNumNodes(100).
									WithMLPolicySource(*testingutil.MakeMLPolicySourceWrapper().
										TorchPolicy().
										Obj(),
									).
									Obj(),
							).
							InitContainer(constants.Node, "override-init-container", "test:runtime", []corev1.EnvVar{
								{
									Name:  "INIT_ENV",
									Value: "original_init",
								},
								{
									Name:  "DATASET_PATH",
									Value: "runtime",
								},
							}...,
							).
							Container(constants.Node, constants.Node, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
							Obj()).
					Obj()
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if the appropriate JobSet is created")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					g.Expect(jobSet).Should(gomega.BeComparableTo(
						testingutil.MakeJobSetWrapper(ns.Name, trainJobKey.Name).
							ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), trainJobKey.Name, string(trainJob.UID)).
							Suspend(false).
							Replicas(1, constants.Node, constants.DatasetInitializer, constants.ModelInitializer).
							Parallelism(1, constants.DatasetInitializer, constants.ModelInitializer).
							Completions(1, constants.DatasetInitializer, constants.ModelInitializer).
							NumNodes(100).
							ServiceAccountName(constants.Node, "override-sa").
							PodLabelForJobs("override-label-key", "override-label-value", constants.Node).
							PodLabelForJobs("custom-label", "custom-value", constants.Node).
							PodAnnotationForJobs("override-annotation-key", "override-annotation-value", constants.Node).
							PodAnnotationForJobs("custom-annotation", "custom-annotation-value", constants.Node).
							InitContainer(constants.Node, "override-init-container", "test:runtime",
								corev1.EnvVar{
									Name:  "INIT_ENV",
									Value: "override_init",
								},
								corev1.EnvVar{
									Name:  "NEW_VALUE",
									Value: "from_overrides",
								},
								corev1.EnvVar{
									Name:  "DATASET_PATH",
									Value: "runtime",
								},
							).
							Container(constants.Node, constants.Node, "test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							ContainerTrainerPorts([]corev1.ContainerPort{{ContainerPort: constants.ContainerTrainerPort, Protocol: "TCP"}}).
							Env(constants.Node, constants.Node,
								[]corev1.EnvVar{
									{
										Name:  "TRAIN_JOB",
										Value: "value",
									},
									{
										Name:  constants.TorchEnvNumNodes,
										Value: "100",
									},
									{
										Name:  constants.TorchEnvNumProcPerNode,
										Value: "1",
									},
									{
										Name: constants.TorchEnvNodeRank,
										ValueFrom: &corev1.EnvVarSource{
											FieldRef: &corev1.ObjectFieldSelector{
												FieldPath: constants.JobCompletionIndexFieldPath,
											},
										},
									},
									{
										Name:  constants.TorchEnvMasterAddr,
										Value: fmt.Sprintf("alpha-%s-0-0.alpha", constants.Node),
									},
									{
										Name:  constants.TorchEnvMasterPort,
										Value: fmt.Sprintf("%d", constants.ContainerTrainerPort),
									},
								}...,
							).
							TrainJobStatus(constants.Node, ns.Name, trainJobKey.Name).
							Obj(),
						util.IgnoreObjectMetadata))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})
		})

		ginkgo.Context("Integration tests for Dynamic Resource Allocation", func() {
			// torchRuntimeSpec returns the Torch runtime spec used by the DRA tests: the node
			// container only requests CPU and memory.
			torchRuntimeSpec := func() *testingutil.TrainingRuntimeSpecWrapper {
				return testingutil.MakeTrainingRuntimeSpecWrapper(testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").Spec).
					WithMLPolicy(
						testingutil.MakeMLPolicyWrapper().
							WithNumNodes(100).
							WithMLPolicySource(*testingutil.MakeMLPolicySourceWrapper().
								TorchPolicy().
								Obj(),
							).
							Obj(),
					).
					Container(constants.Node, constants.Node, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests)
			}
			// draPatch returns a runtimePatch that adds Pod-level claims and a container claim to
			// the given replicated job and container.
			draPatch := func(rJob, container string, podClaims []corev1.PodResourceClaim, containerClaims []corev1.ResourceClaim) trainer.RuntimePatch {
				return trainer.RuntimePatch{
					Manager: "acme.io/manager",
					TrainingRuntimeSpec: &trainer.TrainingRuntimeSpecPatch{
						Template: &trainer.JobSetTemplatePatch{
							Spec: &trainer.JobSetSpecPatch{
								ReplicatedJobs: []trainer.ReplicatedJobPatch{{
									Name: rJob,
									Template: &trainer.JobTemplatePatch{
										Spec: &trainer.JobSpecPatch{
											Template: &trainer.PodTemplatePatch{
												Spec: &trainer.PodSpecPatch{
													ResourceClaims: podClaims,
													Containers: []trainer.ContainerPatch{{
														Name:      container,
														Resources: &corev1.ResourceRequirements{Claims: containerClaims},
													}},
												},
											},
										},
									},
								}},
							},
						},
					},
				}
			}
			// newTrainJob returns a TrainJob with the given resourceClaimsPerNode and runtimePatches.
			newTrainJob := func(claims []trainer.TrainerResourceClaim, patches ...trainer.RuntimePatch) *trainer.TrainJob {
				return testingutil.MakeTrainJobWrapper(ns.Name, "alpha").
					RuntimeRef(trainer.GroupVersion.WithKind(trainer.TrainingRuntimeKind), "alpha").
					Trainer(
						testingutil.MakeTrainJobTrainerWrapper().
							Container("test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							ResourceClaimsPerNode(claims...).
							Obj()).
					RuntimePatches(patches).
					Obj()
			}
			// baseJobSet returns the JobSet expected for newTrainJob before any DRA claims are applied.
			// PET_NPROC_PER_NODE falls back to the CPU count since no GPU resource is requested.
			baseJobSet := func() *testingutil.JobSetWrapper {
				return testingutil.MakeJobSetWrapper(ns.Name, trainJobKey.Name).
					ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), trainJobKey.Name, string(trainJob.UID)).
					Suspend(false).
					Replicas(1, constants.Node, constants.DatasetInitializer, constants.ModelInitializer).
					Parallelism(1, constants.DatasetInitializer, constants.ModelInitializer).
					Completions(1, constants.DatasetInitializer, constants.ModelInitializer).
					NumNodes(100).
					Container(constants.Node, constants.Node, "test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
					ContainerTrainerPorts([]corev1.ContainerPort{{ContainerPort: constants.ContainerTrainerPort, Protocol: "TCP"}}).
					Env(constants.Node, constants.Node,
						[]corev1.EnvVar{
							{
								Name:  constants.TorchEnvNumNodes,
								Value: "100",
							},
							{
								Name:  constants.TorchEnvNumProcPerNode,
								Value: "1",
							},
							{
								Name: constants.TorchEnvNodeRank,
								ValueFrom: &corev1.EnvVarSource{
									FieldRef: &corev1.ObjectFieldSelector{
										FieldPath: constants.JobCompletionIndexFieldPath,
									},
								},
							},
							{
								Name:  constants.TorchEnvMasterAddr,
								Value: fmt.Sprintf("alpha-%s-0-0.alpha", constants.Node),
							},
							{
								Name:  constants.TorchEnvMasterPort,
								Value: fmt.Sprintf("%d", constants.ContainerTrainerPort),
							},
						}...,
					).
					TrainJobStatus(constants.Node, ns.Name, trainJobKey.Name)
			}
			gpuTemplateA := corev1.PodResourceClaim{Name: "gpu", ResourceClaimTemplateName: ptr.To("template-a")}
			gpuTemplateB := corev1.PodResourceClaim{Name: "gpu", ResourceClaimTemplateName: ptr.To("template-b")}
			nicTemplate := corev1.PodResourceClaim{Name: "nic", ResourceClaimTemplateName: ptr.To("nic-template")}
			dataTemplate := corev1.PodResourceClaim{Name: "data", ResourceClaimTemplateName: ptr.To("data-template")}
			gpuClaim := corev1.ResourceClaim{Name: "gpu"}
			nicClaim := corev1.ResourceClaim{Name: "nic"}
			dataClaim := corev1.ResourceClaim{Name: "data"}
			gpuPerNodeB := []trainer.TrainerResourceClaim{{Name: "gpu", ResourceClaimTemplateName: "template-b"}}
			gpuPerNodeA := []trainer.TrainerResourceClaim{{Name: "gpu", ResourceClaimTemplateName: "template-a"}}

			ginkgo.DescribeTable("Merging DRA claims into the JobSet",
				func(runtimeSpec func() *testingutil.TrainingRuntimeSpecWrapper, job func() *trainer.TrainJob, want func(*testingutil.JobSetWrapper) *testingutil.JobSetWrapper) {
					ginkgo.By("Creating Torch TrainingRuntime and TrainJob")
					trainingRuntime = testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").
						RuntimeSpec(runtimeSpec().Obj()).
						Obj()
					gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
					gomega.Eventually(func(g gomega.Gomega) {
						g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
					}, util.Timeout, util.Interval).Should(gomega.Succeed())
					trainJob = job()
					trainJobKey = client.ObjectKeyFromObject(trainJob)
					gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

					ginkgo.By("Checking the claims on the JobSet")
					gomega.Eventually(func(g gomega.Gomega) {
						jobSet := &jobsetv1alpha2.JobSet{}
						g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
						g.Expect(jobSet).Should(gomega.BeComparableTo(want(baseJobSet()).Obj(), util.IgnoreObjectMetadata))
					}, util.Timeout, util.Interval).Should(gomega.Succeed())
				},
				ginkgo.Entry("empty resourceClaimsPerNode adds no DRA fields",
					torchRuntimeSpec,
					func() *trainer.TrainJob { return newTrainJob(nil) },
					func(j *testingutil.JobSetWrapper) *testingutil.JobSetWrapper { return j },
				),
				ginkgo.Entry("resourceClaimsPerNode adds the claim to the node Pod and node container only",
					torchRuntimeSpec,
					func() *trainer.TrainJob { return newTrainJob(gpuPerNodeA) },
					func(j *testingutil.JobSetWrapper) *testingutil.JobSetWrapper {
						return j.PodResourceClaims(constants.Node, gpuTemplateA).
							ContainerResourceClaims(constants.Node, constants.Node, gpuClaim)
					},
				),
				ginkgo.Entry("runtimePatches add a claim to the patched job and container",
					torchRuntimeSpec,
					func() *trainer.TrainJob {
						return newTrainJob(nil, draPatch(constants.Node, constants.Node, []corev1.PodResourceClaim{nicTemplate}, []corev1.ResourceClaim{nicClaim}))
					},
					func(j *testingutil.JobSetWrapper) *testingutil.JobSetWrapper {
						return j.PodResourceClaims(constants.Node, nicTemplate).
							ContainerResourceClaims(constants.Node, constants.Node, nicClaim)
					},
				),
				ginkgo.Entry("runtime template claims reach the JobSet",
					func() *testingutil.TrainingRuntimeSpecWrapper {
						return torchRuntimeSpec().
							PodResourceClaims(constants.Node, gpuTemplateA).
							ContainerResourceClaims(constants.Node, constants.Node, gpuClaim)
					},
					func() *trainer.TrainJob { return newTrainJob(nil) },
					func(j *testingutil.JobSetWrapper) *testingutil.JobSetWrapper {
						return j.PodResourceClaims(constants.Node, gpuTemplateA).
							ContainerResourceClaims(constants.Node, constants.Node, gpuClaim)
					},
				),
				ginkgo.Entry("resourceClaimsPerNode and runtimePatches with distinct claims are merged",
					torchRuntimeSpec,
					func() *trainer.TrainJob {
						return newTrainJob(gpuPerNodeA, draPatch(constants.Node, constants.Node, []corev1.PodResourceClaim{nicTemplate}, []corev1.ResourceClaim{nicClaim}))
					},
					func(j *testingutil.JobSetWrapper) *testingutil.JobSetWrapper {
						return j.PodResourceClaims(constants.Node, nicTemplate, gpuTemplateA).
							ContainerResourceClaims(constants.Node, constants.Node, gpuClaim, nicClaim)
					},
				),
				ginkgo.Entry("resourceClaimsPerNode and runtimePatches on different jobs are merged",
					torchRuntimeSpec,
					func() *trainer.TrainJob {
						return newTrainJob(gpuPerNodeA, draPatch(constants.DatasetInitializer, constants.DatasetInitializer, []corev1.PodResourceClaim{dataTemplate}, []corev1.ResourceClaim{dataClaim}))
					},
					func(j *testingutil.JobSetWrapper) *testingutil.JobSetWrapper {
						return j.PodResourceClaims(constants.Node, gpuTemplateA).
							ContainerResourceClaims(constants.Node, constants.Node, gpuClaim).
							PodResourceClaims(constants.DatasetInitializer, dataTemplate).
							ContainerResourceClaims(constants.DatasetInitializer, constants.DatasetInitializer, dataClaim)
					},
				),
				ginkgo.Entry("runtimePatches container claim consumes a runtime template Pod claim",
					func() *testingutil.TrainingRuntimeSpecWrapper {
						return torchRuntimeSpec().PodResourceClaims(constants.Node, gpuTemplateA)
					},
					func() *trainer.TrainJob {
						return newTrainJob(nil, draPatch(constants.Node, constants.Node, nil, []corev1.ResourceClaim{gpuClaim}))
					},
					func(j *testingutil.JobSetWrapper) *testingutil.JobSetWrapper {
						return j.PodResourceClaims(constants.Node, gpuTemplateA).
							ContainerResourceClaims(constants.Node, constants.Node, gpuClaim)
					},
				),
				ginkgo.Entry("resourceClaimsPerNode and runtimePatches define the same claim: resourceClaimsPerNode wins",
					torchRuntimeSpec,
					func() *trainer.TrainJob {
						return newTrainJob(gpuPerNodeB, draPatch(constants.Node, constants.Node, []corev1.PodResourceClaim{gpuTemplateA}, []corev1.ResourceClaim{gpuClaim}))
					},
					func(j *testingutil.JobSetWrapper) *testingutil.JobSetWrapper {
						return j.PodResourceClaims(constants.Node, gpuTemplateB).
							ContainerResourceClaims(constants.Node, constants.Node, gpuClaim)
					},
				),
				ginkgo.Entry("runtime template and resourceClaimsPerNode define the same claim: resourceClaimsPerNode wins",
					func() *testingutil.TrainingRuntimeSpecWrapper {
						return torchRuntimeSpec().
							PodResourceClaims(constants.Node, gpuTemplateA).
							ContainerResourceClaims(constants.Node, constants.Node, gpuClaim)
					},
					func() *trainer.TrainJob { return newTrainJob(gpuPerNodeB) },
					func(j *testingutil.JobSetWrapper) *testingutil.JobSetWrapper {
						return j.PodResourceClaims(constants.Node, gpuTemplateB).
							ContainerResourceClaims(constants.Node, constants.Node, gpuClaim)
					},
				),
			)

			ginkgo.It("Should wire resourceClaimsPerNode into both launcher and node Pods when the MPI launcher runs as a node", func() {
				ginkgo.By("Creating OpenMPI TrainingRuntime with runLauncherAsNode and TrainJob")
				spec := testingutil.MakeTrainingRuntimeSpecWrapper(testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").Spec).
					LauncherReplica().
					Replicas(1, constants.Launcher).
					WithMLPolicy(
						testingutil.MakeMLPolicyWrapper().
							WithNumNodes(1).
							WithMLPolicySource(*testingutil.MakeMLPolicySourceWrapper().
								MPIPolicy(ptr.To[int32](8), trainer.MPIImplementationOpenMPI, ptr.To("/root/.ssh"), ptr.To(true)).
								Obj(),
							).
							Obj(),
					).
					Container(constants.Node, constants.Node, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
					Obj()
				// With runLauncherAsNode the launcher carries the trainer ancestor label, as in the
				// deepspeed and mlx runtimes, and the node job is matched by name.
				for i := range spec.Template.Spec.ReplicatedJobs {
					rJob := &spec.Template.Spec.ReplicatedJobs[i]
					switch rJob.Name {
					case constants.Launcher:
						rJob.Template.Labels = map[string]string{constants.LabelTrainJobAncestor: constants.AncestorTrainer}
					case constants.Node:
						delete(rJob.Template.Labels, constants.LabelTrainJobAncestor)
					}
				}
				trainingRuntime = testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").RuntimeSpec(spec).Obj()
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				trainJob = testingutil.MakeTrainJobWrapper(ns.Name, "alpha").
					RuntimeRef(trainer.GroupVersion.WithKind(trainer.TrainingRuntimeKind), "alpha").
					Trainer(
						testingutil.MakeTrainJobTrainerWrapper().
							NumNodes(2).
							NumProcPerNode(8).
							Container("test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							ResourceClaimsPerNode(gpuPerNodeA...).
							Obj()).
					Obj()
				trainJobKey = client.ObjectKeyFromObject(trainJob)
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking that both the launcher and node Pods request the claim and their training containers consume it")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					for _, rJobName := range []string{constants.Launcher, constants.Node} {
						idx := slices.IndexFunc(jobSet.Spec.ReplicatedJobs, func(rJob jobsetv1alpha2.ReplicatedJob) bool { return rJob.Name == rJobName })
						g.Expect(idx).ShouldNot(gomega.Equal(-1), "replicatedJob %s", rJobName)
						podSpec := jobSet.Spec.ReplicatedJobs[idx].Template.Spec.Template.Spec
						g.Expect(podSpec.ResourceClaims).Should(gomega.BeComparableTo([]corev1.PodResourceClaim{gpuTemplateA}), "pod resourceClaims of %s", rJobName)
						cIdx := slices.IndexFunc(podSpec.Containers, func(c corev1.Container) bool { return c.Name == constants.Node })
						g.Expect(cIdx).ShouldNot(gomega.Equal(-1), "node container of %s", rJobName)
						g.Expect(podSpec.Containers[cIdx].Resources.Claims).Should(gomega.BeComparableTo([]corev1.ResourceClaim{gpuClaim}), "container claims of %s", rJobName)
						g.Expect(podSpec.Containers[cIdx].Image).Should(gomega.Equal("test:trainjob"))
					}
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})
		})

		ginkgo.Context("Integration Tests for the OpenMPI Runtime", func() {
			var (
				cmKey  client.ObjectKey
				secKey client.ObjectKey
			)
			ginkgo.It("Should succeed to create TrainJob with OpenMPI TrainingRuntime", func() {
				ginkgo.By("Creating OpenMPI TrainingRuntime and TrainJob")
				trainJob = testingutil.MakeTrainJobWrapper(ns.Name, "alpha").
					RuntimeRef(trainer.GroupVersion.WithKind(trainer.TrainingRuntimeKind), "alpha").
					Trainer(
						testingutil.MakeTrainJobTrainerWrapper().
							NumNodes(2).
							Container("test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							Env([]corev1.EnvVar{{Name: "TRAIN_JOB", Value: "value"}}...).
							Obj()).
					Obj()
				trainJobKey = client.ObjectKeyFromObject(trainJob)
				cmKey = client.ObjectKey{
					Name:      fmt.Sprintf("%s%s", trainJobKey.Name, constants.MPIHostfileConfigMapSuffix),
					Namespace: trainJobKey.Namespace,
				}
				secKey = client.ObjectKey{
					Name:      fmt.Sprintf("%s%s", trainJobKey.Name, constants.MPISSHAuthSecretSuffix),
					Namespace: trainJobKey.Namespace,
				}

				trainingRuntime = testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").
					RuntimeSpec(
						testingutil.MakeTrainingRuntimeSpecWrapper(testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").Spec).
							LauncherReplica().
							DependsOn(
								constants.Launcher,
								jobsetv1alpha2.DependsOn{
									Name:   constants.Node,
									Status: jobsetv1alpha2.DependencyReady,
								},
							).
							Replicas(1, constants.Launcher).
							WithMLPolicy(
								testingutil.MakeMLPolicyWrapper().
									WithNumNodes(1).
									WithMLPolicySource(*testingutil.MakeMLPolicySourceWrapper().
										MPIPolicy(ptr.To[int32](8), trainer.MPIImplementationOpenMPI, ptr.To("/root/.ssh"), ptr.To(false)).
										Obj(),
									).
									Obj(),
							).
							Container(constants.Node, constants.Node, "test:runtime", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							Obj()).
					Obj()
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if the appropriate JobSet is created")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					g.Expect(jobSet).Should(gomega.BeComparableTo(
						testingutil.MakeJobSetWrapper(ns.Name, trainJobKey.Name).
							ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), trainJobKey.Name, string(trainJob.UID)).
							Suspend(false).
							LauncherReplica().
							DependsOn(
								constants.Launcher,
								jobsetv1alpha2.DependsOn{
									Name:   constants.Node,
									Status: jobsetv1alpha2.DependencyReady,
								},
							).
							Replicas(1, constants.Node, constants.DatasetInitializer, constants.ModelInitializer, constants.Launcher).
							Parallelism(1, constants.DatasetInitializer, constants.ModelInitializer, constants.Launcher).
							Completions(1, constants.DatasetInitializer, constants.ModelInitializer, constants.Launcher).
							NumNodes(2).
							Container(constants.Node, constants.Node, "test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							// The MPI plugin sets the TrainJob image on the launcher and the nodes.
							Container(constants.Launcher, constants.Node, "test:trainjob", []string{"mpirun"}, []string{"echo.sh"}, nil).
							Volumes(constants.Launcher,
								corev1.Volume{
									Name: constants.MPISSHAuthVolumeName,
									VolumeSource: corev1.VolumeSource{
										Secret: &corev1.SecretVolumeSource{
											SecretName:  fmt.Sprintf("%s%s", trainJobKey.Name, constants.MPISSHAuthSecretSuffix),
											DefaultMode: ptr.To(constants.MPISSHAuthDefaultMode),
											Items: []corev1.KeyToPath{
												{
													Key:  corev1.SSHAuthPrivateKey,
													Path: constants.MPISSHPrivateKeyFile,
													Mode: ptr.To(constants.MPISSHPrivateKeyFileMode),
												},
												{
													Key:  constants.MPISSHPublicKey,
													Path: constants.MPISSHPublicKeyFile,
													Mode: ptr.To(constants.MPISSHPublicKeyFileMode),
												},
												{
													Key:  constants.MPISSHPublicKey,
													Path: constants.MPISSHAuthorizedKeys,
													Mode: ptr.To(constants.MPISSHPublicKeyFileMode),
												},
											},
										},
									},
								},
								corev1.Volume{
									Name: constants.MPIHostfileVolumeName,
									VolumeSource: corev1.VolumeSource{
										ConfigMap: &corev1.ConfigMapVolumeSource{
											LocalObjectReference: corev1.LocalObjectReference{
												Name: fmt.Sprintf("%s%s", trainJobKey.Name, constants.MPIHostfileConfigMapSuffix),
											},
											Items: []corev1.KeyToPath{{
												Key:  constants.MPIHostfileName,
												Path: constants.MPIHostfileName,
												Mode: ptr.To[int32](0444),
											}},
										},
									},
								},
							).
							Volumes(constants.Node,
								corev1.Volume{
									Name: constants.MPISSHAuthVolumeName,
									VolumeSource: corev1.VolumeSource{
										Secret: &corev1.SecretVolumeSource{
											SecretName:  fmt.Sprintf("%s%s", trainJobKey.Name, constants.MPISSHAuthSecretSuffix),
											DefaultMode: ptr.To(constants.MPISSHAuthDefaultMode),
											Items: []corev1.KeyToPath{
												{
													Key:  corev1.SSHAuthPrivateKey,
													Path: constants.MPISSHPrivateKeyFile,
													Mode: ptr.To(constants.MPISSHPrivateKeyFileMode),
												},
												{
													Key:  constants.MPISSHPublicKey,
													Path: constants.MPISSHPublicKeyFile,
													Mode: ptr.To(constants.MPISSHPublicKeyFileMode),
												},
												{
													Key:  constants.MPISSHPublicKey,
													Path: constants.MPISSHAuthorizedKeys,
													Mode: ptr.To(constants.MPISSHPublicKeyFileMode),
												},
											},
										},
									},
								},
							).
							VolumeMounts(constants.Launcher, constants.Node,
								corev1.VolumeMount{Name: constants.MPISSHAuthVolumeName, MountPath: "/root/.ssh"},
								corev1.VolumeMount{Name: constants.MPIHostfileVolumeName, MountPath: constants.MPIHostfileDir},
							).
							VolumeMounts(constants.Node, constants.Node,
								corev1.VolumeMount{Name: constants.MPISSHAuthVolumeName, MountPath: "/root/.ssh"},
							).
							Env(constants.Launcher, constants.Node,
								corev1.EnvVar{
									Name:  constants.OpenMPIEnvHostFileLocation,
									Value: fmt.Sprintf("%s/%s", constants.MPIHostfileDir, constants.MPIHostfileName),
								},
								corev1.EnvVar{
									Name:  constants.OpenMPIEnvKeepFQDNHostNames,
									Value: "true",
								},
								corev1.EnvVar{
									Name:  constants.OpenMPIEnvDefaultSlots,
									Value: "8",
								},
								corev1.EnvVar{
									Name:  constants.OpenMPIEnvKeyRSHArgs,
									Value: constants.MPIEnvDefaultValueSSHArgs,
								},
								corev1.EnvVar{
									Name:  constants.PRTEEnvHostFileLocation,
									Value: fmt.Sprintf("%s/%s", constants.MPIHostfileDir, constants.MPIHostfileName),
								},
								corev1.EnvVar{
									Name:  constants.PRTEEnvKeepFQDNHostNames,
									Value: "false",
								},
								corev1.EnvVar{
									Name:  constants.PRTEEnvDefaultSlots,
									Value: "8",
								},
								corev1.EnvVar{
									Name:  constants.PRTEEnvKeySSHArgs,
									Value: constants.MPIEnvDefaultValueSSHArgs,
								},
							).
							TrainJobStatus(constants.Node, ns.Name, trainJobKey.Name).
							Env(constants.Node, constants.Node,
								corev1.EnvVar{
									Name:  "TRAIN_JOB",
									Value: "value",
								},
							).
							Obj(),
						util.IgnoreObjectMetadata))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if the appropriate ConfigMap is created")
				gomega.Eventually(func(g gomega.Gomega) {
					cm := &corev1.ConfigMap{}
					g.Expect(k8sClient.Get(ctx, cmKey, cm)).To(gomega.Succeed())
					g.Expect(cm).Should(gomega.BeComparableTo(
						testingutil.MakeConfigMapWrapper(cmKey.Name, cmKey.Namespace).
							WithData(map[string]string{
								constants.MPIHostfileName: `alpha-node-0-0.alpha slots=8
alpha-node-0-1.alpha slots=8
`,
							}).
							ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), trainJobKey.Name, string(trainJob.UID)).
							Obj(),
						util.IgnoreObjectMetadata, cmp.Comparer(testingutil.MPISecretDataComparer)))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if the appropriate Secret is created")
				gomega.Eventually(func(g gomega.Gomega) {
					sec := &corev1.Secret{}
					g.Expect(k8sClient.Get(ctx, secKey, sec)).To(gomega.Succeed())
					g.Expect(sec).Should(gomega.BeComparableTo(
						testingutil.MakeSecretWrapper(secKey.Name, secKey.Namespace).
							WithImmutable(true).
							WithData(map[string][]byte{
								corev1.SSHAuthPrivateKey:  []byte("EXIST"),
								constants.MPISSHPublicKey: []byte("EXIST"),
							}).
							WithType(corev1.SecretTypeSSHAuth).
							ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), trainJobKey.Name, string(trainJob.UID)).
							Obj(),
						util.IgnoreObjectMetadata, cmp.Comparer(testingutil.MPISecretDataComparer)))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should succeeded to reconcile TrainJob conditions with Complete condition", func() {
				ginkgo.By("Creating TrainingRuntime and suspended TrainJob")
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if JobSet, ConfigMap, and Secret are created")
				gomega.Expect(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &jobsetv1alpha2.JobSet{})).Should(gomega.Succeed())
					g.Expect(k8sClient.Get(ctx, cmKey, &corev1.ConfigMap{})).Should(gomega.Succeed())
					g.Expect(k8sClient.Get(ctx, secKey, &corev1.Secret{})).Should(gomega.Succeed())
				})

				ginkgo.By("Checking if TrainJob has Suspended=True condition")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobSuspended,
							Status:  metav1.ConditionTrue,
							Reason:  trainer.TrainJobSuspendedReason,
							Message: constants.TrainJobSuspendedMessage,
						},
					}, util.IgnoreConditions))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if the TrainJob has Suspended=False [Resumed] condition after unsuspended")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					gotTrainJob.Spec.Suspend = ptr.To(false)
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobSuspended,
							Status:  metav1.ConditionFalse,
							Reason:  trainer.TrainJobResumedReason,
							Message: constants.TrainJobResumedMessage,
						},
					}, util.IgnoreConditions))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Updating the JobSet conditions and ReplicatedJobsStatus with successful completion")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					meta.SetStatusCondition(&jobSet.Status.Conditions, metav1.Condition{
						Type:    string(jobsetv1alpha2.JobSetCompleted),
						Reason:  jobsetconsts.AllJobsCompletedReason,
						Message: jobsetconsts.AllJobsCompletedMessage,
						Status:  metav1.ConditionTrue,
					})
					jobSet.Status.ReplicatedJobsStatus = []jobsetv1alpha2.ReplicatedJobStatus{
						{
							Name:      constants.DatasetInitializer,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.ModelInitializer,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.Launcher,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.Node,
							Ready:     0,
							Succeeded: 0,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
					}
					g.Expect(k8sClient.Status().Update(ctx, jobSet)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if the TranJob has Suspended=False and Complete=True conditions as well as succeeded JobsStatus")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobSuspended,
							Status:  metav1.ConditionFalse,
							Reason:  trainer.TrainJobResumedReason,
							Message: constants.TrainJobResumedMessage,
						},
						{
							Type:    trainer.TrainJobComplete,
							Status:  metav1.ConditionTrue,
							Reason:  jobsetconsts.AllJobsCompletedReason,
							Message: jobsetconsts.AllJobsCompletedMessage,
						},
					}, util.IgnoreConditions))
					g.Expect(gotTrainJob.Status.JobsStatus).Should(gomega.BeComparableTo([]trainer.JobStatus{
						{
							Name:      constants.DatasetInitializer,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(1)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
						{
							Name:      constants.ModelInitializer,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(1)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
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
					}))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should succeeded to reconcile TrainJob conditions with Failed condition", func() {
				ginkgo.By("Creating TrainingRuntime and suspended TrainJob")
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if JobSet, ConfigMap, and Secret are created")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &jobsetv1alpha2.JobSet{})).Should(gomega.Succeed())
					g.Expect(k8sClient.Get(ctx, cmKey, &corev1.ConfigMap{})).Should(gomega.Succeed())
					g.Expect(k8sClient.Get(ctx, secKey, &corev1.Secret{})).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Unsuspending the TrainJob")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					gotTrainJob.Spec.Suspend = ptr.To(false)
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Waiting for TrainJob Suspended=False condition")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobSuspended,
							Status:  metav1.ConditionFalse,
							Reason:  trainer.TrainJobResumedReason,
							Message: constants.TrainJobResumedMessage,
						},
					}, util.IgnoreConditions))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Updating the JobSet Failed=True condition and ReplicatedJobsStatus with failed jobs")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					meta.SetStatusCondition(&jobSet.Status.Conditions, metav1.Condition{
						Type:    string(jobsetv1alpha2.JobSetFailed),
						Reason:  jobsetconsts.FailedJobsReason,
						Message: jobsetconsts.FailedJobsMessage,
						Status:  metav1.ConditionTrue,
					})
					jobSet.Status.ReplicatedJobsStatus = []jobsetv1alpha2.ReplicatedJobStatus{
						{
							Name:      constants.DatasetInitializer,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.ModelInitializer,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.Launcher,
							Ready:     0,
							Succeeded: 0,
							Failed:    1,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.Node,
							Ready:     0,
							Succeeded: 0,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
					}
					g.Expect(k8sClient.Status().Update(ctx, jobSet)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if the TranJob has Suspended=False [Resumed] and Failed=True conditions as well as failed JobsStatus")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobSuspended,
							Status:  metav1.ConditionFalse,
							Reason:  trainer.TrainJobResumedReason,
							Message: constants.TrainJobResumedMessage,
						},
						{
							Type:    trainer.TrainJobFailed,
							Status:  metav1.ConditionTrue,
							Reason:  jobsetconsts.FailedJobsReason,
							Message: jobsetconsts.FailedJobsMessage,
						},
					}, util.IgnoreConditions))
					g.Expect(gotTrainJob.Status.JobsStatus).Should(gomega.BeComparableTo([]trainer.JobStatus{
						{
							Name:      constants.DatasetInitializer,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(1)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
						{
							Name:      constants.ModelInitializer,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(1)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
						{
							Name:      constants.Launcher,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(0)),
							Failed:    ptr.To(int32(1)),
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
					}))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})
		})

		ginkgo.Context("Integration Tests for the Intel MPI Runtime", func() {
			var (
				cmKey  client.ObjectKey
				secKey client.ObjectKey
			)
			ginkgo.It("Should succeed to create TrainJob with Intel MPI TrainingRuntime", func() {
				ginkgo.By("Creating Intel MPI TrainingRuntime and TrainJob")
				trainJob = testingutil.MakeTrainJobWrapper(ns.Name, "alpha").
					RuntimeRef(trainer.GroupVersion.WithKind(trainer.TrainingRuntimeKind), "alpha").
					Trainer(
						testingutil.MakeTrainJobTrainerWrapper().
							NumNodes(2).
							Container("test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							Env([]corev1.EnvVar{{Name: "TRAIN_JOB", Value: "value"}}...).
							Obj()).
					Obj()
				trainJobKey = client.ObjectKeyFromObject(trainJob)
				cmKey = client.ObjectKey{
					Name:      fmt.Sprintf("%s%s", trainJobKey.Name, constants.MPIHostfileConfigMapSuffix),
					Namespace: trainJobKey.Namespace,
				}
				secKey = client.ObjectKey{
					Name:      fmt.Sprintf("%s%s", trainJobKey.Name, constants.MPISSHAuthSecretSuffix),
					Namespace: trainJobKey.Namespace,
				}

				trainingRuntime = testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").
					RuntimeSpec(
						testingutil.MakeTrainingRuntimeSpecWrapper(testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").Spec).
							LauncherReplica().
							Replicas(1, constants.Launcher).
							WithMLPolicy(
								testingutil.MakeMLPolicyWrapper().
									WithNumNodes(1).
									WithMLPolicySource(*testingutil.MakeMLPolicySourceWrapper().
										MPIPolicy(ptr.To[int32](4), trainer.MPIImplementationIntel, ptr.To("/root/.ssh"), ptr.To(false)).
										Obj(),
									).
									Obj(),
							).
							Container(constants.Node, constants.Node, "test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							Obj()).
					Obj()
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if the appropriate JobSet is created")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					g.Expect(jobSet).Should(gomega.BeComparableTo(
						testingutil.MakeJobSetWrapper(ns.Name, trainJobKey.Name).
							ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), trainJobKey.Name, string(trainJob.UID)).
							Suspend(false).
							LauncherReplica().
							Replicas(1, constants.Node, constants.DatasetInitializer, constants.ModelInitializer, constants.Launcher).
							Parallelism(1, constants.DatasetInitializer, constants.ModelInitializer, constants.Launcher).
							Completions(1, constants.DatasetInitializer, constants.ModelInitializer, constants.Launcher).
							NumNodes(2).
							Container(constants.Node, constants.Node, "test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							// The MPI plugin sets the TrainJob image on the launcher and the nodes.
							Container(constants.Launcher, constants.Node, "test:trainjob", []string{"mpirun"}, []string{"echo.sh"}, nil).
							Volumes(constants.Launcher,
								corev1.Volume{
									Name: constants.MPISSHAuthVolumeName,
									VolumeSource: corev1.VolumeSource{
										Secret: &corev1.SecretVolumeSource{
											SecretName:  fmt.Sprintf("%s%s", trainJobKey.Name, constants.MPISSHAuthSecretSuffix),
											DefaultMode: ptr.To(constants.MPISSHAuthDefaultMode),
											Items: []corev1.KeyToPath{
												{
													Key:  corev1.SSHAuthPrivateKey,
													Path: constants.MPISSHPrivateKeyFile,
													Mode: ptr.To(constants.MPISSHPrivateKeyFileMode),
												},
												{
													Key:  constants.MPISSHPublicKey,
													Path: constants.MPISSHPublicKeyFile,
													Mode: ptr.To(constants.MPISSHPublicKeyFileMode),
												},
												{
													Key:  constants.MPISSHPublicKey,
													Path: constants.MPISSHAuthorizedKeys,
													Mode: ptr.To(constants.MPISSHPublicKeyFileMode),
												},
											},
										},
									},
								},
								corev1.Volume{
									Name: constants.MPIHostfileVolumeName,
									VolumeSource: corev1.VolumeSource{
										ConfigMap: &corev1.ConfigMapVolumeSource{
											LocalObjectReference: corev1.LocalObjectReference{
												Name: fmt.Sprintf("%s%s", trainJobKey.Name, constants.MPIHostfileConfigMapSuffix),
											},
											Items: []corev1.KeyToPath{{
												Key:  constants.MPIHostfileName,
												Path: constants.MPIHostfileName,
												Mode: ptr.To[int32](0444),
											}},
										},
									},
								},
							).
							Volumes(constants.Node,
								corev1.Volume{
									Name: constants.MPISSHAuthVolumeName,
									VolumeSource: corev1.VolumeSource{
										Secret: &corev1.SecretVolumeSource{
											SecretName:  fmt.Sprintf("%s%s", trainJobKey.Name, constants.MPISSHAuthSecretSuffix),
											DefaultMode: ptr.To(constants.MPISSHAuthDefaultMode),
											Items: []corev1.KeyToPath{
												{
													Key:  corev1.SSHAuthPrivateKey,
													Path: constants.MPISSHPrivateKeyFile,
													Mode: ptr.To(constants.MPISSHPrivateKeyFileMode),
												},
												{
													Key:  constants.MPISSHPublicKey,
													Path: constants.MPISSHPublicKeyFile,
													Mode: ptr.To(constants.MPISSHPublicKeyFileMode),
												},
												{
													Key:  constants.MPISSHPublicKey,
													Path: constants.MPISSHAuthorizedKeys,
													Mode: ptr.To(constants.MPISSHPublicKeyFileMode),
												},
											},
										},
									},
								},
							).
							VolumeMounts(constants.Launcher, constants.Node,
								corev1.VolumeMount{Name: constants.MPISSHAuthVolumeName, MountPath: "/root/.ssh"},
								corev1.VolumeMount{Name: constants.MPIHostfileVolumeName, MountPath: constants.MPIHostfileDir},
							).
							VolumeMounts(constants.Node, constants.Node,
								corev1.VolumeMount{Name: constants.MPISSHAuthVolumeName, MountPath: "/root/.ssh"},
							).
							Env(constants.Launcher, constants.Node,
								corev1.EnvVar{
									Name:  constants.IntelMPIEnvHostFile,
									Value: fmt.Sprintf("%s/%s", constants.MPIHostfileDir, constants.MPIHostfileName),
								},
								corev1.EnvVar{
									Name:  constants.IntelMPIEnvPerHost,
									Value: "4",
								},
								corev1.EnvVar{
									Name:  constants.IntelMPIEnvBootstrapExecExtraArgs,
									Value: constants.MPIEnvDefaultValueSSHArgs,
								},
							).
							TrainJobStatus(constants.Node, ns.Name, trainJobKey.Name).
							Env(constants.Node, constants.Node,
								corev1.EnvVar{
									Name:  "TRAIN_JOB",
									Value: "value",
								},
							).
							Obj(),
						util.IgnoreObjectMetadata))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if the appropriate ConfigMap is created")
				gomega.Eventually(func(g gomega.Gomega) {
					cm := &corev1.ConfigMap{}
					g.Expect(k8sClient.Get(ctx, cmKey, cm)).To(gomega.Succeed())
					g.Expect(cm).Should(gomega.BeComparableTo(
						testingutil.MakeConfigMapWrapper(cmKey.Name, cmKey.Namespace).
							WithData(map[string]string{
								constants.MPIHostfileName: `alpha-node-0-0.alpha:4
alpha-node-0-1.alpha:4
`,
							}).
							ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), trainJobKey.Name, string(trainJob.UID)).
							Obj(),
						util.IgnoreObjectMetadata, cmp.Comparer(testingutil.MPISecretDataComparer)))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if the appropriate Secret is created")
				gomega.Eventually(func(g gomega.Gomega) {
					sec := &corev1.Secret{}
					g.Expect(k8sClient.Get(ctx, secKey, sec)).To(gomega.Succeed())
					g.Expect(sec).Should(gomega.BeComparableTo(
						testingutil.MakeSecretWrapper(secKey.Name, secKey.Namespace).
							WithImmutable(true).
							WithData(map[string][]byte{
								corev1.SSHAuthPrivateKey:  []byte("EXIST"),
								constants.MPISSHPublicKey: []byte("EXIST"),
							}).
							WithType(corev1.SecretTypeSSHAuth).
							ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), trainJobKey.Name, string(trainJob.UID)).
							Obj(),
						util.IgnoreObjectMetadata, cmp.Comparer(testingutil.MPISecretDataComparer)))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})
		})

		ginkgo.Context("Integration Tests for the MPICH Runtime", func() {
			var (
				cmKey  client.ObjectKey
				secKey client.ObjectKey
			)
			ginkgo.It("Should succeed to create TrainJob with MPICH TrainingRuntime", func() {
				ginkgo.By("Creating MPICH TrainingRuntime and TrainJob with runLauncherAsNode=true")
				trainJob = testingutil.MakeTrainJobWrapper(ns.Name, "alpha").
					RuntimeRef(trainer.GroupVersion.WithKind(trainer.TrainingRuntimeKind), "alpha").
					Trainer(
						testingutil.MakeTrainJobTrainerWrapper().
							NumNodes(2).
							Container("test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							Env([]corev1.EnvVar{{Name: "TRAIN_JOB", Value: "value"}}...).
							Obj()).
					Obj()
				trainJobKey = client.ObjectKeyFromObject(trainJob)
				cmKey = client.ObjectKey{
					Name:      fmt.Sprintf("%s%s", trainJobKey.Name, constants.MPIHostfileConfigMapSuffix),
					Namespace: trainJobKey.Namespace,
				}
				secKey = client.ObjectKey{
					Name:      fmt.Sprintf("%s%s", trainJobKey.Name, constants.MPISSHAuthSecretSuffix),
					Namespace: trainJobKey.Namespace,
				}

				trainingRuntime = testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").
					RuntimeSpec(
						testingutil.MakeTrainingRuntimeSpecWrapper(testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").Spec).
							LauncherReplica().
							Replicas(1, constants.Launcher).
							WithMLPolicy(
								testingutil.MakeMLPolicyWrapper().
									WithNumNodes(1).
									WithMLPolicySource(*testingutil.MakeMLPolicySourceWrapper().
										MPIPolicy(ptr.To[int32](2), trainer.MPIImplementationMPICH, ptr.To("/root/.ssh"), ptr.To(true)).
										Obj(),
									).
									Obj(),
							).
							Container(constants.Node, constants.Node, "test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							Obj()).
					Obj()
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if the appropriate JobSet is created with adjusted node count")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					g.Expect(jobSet).Should(gomega.BeComparableTo(
						testingutil.MakeJobSetWrapper(ns.Name, trainJobKey.Name).
							ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), trainJobKey.Name, string(trainJob.UID)).
							Suspend(false).
							LauncherReplica().
							Replicas(1, constants.Node, constants.DatasetInitializer, constants.ModelInitializer, constants.Launcher).
							Parallelism(1, constants.DatasetInitializer, constants.ModelInitializer, constants.Launcher).
							Completions(1, constants.DatasetInitializer, constants.ModelInitializer, constants.Launcher).
							NumNodes(1).
							Container(constants.Node, constants.Node, "test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							// The MPI plugin sets the TrainJob image on the launcher and the nodes.
							Container(constants.Launcher, constants.Node, "test:trainjob", []string{"mpirun"}, []string{"echo.sh"}, nil).
							Volumes(constants.Launcher,
								corev1.Volume{
									Name: constants.MPISSHAuthVolumeName,
									VolumeSource: corev1.VolumeSource{
										Secret: &corev1.SecretVolumeSource{
											SecretName:  fmt.Sprintf("%s%s", trainJobKey.Name, constants.MPISSHAuthSecretSuffix),
											DefaultMode: ptr.To(constants.MPISSHAuthDefaultMode),
											Items: []corev1.KeyToPath{
												{
													Key:  corev1.SSHAuthPrivateKey,
													Path: constants.MPISSHPrivateKeyFile,
													Mode: ptr.To(constants.MPISSHPrivateKeyFileMode),
												},
												{
													Key:  constants.MPISSHPublicKey,
													Path: constants.MPISSHPublicKeyFile,
													Mode: ptr.To(constants.MPISSHPublicKeyFileMode),
												},
												{
													Key:  constants.MPISSHPublicKey,
													Path: constants.MPISSHAuthorizedKeys,
													Mode: ptr.To(constants.MPISSHPublicKeyFileMode),
												},
											},
										},
									},
								},
								corev1.Volume{
									Name: constants.MPIHostfileVolumeName,
									VolumeSource: corev1.VolumeSource{
										ConfigMap: &corev1.ConfigMapVolumeSource{
											LocalObjectReference: corev1.LocalObjectReference{
												Name: fmt.Sprintf("%s%s", trainJobKey.Name, constants.MPIHostfileConfigMapSuffix),
											},
											Items: []corev1.KeyToPath{{
												Key:  constants.MPIHostfileName,
												Path: constants.MPIHostfileName,
												Mode: ptr.To[int32](0444),
											}},
										},
									},
								},
							).
							Volumes(constants.Node,
								corev1.Volume{
									Name: constants.MPISSHAuthVolumeName,
									VolumeSource: corev1.VolumeSource{
										Secret: &corev1.SecretVolumeSource{
											SecretName:  fmt.Sprintf("%s%s", trainJobKey.Name, constants.MPISSHAuthSecretSuffix),
											DefaultMode: ptr.To(constants.MPISSHAuthDefaultMode),
											Items: []corev1.KeyToPath{
												{
													Key:  corev1.SSHAuthPrivateKey,
													Path: constants.MPISSHPrivateKeyFile,
													Mode: ptr.To(constants.MPISSHPrivateKeyFileMode),
												},
												{
													Key:  constants.MPISSHPublicKey,
													Path: constants.MPISSHPublicKeyFile,
													Mode: ptr.To(constants.MPISSHPublicKeyFileMode),
												},
												{
													Key:  constants.MPISSHPublicKey,
													Path: constants.MPISSHAuthorizedKeys,
													Mode: ptr.To(constants.MPISSHPublicKeyFileMode),
												},
											},
										},
									},
								},
							).
							VolumeMounts(constants.Launcher, constants.Node,
								corev1.VolumeMount{Name: constants.MPISSHAuthVolumeName, MountPath: "/root/.ssh"},
								corev1.VolumeMount{Name: constants.MPIHostfileVolumeName, MountPath: constants.MPIHostfileDir},
							).
							VolumeMounts(constants.Node, constants.Node,
								corev1.VolumeMount{Name: constants.MPISSHAuthVolumeName, MountPath: "/root/.ssh"},
							).
							Env(constants.Launcher, constants.Node,
								corev1.EnvVar{
									Name:  constants.MPICHEnvHostFile,
									Value: fmt.Sprintf("%s/%s", constants.MPIHostfileDir, constants.MPIHostfileName),
								},
								corev1.EnvVar{
									Name:  constants.MPICHEnvLauncherExtraArgs,
									Value: constants.MPIEnvDefaultValueSSHArgs,
								},
							).
							TrainJobStatus(constants.Node, ns.Name, trainJobKey.Name).
							Env(constants.Node, constants.Node,
								corev1.EnvVar{
									Name:  "TRAIN_JOB",
									Value: "value",
								},
							).
							Obj(),
						util.IgnoreObjectMetadata))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if the appropriate ConfigMap is created with Hydra hostfile format")
				gomega.Eventually(func(g gomega.Gomega) {
					cm := &corev1.ConfigMap{}
					g.Expect(k8sClient.Get(ctx, cmKey, cm)).To(gomega.Succeed())
					g.Expect(cm).Should(gomega.BeComparableTo(
						testingutil.MakeConfigMapWrapper(cmKey.Name, cmKey.Namespace).
							WithData(map[string]string{
								constants.MPIHostfileName: `alpha-launcher-0-0.alpha:2
alpha-node-0-0.alpha:2
`,
							}).
							ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), trainJobKey.Name, string(trainJob.UID)).
							Obj(),
						util.IgnoreObjectMetadata, cmp.Comparer(testingutil.MPISecretDataComparer)))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if the appropriate Secret is created")
				gomega.Eventually(func(g gomega.Gomega) {
					sec := &corev1.Secret{}
					g.Expect(k8sClient.Get(ctx, secKey, sec)).To(gomega.Succeed())
					g.Expect(sec).Should(gomega.BeComparableTo(
						testingutil.MakeSecretWrapper(secKey.Name, secKey.Namespace).
							WithImmutable(true).
							WithData(map[string][]byte{
								corev1.SSHAuthPrivateKey:  []byte("EXIST"),
								constants.MPISSHPublicKey: []byte("EXIST"),
							}).
							WithType(corev1.SecretTypeSSHAuth).
							ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), trainJobKey.Name, string(trainJob.UID)).
							Obj(),
						util.IgnoreObjectMetadata, cmp.Comparer(testingutil.MPISecretDataComparer)))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})
		})

		ginkgo.Context("Integration tests for the TrainJob Timeouts", func() {

			ginkgo.It("Should fail TrainJob with DeadlineExceeded when ActiveDeadlineSeconds expires", func() {
				// We must create the referenced ClusterTrainingRuntime so the webhook passes
				runtime := testingutil.MakeClusterTrainingRuntimeWrapper("mock-mpi").Obj()
				gomega.Expect(client.IgnoreAlreadyExists(k8sClient.Create(ctx, runtime))).Should(gomega.Succeed())

				deadline := int64(1)
				trainJob = testingutil.MakeTrainJobWrapper(ns.Name, "deadline-job").
					RuntimeRef(trainer.GroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "mock-mpi").
					ActiveDeadlineSeconds(deadline).
					Obj()
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				trainJobKey = client.ObjectKeyFromObject(trainJob)

				ginkgo.By("Waiting for TrainJob to fail due to deadline")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.ContainElement(gomega.HaveField("Reason", trainer.TrainJobDeadlineExceededReason)))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Ensuring the underlying JobSet is deleted")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &jobsetv1alpha2.JobSet{})).Should(testingutil.BeNotFoundError())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should not fail TrainJob if ActiveDeadlineSeconds is not exceeded", func() {
				// We must create the referenced ClusterTrainingRuntime so the webhook passes
				runtime := testingutil.MakeClusterTrainingRuntimeWrapper("mock-mpi").Obj()
				gomega.Expect(client.IgnoreAlreadyExists(k8sClient.Create(ctx, runtime))).Should(gomega.Succeed())

				deadline := int64(3600)
				trainJob = testingutil.MakeTrainJobWrapper(ns.Name, "deadline-not-exceeded-job").
					RuntimeRef(trainer.GroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "mock-mpi").
					ActiveDeadlineSeconds(deadline).
					Obj()
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				trainJobKey = client.ObjectKeyFromObject(trainJob)

				ginkgo.By("Ensuring TrainJob does not fail immediately")
				gomega.Consistently(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).ShouldNot(gomega.ContainElement(gomega.HaveField("Reason", trainer.TrainJobDeadlineExceededReason)))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should not start deadline timer if TrainJob is suspended", func() {
				// We must create the referenced ClusterTrainingRuntime so the webhook passes
				runtime := testingutil.MakeClusterTrainingRuntimeWrapper("mock-mpi").Obj()
				gomega.Expect(client.IgnoreAlreadyExists(k8sClient.Create(ctx, runtime))).Should(gomega.Succeed())

				deadline := int64(1)
				trainJob = testingutil.MakeTrainJobWrapper(ns.Name, "deadline-suspended-job").
					RuntimeRef(trainer.GroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "mock-mpi").
					ActiveDeadlineSeconds(deadline).
					Suspend(true).
					Obj()
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				trainJobKey = client.ObjectKeyFromObject(trainJob)

				ginkgo.By("Ensuring TrainJob does not fail while suspended")
				gomega.Consistently(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).ShouldNot(gomega.ContainElement(gomega.HaveField("Reason", trainer.TrainJobDeadlineExceededReason)))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should reset deadline timer upon resume", func() {
				// We must create the referenced ClusterTrainingRuntime so the webhook passes
				runtime := testingutil.MakeClusterTrainingRuntimeWrapper("mock-mpi").Obj()
				gomega.Expect(client.IgnoreAlreadyExists(k8sClient.Create(ctx, runtime))).Should(gomega.Succeed())

				deadline := int64(2)
				trainJob = testingutil.MakeTrainJobWrapper(ns.Name, "deadline-resume-job").
					RuntimeRef(trainer.GroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "mock-mpi").
					ActiveDeadlineSeconds(deadline).
					Suspend(true).
					Obj()
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				trainJobKey = client.ObjectKeyFromObject(trainJob)

				ginkgo.By("Resuming TrainJob")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					gotTrainJob.Spec.Suspend = ptr.To(false)
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Waiting for TrainJob to fail after resumed duration")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.ContainElement(gomega.HaveField("Reason", trainer.TrainJobDeadlineExceededReason)))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Ensuring the underlying JobSet is deleted")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &jobsetv1alpha2.JobSet{})).Should(testingutil.BeNotFoundError())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})
		})

		ginkgo.Context("Integration Tests for the Jax Runtime", func() {
			ginkgo.It("Should succeed to create TrainJob with Jax TrainingRuntime", func() {
				ginkgo.By("Creating Jax TrainingRuntime and TrainJob")
				trainJob = testingutil.MakeTrainJobWrapper(ns.Name, "alpha").
					RuntimeRef(trainer.GroupVersion.WithKind(trainer.TrainingRuntimeKind), "alpha").
					Trainer(
						testingutil.MakeTrainJobTrainerWrapper().
							NumNodes(2).
							Container("test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							Obj()).
					Obj()
				trainJobKey = client.ObjectKeyFromObject(trainJob)

				trainingRuntime = testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").
					RuntimeSpec(
						testingutil.MakeTrainingRuntimeSpecWrapper(testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").Spec).
							Replicas(1, constants.Launcher).
							WithMLPolicy(
								testingutil.MakeMLPolicyWrapper().
									WithNumNodes(1).
									WithMLPolicySource(*testingutil.MakeMLPolicySourceWrapper().
										JAXPolicy().
										Obj(),
									).
									Obj(),
							).
							Container(constants.Node, constants.Node, "test:runtime", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							Obj()).
					Obj()
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if the appropriate JobSet is created")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					g.Expect(jobSet).Should(gomega.BeComparableTo(
						testingutil.MakeJobSetWrapper(ns.Name, trainJobKey.Name).
							ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), trainJobKey.Name, string(trainJob.UID)).
							Suspend(false).
							Replicas(1, constants.Node, constants.DatasetInitializer, constants.ModelInitializer, constants.Launcher).
							Parallelism(1, constants.DatasetInitializer, constants.ModelInitializer, constants.Launcher).
							Completions(1, constants.DatasetInitializer, constants.ModelInitializer, constants.Launcher).
							NumNodes(2).
							Container(constants.Node, constants.Node, "test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							Env(constants.Node, constants.Node,
								corev1.EnvVar{
									Name:  "JAX_NUM_PROCESSES",
									Value: "2",
								},
								corev1.EnvVar{
									Name: "JAX_PROCESS_ID",
									ValueFrom: &corev1.EnvVarSource{
										FieldRef: &corev1.ObjectFieldSelector{
											FieldPath: constants.JobCompletionIndexFieldPath,
										},
									},
								},
								corev1.EnvVar{
									Name:  "JAX_COORDINATOR_ADDRESS",
									Value: fmt.Sprintf("%s-%s-0-0.%s:%d", trainJob.Name, constants.Node, trainJob.Name, constants.ContainerTrainerPort),
								},
							).
							ContainerTrainerPorts([]corev1.ContainerPort{{Protocol: corev1.ProtocolTCP, ContainerPort: constants.ContainerTrainerPort}}).
							TrainJobStatus(constants.Node, ns.Name, trainJobKey.Name).
							Obj(),
						util.IgnoreObjectMetadata))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should succeed to reconcile TrainJob conditions with Complete condition", func() {
				ginkgo.By("Creating TrainingRuntime and suspended TrainJob")
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if the JobSet was created")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &jobsetv1alpha2.JobSet{})).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if TrainJob has Suspended=True condition")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobSuspended,
							Status:  metav1.ConditionTrue,
							Reason:  trainer.TrainJobSuspendedReason,
							Message: constants.TrainJobSuspendedMessage,
						},
					}, util.IgnoreConditions))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if the TrainJob has Suspended=False [Resumed] condition after unsuspended")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					gotTrainJob.Spec.Suspend = ptr.To(false)
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobSuspended,
							Status:  metav1.ConditionFalse,
							Reason:  trainer.TrainJobResumedReason,
							Message: constants.TrainJobResumedMessage,
						},
					}, util.IgnoreConditions))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Updating the JobSet conditions and ReplicatedJobsStatus with successful completion")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					meta.SetStatusCondition(&jobSet.Status.Conditions, metav1.Condition{
						Type:    string(jobsetv1alpha2.JobSetCompleted),
						Reason:  jobsetconsts.AllJobsCompletedReason,
						Message: jobsetconsts.AllJobsCompletedMessage,
						Status:  metav1.ConditionTrue,
					})
					jobSet.Status.ReplicatedJobsStatus = []jobsetv1alpha2.ReplicatedJobStatus{
						{
							Name:      constants.DatasetInitializer,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.ModelInitializer,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.Node,
							Ready:     0,
							Succeeded: 0,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
					}
					g.Expect(k8sClient.Status().Update(ctx, jobSet)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if the TrainJob has Suspended=False and Complete=True conditions as well as succeeded JobsStatus")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobSuspended,
							Status:  metav1.ConditionFalse,
							Reason:  trainer.TrainJobResumedReason,
							Message: constants.TrainJobResumedMessage,
						},
						{
							Type:    trainer.TrainJobComplete,
							Status:  metav1.ConditionTrue,
							Reason:  jobsetconsts.AllJobsCompletedReason,
							Message: jobsetconsts.AllJobsCompletedMessage,
						},
					}, util.IgnoreConditions))
					g.Expect(gotTrainJob.Status.JobsStatus).Should(gomega.BeComparableTo([]trainer.JobStatus{
						{
							Name:      constants.DatasetInitializer,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(1)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
						{
							Name:      constants.ModelInitializer,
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
					}))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should succeed to reconcile TrainJob conditions with Failed condition", func() {
				ginkgo.By("Creating TrainingRuntime and suspended TrainJob")
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if JobSet, ConfigMap, and Secret are created")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &jobsetv1alpha2.JobSet{})).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Unsuspending the TrainJob")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					gotTrainJob.Spec.Suspend = ptr.To(false)
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Waiting for TrainJob Suspended=False condition")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobSuspended,
							Status:  metav1.ConditionFalse,
							Reason:  trainer.TrainJobResumedReason,
							Message: constants.TrainJobResumedMessage,
						},
					}, util.IgnoreConditions))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Updating the JobSet Failed=True condition and ReplicatedJobsStatus with failed jobs")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					meta.SetStatusCondition(&jobSet.Status.Conditions, metav1.Condition{
						Type:    string(jobsetv1alpha2.JobSetFailed),
						Reason:  jobsetconsts.FailedJobsReason,
						Message: jobsetconsts.FailedJobsMessage,
						Status:  metav1.ConditionTrue,
					})
					jobSet.Status.ReplicatedJobsStatus = []jobsetv1alpha2.ReplicatedJobStatus{
						{
							Name:      constants.DatasetInitializer,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.ModelInitializer,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.Node,
							Ready:     0,
							Succeeded: 0,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
					}
					g.Expect(k8sClient.Status().Update(ctx, jobSet)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if the TrainJob has Suspended=False [Resumed] and Failed=True conditions as well as failed JobsStatus")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobSuspended,
							Status:  metav1.ConditionFalse,
							Reason:  trainer.TrainJobResumedReason,
							Message: constants.TrainJobResumedMessage,
						},
						{
							Type:    trainer.TrainJobFailed,
							Status:  metav1.ConditionTrue,
							Reason:  jobsetconsts.FailedJobsReason,
							Message: jobsetconsts.FailedJobsMessage,
						},
					}, util.IgnoreConditions))
					g.Expect(gotTrainJob.Status.JobsStatus).Should(gomega.BeComparableTo([]trainer.JobStatus{
						{
							Name:      constants.DatasetInitializer,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(1)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
						{
							Name:      constants.ModelInitializer,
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
					}))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})
		})

		ginkgo.Context("Integration Tests for the XGBoost Runtime", func() {
			ginkgo.It("Should succeed to create TrainJob with XGBoost TrainingRuntime", func() {
				ginkgo.By("Creating XGBoost TrainingRuntime and TrainJob")
				trainJob = testingutil.MakeTrainJobWrapper(ns.Name, "alpha").
					RuntimeRef(trainer.GroupVersion.WithKind(trainer.TrainingRuntimeKind), "alpha").
					Trainer(
						testingutil.MakeTrainJobTrainerWrapper().
							NumNodes(2).
							Container("test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							Obj()).
					Obj()
				trainJobKey = client.ObjectKeyFromObject(trainJob)

				trainingRuntime = testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").
					RuntimeSpec(
						testingutil.MakeTrainingRuntimeSpecWrapper(testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").Spec).
							WithMLPolicy(
								testingutil.MakeMLPolicyWrapper().
									WithNumNodes(1).
									WithMLPolicySource(*testingutil.MakeMLPolicySourceWrapper().
										XGBoostPolicy().
										Obj(),
									).
									Obj(),
							).
							Container(constants.Node, constants.Node, "test:runtime", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							Obj()).
					Obj()
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if the appropriate JobSet is created")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					g.Expect(jobSet).Should(gomega.BeComparableTo(
						testingutil.MakeJobSetWrapper(ns.Name, trainJobKey.Name).
							ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), trainJobKey.Name, string(trainJob.UID)).
							Suspend(false).
							Replicas(1, constants.Node, constants.DatasetInitializer, constants.ModelInitializer).
							Parallelism(1, constants.DatasetInitializer, constants.ModelInitializer).
							Completions(1, constants.DatasetInitializer, constants.ModelInitializer).
							NumNodes(2).
							Container(constants.Node, constants.Node, "test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							Env(constants.Node, constants.Node,
								corev1.EnvVar{
									Name:  constants.XGBoostEnvTrackerURI,
									Value: fmt.Sprintf("%s-%s-0-0.%s", trainJob.Name, constants.Node, trainJob.Name),
								},
								corev1.EnvVar{
									Name:  constants.XGBoostEnvTrackerPort,
									Value: fmt.Sprintf("%d", constants.ContainerTrainerPort),
								},
								corev1.EnvVar{
									Name: constants.XGBoostEnvTaskID,
									ValueFrom: &corev1.EnvVarSource{
										FieldRef: &corev1.ObjectFieldSelector{
											FieldPath: constants.JobCompletionIndexFieldPath,
										},
									},
								},
								corev1.EnvVar{
									Name:  constants.XGBoostEnvNumWorker,
									Value: fmt.Sprintf("%d", 2),
								},
							).
							ContainerTrainerPorts([]corev1.ContainerPort{{Protocol: corev1.ProtocolTCP, ContainerPort: constants.ContainerTrainerPort}}).
							TrainJobStatus(constants.Node, ns.Name, trainJobKey.Name).
							Obj(),
						util.IgnoreObjectMetadata))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should succeed to reconcile TrainJob conditions with Complete condition", func() {
				ginkgo.By("Creating TrainingRuntime and suspended TrainJob")
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if the JobSet was created")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &jobsetv1alpha2.JobSet{})).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if TrainJob has Suspended=True condition")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobSuspended,
							Status:  metav1.ConditionTrue,
							Reason:  trainer.TrainJobSuspendedReason,
							Message: constants.TrainJobSuspendedMessage,
						},
					}, util.IgnoreConditions))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if the TrainJob has Suspended=False [Resumed] condition after unsuspended")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					gotTrainJob.Spec.Suspend = ptr.To(false)
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobSuspended,
							Status:  metav1.ConditionFalse,
							Reason:  trainer.TrainJobResumedReason,
							Message: constants.TrainJobResumedMessage,
						},
					}, util.IgnoreConditions))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Updating the JobSet conditions and ReplicatedJobsStatus with successful completion")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					meta.SetStatusCondition(&jobSet.Status.Conditions, metav1.Condition{
						Type:    string(jobsetv1alpha2.JobSetCompleted),
						Reason:  jobsetconsts.AllJobsCompletedReason,
						Message: jobsetconsts.AllJobsCompletedMessage,
						Status:  metav1.ConditionTrue,
					})
					jobSet.Status.ReplicatedJobsStatus = []jobsetv1alpha2.ReplicatedJobStatus{
						{
							Name:      constants.DatasetInitializer,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.ModelInitializer,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.Node,
							Ready:     0,
							Succeeded: 0,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
					}
					g.Expect(k8sClient.Status().Update(ctx, jobSet)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if the TrainJob has Suspended=False and Complete=True conditions as well as succeeded JobsStatus")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobSuspended,
							Status:  metav1.ConditionFalse,
							Reason:  trainer.TrainJobResumedReason,
							Message: constants.TrainJobResumedMessage,
						},
						{
							Type:    trainer.TrainJobComplete,
							Status:  metav1.ConditionTrue,
							Reason:  jobsetconsts.AllJobsCompletedReason,
							Message: jobsetconsts.AllJobsCompletedMessage,
						},
					}, util.IgnoreConditions))
					g.Expect(gotTrainJob.Status.JobsStatus).Should(gomega.BeComparableTo([]trainer.JobStatus{
						{
							Name:      constants.DatasetInitializer,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(1)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
						{
							Name:      constants.ModelInitializer,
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
					}))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should succeed to reconcile TrainJob conditions with Failed condition", func() {
				ginkgo.By("Creating TrainingRuntime and suspended TrainJob")
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if JobSet is created")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &jobsetv1alpha2.JobSet{})).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Unsuspending the TrainJob")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					gotTrainJob.Spec.Suspend = ptr.To(false)
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Waiting for TrainJob Suspended=False condition")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobSuspended,
							Status:  metav1.ConditionFalse,
							Reason:  trainer.TrainJobResumedReason,
							Message: constants.TrainJobResumedMessage,
						},
					}, util.IgnoreConditions))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Updating the JobSet Failed=True condition and ReplicatedJobsStatus with failed jobs")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					meta.SetStatusCondition(&jobSet.Status.Conditions, metav1.Condition{
						Type:    string(jobsetv1alpha2.JobSetFailed),
						Reason:  jobsetconsts.FailedJobsReason,
						Message: jobsetconsts.FailedJobsMessage,
						Status:  metav1.ConditionTrue,
					})
					jobSet.Status.ReplicatedJobsStatus = []jobsetv1alpha2.ReplicatedJobStatus{
						{
							Name:      constants.DatasetInitializer,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.ModelInitializer,
							Ready:     0,
							Succeeded: 1,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
						{
							Name:      constants.Node,
							Ready:     0,
							Succeeded: 0,
							Failed:    0,
							Active:    0,
							Suspended: 0,
						},
					}
					g.Expect(k8sClient.Status().Update(ctx, jobSet)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if the TrainJob has Suspended=False [Resumed] and Failed=True conditions as well as failed JobsStatus")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(gotTrainJob.Status.Conditions).Should(gomega.BeComparableTo([]metav1.Condition{
						{
							Type:    trainer.TrainJobSuspended,
							Status:  metav1.ConditionFalse,
							Reason:  trainer.TrainJobResumedReason,
							Message: constants.TrainJobResumedMessage,
						},
						{
							Type:    trainer.TrainJobFailed,
							Status:  metav1.ConditionTrue,
							Reason:  jobsetconsts.FailedJobsReason,
							Message: jobsetconsts.FailedJobsMessage,
						},
					}, util.IgnoreConditions))
					g.Expect(gotTrainJob.Status.JobsStatus).Should(gomega.BeComparableTo([]trainer.JobStatus{
						{
							Name:      constants.DatasetInitializer,
							Ready:     ptr.To(int32(0)),
							Succeeded: ptr.To(int32(1)),
							Failed:    ptr.To(int32(0)),
							Active:    ptr.To(int32(0)),
							Suspended: ptr.To(int32(0)),
						},
						{
							Name:      constants.ModelInitializer,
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
					}))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})
		})
		ginkgo.Context("Integration Tests for the Flux Runtime", func() {
			var (
				configMapKey client.ObjectKey
				secKey       client.ObjectKey
			)

			makeFluxObjects := func(suspend bool) {
				trainJobWrapper := testingutil.MakeTrainJobWrapper(ns.Name, "alpha").
					RuntimeRef(trainer.GroupVersion.WithKind(trainer.TrainingRuntimeKind), "alpha").
					Trainer(
						testingutil.MakeTrainJobTrainerWrapper().
							NumNodes(2).
							Container("test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							Obj(),
					)
				if suspend {
					trainJobWrapper.Suspend(true)
				}
				trainJob = trainJobWrapper.Obj()
				trainJobKey = client.ObjectKeyFromObject(trainJob)

				configMapKey = client.ObjectKey{
					Name:      fmt.Sprintf("%s-flux-entrypoint", trainJobKey.Name),
					Namespace: trainJobKey.Namespace,
				}
				secKey = client.ObjectKey{
					Name:      fmt.Sprintf("%s-flux-curve", trainJobKey.Name),
					Namespace: trainJobKey.Namespace,
				}

				trainingRuntime = testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").
					RuntimeSpec(
						testingutil.MakeTrainingRuntimeSpecWrapper(testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").Spec).
							WithMLPolicy(
								testingutil.MakeMLPolicyWrapper().
									WithNumNodes(2).
									WithMLPolicySource(*testingutil.MakeMLPolicySourceWrapper().
										FluxPolicy(ptr.To[int32](1)).
										Obj(),
									).
									Obj(),
							).
							Container(constants.Node, constants.Node, "test:runtime", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							Obj(),
					).
					Obj()
			}

			ginkgo.It("Should succeed to create TrainJob with Flux TrainingRuntime", func() {
				ginkgo.By("Creating Flux TrainingRuntime and TrainJob")
				makeFluxObjects(false)
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if the appropriate Flux JobSet is created")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					g.Expect(jobSet.Spec.ReplicatedJobs).Should(gomega.HaveLen(3))

					var nodeJob *jobsetv1alpha2.ReplicatedJob
					for i := range jobSet.Spec.ReplicatedJobs {
						if jobSet.Spec.ReplicatedJobs[i].Name == constants.Node {
							nodeJob = &jobSet.Spec.ReplicatedJobs[i]
						}
					}
					g.Expect(nodeJob).ShouldNot(gomega.BeNil())
					g.Expect(nodeJob.Replicas).Should(gomega.Equal(int32(1)))
					g.Expect(nodeJob.Template.Spec.Parallelism).Should(gomega.Equal(ptr.To[int32](2)))
					g.Expect(nodeJob.Template.Spec.Completions).Should(gomega.Equal(ptr.To[int32](2)))

					podSpec := nodeJob.Template.Spec.Template.Spec
					var fluxInstaller *corev1.Container
					for i := range podSpec.InitContainers {
						if podSpec.InitContainers[i].Name == constants.FluxInstallerContainerName {
							fluxInstaller = &podSpec.InitContainers[i]
						}
					}
					g.Expect(fluxInstaller).ShouldNot(gomega.BeNil())
					g.Expect(fluxInstaller.Image).Should(gomega.Equal(constants.FluxInstallerImage))
					g.Expect(fluxInstaller.Command).Should(gomega.Equal([]string{"/bin/bash", "/etc/flux-config/init.sh"}))
					g.Expect(fluxInstaller.VolumeMounts).Should(gomega.ConsistOf(
						corev1.VolumeMount{Name: constants.FluxInstallVolumeName, MountPath: constants.FluxVolumePath},
						corev1.VolumeMount{Name: configMapKey.Name, MountPath: constants.FluxConfigVolumeName, ReadOnly: true},
					))
					g.Expect(podSpec.Volumes).Should(gomega.ContainElements(
						corev1.Volume{
							Name: constants.FluxSpackViewVolumeName,
							VolumeSource: corev1.VolumeSource{
								EmptyDir: &corev1.EmptyDirVolumeSource{},
							},
						},
						corev1.Volume{
							Name: constants.FluxInstallVolumeName,
							VolumeSource: corev1.VolumeSource{
								EmptyDir: &corev1.EmptyDirVolumeSource{},
							},
						},
						corev1.Volume{
							Name: constants.FluxMemoryVolumeName,
							VolumeSource: corev1.VolumeSource{
								EmptyDir: &corev1.EmptyDirVolumeSource{
									Medium: corev1.StorageMediumMemory,
								},
							},
						},
					))
					var configVolume, curveVolume *corev1.Volume
					for i := range podSpec.Volumes {
						switch podSpec.Volumes[i].Name {
						case configMapKey.Name:
							configVolume = &podSpec.Volumes[i]
						case constants.FluxCurveVolumeName:
							curveVolume = &podSpec.Volumes[i]
						}
					}
					g.Expect(configVolume).ShouldNot(gomega.BeNil())
					g.Expect(configVolume.ConfigMap).ShouldNot(gomega.BeNil())
					g.Expect(configVolume.ConfigMap.Name).Should(gomega.Equal(configMapKey.Name))
					g.Expect(curveVolume).ShouldNot(gomega.BeNil())
					g.Expect(curveVolume.Secret).ShouldNot(gomega.BeNil())
					g.Expect(curveVolume.Secret.SecretName).Should(gomega.Equal(secKey.Name))

					var nodeContainer *corev1.Container
					for i := range podSpec.Containers {
						if podSpec.Containers[i].Name == constants.Node {
							nodeContainer = &podSpec.Containers[i]
						}
					}
					g.Expect(nodeContainer).ShouldNot(gomega.BeNil())
					g.Expect(nodeContainer.Image).Should(gomega.Equal("test:trainjob"))
					g.Expect(nodeContainer.Command).Should(gomega.Equal([]string{"/bin/bash", "/etc/flux-config/entrypoint.sh", "trainjob trainjob"}))
					g.Expect(nodeContainer.VolumeMounts).Should(gomega.ContainElements(
						corev1.VolumeMount{Name: constants.FluxInstallVolumeName, MountPath: constants.FluxVolumePath},
						corev1.VolumeMount{Name: constants.FluxSpackViewVolumeName, MountPath: constants.FluxSpackViewVolumePath},
						corev1.VolumeMount{Name: configMapKey.Name, MountPath: constants.FluxConfigVolumeName, ReadOnly: true},
						corev1.VolumeMount{Name: constants.FluxCurveVolumeName, MountPath: constants.FluxCurveVolumePath, ReadOnly: true},
						corev1.VolumeMount{Name: constants.FluxMemoryVolumeName, MountPath: constants.FluxMemoryVolumePath, ReadOnly: true},
					))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking if the Flux ConfigMap and Secret are created")
				gomega.Eventually(func(g gomega.Gomega) {
					cm := &corev1.ConfigMap{}
					g.Expect(k8sClient.Get(ctx, configMapKey, cm)).Should(gomega.Succeed())
					g.Expect(cm.Data).Should(gomega.HaveKey("entrypoint.sh"))
					g.Expect(cm.Data).Should(gomega.HaveKey("init.sh"))

					sec := &corev1.Secret{}
					g.Expect(k8sClient.Get(ctx, secKey, sec)).Should(gomega.Succeed())
					g.Expect(sec.Data).Should(gomega.HaveKey("curve.cert"))
					g.Expect(string(sec.Data["curve.cert"])).Should(gomega.ContainSubstring("public-key"))
					g.Expect(string(sec.Data["curve.cert"])).Should(gomega.ContainSubstring("secret-key"))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should succeed to reconcile TrainJob conditions with Complete condition", func() {
				ginkgo.By("Creating Flux TrainingRuntime and suspended TrainJob")
				makeFluxObjects(true)
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if the JobSet was created")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &jobsetv1alpha2.JobSet{})).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Unsuspending TrainJob")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					gotTrainJob.Spec.Suspend = ptr.To(false)
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Updating JobSet with completed status")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					meta.SetStatusCondition(&jobSet.Status.Conditions, metav1.Condition{
						Type:    string(jobsetv1alpha2.JobSetCompleted),
						Reason:  jobsetconsts.AllJobsCompletedReason,
						Message: jobsetconsts.AllJobsCompletedMessage,
						Status:  metav1.ConditionTrue,
					})
					jobSet.Status.ReplicatedJobsStatus = []jobsetv1alpha2.ReplicatedJobStatus{
						{Name: constants.Node, Ready: 0, Succeeded: 1, Failed: 0, Active: 0, Suspended: 0},
					}
					g.Expect(k8sClient.Status().Update(ctx, jobSet)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking Complete=True condition")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(meta.IsStatusConditionTrue(gotTrainJob.Status.Conditions, trainer.TrainJobComplete)).Should(gomega.BeTrue())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should succeed to reconcile TrainJob conditions with Failed condition", func() {
				ginkgo.By("Creating Flux TrainingRuntime and suspended TrainJob")
				makeFluxObjects(true)
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if the JobSet was created")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &jobsetv1alpha2.JobSet{})).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Unsuspending TrainJob")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					gotTrainJob.Spec.Suspend = ptr.To(false)
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Updating JobSet with failed condition")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					meta.SetStatusCondition(&jobSet.Status.Conditions, metav1.Condition{
						Type:    string(jobsetv1alpha2.JobSetFailed),
						Reason:  jobsetconsts.FailedJobsReason,
						Message: jobsetconsts.FailedJobsMessage,
						Status:  metav1.ConditionTrue,
					})
					jobSet.Status.ReplicatedJobsStatus = []jobsetv1alpha2.ReplicatedJobStatus{
						{Name: constants.Node, Ready: 0, Succeeded: 0, Failed: 1, Active: 0, Suspended: 0},
					}
					g.Expect(k8sClient.Status().Update(ctx, jobSet)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking Failed=True condition")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(meta.IsStatusConditionTrue(gotTrainJob.Status.Conditions, trainer.TrainJobFailed)).Should(gomega.BeTrue())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})
		})

		ginkgo.Context("Integration Tests for Runtime Snapshots", func() {
			ginkgo.It("Should create snapshot ConfigMap with correct structure and ownerReference for a TrainingRuntime", func() {
				ginkgo.By("Creating TrainingRuntime and TrainJob")
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if snapshot ConfigMap is created with correct structure")
				snapshotKey := client.ObjectKey{
					Name:      trainJob.Name + "-runtime-snapshot",
					Namespace: trainJob.Namespace,
				}
				gomega.Eventually(func(g gomega.Gomega) {
					cm := &corev1.ConfigMap{}
					g.Expect(k8sClient.Get(ctx, snapshotKey, cm)).Should(gomega.Succeed())

					// Verify ConfigMap has correct owner reference
					g.Expect(cm.OwnerReferences).Should(gomega.HaveLen(1))
					ownerRef := cm.OwnerReferences[0]
					g.Expect(ownerRef.APIVersion).Should(gomega.Equal(trainer.GroupVersion.String()))
					g.Expect(ownerRef.Kind).Should(gomega.Equal(trainer.TrainJobKind))
					g.Expect(ownerRef.Name).Should(gomega.Equal(trainJob.Name))
					g.Expect(ownerRef.UID).Should(gomega.Equal(trainJob.UID))
					g.Expect(ownerRef.Controller).Should(gomega.Equal(ptr.To(true)))
					g.Expect(ownerRef.BlockOwnerDeletion).Should(gomega.Equal(ptr.To(true)))

					// Verify ConfigMap has runtime data
					g.Expect(cm.Data).Should(gomega.HaveKey("runtime"))
					runtimeYAML := cm.Data["runtime"]
					g.Expect(runtimeYAML).ShouldNot(gomega.BeEmpty())

					// Verify YAML contains expected runtime configuration
					g.Expect(runtimeYAML).Should(gomega.ContainSubstring("kind: TrainingRuntime"))
					g.Expect(runtimeYAML).Should(gomega.ContainSubstring("name: alpha"))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should create snapshot ConfigMap with correct structure and ownerReference for a ClusterTrainingRuntime", func() {
				ginkgo.By("Creating ClusterTrainingRuntime and TrainJob")
				clusterTrainingRuntime := testingutil.MakeClusterTrainingRuntimeWrapper("cluster-training-runtime").Obj()
				gomega.Expect(k8sClient.Create(ctx, clusterTrainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(clusterTrainingRuntime), clusterTrainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				trainJob := testingutil.MakeTrainJobWrapper(ns.Name, "test-job").
					RuntimeRef(trainer.GroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), clusterTrainingRuntime.Name).
					Obj()
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if snapshot ConfigMap is created with correct structure")
				snapshotKey := client.ObjectKey{
					Name:      trainJob.Name + "-runtime-snapshot",
					Namespace: trainJob.Namespace,
				}
				gomega.Eventually(func(g gomega.Gomega) {
					cm := &corev1.ConfigMap{}
					g.Expect(k8sClient.Get(ctx, snapshotKey, cm)).Should(gomega.Succeed())

					// Verify ConfigMap has correct owner reference
					g.Expect(cm.OwnerReferences).Should(gomega.HaveLen(1))
					ownerRef := cm.OwnerReferences[0]
					g.Expect(ownerRef.APIVersion).Should(gomega.Equal(trainer.GroupVersion.String()))
					g.Expect(ownerRef.Kind).Should(gomega.Equal(trainer.TrainJobKind))
					g.Expect(ownerRef.Name).Should(gomega.Equal(trainJob.Name))
					g.Expect(ownerRef.UID).Should(gomega.Equal(trainJob.UID))
					g.Expect(ownerRef.Controller).Should(gomega.Equal(ptr.To(true)))
					g.Expect(ownerRef.BlockOwnerDeletion).Should(gomega.Equal(ptr.To(true)))

					// Verify ConfigMap has runtime data
					g.Expect(cm.Data).Should(gomega.HaveKey("runtime"))
					runtimeYAML := cm.Data["runtime"]
					g.Expect(runtimeYAML).ShouldNot(gomega.BeEmpty())

					// Verify YAML contains expected runtime configuration
					g.Expect(runtimeYAML).Should(gomega.ContainSubstring("kind: ClusterTrainingRuntime"))
					g.Expect(runtimeYAML).Should(gomega.ContainSubstring("name: cluster-training-runtime"))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should use the runtime snapshot during reconciliation rather than the current runtime contents", func() {
				const (
					originalLabelValue = "snapshot-v1"
					updatedLabelValue  = "snapshot-v2"
				)

				ginkgo.By("Creating TrainingRuntime with a discriminating label")
				trainingRuntime.Spec.Template.Labels = map[string]string{
					"snapshot-test-marker": originalLabelValue,
				}
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Creating suspended TrainJob which creates a snapshot")
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Waiting for snapshot ConfigMap to be created")
				snapshotKey := client.ObjectKey{
					Name:      trainJob.Name + "-runtime-snapshot",
					Namespace: trainJob.Namespace,
				}
				gomega.Eventually(func(g gomega.Gomega) {
					cm := &corev1.ConfigMap{}
					g.Expect(k8sClient.Get(ctx, snapshotKey, cm)).Should(gomega.Succeed())
					g.Expect(cm.Data["runtime"]).Should(gomega.ContainSubstring(originalLabelValue))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Verifying initial JobSet is suspended and has the original label from snapshot")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					g.Expect(*jobSet.Spec.Suspend).Should(gomega.BeTrue())
					g.Expect(jobSet.Labels).Should(gomega.HaveKeyWithValue("snapshot-test-marker", originalLabelValue))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Updating the TrainingRuntime with a different label value")
				gomega.Eventually(func(g gomega.Gomega) {
					updatedRuntime := &trainer.TrainingRuntime{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), updatedRuntime)).Should(gomega.Succeed())
					updatedRuntime.Spec.Template.Labels["snapshot-test-marker"] = updatedLabelValue
					g.Expect(k8sClient.Update(ctx, updatedRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Triggering reconciliation by unsuspending the TrainJob")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					gotTrainJob.Spec.Suspend = ptr.To(false)
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Verifying JobSet suspend is updated but labels are not updated")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					g.Expect(*jobSet.Spec.Suspend).Should(gomega.BeFalse())
					// Should still have original value from snapshot
					g.Expect(jobSet.Labels).Should(gomega.HaveKeyWithValue("snapshot-test-marker", originalLabelValue),
						"JobSet should use snapshot label value, not updated runtime value")
					// Explicitly verify it's NOT the updated value
					g.Expect(jobSet.Labels["snapshot-test-marker"]).ShouldNot(gomega.Equal(updatedLabelValue),
						"JobSet should not pick up the updated runtime label")
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				ginkgo.By("Verifying snapshot ConfigMap is unchanged")
				gomega.Eventually(func(g gomega.Gomega) {
					cm := &corev1.ConfigMap{}
					g.Expect(k8sClient.Get(ctx, snapshotKey, cm)).Should(gomega.Succeed())
					g.Expect(cm.Data["runtime"]).Should(gomega.ContainSubstring(originalLabelValue))
					g.Expect(cm.Data["runtime"]).ShouldNot(gomega.ContainSubstring(updatedLabelValue))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should create snapshots for existing TrainJobs that were created before the snapshot feature was added", func() {
				ginkgo.By("Creating TrainingRuntime and TrainJob")
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Waiting for initial snapshot to be created")
				snapshotKey := client.ObjectKey{
					Name:      trainJob.Name + "-runtime-snapshot",
					Namespace: trainJob.Namespace,
				}
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, snapshotKey, &corev1.ConfigMap{})).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Simulating migration by deleting the snapshot ConfigMap")
				cm := &corev1.ConfigMap{}
				gomega.Expect(k8sClient.Get(ctx, snapshotKey, cm)).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Delete(ctx, cm)).Should(gomega.Succeed())

				ginkgo.By("Verifying snapshot is gone")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, snapshotKey, &corev1.ConfigMap{})).Should(testingutil.BeNotFoundError())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Triggering reconciliation to recreate snapshot")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					if gotTrainJob.Annotations == nil {
						gotTrainJob.Annotations = make(map[string]string)
					}
					gotTrainJob.Annotations["migration-test"] = "trigger"
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Verifying snapshot ConfigMap is recreated")
				gomega.Eventually(func(g gomega.Gomega) {
					cm := &corev1.ConfigMap{}
					g.Expect(k8sClient.Get(ctx, snapshotKey, cm)).Should(gomega.Succeed())
					g.Expect(cm.Data).Should(gomega.HaveKey("runtime"))
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should validate an updated TrainJob against the snapshot and not the current TrainingRuntime", func() {
				ginkgo.By("Creating the TrainingRuntime and a suspended TrainJob with a dataset initializer")
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Waiting for the runtime snapshot to be created")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{
						Name:      trainJob.Name + "-runtime-snapshot",
						Namespace: trainJob.Namespace,
					}, &corev1.ConfigMap{})).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Removing the dataset initializer volumeMount to make the live runtime invalid for this TrainJob")
				gomega.Eventually(func(g gomega.Gomega) {
					gotRuntime := &trainer.TrainingRuntime{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), gotRuntime)).Should(gomega.Succeed())
					for i := range gotRuntime.Spec.Template.Spec.ReplicatedJobs {
						rJob := &gotRuntime.Spec.Template.Spec.ReplicatedJobs[i]
						if rJob.Name != constants.DatasetInitializer {
							continue
						}
						containers := rJob.Template.Spec.Template.Spec.Containers
						for j := range containers {
							if containers[j].Name == constants.DatasetInitializer {
								containers[j].VolumeMounts = nil
							}
						}
					}
					g.Expect(k8sClient.Update(ctx, gotRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Resuming the TrainJob should succeed using the runtime snapshot")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					gotTrainJob.Spec.Suspend = ptr.To(false)
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Verifying the JobSet is resumed")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					g.Expect(*jobSet.Spec.Suspend).Should(gomega.BeFalse())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should validate an updated TrainJob against the snapshot and not the current ClusterTrainingRuntime", func() {
				ginkgo.By("Creating the ClusterTrainingRuntime and a suspended TrainJob with a dataset initializer")
				clusterTrainingRuntime := testingutil.MakeClusterTrainingRuntimeWrapper(trainJob.Spec.RuntimeRef.Name).Obj()
				gomega.Expect(k8sClient.Create(ctx, clusterTrainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(clusterTrainingRuntime), clusterTrainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				trainJob.Spec.RuntimeRef.Kind = ptr.To(trainer.ClusterTrainingRuntimeKind)
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Waiting for the runtime snapshot to be created")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{
						Name:      trainJob.Name + "-runtime-snapshot",
						Namespace: trainJob.Namespace,
					}, &corev1.ConfigMap{})).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Removing the dataset initializer volumeMount to make the live runtime invalid for this TrainJob")
				gomega.Eventually(func(g gomega.Gomega) {
					gotRuntime := &trainer.ClusterTrainingRuntime{}
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(clusterTrainingRuntime), gotRuntime)).Should(gomega.Succeed())
					for i := range gotRuntime.Spec.Template.Spec.ReplicatedJobs {
						rJob := &gotRuntime.Spec.Template.Spec.ReplicatedJobs[i]
						if rJob.Name != constants.DatasetInitializer {
							continue
						}
						containers := rJob.Template.Spec.Template.Spec.Containers
						for j := range containers {
							if containers[j].Name == constants.DatasetInitializer {
								containers[j].VolumeMounts = nil
							}
						}
					}
					g.Expect(k8sClient.Update(ctx, gotRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Resuming the TrainJob should succeed using the runtime snapshot")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					gotTrainJob.Spec.Suspend = ptr.To(false)
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Verifying the JobSet is resumed")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					g.Expect(*jobSet.Spec.Suspend).Should(gomega.BeFalse())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should validate an updated TrainJob against the snapshot after the TrainingRuntime is deleted", func() {
				ginkgo.By("Creating the TrainingRuntime and a suspended TrainJob with a dataset initializer")
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Waiting for the runtime snapshot to be created")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{
						Name:      trainJob.Name + "-runtime-snapshot",
						Namespace: trainJob.Namespace,
					}, &corev1.ConfigMap{})).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Deleting the referenced TrainingRuntime")
				gomega.Expect(k8sClient.Delete(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), &trainer.TrainingRuntime{})).Should(testingutil.BeNotFoundError())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Resuming the TrainJob should succeed using the runtime snapshot")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					gotTrainJob.Spec.Suspend = ptr.To(false)
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Verifying the JobSet is resumed")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					g.Expect(*jobSet.Spec.Suspend).Should(gomega.BeFalse())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should validate an updated TrainJob against the snapshot after the ClusterTrainingRuntime is deleted", func() {
				ginkgo.By("Creating the ClusterTrainingRuntime and a suspended TrainJob with a dataset initializer")
				clusterTrainingRuntime := testingutil.MakeClusterTrainingRuntimeWrapper(trainJob.Spec.RuntimeRef.Name).Obj()
				gomega.Expect(k8sClient.Create(ctx, clusterTrainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(clusterTrainingRuntime), clusterTrainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				trainJob.Spec.RuntimeRef.Kind = ptr.To(trainer.ClusterTrainingRuntimeKind)
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Waiting for the runtime snapshot to be created")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKey{
						Name:      trainJob.Name + "-runtime-snapshot",
						Namespace: trainJob.Namespace,
					}, &corev1.ConfigMap{})).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Deleting the referenced ClusterTrainingRuntime")
				gomega.Expect(k8sClient.Delete(ctx, clusterTrainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(clusterTrainingRuntime), &trainer.ClusterTrainingRuntime{})).Should(testingutil.BeNotFoundError())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Resuming the TrainJob should succeed using the runtime snapshot")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					gotTrainJob.Spec.Suspend = ptr.To(false)
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Verifying the JobSet is resumed")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					g.Expect(*jobSet.Spec.Suspend).Should(gomega.BeFalse())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})
		})

		ginkgo.Context("Integration tests for the Volcano PodGroupPolicy", func() {
			ginkgo.BeforeEach(func() {
				trainJob = testingutil.MakeTrainJobWrapper(ns.Name, "alpha").
					RuntimeRef(trainer.GroupVersion.WithKind(trainer.TrainingRuntimeKind), "alpha").
					Trainer(
						testingutil.MakeTrainJobTrainerWrapper().
							Container("test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							Obj()).
					Obj()
				trainJobKey = client.ObjectKeyFromObject(trainJob)

				trainingRuntime = testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").
					RuntimeSpec(
						testingutil.MakeTrainingRuntimeSpecWrapper(testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").Spec).
							PodGroupPolicyVolcano(&trainer.VolcanoPodGroupPolicySource{}).
							Container(constants.Node, constants.Node, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
							Obj()).
					Obj()
			})

			ginkgo.It("Should delete the PodGroup when the TrainJob is suspended, and recreate it on resume", func() {
				ginkgo.By("Creating TrainingRuntime and TrainJob")
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if JobSet and PodGroup are created")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &jobsetv1alpha2.JobSet{})).Should(gomega.Succeed())
					g.Expect(k8sClient.Get(ctx, trainJobKey, &volcanov1beta1.PodGroup{})).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Suspending the TrainJob")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					gotTrainJob.Spec.Suspend = ptr.To(true)
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking that the PodGroup is deleted and does not come back while suspended")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &volcanov1beta1.PodGroup{})).Should(testingutil.BeNotFoundError())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Consistently(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &volcanov1beta1.PodGroup{})).Should(testingutil.BeNotFoundError())
				}, util.ConsistentDuration, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Resuming the TrainJob")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					gotTrainJob.Spec.Suspend = ptr.To(false)
					g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking that the PodGroup is recreated")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &volcanov1beta1.PodGroup{})).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should delete the PodGroup when the TrainJob reaches the Complete condition", func() {
				ginkgo.By("Creating TrainingRuntime and TrainJob")
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if JobSet and PodGroup are created")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &jobsetv1alpha2.JobSet{})).Should(gomega.Succeed())
					g.Expect(k8sClient.Get(ctx, trainJobKey, &volcanov1beta1.PodGroup{})).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Updating the JobSet conditions to successful completion")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					meta.SetStatusCondition(&jobSet.Status.Conditions, metav1.Condition{
						Type:    string(jobsetv1alpha2.JobSetCompleted),
						Reason:  jobsetconsts.AllJobsCompletedReason,
						Message: jobsetconsts.AllJobsCompletedMessage,
						Status:  metav1.ConditionTrue,
					})
					g.Expect(k8sClient.Status().Update(ctx, jobSet)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking that the TrainJob has the Complete condition and the PodGroup is deleted")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(meta.IsStatusConditionTrue(gotTrainJob.Status.Conditions, trainer.TrainJobComplete)).Should(gomega.BeTrue())
					g.Expect(k8sClient.Get(ctx, trainJobKey, &volcanov1beta1.PodGroup{})).Should(testingutil.BeNotFoundError())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})

			ginkgo.It("Should delete the PodGroup when the TrainJob reaches the Failed condition", func() {
				ginkgo.By("Creating TrainingRuntime and TrainJob")
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())

				ginkgo.By("Checking if JobSet and PodGroup are created")
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, trainJobKey, &jobsetv1alpha2.JobSet{})).Should(gomega.Succeed())
					g.Expect(k8sClient.Get(ctx, trainJobKey, &volcanov1beta1.PodGroup{})).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Updating the JobSet conditions to failed")
				gomega.Eventually(func(g gomega.Gomega) {
					jobSet := &jobsetv1alpha2.JobSet{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
					meta.SetStatusCondition(&jobSet.Status.Conditions, metav1.Condition{
						Type:    string(jobsetv1alpha2.JobSetFailed),
						Reason:  jobsetconsts.FailedJobsReason,
						Message: jobsetconsts.FailedJobsMessage,
						Status:  metav1.ConditionTrue,
					})
					g.Expect(k8sClient.Status().Update(ctx, jobSet)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())

				ginkgo.By("Checking that the TrainJob has the Failed condition and the PodGroup is deleted")
				gomega.Eventually(func(g gomega.Gomega) {
					gotTrainJob := &trainer.TrainJob{}
					g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
					g.Expect(meta.IsStatusConditionTrue(gotTrainJob.Status.Conditions, trainer.TrainJobFailed)).Should(gomega.BeTrue())
					g.Expect(k8sClient.Get(ctx, trainJobKey, &volcanov1beta1.PodGroup{})).Should(testingutil.BeNotFoundError())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
			})
		})

		ginkgo.Context("Integration tests for the Workload-Aware Scheduling", func() {
			// getSchedulingObjects returns the Workloads and PodGroups controlled by the TrainJob.
			getSchedulingObjects := func(g gomega.Gomega) ([]schedulingv1beta1.Workload, []schedulingv1beta1.PodGroup) {
				gotTrainJob := &trainer.TrainJob{}
				g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
				var workloadList schedulingv1beta1.WorkloadList
				g.Expect(k8sClient.List(ctx, &workloadList, client.InNamespace(ns.Name))).Should(gomega.Succeed())
				var podGroupList schedulingv1beta1.PodGroupList
				g.Expect(k8sClient.List(ctx, &podGroupList, client.InNamespace(ns.Name))).Should(gomega.Succeed())
				var workloads []schedulingv1beta1.Workload
				for _, workload := range workloadList.Items {
					if metav1.IsControlledBy(&workload, gotTrainJob) {
						workloads = append(workloads, workload)
					}
				}
				var podGroups []schedulingv1beta1.PodGroup
				for _, podGroup := range podGroupList.Items {
					if metav1.IsControlledBy(&podGroup, gotTrainJob) {
						podGroups = append(podGroups, podGroup)
					}
				}
				return workloads, podGroups
			}
			// expectSchedulingObjectsDeleted checks that the controller deleted the Workloads and
			// PodGroups of the TrainJob. envtest runs no kube-controller-manager to remove the
			// scheduling.k8s.io/podgroup-protection finalizer, so the test removes it after the
			// controller has requested the PodGroup deletion.
			expectSchedulingObjectsDeleted := func(g gomega.Gomega) {
				workloads, podGroups := getSchedulingObjects(g)
				g.Expect(workloads).Should(gomega.BeEmpty())
				for i := range podGroups {
					g.Expect(podGroups[i].DeletionTimestamp).ShouldNot(gomega.BeNil())
					if len(podGroups[i].Finalizers) > 0 {
						podGroups[i].Finalizers = nil
						g.Expect(k8sClient.Update(ctx, &podGroups[i])).Should(gomega.Succeed())
					}
				}
				g.Expect(podGroups).Should(gomega.BeEmpty())
			}

			// getReplicatedJobPodGroups returns the TrainJob JobSet and the PodGroup that each of its
			// ReplicatedJobs is assigned to through the Pod schedulingGroup.
			getReplicatedJobPodGroups := func(g gomega.Gomega) (*jobsetv1alpha2.JobSet, map[string]schedulingv1beta1.PodGroup) {
				jobSet := &jobsetv1alpha2.JobSet{}
				g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
				_, podGroups := getSchedulingObjects(g)
				podGroupsByName := make(map[string]schedulingv1beta1.PodGroup, len(podGroups))
				for _, podGroup := range podGroups {
					podGroupsByName[podGroup.Name] = podGroup
				}
				rJobPodGroups := make(map[string]schedulingv1beta1.PodGroup, len(jobSet.Spec.ReplicatedJobs))
				for _, rJob := range jobSet.Spec.ReplicatedJobs {
					schedulingGroup := rJob.Template.Spec.Template.Spec.SchedulingGroup
					g.Expect(schedulingGroup).ShouldNot(gomega.BeNil(), "ReplicatedJob %s", rJob.Name)
					podGroup, ok := podGroupsByName[ptr.Deref(schedulingGroup.PodGroupName, "")]
					g.Expect(ok).Should(gomega.BeTrue(), "PodGroup of ReplicatedJob %s", rJob.Name)
					rJobPodGroups[rJob.Name] = podGroup
				}
				return jobSet, rJobPodGroups
			}
			// replicatedJobPodCount returns the number of Pods of a single Job of the ReplicatedJob.
			replicatedJobPodCount := func(jobSet *jobsetv1alpha2.JobSet, rJobName string) int32 {
				for _, rJob := range jobSet.Spec.ReplicatedJobs {
					if rJob.Name == rJobName {
						return ptr.Deref(rJob.Template.Spec.Parallelism, 1)
					}
				}
				return 0
			}
			// createTrainingRuntimeAndTrainJob creates the TrainingRuntime of the context and the TrainJob.
			createTrainingRuntimeAndTrainJob := func() {
				gomega.Expect(k8sClient.Create(ctx, trainingRuntime)).Should(gomega.Succeed())
				gomega.Eventually(func(g gomega.Gomega) {
					g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainingRuntime), trainingRuntime)).Should(gomega.Succeed())
				}, util.Timeout, util.Interval).Should(gomega.Succeed())
				gomega.Expect(k8sClient.Create(ctx, trainJob)).Should(gomega.Succeed())
			}

			ginkgo.BeforeEach(func() {
				trainJob = testingutil.MakeTrainJobWrapper(ns.Name, "alpha").
					RuntimeRef(trainer.GroupVersion.WithKind(trainer.TrainingRuntimeKind), "alpha").
					Trainer(
						testingutil.MakeTrainJobTrainerWrapper().
							NumNodes(2).
							Container("test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
							Obj()).
					Obj()
				trainJobKey = client.ObjectKeyFromObject(trainJob)
			})

			ginkgo.Context("TrainJob-level (Level 1) scheduling", func() {
				ginkgo.BeforeEach(func() {
					trainingRuntime = testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").
						RuntimeSpec(
							testingutil.MakeTrainingRuntimeSpecWrapper(testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").Spec).
								Scheduling(&trainer.TrainingRuntimeScheduling{}).
								Container(constants.Node, constants.Node, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
								Obj()).
						Obj()
				})

				ginkgo.It("Should create the Workload and the PodGroup (Level 1), and assign the TrainJob Pods to the PodGroup", func() {
					ginkgo.By("Creating TrainingRuntime and TrainJob")
					createTrainingRuntimeAndTrainJob()

					ginkgo.By("Checking that the TrainJob-level Workload and PodGroup are created")
					gomega.Eventually(func(g gomega.Gomega) {
						jobSet := &jobsetv1alpha2.JobSet{}
						g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
						// The TrainJob-level gang covers every Pod of the TrainJob.
						var wantMinCount int32
						for _, rJob := range jobSet.Spec.ReplicatedJobs {
							wantMinCount += rJob.Replicas * ptr.Deref(rJob.Template.Spec.Parallelism, 1)
						}

						workloads, podGroups := getSchedulingObjects(g)
						g.Expect(workloads).Should(gomega.HaveLen(1))
						g.Expect(workloads[0].Spec.PodGroupTemplates).Should(gomega.HaveLen(1))
						template := workloads[0].Spec.PodGroupTemplates[0]
						g.Expect(template.SchedulingPolicy.Gang).ShouldNot(gomega.BeNil())
						g.Expect(template.SchedulingPolicy.Gang.MinCount).Should(gomega.Equal(wantMinCount))

						g.Expect(podGroups).Should(gomega.HaveLen(1))
						podGroup := podGroups[0]
						g.Expect(podGroup.Spec.WorkloadRef).ShouldNot(gomega.BeNil())
						g.Expect(podGroup.Spec.WorkloadRef.WorkloadName).Should(gomega.Equal(workloads[0].Name))
						g.Expect(podGroup.Spec.WorkloadRef.TemplateName).Should(gomega.Equal(template.Name))
						g.Expect(podGroup.Spec.SchedulingPolicy.Gang).ShouldNot(gomega.BeNil())
						g.Expect(podGroup.Spec.SchedulingPolicy.Gang.MinCount).Should(gomega.Equal(wantMinCount))

						// Every Pod of the TrainJob is assigned to the TrainJob-level PodGroup.
						for _, rJob := range jobSet.Spec.ReplicatedJobs {
							schedulingGroup := rJob.Template.Spec.Template.Spec.SchedulingGroup
							g.Expect(schedulingGroup).ShouldNot(gomega.BeNil(), "ReplicatedJob %s", rJob.Name)
							g.Expect(schedulingGroup.PodGroupName).Should(gomega.Equal(ptr.To(podGroup.Name)), "ReplicatedJob %s", rJob.Name)
						}
					}, util.Timeout, util.Interval).Should(gomega.Succeed())
				})

				ginkgo.It("Should delete the Workload and the PodGroup when the TrainJob is suspended, and recreate them on resume", func() {
					ginkgo.By("Creating TrainingRuntime and TrainJob")
					createTrainingRuntimeAndTrainJob()

					ginkgo.By("Checking that the Workload and the PodGroup are created")
					gomega.Eventually(func(g gomega.Gomega) {
						workloads, podGroups := getSchedulingObjects(g)
						g.Expect(workloads).Should(gomega.HaveLen(1))
						g.Expect(podGroups).Should(gomega.HaveLen(1))
					}, util.Timeout, util.Interval).Should(gomega.Succeed())

					ginkgo.By("Suspending the TrainJob")
					gomega.Eventually(func(g gomega.Gomega) {
						gotTrainJob := &trainer.TrainJob{}
						g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
						gotTrainJob.Spec.Suspend = ptr.To(true)
						g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
					}, util.Timeout, util.Interval).Should(gomega.Succeed())

					ginkgo.By("Checking that the Workload and the PodGroup are deleted and do not come back while suspended")
					gomega.Eventually(expectSchedulingObjectsDeleted, util.Timeout, util.Interval).Should(gomega.Succeed())
					gomega.Consistently(func(g gomega.Gomega) {
						workloads, podGroups := getSchedulingObjects(g)
						g.Expect(workloads).Should(gomega.BeEmpty())
						g.Expect(podGroups).Should(gomega.BeEmpty())
					}, util.ConsistentDuration, util.Interval).Should(gomega.Succeed())

					ginkgo.By("Resuming the TrainJob")
					gomega.Eventually(func(g gomega.Gomega) {
						gotTrainJob := &trainer.TrainJob{}
						g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
						gotTrainJob.Spec.Suspend = ptr.To(false)
						g.Expect(k8sClient.Update(ctx, gotTrainJob)).Should(gomega.Succeed())
					}, util.Timeout, util.Interval).Should(gomega.Succeed())

					ginkgo.By("Checking that the Workload and the PodGroup are recreated")
					gomega.Eventually(func(g gomega.Gomega) {
						workloads, podGroups := getSchedulingObjects(g)
						g.Expect(workloads).Should(gomega.HaveLen(1))
						g.Expect(podGroups).Should(gomega.HaveLen(1))
					}, util.Timeout, util.Interval).Should(gomega.Succeed())
				})

				ginkgo.It("Should delete the Workload and the PodGroup when the TrainJob reaches the Complete condition", func() {
					ginkgo.By("Creating TrainingRuntime and TrainJob")
					createTrainingRuntimeAndTrainJob()

					ginkgo.By("Checking that the Workload and the PodGroup are created")
					gomega.Eventually(func(g gomega.Gomega) {
						workloads, podGroups := getSchedulingObjects(g)
						g.Expect(workloads).Should(gomega.HaveLen(1))
						g.Expect(podGroups).Should(gomega.HaveLen(1))
					}, util.Timeout, util.Interval).Should(gomega.Succeed())

					ginkgo.By("Updating the JobSet conditions to successful completion")
					gomega.Eventually(func(g gomega.Gomega) {
						jobSet := &jobsetv1alpha2.JobSet{}
						g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
						meta.SetStatusCondition(&jobSet.Status.Conditions, metav1.Condition{
							Type:    string(jobsetv1alpha2.JobSetCompleted),
							Reason:  jobsetconsts.AllJobsCompletedReason,
							Message: jobsetconsts.AllJobsCompletedMessage,
							Status:  metav1.ConditionTrue,
						})
						g.Expect(k8sClient.Status().Update(ctx, jobSet)).Should(gomega.Succeed())
					}, util.Timeout, util.Interval).Should(gomega.Succeed())

					ginkgo.By("Checking that the TrainJob has the Complete condition and the Workload and the PodGroup are deleted")
					gomega.Eventually(func(g gomega.Gomega) {
						gotTrainJob := &trainer.TrainJob{}
						g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
						g.Expect(meta.IsStatusConditionTrue(gotTrainJob.Status.Conditions, trainer.TrainJobComplete)).Should(gomega.BeTrue())
						expectSchedulingObjectsDeleted(g)
					}, util.Timeout, util.Interval).Should(gomega.Succeed())
				})

				ginkgo.It("Should delete the Workload and the PodGroup when the TrainJob reaches the Failed condition", func() {
					ginkgo.By("Creating TrainingRuntime and TrainJob")
					createTrainingRuntimeAndTrainJob()

					ginkgo.By("Checking that the Workload and the PodGroup are created")
					gomega.Eventually(func(g gomega.Gomega) {
						workloads, podGroups := getSchedulingObjects(g)
						g.Expect(workloads).Should(gomega.HaveLen(1))
						g.Expect(podGroups).Should(gomega.HaveLen(1))
					}, util.Timeout, util.Interval).Should(gomega.Succeed())

					ginkgo.By("Updating the JobSet conditions to failed")
					gomega.Eventually(func(g gomega.Gomega) {
						jobSet := &jobsetv1alpha2.JobSet{}
						g.Expect(k8sClient.Get(ctx, trainJobKey, jobSet)).Should(gomega.Succeed())
						meta.SetStatusCondition(&jobSet.Status.Conditions, metav1.Condition{
							Type:    string(jobsetv1alpha2.JobSetFailed),
							Reason:  jobsetconsts.FailedJobsReason,
							Message: jobsetconsts.FailedJobsMessage,
							Status:  metav1.ConditionTrue,
						})
						g.Expect(k8sClient.Status().Update(ctx, jobSet)).Should(gomega.Succeed())
					}, util.Timeout, util.Interval).Should(gomega.Succeed())

					ginkgo.By("Checking that the TrainJob has the Failed condition and the Workload and the PodGroup are deleted")
					gomega.Eventually(func(g gomega.Gomega) {
						gotTrainJob := &trainer.TrainJob{}
						g.Expect(k8sClient.Get(ctx, trainJobKey, gotTrainJob)).Should(gomega.Succeed())
						g.Expect(meta.IsStatusConditionTrue(gotTrainJob.Status.Conditions, trainer.TrainJobFailed)).Should(gomega.BeTrue())
						expectSchedulingObjectsDeleted(g)
					}, util.Timeout, util.Interval).Should(gomega.Succeed())
				})
			})

			ginkgo.Context("ReplicatedJob-level (Level 2) scheduling", func() {
				ginkgo.Context("Runtime with the MPI launcher depending on the nodes", func() {
					ginkgo.BeforeEach(func() {
						trainingRuntime = testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").
							RuntimeSpec(
								testingutil.MakeTrainingRuntimeSpecWrapper(testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").Spec).
									LauncherReplica().
									DependsOn(constants.Launcher, jobsetv1alpha2.DependsOn{Name: constants.Node, Status: jobsetv1alpha2.DependencyReady}).
									WithMLPolicy(
										testingutil.MakeMLPolicyWrapper().
											WithNumNodes(1).
											WithMLPolicySource(*testingutil.MakeMLPolicySourceWrapper().
												MPIPolicy(ptr.To[int32](8), trainer.MPIImplementationOpenMPI, ptr.To("/root/.ssh"), ptr.To(false)).
												Obj(),
											).
											Obj(),
									).
									Scheduling(&trainer.TrainingRuntimeScheduling{
										ReplicatedJobs: []trainer.ReplicatedJobScheduling{
											{
												TargetReplicatedJobs: []string{constants.DatasetInitializer, constants.ModelInitializer},
												SchedulingPolicy: &schedulingv1alpha3.WorkloadCompositePodGroupSchedulingPolicy{
													Basic: &schedulingv1alpha3.WorkloadCompositePodGroupBasicSchedulingPolicy{},
												},
											},
											{
												TargetReplicatedJobs: []string{constants.Launcher, constants.Node},
												SchedulingPolicy: &schedulingv1alpha3.WorkloadCompositePodGroupSchedulingPolicy{
													Gang: &schedulingv1alpha3.WorkloadCompositePodGroupGangSchedulingPolicy{},
												},
											},
										},
									}).
									Container(constants.Node, constants.Node, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
									Obj()).
							Obj()
					})

					ginkgo.It("Should create a ReplicatedJob gang (Level 2) for the MPI launcher and nodes that excludes the launcher from minCount", func() {
						ginkgo.By("Creating TrainingRuntime and TrainJob")
						createTrainingRuntimeAndTrainJob()

						ginkgo.By("Checking that the launcher and the nodes share a gang PodGroup sized to the node Pods")
						gomega.Eventually(func(g gomega.Gomega) {
							jobSet, rJobPodGroups := getReplicatedJobPodGroups(g)
							workloads, podGroups := getSchedulingObjects(g)
							g.Expect(workloads).Should(gomega.HaveLen(1))
							g.Expect(workloads[0].Spec.PodGroupTemplates).Should(gomega.HaveLen(2))
							g.Expect(podGroups).Should(gomega.HaveLen(2))

							trainerPodGroup := rJobPodGroups[constants.Node]
							g.Expect(rJobPodGroups[constants.Launcher].Name).Should(gomega.Equal(trainerPodGroup.Name))
							g.Expect(trainerPodGroup.Spec.SchedulingPolicy.Gang).ShouldNot(gomega.BeNil())
							// The launcher depends on the nodes, so only the node Pods count towards minCount.
							g.Expect(trainerPodGroup.Spec.SchedulingPolicy.Gang.MinCount).Should(gomega.Equal(replicatedJobPodCount(jobSet, constants.Node)))

							initializerPodGroup := rJobPodGroups[constants.DatasetInitializer]
							g.Expect(rJobPodGroups[constants.ModelInitializer].Name).Should(gomega.Equal(initializerPodGroup.Name))
							g.Expect(initializerPodGroup.Name).ShouldNot(gomega.Equal(trainerPodGroup.Name))
							g.Expect(initializerPodGroup.Spec.SchedulingPolicy.Basic).ShouldNot(gomega.BeNil())
						}, util.Timeout, util.Interval).Should(gomega.Succeed())
					})
				})

				ginkgo.Context("Runtime with the trainer nodes depending on the initializers", func() {
					ginkgo.BeforeEach(func() {
						trainingRuntime = testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").
							RuntimeSpec(
								testingutil.MakeTrainingRuntimeSpecWrapper(testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").Spec).
									DependsOn(constants.Node,
										jobsetv1alpha2.DependsOn{Name: constants.DatasetInitializer, Status: jobsetv1alpha2.DependencyComplete},
										jobsetv1alpha2.DependsOn{Name: constants.ModelInitializer, Status: jobsetv1alpha2.DependencyComplete},
									).
									Scheduling(&trainer.TrainingRuntimeScheduling{
										ReplicatedJobs: []trainer.ReplicatedJobScheduling{
											{
												TargetReplicatedJobs: []string{constants.DatasetInitializer, constants.ModelInitializer},
												SchedulingPolicy: &schedulingv1alpha3.WorkloadCompositePodGroupSchedulingPolicy{
													Basic: &schedulingv1alpha3.WorkloadCompositePodGroupBasicSchedulingPolicy{},
												},
											},
											{
												TargetReplicatedJobs: []string{constants.Node},
												SchedulingPolicy: &schedulingv1alpha3.WorkloadCompositePodGroupSchedulingPolicy{
													Gang: &schedulingv1alpha3.WorkloadCompositePodGroupGangSchedulingPolicy{},
												},
											},
										},
									}).
									Container(constants.Node, constants.Node, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
									Obj()).
							Obj()
					})

					ginkgo.It("Should create a basic PodGroup for the initializers and a gang PodGroup for the trainer nodes", func() {
						ginkgo.By("Creating TrainingRuntime and TrainJob")
						createTrainingRuntimeAndTrainJob()

						ginkgo.By("Checking that the initializers share a basic PodGroup and the nodes form a gang")
						gomega.Eventually(func(g gomega.Gomega) {
							jobSet, rJobPodGroups := getReplicatedJobPodGroups(g)
							workloads, podGroups := getSchedulingObjects(g)
							g.Expect(workloads).Should(gomega.HaveLen(1))
							g.Expect(workloads[0].Spec.PodGroupTemplates).Should(gomega.HaveLen(2))
							g.Expect(podGroups).Should(gomega.HaveLen(2))

							initializerPodGroup := rJobPodGroups[constants.DatasetInitializer]
							g.Expect(rJobPodGroups[constants.ModelInitializer].Name).Should(gomega.Equal(initializerPodGroup.Name))
							g.Expect(initializerPodGroup.Spec.SchedulingPolicy.Basic).ShouldNot(gomega.BeNil())
							g.Expect(initializerPodGroup.Spec.SchedulingPolicy.Gang).Should(gomega.BeNil())

							trainerPodGroup := rJobPodGroups[constants.Node]
							g.Expect(trainerPodGroup.Name).ShouldNot(gomega.Equal(initializerPodGroup.Name))
							g.Expect(trainerPodGroup.Spec.SchedulingPolicy.Gang).ShouldNot(gomega.BeNil())
							g.Expect(trainerPodGroup.Spec.SchedulingPolicy.Gang.MinCount).Should(gomega.Equal(replicatedJobPodCount(jobSet, constants.Node)))
						}, util.Timeout, util.Interval).Should(gomega.Succeed())
					})
				})
			})

			ginkgo.Context("Job-level (Level 3) scheduling", func() {
				ginkgo.BeforeEach(func() {
					trainingRuntime = testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").
						RuntimeSpec(
							testingutil.MakeTrainingRuntimeSpecWrapper(testingutil.MakeTrainingRuntimeWrapper(ns.Name, "alpha").Spec).
								PodResourceClaims(constants.Node, corev1.PodResourceClaim{Name: "tpu-slice", ResourceClaimTemplateName: ptr.To("tpu-slice-template")}).
								Scheduling(&trainer.TrainingRuntimeScheduling{
									ReplicatedJobs: []trainer.ReplicatedJobScheduling{
										{
											TargetReplicatedJobs: []string{constants.DatasetInitializer, constants.ModelInitializer},
											SchedulingPolicy: &schedulingv1alpha3.WorkloadCompositePodGroupSchedulingPolicy{
												Basic: &schedulingv1alpha3.WorkloadCompositePodGroupBasicSchedulingPolicy{},
											},
										},
										{
											TargetReplicatedJobs: []string{constants.Node},
											Job: &trainer.JobScheduling{
												ResourceClaims: []schedulingv1alpha3.WorkloadPodGroupResourceClaim{{
													Name:                      "tpu-slice",
													ResourceClaimTemplateName: ptr.To("tpu-slice-template"),
												}},
											},
										},
									},
								}).
								Container(constants.Node, constants.Node, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
								Obj()).
						Obj()
				})

				ginkgo.It("Should create a Job-level PodGroup with the shared DRA ResourceClaims", func() {
					ginkgo.By("Creating TrainingRuntime and TrainJob")
					createTrainingRuntimeAndTrainJob()

					ginkgo.By("Checking that the node Job has its own gang PodGroup with the shared ResourceClaims")
					gomega.Eventually(func(g gomega.Gomega) {
						jobSet, rJobPodGroups := getReplicatedJobPodGroups(g)
						workloads, podGroups := getSchedulingObjects(g)
						g.Expect(workloads).Should(gomega.HaveLen(1))
						g.Expect(workloads[0].Spec.PodGroupTemplates).Should(gomega.HaveLen(2))
						g.Expect(podGroups).Should(gomega.HaveLen(2))

						trainerPodGroup := rJobPodGroups[constants.Node]
						g.Expect(trainerPodGroup.Name).ShouldNot(gomega.Equal(rJobPodGroups[constants.DatasetInitializer].Name))
						g.Expect(trainerPodGroup.Spec.SchedulingPolicy.Gang).ShouldNot(gomega.BeNil())
						// The Job-level gang size is the number of Pods of a single Job.
						g.Expect(trainerPodGroup.Spec.SchedulingPolicy.Gang.MinCount).Should(gomega.Equal(replicatedJobPodCount(jobSet, constants.Node)))
						g.Expect(trainerPodGroup.Spec.ResourceClaims).Should(gomega.Equal([]schedulingv1beta1.PodGroupResourceClaim{{
							Name:                      "tpu-slice",
							ResourceClaimTemplateName: ptr.To("tpu-slice-template"),
						}}))
					}, util.Timeout, util.Interval).Should(gomega.Succeed())
				})
			})
		})
	})
})
