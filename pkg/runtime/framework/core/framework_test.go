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

package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	apiruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	batchv1ac "k8s.io/client-go/applyconfigurations/batch/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	"k8s.io/klog/v2/ktesting"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
	jobsetv1alpha2 "sigs.k8s.io/jobset/api/jobset/v1alpha2"
	jobsetv1alpha2ac "sigs.k8s.io/jobset/client-go/applyconfiguration/jobset/v1alpha2"
	jobsetconsts "sigs.k8s.io/jobset/pkg/constants"
	schedulerpluginsv1alpha1 "sigs.k8s.io/scheduler-plugins/apis/scheduling/v1alpha1"
	volcanov1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	configapi "github.com/kubeflow/trainer/v2/pkg/apis/config/v1alpha1"
	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/apply"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	"github.com/kubeflow/trainer/v2/pkg/features"
	"github.com/kubeflow/trainer/v2/pkg/runtime"
	"github.com/kubeflow/trainer/v2/pkg/runtime/framework"
	fwkplugins "github.com/kubeflow/trainer/v2/pkg/runtime/framework/plugins"
	"github.com/kubeflow/trainer/v2/pkg/runtime/framework/plugins/coscheduling"
	"github.com/kubeflow/trainer/v2/pkg/runtime/framework/plugins/flux"
	"github.com/kubeflow/trainer/v2/pkg/runtime/framework/plugins/jax"
	"github.com/kubeflow/trainer/v2/pkg/runtime/framework/plugins/jobset"
	jobsetplgconsts "github.com/kubeflow/trainer/v2/pkg/runtime/framework/plugins/jobset/constants"
	"github.com/kubeflow/trainer/v2/pkg/runtime/framework/plugins/mpi"
	"github.com/kubeflow/trainer/v2/pkg/runtime/framework/plugins/plainml"
	"github.com/kubeflow/trainer/v2/pkg/runtime/framework/plugins/torch"
	"github.com/kubeflow/trainer/v2/pkg/runtime/framework/plugins/trainjobstatus"
	"github.com/kubeflow/trainer/v2/pkg/runtime/framework/plugins/volcano"
	"github.com/kubeflow/trainer/v2/pkg/runtime/framework/plugins/xgboost"
	index "github.com/kubeflow/trainer/v2/pkg/runtime/indexer"
	testingutil "github.com/kubeflow/trainer/v2/pkg/util/testing"
)

// TODO: We should introduce mock plugins and use plugins in this framework testing.
// After we migrate the actual plugins to mock one for testing data,
// we can delegate the actual plugin testing to each plugin directories, and implement detailed unit testing.

func TestNew(t *testing.T) {
	cases := map[string]struct {
		registry                                                               fwkplugins.Registry
		emptyCoSchedulingIndexerTrainingRuntimeContainerRuntimeClassKey        bool
		emptyCoSchedulingIndexerClusterTrainingRuntimeContainerRuntimeClassKey bool
		wantFramework                                                          *Framework
		wantError                                                              error
	}{
		"positive case": {
			registry: fwkplugins.NewRegistry(),
			wantFramework: &Framework{
				registry: fwkplugins.NewRegistry(),
				plugins: map[string]framework.Plugin{
					coscheduling.Name:   &coscheduling.CoScheduling{},
					flux.Name:           &flux.Flux{},
					volcano.Name:        &volcano.Volcano{},
					mpi.Name:            &mpi.MPI{},
					plainml.Name:        &plainml.PlainML{},
					torch.Name:          &torch.Torch{},
					jobset.Name:         &jobset.JobSet{},
					jax.Name:            &jax.Jax{},
					trainjobstatus.Name: &trainjobstatus.Status{},
					xgboost.Name:        &xgboost.XGBoost{},
				},
				enforceMLPlugins: []framework.EnforceMLPolicyPlugin{
					&flux.Flux{},
					&mpi.MPI{},
					&plainml.PlainML{},
					&torch.Torch{},
					&jax.Jax{},
					&xgboost.XGBoost{},
				},
				enforcePodGroupPolicyPlugins: []framework.EnforcePodGroupPolicyPlugin{
					&coscheduling.CoScheduling{},
					&volcano.Volcano{},
				},
				enforceRuntimePodSpecPlugins: []framework.EnforceRuntimePodSpecPlugin{
					&trainjobstatus.Status{},
				},
				customValidationPlugins: []framework.CustomValidationPlugin{
					&flux.Flux{},
					&mpi.MPI{},
					&torch.Torch{},
					&jobset.JobSet{},
					&volcano.Volcano{},
					&jax.Jax{},
					&xgboost.XGBoost{},
				},
				watchExtensionPlugins: []framework.WatchExtensionPlugin{
					&flux.Flux{},
					&coscheduling.CoScheduling{},
					&volcano.Volcano{},
					&jobset.JobSet{},
					&mpi.MPI{},
				},
				preComponentBuilderPlugins: []framework.PreComponentBuilderPlugin{
					&jobset.JobSet{},
				},
				componentBuilderPlugins: []framework.ComponentBuilderPlugin{
					&flux.Flux{},
					&coscheduling.CoScheduling{},
					&volcano.Volcano{},
					&jobset.JobSet{},
					&mpi.MPI{},
					&trainjobstatus.Status{},
				},
				componentDeleterPlugins: []framework.ComponentDeleterPlugin{
					&volcano.Volcano{},
				},
				trainJobStatusPlugin: &jobset.JobSet{},
			},
		},
		"indexer key for trainingRuntime and runtimeClass is an empty": {
			registry: fwkplugins.Registry{
				coscheduling.Name: coscheduling.New,
			},
			emptyCoSchedulingIndexerTrainingRuntimeContainerRuntimeClassKey: true,
			wantError: index.ErrorCanNotSetupTrainingRuntimeRuntimeClassIndexer,
		},
		"indexer key for clusterTrainingRuntime and runtimeClass is an empty": {
			registry: fwkplugins.Registry{
				coscheduling.Name: coscheduling.New,
			},
			emptyCoSchedulingIndexerClusterTrainingRuntimeContainerRuntimeClassKey: true,
			wantError: index.ErrorCanNotSetupClusterTrainingRuntimeRuntimeClassIndexer,
		},
	}
	cmpOpts := []cmp.Option{
		cmp.AllowUnexported(Framework{}),
		cmpopts.IgnoreUnexported(coscheduling.CoScheduling{}, flux.Flux{}, volcano.Volcano{}, mpi.MPI{}, plainml.PlainML{}, torch.Torch{}, trainjobstatus.Status{}, jobset.JobSet{}, xgboost.XGBoost{}),
		cmpopts.IgnoreFields(flux.Flux{}, "client", "scheme"),
		cmpopts.IgnoreFields(coscheduling.CoScheduling{}, "client"),
		cmpopts.IgnoreFields(volcano.Volcano{}, "client"),
		cmpopts.IgnoreFields(jobset.JobSet{}, "client", "restMapper", "scheme", "logger"),
		cmpopts.IgnoreTypes(apiruntime.Scheme{}, meta.DefaultRESTMapper{}, fwkplugins.Registry{}),
		cmpopts.SortMaps(func(a, b string) bool { return a < b }),
		cmpopts.SortSlices(func(a, b framework.Plugin) bool { return a.Name() < b.Name() }),
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)

			if tc.emptyCoSchedulingIndexerTrainingRuntimeContainerRuntimeClassKey {
				originTrainingRuntimeRuntimeKey := index.TrainingRuntimeContainerRuntimeClassKey
				index.TrainingRuntimeContainerRuntimeClassKey = ""
				t.Cleanup(func() {
					index.TrainingRuntimeContainerRuntimeClassKey = originTrainingRuntimeRuntimeKey
				})
			}
			if tc.emptyCoSchedulingIndexerClusterTrainingRuntimeContainerRuntimeClassKey {
				originClusterTrainingRuntimeKey := index.ClusterTrainingRuntimeContainerRuntimeClassKey
				index.ClusterTrainingRuntimeContainerRuntimeClassKey = ""
				t.Cleanup(func() {
					index.ClusterTrainingRuntimeContainerRuntimeClassKey = originClusterTrainingRuntimeKey
				})
			}
			clientBuilder := testingutil.NewClientBuilder()
			fwk, err := New(ctx, clientBuilder.Build(), tc.registry, testingutil.AsIndex(clientBuilder), nil)
			if diff := cmp.Diff(tc.wantError, err, cmpopts.EquateErrors()); len(diff) != 0 {
				t.Errorf("Unexpected errors (-want,+got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.wantFramework, fwk, cmpOpts...); len(diff) != 0 {
				t.Errorf("Unexpected framework (-want,+got):\n%s", diff)
			}
		})
	}
}

func TestNewPluginOrderIsDeterministic(t *testing.T) {
	// Verify the implementation detail that plugins are executed in name order.
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	clientBuilder := testingutil.NewClientBuilder()
	registry := fwkplugins.NewRegistry()

	fwk, err := New(ctx, clientBuilder.Build(), registry, testingutil.AsIndex(clientBuilder), nil)
	if err != nil {
		t.Fatalf("Failed to create framework: %v", err)
	}

	assertSorted := func(phase string, names []string) {
		if !slices.IsSorted(names) {
			t.Errorf("%s plugins are not in canonical name-sorted order: %v", phase, names)
		}
	}

	mlNames := make([]string, len(fwk.enforceMLPlugins))
	for i, p := range fwk.enforceMLPlugins {
		mlNames[i] = p.(framework.Plugin).Name()
	}
	assertSorted("enforceMLPlugins", mlNames)

	buildNames := make([]string, len(fwk.componentBuilderPlugins))
	for i, p := range fwk.componentBuilderPlugins {
		buildNames[i] = p.(framework.Plugin).Name()
	}
	assertSorted("componentBuilderPlugins", buildNames)

	validationNames := make([]string, len(fwk.customValidationPlugins))
	for i, p := range fwk.customValidationPlugins {
		validationNames[i] = p.(framework.Plugin).Name()
	}
	assertSorted("customValidationPlugins", validationNames)
}

