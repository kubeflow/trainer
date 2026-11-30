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
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	corev1 "k8s.io/api/core/v1"
	schedulingv1alpha3 "k8s.io/api/scheduling/v1alpha3"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	"k8s.io/klog/v2/ktesting"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
	jobsetv1alpha2 "sigs.k8s.io/jobset/api/jobset/v1alpha2"
	schedulerpluginsv1alpha1 "sigs.k8s.io/scheduler-plugins/apis/scheduling/v1alpha1"
	volcanov1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	"github.com/kubeflow/trainer/v2/pkg/features"
	testingutil "github.com/kubeflow/trainer/v2/pkg/util/testing"
)

func TestClusterTrainingRuntimeNewObjects(t *testing.T) {

	resRequests := corev1.ResourceList{
		corev1.ResourceCPU: resource.MustParse("1"),
	}

	cases := map[string]struct {
		trainJob               *trainer.TrainJob
		clusterTrainingRuntime *trainer.ClusterTrainingRuntime
		configMap              *corev1.ConfigMap
		wantObjs               []runtime.Object
		wantError              error
	}{
		"succeeded to build PodGroup and JobSet with NumNodes from the Runtime and container from the Trainer.": {
			clusterTrainingRuntime: testingutil.MakeClusterTrainingRuntimeWrapper("test-runtime").RuntimeSpec(
				testingutil.MakeTrainingRuntimeSpecWrapper(testingutil.MakeClusterTrainingRuntimeWrapper("test-runtime").Spec).
					JobSetSpec(
						testingutil.MakeJobSetWrapper("", "").
							DependsOn(constants.Node,
								[]jobsetv1alpha2.DependsOn{
									{
										Name:   constants.DatasetInitializer,
										Status: jobsetv1alpha2.DependencyComplete,
									},
									{
										Name:   constants.ModelInitializer,
										Status: jobsetv1alpha2.DependencyComplete,
									},
								}...,
							).
							Obj().
							Spec,
					).
					Container(constants.DatasetInitializer, constants.DatasetInitializer, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
					Container(constants.ModelInitializer, constants.ModelInitializer, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
					WithMLPolicy(
						testingutil.MakeMLPolicyWrapper().
							WithNumNodes(100).
							Obj(),
					).
					Container(constants.Node, constants.Node, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
					PodGroupPolicyCoschedulingSchedulingTimeout(120).
					Obj(),
			).Obj(),
			trainJob: testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				Suspend(true).
				UID("uid").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Trainer(
					testingutil.MakeTrainJobTrainerWrapper().
						Container("test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
						Obj(),
				).
				Obj(),
			wantObjs: []runtime.Object{
				testingutil.MakeJobSetWrapper(metav1.NamespaceDefault, "test-job").
					ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), "test-job", "uid").
					Suspend(true).
					PodLabel(schedulerpluginsv1alpha1.PodGroupLabel, "test-job").
					Replicas(1, constants.DatasetInitializer, constants.ModelInitializer, constants.Node, constants.Launcher).
					Parallelism(1, constants.DatasetInitializer, constants.ModelInitializer, constants.Launcher).
					Completions(1, constants.DatasetInitializer, constants.ModelInitializer, constants.Launcher).
					NumNodes(100).
					Container(constants.DatasetInitializer, constants.DatasetInitializer, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
					Container(constants.ModelInitializer, constants.ModelInitializer, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
					Container(constants.Node, constants.Node, "test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
					DependsOn(constants.Node,
						[]jobsetv1alpha2.DependsOn{
							{
								Name:   constants.DatasetInitializer,
								Status: jobsetv1alpha2.DependencyComplete,
							},
							{
								Name:   constants.ModelInitializer,
								Status: jobsetv1alpha2.DependencyComplete,
							},
						}...,
					).
					Obj(),
				testingutil.MakeSchedulerPluginsPodGroup(metav1.NamespaceDefault, "test-job").
					ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), "test-job", "uid").
					MinMember(102). // 102 replicas = 100 Trainer nodes + 2 Initializers.
					MinResources(corev1.ResourceList{
						corev1.ResourceCPU: resource.MustParse("102"), // Trainer node has 100 CPUs + 2 CPUs from 2 initializer containers.
					}).
					SchedulingTimeout(120).
					Obj(),
			},
		},
		"succeeded to recover and build PodGroup and JobSet when stale snapshot ConfigMap exists from previous TrainJob": {
			clusterTrainingRuntime: testingutil.MakeClusterTrainingRuntimeWrapper("test-runtime").RuntimeSpec(
				testingutil.MakeTrainingRuntimeSpecWrapper(testingutil.MakeClusterTrainingRuntimeWrapper("test-runtime").Spec).
					JobSetSpec(
						testingutil.MakeJobSetWrapper("", "").
							DependsOn(constants.Node,
								[]jobsetv1alpha2.DependsOn{
									{
										Name:   constants.DatasetInitializer,
										Status: jobsetv1alpha2.DependencyComplete,
									},
									{
										Name:   constants.ModelInitializer,
										Status: jobsetv1alpha2.DependencyComplete,
									},
								}...,
							).
							Obj().
							Spec,
					).
					Container(constants.DatasetInitializer, constants.DatasetInitializer, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
					Container(constants.ModelInitializer, constants.ModelInitializer, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
					WithMLPolicy(
						testingutil.MakeMLPolicyWrapper().
							WithNumNodes(100).
							Obj(),
					).
					Container(constants.Node, constants.Node, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
					PodGroupPolicyCoschedulingSchedulingTimeout(120).
					Obj(),
			).Obj(),
			configMap: &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-job-runtime-snapshot",
					Namespace: metav1.NamespaceDefault,
					OwnerReferences: []metav1.OwnerReference{
						{
							APIVersion: trainer.GroupVersion.String(),
							Kind:       trainer.TrainJobKind,
							Name:       "test-job",
							UID:        "stale-uid-123",
							Controller: ptr.To(true),
						},
					},
				},
				Data: map[string]string{
					runtimeDataKey: "stale-runtime-data",
				},
			},
			trainJob: testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				Suspend(true).
				UID("new-uid-456").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Trainer(
					testingutil.MakeTrainJobTrainerWrapper().
						Container("test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
						Obj(),
				).
				Obj(),
			wantObjs: []runtime.Object{
				testingutil.MakeJobSetWrapper(metav1.NamespaceDefault, "test-job").
					ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), "test-job", "new-uid-456").
					Suspend(true).
					PodLabel(schedulerpluginsv1alpha1.PodGroupLabel, "test-job").
					Replicas(1, constants.DatasetInitializer, constants.ModelInitializer, constants.Node, constants.Launcher).
					Parallelism(1, constants.DatasetInitializer, constants.ModelInitializer, constants.Launcher).
					Completions(1, constants.DatasetInitializer, constants.ModelInitializer, constants.Launcher).
					NumNodes(100).
					Container(constants.DatasetInitializer, constants.DatasetInitializer, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
					Container(constants.ModelInitializer, constants.ModelInitializer, "test:runtime", []string{"runtime"}, []string{"runtime"}, resRequests).
					Container(constants.Node, constants.Node, "test:trainjob", []string{"trainjob"}, []string{"trainjob"}, resRequests).
					DependsOn(constants.Node,
						[]jobsetv1alpha2.DependsOn{
							{
								Name:   constants.DatasetInitializer,
								Status: jobsetv1alpha2.DependencyComplete,
							},
							{
								Name:   constants.ModelInitializer,
								Status: jobsetv1alpha2.DependencyComplete,
							},
						}...,
					).
					Obj(),
				testingutil.MakeSchedulerPluginsPodGroup(metav1.NamespaceDefault, "test-job").
					ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), "test-job", "new-uid-456").
					MinMember(102). // 102 replicas = 100 Trainer nodes + 2 Initializers.
					MinResources(corev1.ResourceList{
						corev1.ResourceCPU: resource.MustParse("102"), // Trainer node has 100 CPUs + 2 CPUs from 2 initializer containers.
					}).
					SchedulingTimeout(120).
					Obj(),
			},
		},
		"missing trainingRuntime resource": {
			trainJob: testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				UID("uid").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Trainer(
					testingutil.MakeTrainJobTrainerWrapper().
						Obj(),
				).
				Obj(),
			wantError: errorNotFoundSpecifiedClusterTrainingRuntime,
		},
	}
	cmpOpts := []cmp.Option{
		cmpopts.SortSlices(func(a, b runtime.Object) bool {
			return a.GetObjectKind().GroupVersionKind().String() < b.GetObjectKind().GroupVersionKind().String()
		}),
		cmpopts.EquateEmpty(),
		cmpopts.SortMaps(func(a, b string) bool { return a < b }),
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			clientBuilder := testingutil.NewClientBuilder()
			if tc.clusterTrainingRuntime != nil {
				clientBuilder.WithObjects(tc.clusterTrainingRuntime)
			}
			if tc.configMap != nil {
				clientBuilder.WithObjects(tc.configMap)
			}
			c := clientBuilder.Build()

			trainingRuntime, err := NewTrainingRuntime(ctx, c, testingutil.AsIndex(clientBuilder), nil)
			if err != nil {
				t.Fatal(err)
			}
			var ok bool
			trainingRuntimeFactory, ok = trainingRuntime.(*TrainingRuntime)
			if !ok {
				t.Fatal("Failed type assertion from Runtime interface to TrainingRuntime")
			}

			clTrainingRuntime, err := NewClusterTrainingRuntime(ctx, c, testingutil.AsIndex(clientBuilder), nil)
			if err != nil {
				t.Fatal(err)
			}

			objs, err := clTrainingRuntime.NewObjects(ctx, tc.trainJob)
			if diff := cmp.Diff(tc.wantError, err, cmpopts.EquateErrors()); len(diff) != 0 {
				t.Errorf("Unexpected error (-want,+got):\n%s", diff)
			}

			resultObjs, err := testingutil.ToObject(c.Scheme(), objs...)
			if err != nil {
				t.Errorf("Pipeline built unrecognizable objects: %v", err)
			}

			if diff := cmp.Diff(tc.wantObjs, resultObjs, cmpOpts...); len(diff) != 0 {
				t.Errorf("Unexpected objects (-want,+got):\n%s", diff)
			}

			if tc.configMap != nil && tc.wantError == nil {
				snapshotCM := &corev1.ConfigMap{}
				cmKey := client.ObjectKey{
					Name:      tc.trainJob.Name + runtimeSnapshotSuffix,
					Namespace: tc.trainJob.Namespace,
				}
				if err := c.Get(ctx, cmKey, snapshotCM); err != nil {
					t.Errorf("Expected snapshot ConfigMap to exist after NewObjects, got err: %v", err)
				} else {
					if len(snapshotCM.OwnerReferences) != 1 {
						t.Errorf("Expected snapshot ConfigMap to have exactly 1 owner reference, got %d", len(snapshotCM.OwnerReferences))
					}
					if owner := metav1.GetControllerOf(snapshotCM); owner == nil || owner.UID != tc.trainJob.UID {
						t.Errorf("Expected snapshot ConfigMap to be owned by %s, got owner: %+v", tc.trainJob.UID, owner)
					}
					if snapshotCM.Data[runtimeDataKey] == tc.configMap.Data[runtimeDataKey] {
						t.Errorf("Expected snapshot ConfigMap data to be refreshed from live runtime, but still had stale data")
					}
				}
			}
		})
	}
}

