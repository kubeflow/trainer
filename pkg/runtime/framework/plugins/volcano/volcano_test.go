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

package volcano

import (
	"cmp"
	"context"
	"errors"
	"strconv"
	"testing"

	gocmp "github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	schedulingv1 "k8s.io/api/scheduling/v1"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	apiruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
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
	volcanov1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/apply"
	"github.com/kubeflow/trainer/v2/pkg/runtime"
	"github.com/kubeflow/trainer/v2/pkg/runtime/framework"
	utiltesting "github.com/kubeflow/trainer/v2/pkg/util/testing"
)

func TestVolcano(t *testing.T) {
	objCmpOpts := []gocmp.Option{
		cmpopts.SortSlices(func(a, b apiruntime.Object) int {
			return cmp.Compare(a.GetObjectKind().GroupVersionKind().String(), b.GetObjectKind().GroupVersionKind().String())
		}),
		cmpopts.SortSlices(func(a, b corev1.EnvVar) int { return cmp.Compare(a.Name, b.Name) }),
	}

	errorGetPodGroup := errors.New("error when getting existing PodGroup")

	jobSetSpecApply, err := apply.FromTypedObjWithFields[jobsetv1alpha2ac.JobSetSpecApplyConfiguration](&jobsetv1alpha2.JobSet{
		TypeMeta: metav1.TypeMeta{
			APIVersion: jobsetv1alpha2.GroupVersion.String(),
			Kind:       "JobSet",
		},
		Spec: jobsetv1alpha2.JobSetSpec{
			ReplicatedJobs: []jobsetv1alpha2.ReplicatedJob{
				{
					Name: "launcher",
					Template: batchv1.JobTemplateSpec{
						Spec: batchv1.JobSpec{
							Template: corev1.PodTemplateSpec{
								Spec: corev1.PodSpec{
									PriorityClassName: "high-priority",
								},
							},
						},
					},
				},
			},
		},
	}, "spec")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	createBaseInfo := &runtime.Info{
		TemplateSpec: runtime.TemplateSpec{
			ObjApply: jobSetSpecApply,
			PodSets: []runtime.PodSet{
				{
					Name:  "launcher",
					Count: ptr.To[int32](1),
					SinglePodRequests: corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("300m"),
						corev1.ResourceMemory: resource.MustParse("1Gi"),
					},
				},
				{
					Name:  "worker",
					Count: ptr.To[int32](4),
					SinglePodRequests: corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("500m"),
						corev1.ResourceMemory: resource.MustParse("0.5Gi"),
					},
				},
			},
		},
	}

	cases := map[string]struct {
		trainJob                   *trainer.TrainJob
		info                       *runtime.Info
		objs                       []client.Object
		expectInfo                 *runtime.Info
		expectObjs                 []apiruntime.Object
		expectEnforcePodGroupError error
		expectBuildError           error
	}{
		"Test nil info": {},
		"inject group-name annotation": {
			trainJob: &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "test-trainjob"}},
			info: &runtime.Info{
				Scheduler: &runtime.Scheduler{},
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Volcano: &trainer.VolcanoPodGroupPolicySource{},
						},
					},
				},
			},
			objs: []client.Object{},
			expectInfo: &runtime.Info{
				Scheduler: &runtime.Scheduler{
					PodAnnotations: map[string]string{
						volcanov1beta1.KubeGroupNameAnnotationKey: "test-trainjob",
					},
				},
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Volcano: &trainer.VolcanoPodGroupPolicySource{},
						},
					},
				},
			},
			expectObjs: []apiruntime.Object{
				&volcanov1beta1.PodGroup{
					TypeMeta: metav1.TypeMeta{
						APIVersion: volcanov1beta1.SchemeGroupVersion.String(),
						Kind:       "PodGroup",
					},
					ObjectMeta: metav1.ObjectMeta{
						Name: "test-trainjob",
						OwnerReferences: []metav1.OwnerReference{
							{
								APIVersion:         trainer.GroupVersion.String(),
								Kind:               trainer.TrainJobKind,
								Name:               "test-trainjob",
								UID:                types.UID(""),
								Controller:         ptr.To(true),
								BlockOwnerDeletion: ptr.To(true),
							},
						},
					},
					Spec: volcanov1beta1.PodGroupSpec{
						MinResources: &corev1.ResourceList{},
					},
				},
			},
			expectEnforcePodGroupError: nil,
			expectBuildError:           nil,
		},
		"PodGroup exists and trainjob not suspended": {
			trainJob: &trainer.TrainJob{
				ObjectMeta: metav1.ObjectMeta{Name: "job-exist-running", Namespace: "test-ns", UID: "1"},
				Spec:       trainer.TrainJobSpec{Suspend: ptr.To(false)},
			},
			info: &runtime.Info{
				TemplateSpec: createBaseInfo.TemplateSpec,
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Volcano: &trainer.VolcanoPodGroupPolicySource{},
						},
					},
				},
				Scheduler: &runtime.Scheduler{},
			},
			objs: []client.Object{
				&volcanov1beta1.PodGroup{
					ObjectMeta: metav1.ObjectMeta{Name: "job-exist-running", Namespace: "test-ns"},
				},
			},
			expectInfo: &runtime.Info{
				TemplateSpec: createBaseInfo.TemplateSpec,
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Volcano: &trainer.VolcanoPodGroupPolicySource{},
						},
					},
				},
				Scheduler: &runtime.Scheduler{
					PodAnnotations: map[string]string{
						volcanov1beta1.KubeGroupNameAnnotationKey: "job-exist-running",
					},
				},
			},
			expectObjs:                 nil,
			expectEnforcePodGroupError: nil,
			expectBuildError:           nil,
		},
		"PodGroup exists and trainjob suspended": {
			trainJob: &trainer.TrainJob{
				ObjectMeta: metav1.ObjectMeta{Name: "job-update", Namespace: "test-ns", UID: "2"},
				Spec:       trainer.TrainJobSpec{Suspend: ptr.To(true)},
			},
			info: &runtime.Info{
				TemplateSpec: createBaseInfo.TemplateSpec,
				Annotations: map[string]string{
					"scheduling.volcano.sh/queue-name": "q1",
				},
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Volcano: &trainer.VolcanoPodGroupPolicySource{
								NetworkTopology: &volcanov1beta1.NetworkTopologySpec{
									Mode:               volcanov1beta1.HardNetworkTopologyMode,
									HighestTierAllowed: ptr.To(1),
								},
							},
						},
					},
				},
				Scheduler: &runtime.Scheduler{},
			},
			objs: []client.Object{
				&volcanov1beta1.PodGroup{ObjectMeta: metav1.ObjectMeta{Name: "job-update", Namespace: "test-ns"}},
			},
			expectInfo: &runtime.Info{
				TemplateSpec: createBaseInfo.TemplateSpec,
				Annotations: map[string]string{
					"scheduling.volcano.sh/queue-name": "q1",
				},
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Volcano: &trainer.VolcanoPodGroupPolicySource{
								NetworkTopology: &volcanov1beta1.NetworkTopologySpec{
									Mode:               volcanov1beta1.HardNetworkTopologyMode,
									HighestTierAllowed: ptr.To(1),
								},
							},
						},
					},
				},
				Scheduler: &runtime.Scheduler{
					PodAnnotations: map[string]string{
						volcanov1beta1.KubeGroupNameAnnotationKey: "job-update",
					},
				},
			},
			// Build() defers entirely to Delete() while suspended (see the comment in
			// Build() on the oscillation this avoids), so it must not (re)apply the
			// PodGroup here even though one already exists.
			expectObjs:                 nil,
			expectEnforcePodGroupError: nil,
			expectBuildError:           nil,
		},
		"PodGroup does not exist and trainjob suspended": {
			trainJob: &trainer.TrainJob{
				ObjectMeta: metav1.ObjectMeta{Name: "job-suspended-new", Namespace: "test-ns", UID: "4"},
				Spec:       trainer.TrainJobSpec{Suspend: ptr.To(true)},
			},
			info: &runtime.Info{
				TemplateSpec: createBaseInfo.TemplateSpec,
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Volcano: &trainer.VolcanoPodGroupPolicySource{},
						},
					},
				},
				Scheduler: &runtime.Scheduler{},
			},
			objs: nil,
			expectInfo: &runtime.Info{
				TemplateSpec: createBaseInfo.TemplateSpec,
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Volcano: &trainer.VolcanoPodGroupPolicySource{},
						},
					},
				},
				Scheduler: &runtime.Scheduler{
					PodAnnotations: map[string]string{
						volcanov1beta1.KubeGroupNameAnnotationKey: "job-suspended-new",
					},
				},
			},
			// Regression guard for the create/delete oscillation: a suspended TrainJob
			// whose PodGroup was already removed (e.g. by Delete()) must not have it
			// recreated on the next reconcile while still suspended.
			expectObjs:                 nil,
			expectEnforcePodGroupError: nil,
			expectBuildError:           nil,
		},
		"PodGroup does not exist and trainjob resumed from suspend": {
			trainJob: &trainer.TrainJob{
				ObjectMeta: metav1.ObjectMeta{Name: "job-resumed", Namespace: "test-ns", UID: "5"},
				Spec:       trainer.TrainJobSpec{Suspend: ptr.To(false)},
			},
			info: &runtime.Info{
				TemplateSpec: createBaseInfo.TemplateSpec,
				Annotations: map[string]string{
					"scheduling.volcano.sh/queue-name": "q1",
				},
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Volcano: &trainer.VolcanoPodGroupPolicySource{
								NetworkTopology: &volcanov1beta1.NetworkTopologySpec{
									Mode:               volcanov1beta1.HardNetworkTopologyMode,
									HighestTierAllowed: ptr.To(1),
								},
							},
						},
					},
				},
				Scheduler: &runtime.Scheduler{},
			},
			objs: nil,
			expectInfo: &runtime.Info{
				TemplateSpec: createBaseInfo.TemplateSpec,
				Annotations: map[string]string{
					"scheduling.volcano.sh/queue-name": "q1",
				},
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Volcano: &trainer.VolcanoPodGroupPolicySource{
								NetworkTopology: &volcanov1beta1.NetworkTopologySpec{
									Mode:               volcanov1beta1.HardNetworkTopologyMode,
									HighestTierAllowed: ptr.To(1),
								},
							},
						},
					},
				},
				Scheduler: &runtime.Scheduler{
					PodAnnotations: map[string]string{
						volcanov1beta1.KubeGroupNameAnnotationKey: "job-resumed",
					},
				},
			},
			// Once resumed, Build() must recreate the PodGroup exactly as if this were
			// a first-time create: no state carries over from before it was deleted
			// while suspended. Queue and NetworkTopology are included here to confirm
			// they are (re)applied on resume, not just MinMember/MinResources.
			expectObjs: []apiruntime.Object{
				&volcanov1beta1.PodGroup{
					TypeMeta: metav1.TypeMeta{
						APIVersion: volcanov1beta1.SchemeGroupVersion.String(),
						Kind:       "PodGroup",
					},
					ObjectMeta: metav1.ObjectMeta{
						Name:      "job-resumed",
						Namespace: "test-ns",
						OwnerReferences: []metav1.OwnerReference{
							{
								APIVersion:         trainer.GroupVersion.String(),
								Kind:               trainer.TrainJobKind,
								Name:               "job-resumed",
								UID:                types.UID(strconv.Itoa(5)),
								Controller:         ptr.To(true),
								BlockOwnerDeletion: ptr.To(true),
							},
						},
					},
					Spec: volcanov1beta1.PodGroupSpec{
						MinMember: 5,
						MinResources: &corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("2300m"),
							corev1.ResourceMemory: resource.MustParse("3Gi"),
						},
						Queue:             "q1",
						PriorityClassName: "high-priority",
						NetworkTopology: &volcanov1beta1.NetworkTopologySpec{
							Mode:               volcanov1beta1.HardNetworkTopologyMode,
							HighestTierAllowed: ptr.To(1),
						},
					},
				},
			},
			expectEnforcePodGroupError: nil,
			expectBuildError:           nil,
		},
		"Error when getting existing PodGroup": {
			trainJob: &trainer.TrainJob{
				ObjectMeta: metav1.ObjectMeta{Name: "job-error", Namespace: "test-ns", UID: "3"},
				Spec:       trainer.TrainJobSpec{Suspend: ptr.To(false)},
			},
			info: &runtime.Info{
				TemplateSpec: createBaseInfo.TemplateSpec,
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Volcano: &trainer.VolcanoPodGroupPolicySource{},
						},
					},
				},
				Scheduler: &runtime.Scheduler{},
			},
			objs: nil,
			expectInfo: &runtime.Info{
				TemplateSpec: createBaseInfo.TemplateSpec,
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Volcano: &trainer.VolcanoPodGroupPolicySource{},
						},
					},
				},
				Scheduler: &runtime.Scheduler{
					PodAnnotations: map[string]string{
						volcanov1beta1.KubeGroupNameAnnotationKey: "job-error",
					},
				},
			},
			expectObjs:                 nil,
			expectEnforcePodGroupError: nil,
			expectBuildError:           errorGetPodGroup,
		},
		"NetworkTopology with empty Mode omits Mode": {
			trainJob: &trainer.TrainJob{
				ObjectMeta: metav1.ObjectMeta{Name: "job-nt-empty-mode", Namespace: "test-ns", UID: "6"},
				Spec:       trainer.TrainJobSpec{Suspend: ptr.To(false)},
			},
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  "node",
							Count: ptr.To[int32](2),
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("1"),
							},
						},
					},
				},
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Volcano: &trainer.VolcanoPodGroupPolicySource{
								NetworkTopology: &volcanov1beta1.NetworkTopologySpec{
									HighestTierAllowed: ptr.To(1),
								},
							},
						},
					},
				},
				Scheduler: &runtime.Scheduler{},
			},
			expectInfo: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  "node",
							Count: ptr.To[int32](2),
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("1"),
							},
						},
					},
				},
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Volcano: &trainer.VolcanoPodGroupPolicySource{
								NetworkTopology: &volcanov1beta1.NetworkTopologySpec{
									HighestTierAllowed: ptr.To(1),
								},
							},
						},
					},
				},
				Scheduler: &runtime.Scheduler{
					PodAnnotations: map[string]string{
						volcanov1beta1.KubeGroupNameAnnotationKey: "job-nt-empty-mode",
					},
				},
			},
			expectObjs: []apiruntime.Object{
				&volcanov1beta1.PodGroup{
					TypeMeta: metav1.TypeMeta{
						APIVersion: volcanov1beta1.SchemeGroupVersion.String(),
						Kind:       "PodGroup",
					},
					ObjectMeta: metav1.ObjectMeta{
						Name:      "job-nt-empty-mode",
						Namespace: "test-ns",
						OwnerReferences: []metav1.OwnerReference{
							{
								APIVersion:         trainer.GroupVersion.String(),
								Kind:               trainer.TrainJobKind,
								Name:               "job-nt-empty-mode",
								UID:                types.UID("6"),
								Controller:         ptr.To(true),
								BlockOwnerDeletion: ptr.To(true),
							},
						},
					},
					Spec: volcanov1beta1.PodGroupSpec{
						MinMember: 2,
						MinResources: &corev1.ResourceList{
							corev1.ResourceCPU: resource.MustParse("2"),
						},
						NetworkTopology: &volcanov1beta1.NetworkTopologySpec{
							HighestTierAllowed: ptr.To(1),
						},
					},
				},
			},
		},
		"PodSet with nil Count does not panic": {
			trainJob: &trainer.TrainJob{
				ObjectMeta: metav1.ObjectMeta{Name: "job-nil-count", Namespace: "test-ns", UID: "7"},
				Spec:       trainer.TrainJobSpec{Suspend: ptr.To(false)},
			},
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  "node",
							Count: nil,
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("1"),
							},
						},
					},
				},
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Volcano: &trainer.VolcanoPodGroupPolicySource{},
						},
					},
				},
				Scheduler: &runtime.Scheduler{},
			},
			expectInfo: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  "node",
							Count: nil,
							SinglePodRequests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("1"),
							},
						},
					},
				},
				RuntimePolicy: runtime.RuntimePolicy{
					PodGroupPolicy: &trainer.PodGroupPolicy{
						PodGroupPolicySource: trainer.PodGroupPolicySource{
							Volcano: &trainer.VolcanoPodGroupPolicySource{},
						},
					},
				},
				Scheduler: &runtime.Scheduler{
					PodAnnotations: map[string]string{
						volcanov1beta1.KubeGroupNameAnnotationKey: "job-nil-count",
					},
				},
			},
			expectObjs: []apiruntime.Object{
				&volcanov1beta1.PodGroup{
					TypeMeta: metav1.TypeMeta{
						APIVersion: volcanov1beta1.SchemeGroupVersion.String(),
						Kind:       "PodGroup",
					},
					ObjectMeta: metav1.ObjectMeta{
						Name:      "job-nil-count",
						Namespace: "test-ns",
						OwnerReferences: []metav1.OwnerReference{
							{
								APIVersion:         trainer.GroupVersion.String(),
								Kind:               trainer.TrainJobKind,
								Name:               "job-nil-count",
								UID:                types.UID("7"),
								Controller:         ptr.To(true),
								BlockOwnerDeletion: ptr.To(true),
							},
						},
					},
					Spec: volcanov1beta1.PodGroupSpec{
						MinMember:    0,
						MinResources: &corev1.ResourceList{},
					},
				},
			},
		},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			var cancel func()
			ctx, cancel = context.WithCancel(ctx)
			t.Cleanup(cancel)

			clientBuilder := utiltesting.NewClientBuilder().WithObjects(c.objs...)

			if name == "Error when getting existing PodGroup" {
				clientBuilder.WithInterceptorFuncs(interceptor.Funcs{
					Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						return errorGetPodGroup
					},
				})
			}

			cli := clientBuilder.Build()
			plugin, err := New(ctx, cli, utiltesting.AsIndex(clientBuilder), nil)
			if err != nil {
				t.Fatalf("Failed to create plugin: %v", err)
			}

			// Test EnforcePodGroupPolicy
			err = plugin.(framework.EnforcePodGroupPolicyPlugin).EnforcePodGroupPolicy(c.info, c.trainJob)

			if diff := gocmp.Diff(c.expectEnforcePodGroupError, err, cmpopts.EquateErrors()); len(diff) != 0 {
				t.Errorf("Unexpected error from EnforcePodGroupPolicy (-want,+got):\n%s", diff)
			}
			if diff := gocmp.Diff(c.expectInfo, c.info,
				cmpopts.SortSlices(func(a, b string) bool { return a < b }),
				cmpopts.SortMaps(func(a, b int) bool { return a < b }),
			); len(diff) != 0 {
				t.Errorf("Unexpected info from EnforcePodGroupPolicy (-want,+got):\n%s", diff)
			}

			// Test Build
			var objs []apiruntime.ApplyConfiguration
			objs, err = plugin.(framework.ComponentBuilderPlugin).Build(ctx, c.info, c.trainJob)
			if diff := gocmp.Diff(c.expectBuildError, err, cmpopts.EquateErrors()); len(diff) != 0 {
				t.Errorf("Unexpected error from Build (-want, +got): %s", diff)
			}

			// Convert objects and compare
			var typedObjs []apiruntime.Object
			typedObjs, err = utiltesting.ToObject(cli.Scheme(), objs...)
			if err != nil {
				t.Errorf("Failed to convert object: %v", err)
			}
			if diff := gocmp.Diff(c.expectObjs, typedObjs, objCmpOpts...); len(diff) != 0 {
				t.Errorf("Unexpected objects from Build (-want, +got): %s", diff)
			}
		})
	}
}