func TestRunEnforceMLPolicyPlugins(t *testing.T) {
	cases := map[string]struct {
		registry        fwkplugins.Registry
		runtimeInfo     *runtime.Info
		trainJob        *trainer.TrainJob
		wantRuntimeInfo *runtime.Info
		wantError       error
	}{
		"plainml MLPolicy is applied to runtime.Info, TrainJob doesn't have numNodes": {
			registry: fwkplugins.NewRegistry(),
			runtimeInfo: runtime.NewInfo(
				runtime.WithMLPolicySource(testingutil.MakeMLPolicyWrapper().Obj()),
				runtime.WithPodSet(constants.DatasetInitializer, ptr.To(constants.DatasetInitializer), 1, corev1.PodSpec{}, corev1ac.PodSpec().
					WithContainers(
						corev1ac.Container().WithName(constants.DatasetInitializer),
					),
				),
				runtime.WithPodSet(constants.ModelInitializer, ptr.To(constants.ModelInitializer), 1, corev1.PodSpec{}, corev1ac.PodSpec().
					WithContainers(
						corev1ac.Container().WithName(constants.ModelInitializer),
					),
				),
				runtime.WithPodSet(constants.Node, ptr.To(constants.AncestorTrainer), 10, corev1.PodSpec{}, corev1ac.PodSpec().
					WithContainers(corev1ac.Container().WithName(constants.Node)),
				),
			),
			trainJob: &trainer.TrainJob{
				Spec: trainer.TrainJobSpec{},
			},
			wantRuntimeInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					MLPolicySource: testingutil.MakeMLPolicySourceWrapper().Obj(),
				},
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     constants.DatasetInitializer,
							Ancestor: ptr.To(constants.DatasetInitializer),
							Count:    ptr.To[int32](1),
							Containers: []runtime.Container{
								{
									Name: constants.DatasetInitializer,
								},
							},
						},
						{
							Name:     constants.ModelInitializer,
							Ancestor: ptr.To(constants.ModelInitializer),
							Count:    ptr.To[int32](1),
							Containers: []runtime.Container{
								{
									Name: constants.ModelInitializer,
								},
							},
						},
						{
							Name:     constants.Node,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](10),
							Containers: []runtime.Container{{
								Name: constants.Node,
							}},
						},
					},
				},
				Scheduler: &runtime.Scheduler{PodLabels: make(map[string]string)},
			},
		},
		"plainml MLPolicy is applied to runtime.Info, TrainJob has numNodes": {
			registry: fwkplugins.NewRegistry(),
			runtimeInfo: runtime.NewInfo(
				runtime.WithMLPolicySource(
					testingutil.MakeMLPolicyWrapper().Obj(),
				),
				runtime.WithPodSet(constants.DatasetInitializer, ptr.To(constants.DatasetInitializer), 1, corev1.PodSpec{}, corev1ac.PodSpec().
					WithContainers(
						corev1ac.Container().WithName(constants.DatasetInitializer),
					),
				),
				runtime.WithPodSet(constants.ModelInitializer, ptr.To(constants.ModelInitializer), 1, corev1.PodSpec{}, corev1ac.PodSpec().
					WithContainers(
						corev1ac.Container().WithName(constants.ModelInitializer),
					),
				),
				runtime.WithPodSet(constants.Node, ptr.To(constants.AncestorTrainer), 10, corev1.PodSpec{}, corev1ac.PodSpec().
					WithContainers(corev1ac.Container().WithName(constants.Node)),
				),
			),
			trainJob: &trainer.TrainJob{
				Spec: trainer.TrainJobSpec{
					Trainer: &trainer.Trainer{
						NumNodes: ptr.To[int32](30),
					},
				},
			},
			wantRuntimeInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					MLPolicySource: testingutil.MakeMLPolicySourceWrapper().Obj(),
				},
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     constants.DatasetInitializer,
							Ancestor: ptr.To(constants.DatasetInitializer),
							Count:    ptr.To[int32](1),
							Containers: []runtime.Container{
								{
									Name: constants.DatasetInitializer,
								},
							},
						},
						{
							Name:     constants.ModelInitializer,
							Ancestor: ptr.To(constants.ModelInitializer),
							Count:    ptr.To[int32](1),
							Containers: []runtime.Container{
								{
									Name: constants.ModelInitializer,
								},
							},
						},
						{
							Name:     constants.Node,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](30),
							Containers: []runtime.Container{{
								Name: constants.Node,
							}},
						},
					},
				},
				Scheduler: &runtime.Scheduler{PodLabels: make(map[string]string)},
			},
		},
		"registry is empty": {
			runtimeInfo: &runtime.Info{
				Scheduler: &runtime.Scheduler{PodLabels: make(map[string]string)},
			},
			wantRuntimeInfo: &runtime.Info{
				Scheduler: &runtime.Scheduler{PodLabels: make(map[string]string)},
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			clientBuilder := testingutil.NewClientBuilder()

			fwk, err := New(ctx, clientBuilder.Build(), tc.registry, testingutil.AsIndex(clientBuilder), nil)
			if err != nil {
				t.Fatal(err)
			}
			err = fwk.RunEnforceMLPolicyPlugins(tc.runtimeInfo, tc.trainJob)
			if diff := cmp.Diff(tc.wantError, err, cmpopts.EquateErrors()); len(diff) != 0 {
				t.Errorf("Unexpected error (-want,+got): %s", diff)
			}
			if diff := cmp.Diff(tc.wantRuntimeInfo, tc.runtimeInfo, cmpopts.EquateEmpty()); len(diff) != 0 {
				t.Errorf("Unexpected runtime.Info (-want,+got): %s", diff)
			}
		})
	}
}

func TestRunEnforcePodGroupPolicyPlugins(t *testing.T) {
	cases := map[string]struct {
		registry        fwkplugins.Registry
		runtimeInfo     *runtime.Info
		trainJob        *trainer.TrainJob
		wantRuntimeInfo *runtime.Info
		wantError       error
	}{
		"coscheduling plugin is applied to runtime.Info": {
			registry: fwkplugins.NewRegistry(),
			runtimeInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Coscheduling: &trainer.CoschedulingPodGroupPolicySource{
								ScheduleTimeoutSeconds: ptr.To[int32](99),
							},
						},
					},
				},
				Scheduler: &runtime.Scheduler{},
			},
			trainJob: &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "test-job", Namespace: metav1.NamespaceDefault}},
			wantRuntimeInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Coscheduling: &trainer.CoschedulingPodGroupPolicySource{
								ScheduleTimeoutSeconds: ptr.To[int32](99),
							},
						},
					},
				},
				Scheduler: &runtime.Scheduler{
					PodLabels: map[string]string{
						schedulerpluginsv1alpha1.PodGroupLabel: "test-job",
					},
				},
			},
		},
		"volcano plugin is applied to runtime.Info": {
			registry: fwkplugins.NewRegistry(),
			runtimeInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Volcano: &trainer.VolcanoPodGroupPolicySource{},
						},
					},
				},
				Scheduler: &runtime.Scheduler{},
			},
			trainJob: &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "test-volcano-job", Namespace: metav1.NamespaceDefault}},
			wantRuntimeInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Volcano: &trainer.VolcanoPodGroupPolicySource{},
						},
					},
				},
				Scheduler: &runtime.Scheduler{
					PodAnnotations: map[string]string{
						volcanov1beta1.KubeGroupNameAnnotationKey: "test-volcano-job",
					},
				},
			},
		},
		"an empty registry": {
			trainJob:        &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "test-job", Namespace: metav1.NamespaceDefault}},
			runtimeInfo:     &runtime.Info{},
			wantRuntimeInfo: &runtime.Info{},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			clientBuilder := testingutil.NewClientBuilder()

			fwk, err := New(ctx, clientBuilder.Build(), tc.registry, testingutil.AsIndex(clientBuilder), nil)
			if err != nil {
				t.Fatal(err)
			}
			err = fwk.RunEnforcePodGroupPolicyPlugins(tc.runtimeInfo, tc.trainJob)
			if diff := cmp.Diff(tc.wantError, err, cmpopts.EquateErrors()); len(diff) != 0 {
				t.Errorf("Unexpected error (-want,+got): %s", diff)
			}
			if diff := cmp.Diff(tc.wantRuntimeInfo, tc.runtimeInfo); len(diff) != 0 {
				t.Errorf("Unexpected runtime.Info (-want,+got): %s", diff)
			}
		})
	}
}

func TestRunCustomValidationPlugins(t *testing.T) {
	cases := map[string]struct {
		registry     fwkplugins.Registry
		oldObj       *trainer.TrainJob
		newObj       *trainer.TrainJob
		wantWarnings admission.Warnings
		wantError    field.ErrorList
	}{
		// Need to implement more detail testing after we implement custom validator in any plugins.
		"there are not any custom validations": {
			registry: fwkplugins.NewRegistry(),
			oldObj:   testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").Obj(),
			newObj:   testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").Obj(),
		},
		"an empty registry": {
			oldObj: testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").Obj(),
			newObj: testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").Obj(),
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			clientBuildr := testingutil.NewClientBuilder()

			fwk, err := New(ctx, clientBuildr.Build(), tc.registry, testingutil.AsIndex(clientBuildr), nil)
			if err != nil {
				t.Fatal(err)
			}
			jobSetSpecApply, err := apply.FromTypedObjWithFields[jobsetv1alpha2ac.JobSetSpecApplyConfiguration](
				testingutil.MakeJobSetWrapper(metav1.NamespaceDefault, "test").Obj(),
				"spec",
			)
			if err != nil {
				t.Fatalf("Failed to convert typed JobSet to ApplyConfigurations: %v", err)
			}
			runtimeInfo := runtime.NewInfo(
				runtime.WithTemplateSpecObjApply(jobSetSpecApply),
			)
			warnings, errs := fwk.RunCustomValidationPlugins(ctx, runtimeInfo, tc.oldObj, tc.newObj)
			if diff := cmp.Diff(tc.wantWarnings, warnings, cmpopts.SortSlices(func(a, b string) bool { return a < b })); len(diff) != 0 {
				t.Errorf("Unexpected warninigs (-want,+got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.wantError, errs, cmpopts.IgnoreFields(field.Error{}, "Detail", "BadValue")); len(diff) != 0 {
				t.Errorf("Unexpected error (-want,+got):\n%s", diff)
			}
		})
	}
}

func nodeContainerRequests(cpu, memory string) *corev1ac.ResourceRequirementsApplyConfiguration {
	return corev1ac.ResourceRequirements().WithRequests(corev1.ResourceList{
		corev1.ResourceCPU:    resource.MustParse(cpu),
		corev1.ResourceMemory: resource.MustParse(memory),
	})
}