func TestClusterTrainingRuntimeDeleteObjects(t *testing.T) {
	errGetPodGroup := errors.New("failed to get the PodGroup")

	failedTrainJob := func(name string) *trainer.TrainJob {
		return testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, name).
			UID("uid").
			RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
			Conditions(metav1.Condition{Type: trainer.TrainJobFailed, Status: metav1.ConditionTrue}).
			Obj()
	}
	runningTrainJob := func(name string) *trainer.TrainJob {
		return testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, name).
			UID("uid").
			RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
			Obj()
	}
	ownedPodGroup := func(name string) *volcanov1beta1.PodGroup {
		// No TypeMeta: Delete() returns whatever the fake client's Get() populates,
		// which (like a real client) leaves TypeMeta unset on a typed object.
		pg := testingutil.MakeVolcanoPodGroup(metav1.NamespaceDefault, name).
			ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), name, "uid").
			Obj()
		pg.TypeMeta = metav1.TypeMeta{}
		return pg
	}

	cases := map[string]struct {
		trainJob       *trainer.TrainJob
		podGroup       *volcanov1beta1.PodGroup
		podGroupGetErr error
		wantObjs       []client.Object
		wantErr        error
	}{
		"failed TrainJob returns its PodGroup, without the runtime existing": {
			trainJob: failedTrainJob("test-job"),
			podGroup: ownedPodGroup("test-job"),
			wantObjs: []client.Object{ownedPodGroup("test-job")},
		},
		"running TrainJob returns nothing": {
			trainJob: runningTrainJob("test-job"),
			podGroup: ownedPodGroup("test-job"),
			wantObjs: nil,
		},
		"failed TrainJob without a PodGroup returns nothing": {
			trainJob: failedTrainJob("test-job"),
			wantObjs: nil,
		},
		"failed read of the PodGroup is returned so the reconcile is retried": {
			trainJob:       failedTrainJob("test-job"),
			podGroup:       ownedPodGroup("test-job"),
			podGroupGetErr: errGetPodGroup,
			wantErr:        errGetPodGroup,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			ctx, cancel := context.WithCancel(ctx)
			t.Cleanup(cancel)

			// The runtime is deliberately not created: DeleteObjects must not need it.
			clientBuilder := testingutil.WithVolcanoPodGroupRESTMapping(testingutil.NewClientBuilder())
			if tc.podGroup != nil {
				clientBuilder.WithObjects(tc.podGroup)
			}
			if tc.podGroupGetErr != nil {
				clientBuilder.WithInterceptorFuncs(interceptor.Funcs{
					Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						if _, ok := obj.(*volcanov1beta1.PodGroup); ok {
							return tc.podGroupGetErr
						}
						return c.Get(ctx, key, obj, opts...)
					},
				})
			}
			c := clientBuilder.Build()

			// ClusterTrainingRuntime requires TrainingRuntime to be initialized first.
			if _, err := NewTrainingRuntime(ctx, c, testingutil.AsIndex(clientBuilder), nil); err != nil {
				t.Fatal(err)
			}
			rt, err := NewClusterTrainingRuntime(ctx, c, testingutil.AsIndex(clientBuilder), nil)
			if err != nil {
				t.Fatal(err)
			}
			gotObjs, err := rt.DeleteObjects(ctx, tc.trainJob)
			if diff := cmp.Diff(tc.wantErr, err, cmpopts.EquateErrors()); len(diff) != 0 {
				t.Errorf("Unexpected error (-want,+got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.wantObjs, gotObjs, cmpopts.IgnoreFields(metav1.ObjectMeta{}, "ResourceVersion")); len(diff) != 0 {
				t.Errorf("Unexpected objects (-want,+got):\n%s", diff)
			}
		})
	}
}