func TestVolcanoDelete(t *testing.T) {
	errorGetPodGroup := errors.New("error when getting existing PodGroup")

	ownedPodGroup := &volcanov1beta1.PodGroup{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-trainjob",
			Namespace: "test-ns",
			OwnerReferences: []metav1.OwnerReference{
				{
					APIVersion:         trainer.GroupVersion.String(),
					Kind:               trainer.TrainJobKind,
					Name:               "test-trainjob",
					UID:                types.UID("1"),
					Controller:         ptr.To(true),
					BlockOwnerDeletion: ptr.To(true),
				},
			},
		},
	}
	notOwnedPodGroup := &volcanov1beta1.PodGroup{
		ObjectMeta: metav1.ObjectMeta{Name: "test-trainjob", Namespace: "test-ns"},
	}

	failedTrainJob := &trainer.TrainJob{
		ObjectMeta: metav1.ObjectMeta{Name: "test-trainjob", Namespace: "test-ns", UID: "1"},
		Status: trainer.TrainJobStatus{
			Conditions: []metav1.Condition{
				{Type: trainer.TrainJobFailed, Status: metav1.ConditionTrue},
			},
		},
	}

	cases := map[string]struct {
		trainJob      *trainer.TrainJob
		objs          []client.Object
		withError     bool
		withNoKindErr bool
		// crdNotInstalled builds a client whose REST mapper does not know the PodGroup kind,
		// as on a cluster without Volcano.
		crdNotInstalled bool
		wantObjs        []client.Object
	}{
		"nil trainjob": {
			trainJob: nil,
			objs:     []client.Object{ownedPodGroup},
			wantObjs: nil,
		},
		"running trainjob is not touched": {
			trainJob: &trainer.TrainJob{
				ObjectMeta: metav1.ObjectMeta{Name: "test-trainjob", Namespace: "test-ns", UID: "1"},
			},
			objs:     []client.Object{ownedPodGroup},
			wantObjs: nil,
		},
		"complete trainjob returns its PodGroup": {
			trainJob: &trainer.TrainJob{
				ObjectMeta: metav1.ObjectMeta{Name: "test-trainjob", Namespace: "test-ns", UID: "1"},
				Status: trainer.TrainJobStatus{
					Conditions: []metav1.Condition{
						{Type: trainer.TrainJobComplete, Status: metav1.ConditionTrue},
					},
				},
			},
			objs:     []client.Object{ownedPodGroup},
			wantObjs: []client.Object{ownedPodGroup},
		},
		"failed trainjob returns its PodGroup": {
			trainJob: failedTrainJob,
			objs:     []client.Object{ownedPodGroup},
			wantObjs: []client.Object{ownedPodGroup},
		},
		"suspended trainjob returns its PodGroup": {
			trainJob: &trainer.TrainJob{
				ObjectMeta: metav1.ObjectMeta{Name: "test-trainjob", Namespace: "test-ns", UID: "1"},
				Spec:       trainer.TrainJobSpec{Suspend: ptr.To(true)},
			},
			objs:     []client.Object{ownedPodGroup},
			wantObjs: []client.Object{ownedPodGroup},
		},
		"suspend field nil defaults to not-suspended": {
			trainJob: &trainer.TrainJob{
				ObjectMeta: metav1.ObjectMeta{Name: "test-trainjob", Namespace: "test-ns", UID: "1"},
			},
			objs:     []client.Object{ownedPodGroup},
			wantObjs: nil,
		},
		"PodGroup already deleted is idempotent": {
			trainJob: failedTrainJob,
			objs:     nil,
			wantObjs: nil,
		},
		"PodGroup not controlled by this trainjob is left alone": {
			trainJob: failedTrainJob,
			objs:     []client.Object{notOwnedPodGroup},
			wantObjs: nil,
		},
		"Get error is propagated": {
			trainJob:  failedTrainJob,
			objs:      []client.Object{ownedPodGroup},
			withError: true,
			wantObjs:  nil,
		},
		"Volcano CRD removed after startup is tolerated like NotFound": {
			trainJob:      failedTrainJob,
			objs:          []client.Object{ownedPodGroup},
			withNoKindErr: true,
			wantObjs:      nil,
		},
		"Volcano CRD not installed makes no API call": {
			trainJob:        failedTrainJob,
			objs:            []client.Object{ownedPodGroup},
			crdNotInstalled: true,
			wantObjs:        nil,
		},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			ctx, cancel := context.WithCancel(ctx)
			t.Cleanup(cancel)

			clientBuilder := utiltesting.NewClientBuilder().WithObjects(c.objs...)
			if !c.crdNotInstalled {
				utiltesting.WithVolcanoPodGroupRESTMapping(clientBuilder)
			}
			switch {
			case c.crdNotInstalled:
				clientBuilder.WithInterceptorFuncs(interceptor.Funcs{
					Get: func(ctx context.Context, cli client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						if _, ok := obj.(*volcanov1beta1.PodGroup); ok {
							t.Errorf("Unexpected PodGroup Get on a cluster without the Volcano CRD")
						}
						return cli.Get(ctx, key, obj, opts...)
					},
				})
			case c.withError:
				clientBuilder.WithInterceptorFuncs(interceptor.Funcs{
					Get: func(ctx context.Context, cli client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						return errorGetPodGroup
					},
				})
			case c.withNoKindErr:
				clientBuilder.WithInterceptorFuncs(interceptor.Funcs{
					Get: func(ctx context.Context, cli client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						return &apimeta.NoKindMatchError{GroupKind: volcanov1beta1.SchemeGroupVersion.WithKind("PodGroup").GroupKind()}
					},
				})
			}
			cli := clientBuilder.Build()
			plugin, err := New(ctx, cli, utiltesting.AsIndex(clientBuilder), nil)
			if err != nil {
				t.Fatalf("Failed to create plugin: %v", err)
			}

			gotObjs, err := plugin.(framework.ComponentDeleterPlugin).Delete(ctx, c.trainJob)

			var wantErr error
			if c.withError {
				wantErr = errorGetPodGroup
			}
			if diff := gocmp.Diff(wantErr, err, cmpopts.EquateErrors()); len(diff) != 0 {
				t.Errorf("Unexpected error from Delete (-want, +got): %s", diff)
			}
			if diff := gocmp.Diff(c.wantObjs, gotObjs,
				cmpopts.IgnoreFields(metav1.ObjectMeta{}, "ResourceVersion"),
			); len(diff) != 0 {
				t.Errorf("Unexpected objects from Delete (-want, +got): %s", diff)
			}
		})
	}
}