func TestRunComponentBuilderPlugins(t *testing.T) {
	const testCACert = "test-ca-cert-data"

	cases := map[string]struct {
		registry        fwkplugins.Registry
		runtimeInfo     *runtime.Info
		trainingRuntime *trainer.TrainingRuntime
		trainJob        *trainer.TrainJob
		wantRuntimeInfo *runtime.Info
		wantObjs        []apiruntime.Object
		wantError       error
	}{
		"succeeded to build JobSet with container resources applied both to Launcher and Node replicatedJob": {
			registry: fwkplugins.NewRegistry(),
			trainingRuntime: testingutil.MakeTrainingRuntimeWrapper(metav1.NamespaceDefault, "test-runtime").
				Obj(),
			runtimeInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					MLPolicySource: testingutil.MakeMLPolicySourceWrapper().
						MPIPolicy(ptr.To[int32](1), trainer.MPIImplementationOpenMPI, ptr.To("/root/.ssh"), ptr.To(true)).
						Obj(),
				},
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     constants.DatasetInitializer,
							Ancestor: ptr.To(constants.DatasetInitializer),
							Count:    ptr.To[int32](1),
							Containers: []runtime.Container{
								{
									VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
										*corev1ac.VolumeMount().
											WithName(jobsetplgconsts.VolumeNameInitializer).
											WithMountPath(constants.DatasetMountPath),
									},
								},
							},
							Volumes: []corev1ac.VolumeApplyConfiguration{
								*corev1ac.Volume().
									WithName(jobsetplgconsts.VolumeNameInitializer).
									WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
										WithClaimName(jobsetplgconsts.VolumeNameInitializer),
									),
							},
						},
						{
							Name:     constants.ModelInitializer,
							Ancestor: ptr.To(constants.ModelInitializer),
							Count:    ptr.To[int32](1),
							Containers: []runtime.Container{
								{
									VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
										*corev1ac.VolumeMount().
											WithName(jobsetplgconsts.VolumeNameInitializer).
											WithMountPath(constants.ModelMountPath),
									},
								},
							},
							Volumes: []corev1ac.VolumeApplyConfiguration{
								*corev1ac.Volume().
									WithName(jobsetplgconsts.VolumeNameInitializer).
									WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
										WithClaimName(jobsetplgconsts.VolumeNameInitializer),
									),
							},
						},
						{
							Name:     constants.Launcher,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](1),
							Endpoints: func(yield func(string) bool) {
								yield("test-job-launcher-0-0.test-job")
							},
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("1"),
								corev1.ResourceMemory: resource.MustParse("4Gi"),
							},
							Containers: []runtime.Container{{
								Name: constants.Node,
								VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
									*corev1ac.VolumeMount().
										WithName(jobsetplgconsts.VolumeNameInitializer).
										WithMountPath(constants.ModelMountPath),
								},
							}},
							Volumes: []corev1ac.VolumeApplyConfiguration{
								*corev1ac.Volume().
									WithName(jobsetplgconsts.VolumeNameInitializer).
									WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
										WithClaimName(jobsetplgconsts.VolumeNameInitializer),
									),
							},
						},
						{
							Name:  constants.Node,
							Count: ptr.To[int32](2),
							Endpoints: func(yield func(string) bool) {
								yield("test-job-node-0-0.test-job")
								yield("test-job-node-0-1.test-job")
							},
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("1"),
								corev1.ResourceMemory: resource.MustParse("4Gi"),
							},
							Containers: []runtime.Container{{
								Name: constants.Node,
								VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
									*corev1ac.VolumeMount().
										WithName(jobsetplgconsts.VolumeNameInitializer).
										WithMountPath(constants.ModelMountPath),
								},
							}},
							Volumes: []corev1ac.VolumeApplyConfiguration{
								*corev1ac.Volume().
									WithName(jobsetplgconsts.VolumeNameInitializer).
									WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
										WithClaimName(jobsetplgconsts.VolumeNameInitializer),
									),
							},
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.DatasetInitializer).
								WithGroupName("default").
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{
										constants.LabelTrainJobAncestor: constants.DatasetInitializer,
									}).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().
														WithName(constants.DatasetInitializer).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.DatasetMountPath),
														),
												).
												WithVolumes(
													corev1ac.Volume().
														WithName(jobsetplgconsts.VolumeNameInitializer).
														WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
															WithClaimName(jobsetplgconsts.VolumeNameInitializer)),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.ModelInitializer).
								WithGroupName("default").
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{
										constants.LabelTrainJobAncestor: constants.ModelInitializer,
									}).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().
														WithName(constants.ModelInitializer).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.ModelMountPath),
														),
												).
												WithVolumes(
													corev1ac.Volume().
														WithName(jobsetplgconsts.VolumeNameInitializer).
														WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
															WithClaimName(jobsetplgconsts.VolumeNameInitializer)),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Launcher).
								WithGroupName("default").
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{
										constants.LabelTrainJobAncestor: constants.AncestorTrainer,
									}).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().
														WithName(constants.Node).
														WithResources(nodeContainerRequests("1", "4Gi")).
														WithImage("test:runtime").
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.DatasetMountPath),
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.ModelMountPath),
														),
												).
												WithVolumes(
													corev1ac.Volume().
														WithName(jobsetplgconsts.VolumeNameInitializer).
														WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
															WithClaimName(jobsetplgconsts.VolumeNameInitializer)),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithGroupName("default").
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{
										constants.LabelTrainJobAncestor: "invalid",
									}).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().
														WithName(constants.Node).
														WithResources(nodeContainerRequests("1", "4Gi")).
														WithCommand("command:openssh").
														WithArgs("args:openssh").
														WithImage("test:openssh").
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.DatasetMountPath),
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.ModelMountPath),
														),
												).
												WithVolumes(
													corev1ac.Volume().
														WithName(jobsetplgconsts.VolumeNameInitializer).
														WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
															WithClaimName(jobsetplgconsts.VolumeNameInitializer)),
												),
											),
										),
									),
								),
						),
				},
				Scheduler: &runtime.Scheduler{},
			},
			trainJob: testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				UID("uid").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.TrainingRuntimeKind), "test-runtime").
				Trainer(
					testingutil.MakeTrainJobTrainerWrapper().
						NumNodes(100).
						Container("test:trainjob", []string{"trainjob"}, []string{"trainjob"}, corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("1"),
							corev1.ResourceMemory: resource.MustParse("4Gi"),
						}).
						Obj(),
				).
				Obj(),
			wantRuntimeInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					MLPolicySource: testingutil.MakeMLPolicySourceWrapper().
						MPIPolicy(ptr.To[int32](1), trainer.MPIImplementationOpenMPI, ptr.To("/root/.ssh"), ptr.To(true)).
						Obj(),
				},
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithReplicas(1).
								WithName(constants.DatasetInitializer).
								WithGroupName("default").
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{
										constants.LabelTrainJobAncestor: constants.DatasetInitializer,
									}).
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithCompletions(1).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithLabels(map[string]string{}).
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().
														WithName(constants.DatasetInitializer).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.DatasetMountPath),
														),
												).
												WithVolumes(
													corev1ac.Volume().
														WithName(jobsetplgconsts.VolumeNameInitializer).
														WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
															WithClaimName(jobsetplgconsts.VolumeNameInitializer)),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithReplicas(1).
								WithName(constants.ModelInitializer).
								WithGroupName("default").
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{
										constants.LabelTrainJobAncestor: constants.ModelInitializer,
									}).
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithCompletions(1).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithLabels(map[string]string{}).
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().
														WithName(constants.ModelInitializer).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.ModelMountPath),
														),
												).
												WithVolumes(
													corev1ac.Volume().
														WithName(jobsetplgconsts.VolumeNameInitializer).
														WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
															WithClaimName(jobsetplgconsts.VolumeNameInitializer)),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Launcher).
								WithReplicas(1).
								WithGroupName("default").
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{
										constants.LabelTrainJobAncestor: constants.AncestorTrainer,
									}).
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithCompletions(1).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithLabels(map[string]string{}).
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().
														WithName(constants.Node).
														WithResources(nodeContainerRequests("1", "4Gi")).
														WithImage("test:trainjob").
														WithCommand("trainjob").
														WithArgs("trainjob").
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.DatasetMountPath),
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.ModelMountPath),
															corev1ac.VolumeMount().
																WithName(constants.MPISSHAuthVolumeName).
																WithMountPath("/root/.ssh"),
															corev1ac.VolumeMount().
																WithName(constants.MPIHostfileVolumeName).
																WithMountPath("/etc/mpi"),
														).
														WithEnv(corev1ac.EnvVar().
															WithName(constants.OpenMPIEnvHostFileLocation).
															WithValue(fmt.Sprintf("%s/%s", constants.MPIHostfileDir, constants.MPIHostfileName)),
														).
														WithEnv(corev1ac.EnvVar().
															WithName(constants.OpenMPIEnvKeepFQDNHostNames).
															WithValue("true")).
														WithEnv(corev1ac.EnvVar().
															WithName(constants.OpenMPIEnvDefaultSlots).
															WithValue("1"),
														).
														WithEnv(corev1ac.EnvVar().
															WithName(constants.OpenMPIEnvKeyRSHArgs).
															WithValue(constants.OpenMPIEnvDefaultValueRSHArgs),
														).
														WithEnv(corev1ac.EnvVar().
															WithName(constants.PRTEEnvHostFileLocation).
															WithValue(fmt.Sprintf("%s/%s", constants.MPIHostfileDir, constants.MPIHostfileName)),
														).
														WithEnv(corev1ac.EnvVar().
															WithName(constants.PRTEEnvKeepFQDNHostNames).
															WithValue("false"),
														).
														WithEnv(corev1ac.EnvVar().
															WithName(constants.PRTEEnvDefaultSlots).
															WithValue("1"),
														).
														WithEnv(corev1ac.EnvVar().
															WithName(constants.PRTEEnvKeySSHArgs).
															WithValue(constants.OpenMPIEnvDefaultValueRSHArgs),
														),
												).
												WithVolumes(
													corev1ac.Volume().
														WithName(jobsetplgconsts.VolumeNameInitializer).
														WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
															WithClaimName(jobsetplgconsts.VolumeNameInitializer)),
													corev1ac.Volume().
														WithName(constants.MPISSHAuthVolumeName).
														WithSecret(corev1ac.SecretVolumeSource().
															WithSecretName(fmt.Sprintf("test-job%s", constants.MPISSHAuthSecretSuffix)).
															WithDefaultMode(constants.MPISSHAuthDefaultMode).
															WithItems(
																corev1ac.KeyToPath().
																	WithKey(corev1.SSHAuthPrivateKey).
																	WithPath(constants.MPISSHPrivateKeyFile).
																	WithMode(constants.MPISSHPrivateKeyFileMode),
																corev1ac.KeyToPath().
																	WithKey(constants.MPISSHPublicKey).
																	WithPath(constants.MPISSHPublicKeyFile).
																	WithMode(constants.MPISSHPublicKeyFileMode),
																corev1ac.KeyToPath().
																	WithKey(constants.MPISSHPublicKey).
																	WithPath(constants.MPISSHAuthorizedKeys).
																	WithMode(constants.MPISSHPublicKeyFileMode),
															),
														),
													corev1ac.Volume().
														WithName(constants.MPIHostfileVolumeName).
														WithConfigMap(corev1ac.ConfigMapVolumeSource().
															WithName(fmt.Sprintf("test-job%s", constants.MPIHostfileConfigMapSuffix)).
															WithItems(
																corev1ac.KeyToPath().
																	WithKey(constants.MPIHostfileName).
																	WithPath(constants.MPIHostfileName).
																	WithMode(0444),
															),
														),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithGroupName("default").
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{
										constants.LabelTrainJobAncestor: "invalid",
									}).
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(99).
										WithCompletions(99).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithLabels(map[string]string{}).
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().
														WithName(constants.Node).
														WithArgs("args:openssh").
														WithCommand("command:openssh").
														WithResources(nodeContainerRequests("1", "4Gi")).
														WithImage("test:trainjob").
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.DatasetMountPath),
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.ModelMountPath),
															corev1ac.VolumeMount().
																WithName(constants.MPISSHAuthVolumeName).
																WithMountPath("/root/.ssh"),
														),
												).
												WithVolumes(
													corev1ac.Volume().
														WithName(jobsetplgconsts.VolumeNameInitializer).
														WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
															WithClaimName(jobsetplgconsts.VolumeNameInitializer)),
													corev1ac.Volume().
														WithName(constants.MPISSHAuthVolumeName).
														WithSecret(corev1ac.SecretVolumeSource().
															WithSecretName(fmt.Sprintf("test-job%s", constants.MPISSHAuthSecretSuffix)).
															WithDefaultMode(constants.MPISSHAuthDefaultMode).
															WithItems(
																corev1ac.KeyToPath().
																	WithKey(corev1.SSHAuthPrivateKey).
																	WithPath(constants.MPISSHPrivateKeyFile).
																	WithMode(constants.MPISSHPrivateKeyFileMode),
																corev1ac.KeyToPath().
																	WithKey(constants.MPISSHPublicKey).
																	WithPath(constants.MPISSHPublicKeyFile).
																	WithMode(constants.MPISSHPublicKeyFileMode),
																corev1ac.KeyToPath().
																	WithKey(constants.MPISSHPublicKey).
																	WithPath(constants.MPISSHAuthorizedKeys).
																	WithMode(constants.MPISSHPublicKeyFileMode),
															),
														),
												),
											),
										),
									),
								),
						),
					PodSets: []runtime.PodSet{
						{
							Name:     constants.DatasetInitializer,
							Ancestor: ptr.To(constants.DatasetInitializer),
							Count:    ptr.To[int32](1),
							Containers: []runtime.Container{
								{
									VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
										*corev1ac.VolumeMount().
											WithName(jobsetplgconsts.VolumeNameInitializer).
											WithMountPath(constants.DatasetMountPath),
									},
								},
							},
							Volumes: []corev1ac.VolumeApplyConfiguration{
								*corev1ac.Volume().
									WithName(jobsetplgconsts.VolumeNameInitializer).
									WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
										WithClaimName(jobsetplgconsts.VolumeNameInitializer),
									),
							},
						},
						{
							Name:     constants.ModelInitializer,
							Ancestor: ptr.To(constants.ModelInitializer),
							Count:    ptr.To[int32](1),
							Containers: []runtime.Container{
								{
									VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
										*corev1ac.VolumeMount().
											WithName(jobsetplgconsts.VolumeNameInitializer).
											WithMountPath(constants.ModelMountPath),
									},
								},
							},
							Volumes: []corev1ac.VolumeApplyConfiguration{
								*corev1ac.Volume().
									WithName(jobsetplgconsts.VolumeNameInitializer).
									WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
										WithClaimName(jobsetplgconsts.VolumeNameInitializer),
									),
							},
						},
						{
							Name:     constants.Launcher,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](1),
							Endpoints: func(yield func(string) bool) {
								yield("test-job-launcher-0-0.test-job")
							},
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("1"),
								corev1.ResourceMemory: resource.MustParse("4Gi"),
							},
							Containers: []runtime.Container{{
								Name:  constants.Node,
								Image: "test:trainjob",
								VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
									*corev1ac.VolumeMount().
										WithName(jobsetplgconsts.VolumeNameInitializer).
										WithMountPath(constants.ModelMountPath),
									*corev1ac.VolumeMount().
										WithName(constants.MPISSHAuthVolumeName).
										WithMountPath("/root/.ssh"),
									*corev1ac.VolumeMount().
										WithName(constants.MPIHostfileVolumeName).
										WithMountPath("/etc/mpi"),
								},
								Env: []corev1ac.EnvVarApplyConfiguration{
									*corev1ac.EnvVar().
										WithName(constants.OpenMPIEnvHostFileLocation).
										WithValue(fmt.Sprintf("%s/%s", constants.MPIHostfileDir, constants.MPIHostfileName)),
									*corev1ac.EnvVar().
										WithName(constants.OpenMPIEnvKeepFQDNHostNames).
										WithValue("true"),
									*corev1ac.EnvVar().
										WithName(constants.OpenMPIEnvDefaultSlots).
										WithValue("1"),
									*corev1ac.EnvVar().
										WithName(constants.OpenMPIEnvKeyRSHArgs).
										WithValue(constants.OpenMPIEnvDefaultValueRSHArgs),
									*corev1ac.EnvVar().
										WithName(constants.PRTEEnvHostFileLocation).
										WithValue(fmt.Sprintf("%s/%s", constants.MPIHostfileDir, constants.MPIHostfileName)),
									*corev1ac.EnvVar().
										WithName(constants.PRTEEnvKeepFQDNHostNames).
										WithValue("false"),
									*corev1ac.EnvVar().
										WithName(constants.PRTEEnvDefaultSlots).
										WithValue("1"),
									*corev1ac.EnvVar().
										WithName(constants.PRTEEnvKeySSHArgs).
										WithValue(constants.OpenMPIEnvDefaultValueRSHArgs),
								},
							}},
							Volumes: []corev1ac.VolumeApplyConfiguration{
								*corev1ac.Volume().
									WithName(jobsetplgconsts.VolumeNameInitializer).
									WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
										WithClaimName(jobsetplgconsts.VolumeNameInitializer),
									),
								*corev1ac.Volume().
									WithName(constants.MPISSHAuthVolumeName).
									WithSecret(corev1ac.SecretVolumeSource().
										WithSecretName(fmt.Sprintf("test-job%s", constants.MPISSHAuthSecretSuffix)).
										WithDefaultMode(constants.MPISSHAuthDefaultMode).
										WithItems(
											corev1ac.KeyToPath().
												WithKey(corev1.SSHAuthPrivateKey).
												WithPath(constants.MPISSHPrivateKeyFile).
												WithMode(constants.MPISSHPrivateKeyFileMode),
											corev1ac.KeyToPath().
												WithKey(constants.MPISSHPublicKey).
												WithPath(constants.MPISSHPublicKeyFile).
												WithMode(constants.MPISSHPublicKeyFileMode),
											corev1ac.KeyToPath().
												WithKey(constants.MPISSHPublicKey).
												WithPath(constants.MPISSHAuthorizedKeys).
												WithMode(constants.MPISSHPublicKeyFileMode),
										),
									),
								*corev1ac.Volume().
									WithName(constants.MPIHostfileVolumeName).
									WithConfigMap(corev1ac.ConfigMapVolumeSource().
										WithName(fmt.Sprintf("test-job%s", constants.MPIHostfileConfigMapSuffix)).
										WithItems(
											corev1ac.KeyToPath().
												WithKey(constants.MPIHostfileName).
												WithPath(constants.MPIHostfileName).
												WithMode(0444),
										),
									),
							},
						},
						{
							Name:  constants.Node,
							Count: ptr.To[int32](99),
							Endpoints: func(yield func(string) bool) {
								yield("test-job-node-0-0.test-job")
								yield("test-job-node-0-1.test-job")
							},
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("1"),
								corev1.ResourceMemory: resource.MustParse("4Gi"),
							},
							Containers: []runtime.Container{{
								Name:  constants.Node,
								Image: "test:trainjob",
								VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
									*corev1ac.VolumeMount().
										WithName(jobsetplgconsts.VolumeNameInitializer).
										WithMountPath(constants.ModelMountPath),
									*corev1ac.VolumeMount().
										WithName(constants.MPISSHAuthVolumeName).
										WithMountPath("/root/.ssh"),
								},
							}},
							Volumes: []corev1ac.VolumeApplyConfiguration{
								*corev1ac.Volume().
									WithName(jobsetplgconsts.VolumeNameInitializer).
									WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
										WithClaimName(jobsetplgconsts.VolumeNameInitializer),
									),
								*corev1ac.Volume().
									WithName(constants.MPISSHAuthVolumeName).
									WithSecret(corev1ac.SecretVolumeSource().
										WithSecretName(fmt.Sprintf("test-job%s", constants.MPISSHAuthSecretSuffix)).
										WithDefaultMode(constants.MPISSHAuthDefaultMode).
										WithItems(
											corev1ac.KeyToPath().
												WithKey(corev1.SSHAuthPrivateKey).
												WithPath(constants.MPISSHPrivateKeyFile).
												WithMode(constants.MPISSHPrivateKeyFileMode),
											corev1ac.KeyToPath().
												WithKey(constants.MPISSHPublicKey).
												WithPath(constants.MPISSHPublicKeyFile).
												WithMode(constants.MPISSHPublicKeyFileMode),
											corev1ac.KeyToPath().
												WithKey(constants.MPISSHPublicKey).
												WithPath(constants.MPISSHAuthorizedKeys).
												WithMode(constants.MPISSHPublicKeyFileMode),
										),
									),
							},
						},
					},
				},
				Scheduler: &runtime.Scheduler{},
			},
			wantObjs: []apiruntime.Object{
				testingutil.MakeJobSetWrapper(metav1.NamespaceDefault, "test-job").
					// This is needed to override default label in MakeJobSetWrapper() for Node rJob.
					// TODO (andreyvelich): Refactor test wrappers to simplify this.
					ReplicatedJobLabel(constants.LabelTrainJobAncestor, "invalid", constants.Node).
					ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), "test-job", "uid").
					NumNodes(99).
					LauncherReplica().
					Replicas(1, constants.DatasetInitializer, constants.ModelInitializer, constants.Launcher, constants.Node).
					VolumeMounts(constants.Launcher, constants.Node,
						corev1.VolumeMount{
							Name:      jobsetplgconsts.VolumeNameInitializer,
							MountPath: constants.DatasetMountPath,
						},
						corev1.VolumeMount{
							Name:      jobsetplgconsts.VolumeNameInitializer,
							MountPath: constants.ModelMountPath,
						},
						corev1.VolumeMount{
							Name:      constants.MPISSHAuthVolumeName,
							MountPath: "/root/.ssh",
						},
						corev1.VolumeMount{
							Name:      constants.MPIHostfileVolumeName,
							MountPath: "/etc/mpi",
						},
					).
					VolumeMounts(constants.Node, constants.Node,
						corev1.VolumeMount{
							Name:      constants.MPISSHAuthVolumeName,
							MountPath: "/root/.ssh",
						},
					).
					Volumes(constants.Launcher, []corev1.Volume{
						{
							Name: jobsetplgconsts.VolumeNameInitializer,
							VolumeSource: corev1.VolumeSource{
								PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{
									ClaimName: jobsetplgconsts.VolumeNameInitializer,
								},
							},
						},
						{
							Name: constants.MPISSHAuthVolumeName,
							VolumeSource: corev1.VolumeSource{
								Secret: &corev1.SecretVolumeSource{
									SecretName:  fmt.Sprintf("test-job%s", constants.MPISSHAuthSecretSuffix),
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
						{
							Name: constants.MPIHostfileVolumeName,
							VolumeSource: corev1.VolumeSource{
								ConfigMap: &corev1.ConfigMapVolumeSource{
									LocalObjectReference: corev1.LocalObjectReference{
										Name: fmt.Sprintf("test-job%s", constants.MPIHostfileConfigMapSuffix),
									},
									Items: []corev1.KeyToPath{
										{
											Key:  constants.MPIHostfileName,
											Path: constants.MPIHostfileName,
											Mode: func(i int32) *int32 { return &i }(0444),
										},
									},
								},
							},
						}}...,
					).
					Volumes(constants.Node, []corev1.Volume{
						{
							Name: constants.MPISSHAuthVolumeName,
							VolumeSource: corev1.VolumeSource{
								Secret: &corev1.SecretVolumeSource{
									SecretName:  fmt.Sprintf("test-job%s", constants.MPISSHAuthSecretSuffix),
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
						}}...,
					).
					Env(constants.Launcher, constants.Node, []corev1.EnvVar{
						{
							Name:  constants.OpenMPIEnvHostFileLocation,
							Value: fmt.Sprintf("%s/%s", constants.MPIHostfileDir, constants.MPIHostfileName),
						},
						{
							Name:  constants.OpenMPIEnvKeepFQDNHostNames,
							Value: "true",
						},
						{
							Name:  constants.OpenMPIEnvDefaultSlots,
							Value: "1",
						},
						{
							Name:  constants.OpenMPIEnvKeyRSHArgs,
							Value: constants.OpenMPIEnvDefaultValueRSHArgs,
						},
						{
							Name:  constants.PRTEEnvHostFileLocation,
							Value: fmt.Sprintf("%s/%s", constants.MPIHostfileDir, constants.MPIHostfileName),
						},
						{
							Name:  constants.PRTEEnvKeepFQDNHostNames,
							Value: "false",
						},
						{
							Name:  constants.PRTEEnvDefaultSlots,
							Value: "1",
						},
						{
							Name:  constants.PRTEEnvKeySSHArgs,
							Value: constants.OpenMPIEnvDefaultValueRSHArgs,
						}}...,
					).
					Parallelism(1, constants.Launcher, constants.ModelInitializer, constants.DatasetInitializer).
					Completions(1, constants.Launcher, constants.ModelInitializer, constants.DatasetInitializer).
					ReplicatedJobLabel(constants.LabelTrainJobAncestor, "trainer", constants.Launcher).
					Container(constants.Launcher, constants.Node, "test:trainjob", []string{"trainjob"}, []string{"trainjob"}, corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("1"),
						corev1.ResourceMemory: resource.MustParse("4Gi"),
					}).
					Container(constants.Node, constants.Node, "test:trainjob", []string{"command:openssh"}, []string{"args:openssh"}, corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("1"),
						corev1.ResourceMemory: resource.MustParse("4Gi"),
					}).
					Obj(),
				testingutil.MakeSecretWrapper(fmt.Sprintf("test-job%s", constants.MPISSHAuthSecretSuffix), metav1.NamespaceDefault).
					WithImmutable(true).
					WithType(corev1.SecretTypeSSHAuth).
					WithData(map[string][]byte{
						constants.MPISSHPublicKey: []byte("EXIST"),
						corev1.SSHAuthPrivateKey:  []byte("EXIST"),
					}).
					ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), "test-job", "uid").
					Obj(),
				testingutil.MakeConfigMapWrapper(fmt.Sprintf("test-job%s", constants.MPIHostfileConfigMapSuffix), metav1.NamespaceDefault).
					WithData(map[string]string{
						constants.MPIHostfileName: `test-job-launcher-0-0.test-job slots=1
test-job-node-0-0.test-job slots=1
test-job-node-0-1.test-job slots=1
`,
					}).
					ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), "test-job", "uid").
					Obj(),
			},
		},
		"succeeded to build PodGroup and JobSet with NumNodes from TrainJob with coscheduling plugin": {
			registry: fwkplugins.NewRegistry(),
			trainingRuntime: testingutil.MakeTrainingRuntimeWrapper(metav1.NamespaceDefault, "test-runtime").
				Obj(),
			runtimeInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Coscheduling: &trainer.CoschedulingPodGroupPolicySource{
								ScheduleTimeoutSeconds: ptr.To[int32](300),
							},
						},
					},
				},
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     constants.DatasetInitializer,
							Ancestor: ptr.To(constants.DatasetInitializer),
							Count:    ptr.To[int32](1),
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("1"),
								corev1.ResourceMemory: resource.MustParse("4Gi"),
							},
							Containers: []runtime.Container{
								{
									VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
										*corev1ac.VolumeMount().
											WithName(jobsetplgconsts.VolumeNameInitializer).
											WithMountPath(constants.DatasetMountPath),
									},
								},
							},
							Volumes: []corev1ac.VolumeApplyConfiguration{
								*corev1ac.Volume().
									WithName(jobsetplgconsts.VolumeNameInitializer).
									WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
										WithClaimName(jobsetplgconsts.VolumeNameInitializer),
									),
							},
						},
						{
							Name:     constants.ModelInitializer,
							Ancestor: ptr.To(constants.ModelInitializer),
							Count:    ptr.To[int32](1),
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("1"),
								corev1.ResourceMemory: resource.MustParse("4Gi"),
							},
							Containers: []runtime.Container{
								{
									VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
										*corev1ac.VolumeMount().
											WithName(jobsetplgconsts.VolumeNameInitializer).
											WithMountPath(constants.ModelMountPath),
									},
								},
							},
							Volumes: []corev1ac.VolumeApplyConfiguration{
								*corev1ac.Volume().
									WithName(jobsetplgconsts.VolumeNameInitializer).
									WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
										WithClaimName(jobsetplgconsts.VolumeNameInitializer),
									),
							},
						},
						{
							Name:     constants.Node,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](1),
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("2"),
								corev1.ResourceMemory: resource.MustParse("8Gi"),
							},
							Containers: []runtime.Container{{
								Name: constants.Node,
								VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
									*corev1ac.VolumeMount().
										WithName(jobsetplgconsts.VolumeNameInitializer).
										WithMountPath(constants.DatasetMountPath),
									*corev1ac.VolumeMount().
										WithName(jobsetplgconsts.VolumeNameInitializer).
										WithMountPath(constants.ModelMountPath),
								},
							}},
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.DatasetInitializer).
								WithGroupName("default").
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{
										constants.LabelTrainJobAncestor: constants.DatasetInitializer,
									}).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().
														WithName(constants.DatasetInitializer).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.DatasetMountPath),
														),
												).
												WithVolumes(
													corev1ac.Volume().
														WithName(jobsetplgconsts.VolumeNameInitializer).
														WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
															WithClaimName(jobsetplgconsts.VolumeNameInitializer)),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.ModelInitializer).
								WithGroupName("default").
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{
										constants.LabelTrainJobAncestor: constants.ModelInitializer,
									}).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().
														WithName(constants.ModelInitializer).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.ModelMountPath),
														),
												).
												WithVolumes(
													corev1ac.Volume().
														WithName(jobsetplgconsts.VolumeNameInitializer).
														WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
															WithClaimName(jobsetplgconsts.VolumeNameInitializer)),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithGroupName("default").
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{
										constants.LabelTrainJobAncestor: constants.AncestorTrainer,
									}).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().
														WithName(constants.Node).
														WithResources(nodeContainerRequests("2", "8Gi")).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.DatasetMountPath),
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.ModelMountPath),
														),
												).
												WithVolumes(
													corev1ac.Volume().
														WithName(jobsetplgconsts.VolumeNameInitializer).
														WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
															WithClaimName(jobsetplgconsts.VolumeNameInitializer)),
												),
											),
										),
									),
								),
						),
				},
				Scheduler: &runtime.Scheduler{PodLabels: make(map[string]string)},
			},
			trainJob: testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				UID("uid").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.TrainingRuntimeKind), "test-runtime").
				Trainer(
					testingutil.MakeTrainJobTrainerWrapper().
						NumNodes(100).
						Container("test:trainjob", []string{"trainjob"}, []string{"trainjob"}, corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("2"),
							corev1.ResourceMemory: resource.MustParse("8Gi"),
						}).
						Obj(),
				).
				Obj(),
			wantRuntimeInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Coscheduling: &trainer.CoschedulingPodGroupPolicySource{
								ScheduleTimeoutSeconds: ptr.To[int32](300),
							},
						},
					},
				},
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithReplicas(1).
								WithName(constants.DatasetInitializer).
								WithGroupName("default").
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{
										constants.LabelTrainJobAncestor: constants.DatasetInitializer,
									}).
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithCompletions(1).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithLabels(map[string]string{
												schedulerpluginsv1alpha1.PodGroupLabel: "test-job",
											}).
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().
														WithName(constants.DatasetInitializer).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.DatasetMountPath),
														),
												).
												WithVolumes(
													corev1ac.Volume().
														WithName(jobsetplgconsts.VolumeNameInitializer).
														WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
															WithClaimName(jobsetplgconsts.VolumeNameInitializer)),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithReplicas(1).
								WithName(constants.ModelInitializer).
								WithGroupName("default").
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{
										constants.LabelTrainJobAncestor: constants.ModelInitializer,
									}).
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithCompletions(1).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithLabels(map[string]string{
												schedulerpluginsv1alpha1.PodGroupLabel: "test-job",
											}).
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().
														WithName(constants.ModelInitializer).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.ModelMountPath),
														),
												).
												WithVolumes(
													corev1ac.Volume().
														WithName(jobsetplgconsts.VolumeNameInitializer).
														WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
															WithClaimName(jobsetplgconsts.VolumeNameInitializer)),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithGroupName("default").
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{
										constants.LabelTrainJobAncestor: constants.AncestorTrainer,
									}).
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(100).
										WithCompletions(100).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithLabels(map[string]string{
												schedulerpluginsv1alpha1.PodGroupLabel: "test-job",
											}).
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().
														WithName(constants.Node).
														WithImage("test:trainjob").
														WithCommand("trainjob").
														WithArgs("trainjob").
														WithResources(nodeContainerRequests("2", "8Gi")).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.DatasetMountPath),
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.ModelMountPath),
														),
												).
												WithVolumes(
													corev1ac.Volume().
														WithName(jobsetplgconsts.VolumeNameInitializer).
														WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
															WithClaimName(jobsetplgconsts.VolumeNameInitializer)),
												),
											),
										),
									),
								),
						),
					PodSets: []runtime.PodSet{
						{
							Name:     constants.DatasetInitializer,
							Ancestor: ptr.To(constants.DatasetInitializer),
							Count:    ptr.To[int32](1),
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("1"),
								corev1.ResourceMemory: resource.MustParse("4Gi"),
							},
							Containers: []runtime.Container{
								{
									VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
										*corev1ac.VolumeMount().
											WithName(jobsetplgconsts.VolumeNameInitializer).
											WithMountPath(constants.DatasetMountPath),
									},
								},
							},
							Volumes: []corev1ac.VolumeApplyConfiguration{
								*corev1ac.Volume().
									WithName(jobsetplgconsts.VolumeNameInitializer).
									WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
										WithClaimName(jobsetplgconsts.VolumeNameInitializer),
									),
							},
						},
						{
							Name:     constants.ModelInitializer,
							Ancestor: ptr.To(constants.ModelInitializer),
							Count:    ptr.To[int32](1),
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("1"),
								corev1.ResourceMemory: resource.MustParse("4Gi"),
							},
							Containers: []runtime.Container{
								{
									VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
										*corev1ac.VolumeMount().
											WithName(jobsetplgconsts.VolumeNameInitializer).
											WithMountPath(constants.ModelMountPath),
									},
								},
							},
							Volumes: []corev1ac.VolumeApplyConfiguration{
								*corev1ac.Volume().
									WithName(jobsetplgconsts.VolumeNameInitializer).
									WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
										WithClaimName(jobsetplgconsts.VolumeNameInitializer),
									),
							},
						},
						{
							Name:     constants.Node,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](100),
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("2"),
								corev1.ResourceMemory: resource.MustParse("8Gi"),
							},
							Containers: []runtime.Container{{
								Name:  constants.Node,
								Image: "test:trainjob",
								VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
									*corev1ac.VolumeMount().
										WithName(jobsetplgconsts.VolumeNameInitializer).
										WithMountPath(constants.DatasetMountPath),
									*corev1ac.VolumeMount().
										WithName(jobsetplgconsts.VolumeNameInitializer).
										WithMountPath(constants.ModelMountPath),
								},
							}},
						},
					},
				},
				Scheduler: &runtime.Scheduler{
					PodLabels: map[string]string{schedulerpluginsv1alpha1.PodGroupLabel: "test-job"},
				}},
			wantObjs: []apiruntime.Object{
				testingutil.MakeSchedulerPluginsPodGroup(metav1.NamespaceDefault, "test-job").
					SchedulingTimeout(300).
					MinMember(102). // 102 replicas = 100 Trainer nodes + 2 Initializer.
					MinResources(corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("202"), // 2 CPU and 8Gi per trainer replica, 1 CPU and 4Gi per initializer.
						corev1.ResourceMemory: resource.MustParse("808Gi"),
					}).
					ControllerReference(trainer.SchemeGroupVersion.WithKind("TrainJob"), "test-job", "uid").
					Obj(),
				testingutil.MakeJobSetWrapper(metav1.NamespaceDefault, "test-job").
					ControllerReference(trainer.SchemeGroupVersion.WithKind("TrainJob"), "test-job", "uid").
					PodLabel(schedulerpluginsv1alpha1.PodGroupLabel, "test-job").
					Replicas(1, constants.DatasetInitializer, constants.ModelInitializer, constants.Node).
					Parallelism(1, constants.DatasetInitializer, constants.ModelInitializer).
					Completions(1, constants.DatasetInitializer, constants.ModelInitializer).
					NumNodes(100).
					Container(constants.Node, constants.Node, "test:trainjob", []string{"trainjob"}, []string{"trainjob"}, corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("2"),
						corev1.ResourceMemory: resource.MustParse("8Gi"),
					}).
					Obj(),
			},
		},
		"succeeded to build PodGroup and JobSet with NumNodes from TrainJob with volcano plugin": {
			registry: fwkplugins.NewRegistry(),
			runtimeInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Volcano: &trainer.VolcanoPodGroupPolicySource{
								NetworkTopology: &volcanov1beta1.NetworkTopologySpec{
									Mode:               "soft",
									HighestTierAllowed: ptr.To[int](2),
								},
							},
						},
					},
				},
				Annotations: map[string]string{
					volcanov1beta1.QueueNameAnnotationKey: "q1",
				},
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     constants.DatasetInitializer,
							Ancestor: ptr.To(constants.DatasetInitializer),
							Count:    ptr.To[int32](1),
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("1"),
								corev1.ResourceMemory: resource.MustParse("4Gi"),
							},
							Containers: []runtime.Container{
								{
									VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
										*corev1ac.VolumeMount().
											WithName(jobsetplgconsts.VolumeNameInitializer).
											WithMountPath(constants.DatasetMountPath),
									},
								},
							},
							Volumes: []corev1ac.VolumeApplyConfiguration{
								*corev1ac.Volume().
									WithName(jobsetplgconsts.VolumeNameInitializer).
									WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
										WithClaimName(jobsetplgconsts.VolumeNameInitializer),
									),
							},
						},
						{
							Name:     constants.ModelInitializer,
							Ancestor: ptr.To(constants.ModelInitializer),
							Count:    ptr.To[int32](1),
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("1"),
								corev1.ResourceMemory: resource.MustParse("4Gi"),
							},
							Containers: []runtime.Container{
								{
									VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
										*corev1ac.VolumeMount().
											WithName(jobsetplgconsts.VolumeNameInitializer).
											WithMountPath(constants.ModelMountPath),
									},
								},
							},
							Volumes: []corev1ac.VolumeApplyConfiguration{
								*corev1ac.Volume().
									WithName(jobsetplgconsts.VolumeNameInitializer).
									WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
										WithClaimName(jobsetplgconsts.VolumeNameInitializer),
									),
							},
						},
						{
							Name:     constants.Node,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](1),
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("1"),
								corev1.ResourceMemory: resource.MustParse("4Gi"),
							},
							Containers: []runtime.Container{{
								Name: constants.Node,
								VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
									*corev1ac.VolumeMount().
										WithName(jobsetplgconsts.VolumeNameInitializer).
										WithMountPath(constants.DatasetMountPath),
									*corev1ac.VolumeMount().
										WithName(jobsetplgconsts.VolumeNameInitializer).
										WithMountPath(constants.ModelMountPath),
								},
							}},
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.DatasetInitializer).
								WithGroupName("default").
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{
										constants.LabelTrainJobAncestor: constants.DatasetInitializer,
									}).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithPriorityClassName("system-node-critical").
												WithContainers(
													corev1ac.Container().
														WithName(constants.DatasetInitializer).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.DatasetMountPath),
														),
												).
												WithVolumes(
													corev1ac.Volume().
														WithName(jobsetplgconsts.VolumeNameInitializer).
														WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
															WithClaimName(jobsetplgconsts.VolumeNameInitializer)),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.ModelInitializer).
								WithGroupName("default").
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{
										constants.LabelTrainJobAncestor: constants.ModelInitializer,
									}).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithPriorityClassName("system-node-critical").
												WithContainers(
													corev1ac.Container().
														WithName(constants.ModelInitializer).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.ModelMountPath),
														),
												).
												WithVolumes(
													corev1ac.Volume().
														WithName(jobsetplgconsts.VolumeNameInitializer).
														WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
															WithClaimName(jobsetplgconsts.VolumeNameInitializer)),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithGroupName("default").
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{
										constants.LabelTrainJobAncestor: constants.AncestorTrainer,
									}).
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithPriorityClassName("system-node-critical").
												WithContainers(
													corev1ac.Container().
														WithName(constants.Node).
														WithResources(nodeContainerRequests("1", "4Gi")).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.DatasetMountPath),
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.ModelMountPath),
														),
												).
												WithVolumes(
													corev1ac.Volume().
														WithName(jobsetplgconsts.VolumeNameInitializer).
														WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
															WithClaimName(jobsetplgconsts.VolumeNameInitializer)),
												),
											),
										),
									),
								),
						),
				},
				Scheduler: &runtime.Scheduler{PodAnnotations: make(map[string]string)},
			},

			trainJob: testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-volcano-job").
				UID("uid").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.TrainingRuntimeKind), "test-runtime").
				Trainer(
					testingutil.MakeTrainJobTrainerWrapper().
						NumNodes(100).
						Container("test:trainjob", []string{"trainjob"}, []string{"trainjob"}, corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("1"),
							corev1.ResourceMemory: resource.MustParse("4Gi"),
						}).
						Obj(),
				).
				Obj(),
			wantRuntimeInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Volcano: &trainer.VolcanoPodGroupPolicySource{
								NetworkTopology: &volcanov1beta1.NetworkTopologySpec{
									Mode:               "soft",
									HighestTierAllowed: ptr.To[int](2),
								},
							},
						},
					},
				},
				Annotations: map[string]string{
					volcanov1beta1.QueueNameAnnotationKey: "q1",
				},
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     constants.DatasetInitializer,
							Ancestor: ptr.To(constants.DatasetInitializer),
							Count:    ptr.To[int32](1),
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("1"),
								corev1.ResourceMemory: resource.MustParse("4Gi"),
							},
							Containers: []runtime.Container{
								{
									VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
										*corev1ac.VolumeMount().
											WithName(jobsetplgconsts.VolumeNameInitializer).
											WithMountPath(constants.DatasetMountPath),
									},
								},
							},
							Volumes: []corev1ac.VolumeApplyConfiguration{
								*corev1ac.Volume().
									WithName(jobsetplgconsts.VolumeNameInitializer).
									WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
										WithClaimName(jobsetplgconsts.VolumeNameInitializer),
									),
							},
						},
						{
							Name:     constants.ModelInitializer,
							Ancestor: ptr.To(constants.ModelInitializer),
							Count:    ptr.To[int32](1),
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("1"),
								corev1.ResourceMemory: resource.MustParse("4Gi"),
							},
							Containers: []runtime.Container{
								{
									VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
										*corev1ac.VolumeMount().
											WithName(jobsetplgconsts.VolumeNameInitializer).
											WithMountPath(constants.ModelMountPath),
									},
								},
							},
							Volumes: []corev1ac.VolumeApplyConfiguration{
								*corev1ac.Volume().
									WithName(jobsetplgconsts.VolumeNameInitializer).
									WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
										WithClaimName(jobsetplgconsts.VolumeNameInitializer),
									),
							},
						},
						{
							Name:     constants.Node,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](100),
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("1"),
								corev1.ResourceMemory: resource.MustParse("4Gi"),
							},
							Containers: []runtime.Container{{
								Name:  constants.Node,
								Image: "test:trainjob",
								VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
									*corev1ac.VolumeMount().
										WithName(jobsetplgconsts.VolumeNameInitializer).
										WithMountPath(constants.DatasetMountPath),
									*corev1ac.VolumeMount().
										WithName(jobsetplgconsts.VolumeNameInitializer).
										WithMountPath(constants.ModelMountPath),
								},
							}},
						},
					},
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.DatasetInitializer).
								WithGroupName("default").
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{
										constants.LabelTrainJobAncestor: constants.DatasetInitializer,
									}).
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithCompletions(1).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithAnnotations(map[string]string{
												volcanov1beta1.KubeGroupNameAnnotationKey: "test-volcano-job",
											}).
											WithSpec(corev1ac.PodSpec().
												WithPriorityClassName("system-node-critical").
												WithContainers(
													corev1ac.Container().
														WithName(constants.DatasetInitializer).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.DatasetMountPath),
														),
												).
												WithVolumes(
													corev1ac.Volume().
														WithName(jobsetplgconsts.VolumeNameInitializer).
														WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
															WithClaimName(jobsetplgconsts.VolumeNameInitializer)),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.ModelInitializer).
								WithGroupName("default").
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{
										constants.LabelTrainJobAncestor: constants.ModelInitializer,
									}).
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(1).
										WithCompletions(1).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithAnnotations(map[string]string{
												volcanov1beta1.KubeGroupNameAnnotationKey: "test-volcano-job",
											}).
											WithSpec(corev1ac.PodSpec().
												WithPriorityClassName("system-node-critical").
												WithContainers(
													corev1ac.Container().
														WithName(constants.ModelInitializer).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.ModelMountPath),
														),
												).
												WithVolumes(
													corev1ac.Volume().
														WithName(jobsetplgconsts.VolumeNameInitializer).
														WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
															WithClaimName(jobsetplgconsts.VolumeNameInitializer)),
												),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithName(constants.Node).
								WithGroupName("default").
								WithReplicas(1).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithLabels(map[string]string{
										constants.LabelTrainJobAncestor: constants.AncestorTrainer,
									}).
									WithSpec(batchv1ac.JobSpec().
										WithParallelism(100).
										WithCompletions(100).
										WithTemplate(corev1ac.PodTemplateSpec().
											WithAnnotations(map[string]string{
												volcanov1beta1.KubeGroupNameAnnotationKey: "test-volcano-job",
											}).
											WithSpec(corev1ac.PodSpec().
												WithPriorityClassName("system-node-critical").
												WithContainers(
													corev1ac.Container().
														WithName(constants.Node).
														WithName(constants.Node).
														WithImage("test:trainjob").
														WithCommand("trainjob").
														WithArgs("trainjob").
														WithResources(nodeContainerRequests("1", "4Gi")).
														WithVolumeMounts(
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.DatasetMountPath),
															corev1ac.VolumeMount().
																WithName(jobsetplgconsts.VolumeNameInitializer).
																WithMountPath(constants.ModelMountPath),
														),
												).
												WithVolumes(
													corev1ac.Volume().
														WithName(jobsetplgconsts.VolumeNameInitializer).
														WithPersistentVolumeClaim(corev1ac.PersistentVolumeClaimVolumeSource().
															WithClaimName(jobsetplgconsts.VolumeNameInitializer)),
												),
											),
										),
									),
								),
						),
				},
				Scheduler: &runtime.Scheduler{PodAnnotations: map[string]string{
					volcanov1beta1.KubeGroupNameAnnotationKey: "test-volcano-job",
				},
				},
			},
			wantObjs: []apiruntime.Object{
				testingutil.MakeVolcanoPodGroup(metav1.NamespaceDefault, "test-volcano-job").
					MinMember(102). // 102 replicas = 100 Trainer nodes + 2 Initializer.
					MinResources(&corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("102"), // 1 CPU and 4Gi per replica.
						corev1.ResourceMemory: resource.MustParse("408Gi"),
					}).
					Queue("q1").
					PriorityClassName("system-node-critical").
					NetworkTopology("soft", 2).
					ControllerReference(trainer.SchemeGroupVersion.WithKind("TrainJob"), "test-volcano-job", "uid").
					Obj(),
				testingutil.MakeJobSetWrapper(metav1.NamespaceDefault, "test-volcano-job").
					ControllerReference(trainer.SchemeGroupVersion.WithKind("TrainJob"), "test-volcano-job", "uid").
					Annotation(volcanov1beta1.QueueNameAnnotationKey, "q1").
					PodAnnotation(volcanov1beta1.KubeGroupNameAnnotationKey, "test-volcano-job").
					PodPriorityClassName("system-node-critical").
					Replicas(1, constants.DatasetInitializer, constants.ModelInitializer, constants.Node).
					Parallelism(1, constants.DatasetInitializer, constants.ModelInitializer).
					Completions(1, constants.DatasetInitializer, constants.ModelInitializer).
					NumNodes(100).
					Container(constants.Node, constants.Node, "test:trainjob", []string{"trainjob"}, []string{"trainjob"}, corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("1"),
						corev1.ResourceMemory: resource.MustParse("4Gi"),
					}).
					Obj(),
			},
		},
		"an empty registry": {},
	}
	cmpOpts := []cmp.Option{
		cmpopts.SortSlices(testingutil.CompareObjectsByGVKAndName),
		cmp.Comparer(testingutil.MPISecretDataComparer),
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)

			clientBuilder := testingutil.NewClientBuilder().
				WithObjects(testingutil.MakeWebhookCertSecret(testCACert))
			c := clientBuilder.Build()

			fwk, err := New(ctx, c, tc.registry, testingutil.AsIndex(clientBuilder), testingutil.DefaultTestConfiguration())
			if err != nil {
				t.Fatal(err)
			}

			if err = fwk.RunEnforcePodGroupPolicyPlugins(tc.runtimeInfo, tc.trainJob); err != nil {
				t.Fatal(err)
			}
			if err = fwk.RunEnforceMLPolicyPlugins(tc.runtimeInfo, tc.trainJob); err != nil {
				t.Fatal(err)
			}
			// Sync PodSets to JobSet template spec (mimics trainingruntime.syncPodSets)
			if tc.runtimeInfo != nil {
				if jsSpec, ok := runtime.TemplateSpecApply[jobsetv1alpha2ac.JobSetSpecApplyConfiguration](tc.runtimeInfo); ok {
					for psIdx, ps := range tc.runtimeInfo.TemplateSpec.PodSets {
						if ps.Count != nil {
							jsSpec.ReplicatedJobs[psIdx].Template.Spec.Parallelism = ps.Count
							jsSpec.ReplicatedJobs[psIdx].Template.Spec.Completions = ps.Count
						}
						apply.UpsertVolumes(&jsSpec.ReplicatedJobs[psIdx].Template.Spec.Template.Spec.Volumes, ps.Volumes...)
						for containerIdx, container := range ps.Containers {
							apply.UpsertEnvVars(
								&jsSpec.ReplicatedJobs[psIdx].Template.Spec.Template.Spec.Containers[containerIdx].Env,
								container.Env...,
							)
							apply.UpsertPort(
								&jsSpec.ReplicatedJobs[psIdx].Template.Spec.Template.Spec.Containers[containerIdx].Ports,
								container.Ports...,
							)
							apply.UpsertVolumeMounts(
								&jsSpec.ReplicatedJobs[psIdx].Template.Spec.Template.Spec.Containers[containerIdx].VolumeMounts,
								container.VolumeMounts...,
							)
						}
					}
				}
			}
			objs, err := fwk.RunComponentBuilderPlugins(ctx, tc.runtimeInfo, tc.trainJob)

			if diff := cmp.Diff(tc.wantError, err, cmpopts.EquateErrors()); len(diff) != 0 {
				t.Errorf("Unexpected errors (-want,+got):\n%s", diff)
			}

			if diff := cmp.Diff(tc.wantRuntimeInfo, tc.runtimeInfo, testingutil.PodSetEndpointsCmpOpts); len(diff) != 0 {
				t.Errorf("Unexpected runtime.Info (-want,+got)\n%s", diff)
			}

			resultObjs, err := testingutil.ToObject(c.Scheme(), objs...)
			if err != nil {
				t.Errorf("Pipeline built unrecognizable objects: %v", err)
			}

			wantObjs := tc.wantObjs
			if tc.wantError == nil && len(tc.registry) > 0 && tc.runtimeInfo != nil && tc.trainJob != nil {
				wantObjs = append(
					append([]apiruntime.Object(nil), wantObjs...),
					testingutil.MakeTrainJobStatusConfigMap(tc.trainJob.Namespace, tc.trainJob.Name, string(tc.trainJob.UID), testCACert),
				)
			}
			if diff := cmp.Diff(wantObjs, resultObjs, cmpOpts...); len(diff) != 0 {
				t.Errorf("Unexpected objects (-want,+got):\n%s", diff)
			}
		})
	}
}