func TestClusterTrainingRuntimeValidateObjects(t *testing.T) {
	// Do not use t.Parallel() — SetFeatureGateDuringTest mutates global state.
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, features.TrainJobWorkloadAwareScheduling, true)
	validRuntime := testingutil.MakeClusterTrainingRuntimeWrapper("test-runtime").Obj()
	staleSnapshot := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-job-runtime-snapshot",
			Namespace: metav1.NamespaceDefault,
			OwnerReferences: []metav1.OwnerReference{{
				UID:        "uid-deleted-test-job",
				Controller: ptr.To(true),
			}},
		},
	}
	recreatedTrainJob := testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
		UID("uid-test-job").
		RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
		Obj()

	deprecatedRuntime := testingutil.MakeClusterTrainingRuntimeWrapper("deprecated-runtime").Obj()
	deprecatedRuntime.Labels = map[string]string{
		constants.LabelSupport: constants.SupportDeprecated,
	}

	cases := map[string]struct {
		trainJob        *trainer.TrainJob
		oldTrainJob     *trainer.TrainJob
		existingRuntime *trainer.ClusterTrainingRuntime
		existingObjects []client.Object
		wantErrs        field.ErrorList
		wantWarnings    admission.Warnings
	}{
		"succeeds when runtime exists and is valid": {
			trainJob: testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Obj(),
			existingRuntime: validRuntime,
			wantErrs:        nil,
			wantWarnings:    nil,
		},
		"returns field error when runtime does not exist": {
			trainJob: testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "nonexistent-runtime").
				Obj(),
			existingRuntime: nil,
			wantErrs: field.ErrorList{
				field.Invalid(field.NewPath("spec", "runtimeRef"), trainer.RuntimeRef{
					Name:     "nonexistent-runtime",
					APIGroup: ptr.To(trainer.GroupVersion.Group),
					Kind:     ptr.To(trainer.ClusterTrainingRuntimeKind),
				}, ""),
			},
			wantWarnings: nil,
		},
		"returns warning when runtime is deprecated": {
			trainJob: testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "deprecated-runtime").
				Obj(),
			existingRuntime: deprecatedRuntime,
			wantErrs:        nil,
			wantWarnings: admission.Warnings{
				`Referenced ClusterTrainingRuntime "deprecated-runtime" is deprecated and will be removed in a future release of Kubeflow Trainer. See runtime deprecation policy: ` + constants.RuntimeDeprecationPolicyURL,
			},
		},
		"returns field error when TrainJob sets resourceClaimsPerNode and runtime sets Job-level resourceClaims": {
			trainJob: testingutil.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "test-runtime").
				Trainer(testingutil.MakeTrainJobTrainerWrapper().
					ResourceClaimsPerNode(trainer.TrainerResourceClaim{Name: "gpu", ResourceClaimTemplateName: "gpu-template"}).
					Obj()).
				Obj(),
			existingRuntime: testingutil.MakeClusterTrainingRuntimeWrapper("test-runtime").
				RuntimeSpec(testingutil.MakeTrainingRuntimeSpecWrapper(testingutil.MakeClusterTrainingRuntimeWrapper("test-runtime").Obj().Spec).
					Scheduling(&trainer.TrainingRuntimeScheduling{
						ReplicatedJobs: []trainer.ReplicatedJobScheduling{
							{TargetReplicatedJobs: []string{constants.DatasetInitializer, constants.ModelInitializer}},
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
					Obj()).
				Obj(),
			wantErrs: field.ErrorList{
				field.Forbidden(field.NewPath("spec", "trainer", "resourceClaimsPerNode"), ""),
			},
		},
		"succeeds on create when the snapshot of a deleted TrainJob still exists": {
			trainJob:        recreatedTrainJob,
			existingRuntime: validRuntime,
			existingObjects: []client.Object{staleSnapshot},
			wantErrs:        nil,
		},
		"returns internal error on update when the snapshot belongs to another TrainJob": {
			trainJob:        recreatedTrainJob,
			oldTrainJob:     recreatedTrainJob,
			existingRuntime: validRuntime,
			existingObjects: []client.Object{staleSnapshot},
			wantErrs: field.ErrorList{
				field.InternalError(field.NewPath("spec", "runtimeRef"), errors.New("unable to get runtime snapshot: invalid runtime snapshot: a snapshot configmap exists but is owned by another object")),
			},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)

			clientBuilder := testingutil.WithWorkloadRESTMapping(testingutil.NewClientBuilder())
			if tc.existingRuntime != nil {
				clientBuilder = clientBuilder.WithObjects(tc.existingRuntime)
			}
			clientBuilder = clientBuilder.WithObjects(tc.existingObjects...)
			c := clientBuilder.Build()

			// Initialize the runtime factory (ClusterTrainingRuntime requires TrainingRuntime to be initialized first)
			_, err := NewTrainingRuntime(ctx, c, testingutil.AsIndex(clientBuilder), nil)
			if err != nil {
				t.Fatalf("Failed to initialize TrainingRuntime: %v", err)
			}

			clTrainingRuntime, err := NewClusterTrainingRuntime(ctx, c, testingutil.AsIndex(clientBuilder), nil)
			if err != nil {
				t.Fatal(err)
			}

			warnings, fieldErrors := clTrainingRuntime.ValidateObjects(ctx, tc.oldTrainJob, tc.trainJob)

			if diff := cmp.Diff(tc.wantErrs, fieldErrors,
				cmpopts.IgnoreFields(field.Error{}, "Detail"),
				cmp.FilterPath(func(p cmp.Path) bool {
					sf, ok := p.Last().(cmp.StructField)
					return ok && sf.Name() == "BadValue"
				}, cmp.Transformer("ErrorString", func(v any) any {
					if err, ok := v.(error); ok {
						return err.Error()
					}
					return v
				}))); diff != "" {
				t.Errorf("Unexpected field errors (-want,+got):\n%s", diff)
			}

			if diff := cmp.Diff(tc.wantWarnings, warnings); diff != "" {
				t.Errorf("Unexpected warnings (-want,+got):\n%s", diff)
			}
		})
	}
}