// countingRESTMapper counts RESTMapping lookups.
type countingRESTMapper struct {
	apimeta.RESTMapper
	calls int
}

func (m *countingRESTMapper) RESTMapping(gk schema.GroupKind, versions ...string) (*apimeta.RESTMapping, error) {
	m.calls++
	return m.RESTMapper.RESTMapping(gk, versions...)
}

func TestVolcanoPodGroupCRDInstalled(t *testing.T) {
	cases := map[string]struct {
		withPodGroupMapping bool
		want                bool
	}{
		"PodGroup kind known to the REST mapper": {
			withPodGroupMapping: true,
			want:                true,
		},
		"PodGroup kind unknown to the REST mapper": {
			want: false,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			ctx, cancel := context.WithCancel(ctx)
			t.Cleanup(cancel)

			clientBuilder := utiltesting.NewClientBuilder()
			if tc.withPodGroupMapping {
				utiltesting.WithVolcanoPodGroupRESTMapping(clientBuilder)
			}
			plugin, err := New(ctx, clientBuilder.Build(), utiltesting.AsIndex(clientBuilder), nil)
			if err != nil {
				t.Fatalf("Failed to create plugin: %v", err)
			}
			v := plugin.(*Volcano)
			counter := &countingRESTMapper{RESTMapper: v.restMapper}
			v.restMapper = counter

			// The result is computed once and reused, even across many reconciles.
			for range 5 {
				if got := v.podGroupCRDInstalled(); got != tc.want {
					t.Errorf("podGroupCRDInstalled() = %v, want %v", got, tc.want)
				}
			}
			if counter.calls != 1 {
				t.Errorf("REST mapper was consulted %d times, want 1", counter.calls)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	cases := map[string]struct {
		info         *runtime.Info
		oldObj       *trainer.TrainJob
		newObj       *trainer.TrainJob
		objs         []client.Object
		wantError    field.ErrorList
		wantWarnings admission.Warnings
	}{
		"no action when info is nil": {},
		"no action when Volcano policy not enabled": {
			info: runtime.NewInfo(),
			oldObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Obj(),
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Obj(),
		},
		"queue annotation is empty": {
			info: runtime.NewInfo(
				runtime.WithPodGroupPolicy(&trainer.PodGroupPolicy{
					PodGroupPolicySource: trainer.PodGroupPolicySource{
						Volcano: &trainer.VolcanoPodGroupPolicySource{},
					},
				}),
				runtime.WithAnnotations(map[string]string{
					volcanov1beta1.QueueNameAnnotationKey: "",
				}),
			),
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Obj(),
			wantError: field.ErrorList{
				field.Invalid(
					field.NewPath("spec").Child("annotations").Key(volcanov1beta1.QueueNameAnnotationKey),
					"",
					"Volcano queue name must not be empty",
				),
			},
		},
		"priorityClassName does not exist": {
			info: runtime.NewInfo(
				runtime.WithPodGroupPolicy(&trainer.PodGroupPolicy{
					PodGroupPolicySource: trainer.PodGroupPolicySource{
						Volcano: &trainer.VolcanoPodGroupPolicySource{},
					},
				}),
				runtime.WithTemplateSpecObjApply(
					jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(jobsetv1alpha2ac.ReplicatedJob().
							WithTemplate(batchv1ac.JobTemplateSpec().
								WithSpec(batchv1ac.JobSpec().
									WithTemplate(corev1ac.PodTemplateSpec().
										WithSpec(corev1ac.PodSpec().
											WithPriorityClassName("non-existent"),
										),
									),
								),
							),
						),
				),
			),
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").Obj(),
			wantError: field.ErrorList{
				field.Invalid(
					field.NewPath("spec").Child("templateSpec").Child("priorityClassName"),
					"non-existent",
					`PriorityClass "non-existent" doesn't exist: priorityclasses.scheduling.k8s.io "non-existent" not found`,
				),
			},
		},
		"priorityClassName exists": {
			info: runtime.NewInfo(
				runtime.WithPodGroupPolicy(&trainer.PodGroupPolicy{
					PodGroupPolicySource: trainer.PodGroupPolicySource{
						Volcano: &trainer.VolcanoPodGroupPolicySource{},
					},
				}),
				runtime.WithTemplateSpecObjApply(runtime.TemplateSpec{
					ObjApply: jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(jobsetv1alpha2ac.ReplicatedJob().
							WithTemplate(batchv1ac.JobTemplateSpec().
								WithSpec(batchv1ac.JobSpec().
									WithTemplate(corev1ac.PodTemplateSpec().
										WithSpec(corev1ac.PodSpec().
											WithPriorityClassName("existing-priority"),
										),
									),
								),
							),
						),
				}),
			),
			objs: []client.Object{
				&schedulingv1.PriorityClass{
					ObjectMeta: metav1.ObjectMeta{Name: "existing-priority"},
					Value:      100,
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").Obj(),
		},
		"a valid priorityClassName on one ReplicatedJob must not skip validation of the rest": {
			info: runtime.NewInfo(
				runtime.WithPodGroupPolicy(&trainer.PodGroupPolicy{
					PodGroupPolicySource: trainer.PodGroupPolicySource{
						Volcano: &trainer.VolcanoPodGroupPolicySource{},
					},
				}),
				runtime.WithTemplateSpecObjApply(
					jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithPriorityClassName("system-cluster-critical"),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithPriorityClassName("non-existent"),
											),
										),
									),
								),
						),
				),
			),
			objs: []client.Object{
				&schedulingv1.PriorityClass{
					ObjectMeta: metav1.ObjectMeta{Name: "system-cluster-critical"},
					Value:      2000000000,
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").Obj(),
			wantError: field.ErrorList{
				field.Invalid(
					field.NewPath("spec").Child("templateSpec").Child("priorityClassName"),
					"non-existent",
					`PriorityClass "non-existent" doesn't exist: priorityclasses.scheduling.k8s.io "non-existent" not found`,
				),
			},
		},
		"built-in system priorityClassNames are validated like any other name": {
			info: runtime.NewInfo(
				runtime.WithPodGroupPolicy(&trainer.PodGroupPolicy{
					PodGroupPolicySource: trainer.PodGroupPolicySource{
						Volcano: &trainer.VolcanoPodGroupPolicySource{},
					},
				}),
				runtime.WithTemplateSpecObjApply(
					jobsetv1alpha2ac.JobSetSpec().
						WithReplicatedJobs(
							jobsetv1alpha2ac.ReplicatedJob().
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithPriorityClassName("system-cluster-critical"),
											),
										),
									),
								),
							jobsetv1alpha2ac.ReplicatedJob().
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithPriorityClassName("system-node-critical"),
											),
										),
									),
								),
						),
				),
			),
			objs: []client.Object{
				&schedulingv1.PriorityClass{
					ObjectMeta: metav1.ObjectMeta{Name: "system-cluster-critical"},
					Value:      2000000000,
				},
				&schedulingv1.PriorityClass{
					ObjectMeta: metav1.ObjectMeta{Name: "system-node-critical"},
					Value:      2000001000,
				},
			},
			newObj: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").Obj(),
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			ctx, cancel := context.WithCancel(ctx)
			t.Cleanup(cancel)

			clientBuilder := utiltesting.NewClientBuilder().WithObjects(tc.objs...)
			cli := clientBuilder.Build()

			v, err := New(ctx, cli, nil, nil)
			if err != nil {
				t.Fatalf("failed to init Volcano plugin: %v", err)
			}

			warnings, errs := v.(framework.CustomValidationPlugin).Validate(ctx, tc.info, tc.oldObj, tc.newObj)

			if diff := gocmp.Diff(tc.wantError, errs); diff != "" {
				t.Errorf("Unexpected Validate errors (-want,+got):\n%s", diff)
			}

			if diff := gocmp.Diff(tc.wantWarnings, warnings); diff != "" {
				t.Errorf("Unexpected Validate warnings (-want,+got):\n%s", diff)
			}
		})
	}
}

func TestVolcanoReconcilerBuilders(t *testing.T) {
	cases := map[string]struct {
		withPodGroupMapping bool
		wantBuilders        int
	}{
		"PodGroup CRD installed returns watch builder": {
			withPodGroupMapping: true,
			wantBuilders:        1,
		},
		"PodGroup CRD missing returns nil": {
			withPodGroupMapping: false,
			wantBuilders:        0,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			ctx, cancel := context.WithCancel(ctx)
			t.Cleanup(cancel)

			clientBuilder := utiltesting.NewClientBuilder()
			if tc.withPodGroupMapping {
				utiltesting.WithVolcanoPodGroupRESTMapping(clientBuilder)
			}
			plugin, err := New(ctx, clientBuilder.Build(), utiltesting.AsIndex(clientBuilder), nil)
			if err != nil {
				t.Fatalf("Failed to create plugin: %v", err)
			}
			v := plugin.(*Volcano)
			if v.logger.GetSink() == nil {
				t.Errorf("Expected plugin logger to be initialized from context")
			}
			builders := v.ReconcilerBuilders()
			if len(builders) != tc.wantBuilders {
				t.Errorf("ReconcilerBuilders() len = %d, want %d", len(builders), tc.wantBuilders)
			}
		})
	}
}