func TestRunComponentDeleterPlugins(t *testing.T) {
	ownedPodGroup := &volcanov1beta1.PodGroup{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-trainjob",
			Namespace: metav1.NamespaceDefault,
			OwnerReferences: []metav1.OwnerReference{
				{
					APIVersion:         trainer.GroupVersion.String(),
					Kind:               trainer.TrainJobKind,
					Name:               "test-trainjob",
					UID:                "1",
					Controller:         ptr.To(true),
					BlockOwnerDeletion: ptr.To(true),
				},
			},
		},
	}
	failedTrainJob := &trainer.TrainJob{
		ObjectMeta: metav1.ObjectMeta{Name: "test-trainjob", Namespace: metav1.NamespaceDefault, UID: "1"},
		Status: trainer.TrainJobStatus{
			Conditions: []metav1.Condition{
				{Type: trainer.TrainJobFailed, Status: metav1.ConditionTrue},
			},
		},
	}
	runningTrainJob := &trainer.TrainJob{
		ObjectMeta: metav1.ObjectMeta{Name: "test-trainjob", Namespace: metav1.NamespaceDefault, UID: "1"},
	}

	errGetPodGroup := errors.New("error when getting existing PodGroup")

	cases := map[string]struct {
		registry  fwkplugins.Registry
		objs      []client.Object
		trainJob  *trainer.TrainJob
		withError bool
		wantObjs  []client.Object
		wantError error
	}{
		"empty registry returns nothing": {
			registry: fwkplugins.Registry{},
			trainJob: failedTrainJob,
			wantObjs: nil,
		},
		"failed trainjob: volcano returns its PodGroup": {
			registry: fwkplugins.NewRegistry(),
			objs:     []client.Object{ownedPodGroup},
			trainJob: failedTrainJob,
			wantObjs: []client.Object{ownedPodGroup},
		},
		"running trainjob: nothing to delete": {
			registry: fwkplugins.NewRegistry(),
			objs:     []client.Object{ownedPodGroup},
			trainJob: runningTrainJob,
			wantObjs: nil,
		},
		"a plugin's Get error is propagated and no objects are returned": {
			registry:  fwkplugins.NewRegistry(),
			objs:      []client.Object{ownedPodGroup},
			trainJob:  failedTrainJob,
			withError: true,
			wantObjs:  nil,
			wantError: errGetPodGroup,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)

			clientBuilder := testingutil.WithVolcanoPodGroupRESTMapping(testingutil.NewClientBuilder().WithObjects(tc.objs...))
			if tc.withError {
				clientBuilder.WithInterceptorFuncs(interceptor.Funcs{
					Get: func(ctx context.Context, cli client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						return errGetPodGroup
					},
				})
			}
			fwk, err := New(ctx, clientBuilder.Build(), tc.registry, testingutil.AsIndex(clientBuilder), nil)
			if err != nil {
				t.Fatalf("Failed to create framework: %v", err)
			}

			gotObjs, err := fwk.RunComponentDeleterPlugins(ctx, tc.trainJob)
			if diff := cmp.Diff(tc.wantError, err, cmpopts.EquateErrors()); len(diff) != 0 {
				t.Errorf("Unexpected error (-want,+got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.wantObjs, gotObjs, cmpopts.IgnoreFields(metav1.ObjectMeta{}, "ResourceVersion")); len(diff) != 0 {
				t.Errorf("Unexpected objects (-want,+got):\n%s", diff)
			}
		})
	}
}

func TestWatchExtensionPlugins(t *testing.T) {
	cases := map[string]struct {
		registry    fwkplugins.Registry
		wantPlugins []framework.WatchExtensionPlugin
	}{
		"coscheduling, jobset, and mpi are performed": {
			registry: fwkplugins.NewRegistry(),
			wantPlugins: []framework.WatchExtensionPlugin{
				&flux.Flux{},
				&coscheduling.CoScheduling{},
				&volcano.Volcano{},
				&jobset.JobSet{},
				&mpi.MPI{},
			},
		},
		"an empty registry": {
			wantPlugins: nil,
		},
	}
	cmpOpts := []cmp.Option{
		cmpopts.SortSlices(func(a, b framework.Plugin) bool { return a.Name() < b.Name() }),
		cmpopts.IgnoreUnexported(coscheduling.CoScheduling{}, volcano.Volcano{}, jobset.JobSet{}, mpi.MPI{}, flux.Flux{}),
		cmpopts.IgnoreFields(flux.Flux{}, "client", "scheme"),
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			clientBuilder := testingutil.NewClientBuilder()

			fwk, err := New(ctx, clientBuilder.Build(), tc.registry, testingutil.AsIndex(clientBuilder), nil)
			if err != nil {
				t.Fatal(err)
			}
			plugins := fwk.WatchExtensionPlugins()
			if diff := cmp.Diff(tc.wantPlugins, plugins, cmpOpts...); len(diff) != 0 {
				t.Errorf("Unexpected plugins (-want,+got):\n%s", diff)
			}
		})
	}
}

type fakeTrainJobStatusPlugin struct{}

var _ framework.TrainJobStatusPlugin = (*fakeTrainJobStatusPlugin)(nil)

func newFakeJobsStatusPlugin(context.Context, client.Client, client.FieldIndexer, *configapi.Configuration) (framework.Plugin, error) {
	return &fakeTrainJobStatusPlugin{}, nil
}

const fakeJobsStatusPluginName = "fake-train-job-status"

func (f fakeTrainJobStatusPlugin) Name() string { return fakeJobsStatusPluginName }
func (f fakeTrainJobStatusPlugin) Status(context.Context, *trainer.TrainJob) (*trainer.TrainJobStatus, error) {
	return &trainer.TrainJobStatus{
		JobsStatus: []trainer.JobStatus{
			{
				Name:      "fake-job",
				Ready:     ptr.To(int32(1)),
				Succeeded: ptr.To(int32(0)),
				Failed:    ptr.To(int32(0)),
				Active:    ptr.To(int32(1)),
				Suspended: ptr.To(int32(0)),
			},
		},
	}, nil
}

func TestTrainJobStatusPlugins(t *testing.T) {
	lastTransitionTime := metav1.Time{Time: time.Now()}.Rfc3339Copy()
	cases := map[string]struct {
		registry   fwkplugins.Registry
		trainJob   *trainer.TrainJob
		jobSet     *jobsetv1alpha2.JobSet
		wantStatus *trainer.TrainJobStatus
		wantError  error
	}{
		"jobSet has not been finalized, yet": {
			registry: fwkplugins.NewRegistry(),
			trainJob: testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "testing").
				Obj(),
			jobSet: testingutil.MakeJobSetWrapper(metav1.NamespaceDefault, "testing").
				Conditions(metav1.Condition{
					Type:    string(jobsetv1alpha2.JobSetSuspended),
					Reason:  jobsetconsts.JobSetSuspendedReason,
					Message: jobsetconsts.JobSetSuspendedMessage,
					Status:  metav1.ConditionFalse,
				}).
				Obj(),
			wantStatus: &trainer.TrainJobStatus{},
		},
		"succeeded to obtain completed terminal condition": {
			registry: fwkplugins.NewRegistry(),
			trainJob: testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "testing").
				Obj(),
			jobSet: testingutil.MakeJobSetWrapper(metav1.NamespaceDefault, "testing").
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
		"succeeded to obtain failed terminal condition": {
			registry: fwkplugins.NewRegistry(),
			trainJob: testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "testing").
				Obj(),
			jobSet: testingutil.MakeJobSetWrapper(metav1.NamespaceDefault, "testing").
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
		"failed to obtain TrainJob status due to multiple trainJobStatus plugin": {
			registry: fwkplugins.Registry{
				jobset.Name:              jobset.New,
				fakeJobsStatusPluginName: newFakeJobsStatusPlugin,
			},
			wantError: errorTooManyTrainJobStatusPlugin,
		},
		"JobSet with empty replicated jobs status": {
			registry: fwkplugins.NewRegistry(),
			trainJob: testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "testing").
				Obj(),
			jobSet: testingutil.MakeJobSetWrapper(metav1.NamespaceDefault, "testing").
				Obj(),
			wantStatus: &trainer.TrainJobStatus{},
		},
		"succeeded to obtain JobsStatus from JobSet with multiple replicated jobs": {
			registry: fwkplugins.NewRegistry(),
			trainJob: testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "testing").
				Obj(),
			jobSet: testingutil.MakeJobSetWrapper(metav1.NamespaceDefault, "testing").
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
						Name:      constants.ModelInitializer,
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
						Failed:    0,
						Active:    2,
						Suspended: 0,
					},
				}).
				Obj(),
			wantStatus: &trainer.TrainJobStatus{
				JobsStatus: []trainer.JobStatus{
					{
						Name:      constants.DatasetInitializer,
						Ready:     ptr.To(int32(1)),
						Succeeded: ptr.To(int32(1)),
						Failed:    ptr.To(int32(0)),
						Active:    ptr.To(int32(0)),
						Suspended: ptr.To(int32(0)),
					},
					{
						Name:      constants.ModelInitializer,
						Ready:     ptr.To(int32(1)),
						Succeeded: ptr.To(int32(1)),
						Failed:    ptr.To(int32(0)),
						Active:    ptr.To(int32(0)),
						Suspended: ptr.To(int32(0)),
					},
					{
						Name:      constants.Node,
						Ready:     ptr.To(int32(2)),
						Succeeded: ptr.To(int32(0)),
						Failed:    ptr.To(int32(0)),
						Active:    ptr.To(int32(2)),
						Suspended: ptr.To(int32(0)),
					},
				},
			},
		},
		"succeeded to obtain JobsStatus from JobSet with failed job": {
			registry: fwkplugins.NewRegistry(),
			trainJob: testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "testing").
				Obj(),
			jobSet: testingutil.MakeJobSetWrapper(metav1.NamespaceDefault, "testing").
				ReplicatedJobsStatuses([]jobsetv1alpha2.ReplicatedJobStatus{
					{
						Name:      constants.Node,
						Ready:     0,
						Succeeded: 0,
						Failed:    1,
						Active:    0,
						Suspended: 0,
					},
				}).
				Obj(),
			wantStatus: &trainer.TrainJobStatus{
				JobsStatus: []trainer.JobStatus{
					{
						Name:      constants.Node,
						Ready:     ptr.To(int32(0)),
						Succeeded: ptr.To(int32(0)),
						Failed:    ptr.To(int32(1)),
						Active:    ptr.To(int32(0)),
						Suspended: ptr.To(int32(0)),
					},
				},
			},
		},
		"failed to obtain JobsStatus due to multiple JobsStatusPlugins": {
			registry: fwkplugins.Registry{
				jobset.Name:              jobset.New,
				fakeJobsStatusPluginName: newFakeJobsStatusPlugin,
			},
			wantError: errorTooManyTrainJobStatusPlugin,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			clientBuilder := testingutil.NewClientBuilder()
			if tc.jobSet != nil {
				clientBuilder = clientBuilder.WithObjects(tc.jobSet)
			}
			c := clientBuilder.Build()

			fwk, err := New(ctx, c, tc.registry, testingutil.AsIndex(clientBuilder), nil)
			if err != nil {
				if diff := cmp.Diff(tc.wantError, err, cmpopts.EquateErrors()); len(diff) != 0 {
					t.Errorf("Unexpected error (-want,+got):\n%s", diff)
				}
				return
			}

			gotStatus, gotErr := fwk.RunTrainJobStatusPlugin(ctx, tc.trainJob)
			if diff := cmp.Diff(tc.wantError, gotErr, cmpopts.EquateErrors()); len(diff) != 0 {
				t.Errorf("Unexpected error (-want,+got):\n%s", diff)
			}

			if diff := cmp.Diff(tc.wantStatus, gotStatus); len(diff) != 0 {
				t.Errorf("Unexpected TrainJob status (-want,+got):\n%s", diff)
			}
		})
	}
}

func TestRunPreComponentBuilderPlugins(t *testing.T) {
	cases := map[string]struct {
		registry        fwkplugins.Registry
		runtimeInfo     *runtime.Info
		trainJob        *trainer.TrainJob
		wantError       error
		wantRuntimeInfo *runtime.Info
	}{
		"Pod network and parallel count are synced by jobset plugin": {
			trainJob: testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				Obj(),
			registry: fwkplugins.NewRegistry(),
			runtimeInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					MLPolicySource: testingutil.MakeMLPolicySourceWrapper().Obj(),
				},
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:       constants.Node,
							Count:      ptr.To[int32](2),
							Containers: make([]runtime.Container, 1),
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
													corev1ac.Container().
														WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
			wantRuntimeInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					MLPolicySource: testingutil.MakeMLPolicySourceWrapper().Obj(),
				},
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:       constants.Node,
							Containers: make([]runtime.Container, 1),
							Count:      ptr.To[int32](2),
							Endpoints: func(yield func(string) bool) {
								yield("test-job-node-0-0.test-job")
								yield("test-job-node-0-1.test-job")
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
													corev1ac.Container().
														WithName(constants.Node),
												),
											),
										),
									),
								),
						),
				},
			},
		},
		"am empty registry": {
			trainJob:        testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").Obj(),
			runtimeInfo:     &runtime.Info{},
			wantRuntimeInfo: &runtime.Info{},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			var cancel func()
			ctx, cancel = context.WithCancel(ctx)
			t.Cleanup(cancel)
			cliBuilder := testingutil.NewClientBuilder()
			fwk, err := New(ctx, cliBuilder.Build(), tc.registry, testingutil.AsIndex(cliBuilder), nil)
			if err != nil {
				t.Fatal(err)
			}
			err = fwk.RunPreComponentBuilderPlugins(tc.runtimeInfo, tc.trainJob)
			if diff := cmp.Diff(tc.wantError, err); len(diff) != 0 {
				t.Errorf("Unexpected error (-want,+got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.wantRuntimeInfo, tc.runtimeInfo, testingutil.PodSetEndpointsCmpOpts); len(diff) != 0 {
				t.Errorf("Unexpected runtimeInfo (-want,+got):\n%s", diff)
			}
		})
	}
}

type stubPodSpecPlugin struct {
	name             string
	enforceCalls     int
	enforceInfoCalls int
}

func (s *stubPodSpecPlugin) Name() string { return s.name }

func (s *stubPodSpecPlugin) EnforcePodSpec(podSets runtime.PodSets, _ *trainer.TrainJob) error {
	s.enforceCalls++
	podSets[0].Count = ptr.To[int32](2)
	return nil
}

type stubRuntimePodSpecPlugin struct {
	stubPodSpecPlugin
}

func (s *stubRuntimePodSpecPlugin) EnforceRuntimePodSpec(info *runtime.Info, _ *trainer.TrainJob) error {
	s.enforceInfoCalls++
	info.TemplateSpec.PodSets[0].Count = ptr.To[int32](3)
	return nil
}

type stubRuntimeOnlyPodSpecPlugin struct {
	name             string
	enforceInfoCalls int
	err              error
}

func (s *stubRuntimeOnlyPodSpecPlugin) Name() string { return s.name }

func (s *stubRuntimeOnlyPodSpecPlugin) EnforceRuntimePodSpec(info *runtime.Info, _ *trainer.TrainJob) error {
	s.enforceInfoCalls++
	if s.err != nil {
		return s.err
	}
	if info != nil && len(info.TemplateSpec.PodSets) > 0 {
		info.TemplateSpec.PodSets[0].Count = ptr.To[int32](3)
	}
	return nil
}

func TestRunEnforcePodSpecPlugins(t *testing.T) {
	errRuntime := errors.New("runtime plugin failed")

	cases := map[string]struct {
		runtimeOnly      *stubRuntimeOnlyPodSpecPlugin
		dual             *stubRuntimePodSpecPlugin
		legacy           *stubPodSpecPlugin
		nilInfo          bool
		wantErr          error
		wantCount        int32
		wantRuntimeCalls int
		wantDualInfoCall int
		wantDualLegacy   int
		wantLegacyCalls  int
	}{
		"runtime-aware plugin runs EnforceRuntimePodSpec before legacy-only plugin": {
			dual:             &stubRuntimePodSpecPlugin{stubPodSpecPlugin: stubPodSpecPlugin{name: "runtime-aware"}},
			legacy:           &stubPodSpecPlugin{name: "legacy-only"},
			wantCount:        2,
			wantDualInfoCall: 1,
			wantDualLegacy:   0,
			wantLegacyCalls:  1,
		},
		"runtime-only plugin updates runtime info": {
			runtimeOnly:      &stubRuntimeOnlyPodSpecPlugin{name: "runtime-only"},
			wantCount:        3,
			wantRuntimeCalls: 1,
		},
		"runtime plugin error stops legacy fallback execution": {
			runtimeOnly:      &stubRuntimeOnlyPodSpecPlugin{name: "runtime-err", err: errRuntime},
			legacy:           &stubPodSpecPlugin{name: "legacy-only"},
			wantErr:          errRuntime,
			wantCount:        1,
			wantRuntimeCalls: 1,
			wantLegacyCalls:  0,
		},
		"nil info is a no-op": {
			runtimeOnly:      &stubRuntimeOnlyPodSpecPlugin{name: "runtime-only"},
			legacy:           &stubPodSpecPlugin{name: "legacy-only"},
			nilInfo:          true,
			wantRuntimeCalls: 0,
			wantLegacyCalls:  0,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			clientBuilder := testingutil.NewClientBuilder()

			registry := fwkplugins.Registry{}
			if tc.runtimeOnly != nil {
				p := tc.runtimeOnly
				registry[p.name] = func(_ context.Context, _ client.Client, _ client.FieldIndexer, _ *configapi.Configuration) (framework.Plugin, error) {
					return p, nil
				}
			}
			if tc.dual != nil {
				p := tc.dual
				registry[p.name] = func(_ context.Context, _ client.Client, _ client.FieldIndexer, _ *configapi.Configuration) (framework.Plugin, error) {
					return p, nil
				}
			}
			if tc.legacy != nil {
				p := tc.legacy
				registry[p.name] = func(_ context.Context, _ client.Client, _ client.FieldIndexer, _ *configapi.Configuration) (framework.Plugin, error) {
					return p, nil
				}
			}

			fwk, err := New(ctx, clientBuilder.Build(), registry, testingutil.AsIndex(clientBuilder), nil)
			if err != nil {
				t.Fatal(err)
			}

			var info *runtime.Info
			if !tc.nilInfo {
				info = &runtime.Info{
					TemplateSpec: runtime.TemplateSpec{
						PodSets: []runtime.PodSet{{Name: constants.Node, Count: ptr.To[int32](1)}},
					},
				}
			}

			err = fwk.RunEnforcePodSpecPlugins(info, &trainer.TrainJob{})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Unexpected error: want %v, got %v", tc.wantErr, err)
			}
			if tc.runtimeOnly != nil && tc.runtimeOnly.enforceInfoCalls != tc.wantRuntimeCalls {
				t.Errorf("Expected runtimeOnly enforceInfoCalls=%d, got %d", tc.wantRuntimeCalls, tc.runtimeOnly.enforceInfoCalls)
			}
			if tc.dual != nil && (tc.dual.enforceInfoCalls != tc.wantDualInfoCall || tc.dual.enforceCalls != tc.wantDualLegacy) {
				t.Errorf("Expected dual calls (info=%d, legacy=%d), got (info=%d, legacy=%d)", tc.wantDualInfoCall, tc.wantDualLegacy, tc.dual.enforceInfoCalls, tc.dual.enforceCalls)
			}
			if tc.legacy != nil && tc.legacy.enforceCalls != tc.wantLegacyCalls {
				t.Errorf("Expected legacy enforceCalls=%d, got %d", tc.wantLegacyCalls, tc.legacy.enforceCalls)
			}
			if info != nil && ptr.Deref(info.TemplateSpec.PodSets[0].Count, 0) != tc.wantCount {
				t.Errorf("Expected PodSets[0].Count=%d, got %d", tc.wantCount, ptr.Deref(info.TemplateSpec.PodSets[0].Count, 0))
			}
		})
	}
}

func TestRunEnforceSchedulingPlugins(t *testing.T) {
	// Do not use t.Parallel() — SetFeatureGateDuringTest mutates global state.
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, features.TrainJobWorkloadAwareScheduling, true)
	cases := map[string]struct {
		registry        fwkplugins.Registry
		runtimeInfo     *runtime.Info
		trainJob        *trainer.TrainJob
		wantRuntimeInfo *runtime.Info
	}{
		"WorkloadAwareScheduling plugin is applied to runtime.Info": {
			registry: fwkplugins.NewRegistry(),
			runtimeInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					Scheduling: &trainer.TrainingRuntimeScheduling{},
				},
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{{Name: constants.Node, Count: ptr.To[int32](1)}},
				},
			},
			trainJob: &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "test-job", Namespace: metav1.NamespaceDefault, UID: "uid"}},
			wantRuntimeInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					Scheduling: &trainer.TrainingRuntimeScheduling{},
				},
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{{
						Name:            constants.Node,
						Count:           ptr.To[int32](1),
						SchedulingGroup: corev1ac.PodSchedulingGroup().WithPodGroupName("test-job-e2577dd78b-b6ff97ef4e"),
					}},
				},
			},
		},
		"an empty registry": {
			runtimeInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					Scheduling: &trainer.TrainingRuntimeScheduling{},
				},
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{{Name: constants.Node, Count: ptr.To[int32](1)}},
				},
			},
			trainJob: &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "test-job", Namespace: metav1.NamespaceDefault, UID: "uid"}},
			wantRuntimeInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					Scheduling: &trainer.TrainingRuntimeScheduling{},
				},
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{{Name: constants.Node, Count: ptr.To[int32](1)}},
				},
			},
		},
		"runtime.Info is nil": {
			registry: fwkplugins.NewRegistry(),
			trainJob: &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "test-job", Namespace: metav1.NamespaceDefault, UID: "uid"}},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			clientBuilder := testingutil.WithWorkloadRESTMapping(testingutil.NewClientBuilder())

			fwk, err := New(ctx, clientBuilder.Build(), tc.registry, testingutil.AsIndex(clientBuilder), nil)
			if err != nil {
				t.Fatal(err)
			}
			if err = fwk.RunEnforceSchedulingPlugins(tc.runtimeInfo, tc.trainJob); err != nil {
				t.Fatalf("Unexpected error: %v", err)
			}
			if diff := cmp.Diff(tc.wantRuntimeInfo, tc.runtimeInfo); len(diff) != 0 {
				t.Errorf("Unexpected runtime.Info (-want,+got): %s", diff)
			}
		})
	}
}
