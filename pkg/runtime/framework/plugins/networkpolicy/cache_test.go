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

package networkpolicy

import (
	"context"
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	utiltesting "github.com/kubeflow/trainer/v2/pkg/util/testing"
)

func TestNetworkPolicyCachePodLabels(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate func([]client.Object) []client.Object
		leader string
		worker string
	}{
		"existing owned cache": {leader: "job-uid", worker: "job-uid"},
		"already labeled cache": {
			mutate: func(objects []client.Object) []client.Object {
				for _, i := range []int{2, 4} {
					objects[i].GetLabels()[constants.LabelTrainJobCacheUID] = "job-uid"
				}
				return objects
			}, leader: "job-uid", worker: "job-uid",
		},
		"independently owned same-name LWS": {
			mutate: func(objects []client.Object) []client.Object {
				objects[0].SetOwnerReferences(nil)
				return objects
			},
		},
		"LWS belongs to previous same-name TrainJob": {
			mutate: func(objects []client.Object) []client.Object {
				refs := objects[0].GetOwnerReferences()
				refs[0].UID = "old-job-uid"
				objects[0].SetOwnerReferences(refs)
				return objects
			},
		},
		"LWS has a different controller kind": {
			mutate: func(objects []client.Object) []client.Object {
				refs := objects[0].GetOwnerReferences()
				refs[0].Kind = "Job"
				objects[0].SetOwnerReferences(refs)
				return objects
			},
		},
		"missing LWS": {
			mutate: func(objects []client.Object) []client.Object { return objects[1:] },
		},
		"replaced leader StatefulSet": {
			mutate: func(objects []client.Object) []client.Object {
				objects[1].SetUID("replacement-uid")
				return objects
			},
		},
		"replaced leader Pod": {
			mutate: func(objects []client.Object) []client.Object {
				objects[2].SetUID("replacement-uid")
				return objects
			}, leader: "job-uid",
		},
		"worker StatefulSet belongs to another LWS": {
			mutate: func(objects []client.Object) []client.Object {
				objects[3].SetOwnerReferences([]metav1.OwnerReference{{APIVersion: cacheGVK.GroupVersion().String(), Kind: cacheGVK.Kind, Name: "foreign", UID: "foreign-uid", Controller: ptr.To(true)}})
				return objects
			}, leader: "job-uid",
		},
		"worker Pod has stale StatefulSet UID": {
			mutate: func(objects []client.Object) []client.Object {
				objects[3].SetUID("replacement-uid")
				return objects
			}, leader: "job-uid",
		},
		"missing leader StatefulSet": {
			mutate: func(objects []client.Object) []client.Object { return append(objects[:1], objects[2:]...) },
		},
		"non-controller owner reference": {
			mutate: func(objects []client.Object) []client.Object {
				objects[2].GetOwnerReferences()[0].Controller = ptr.To(false)
				return objects
			},
		},
		"remove stale identity from unrelated cache": {
			mutate: func(objects []client.Object) []client.Object {
				objects[0].SetOwnerReferences(nil)
				for _, i := range []int{2, 4} {
					objects[i].GetLabels()[constants.LabelTrainJobCacheUID] = "job-uid"
				}
				return objects
			},
		},
		"preserve unrelated identity": {
			mutate: func(objects []client.Object) []client.Object {
				objects[0].SetOwnerReferences(nil)
				for _, i := range []int{2, 4} {
					objects[i].GetLabels()[constants.LabelTrainJobCacheUID] = "foreign-uid"
				}
				return objects
			}, leader: "foreign-uid", worker: "foreign-uid",
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			job := &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "alpha", Namespace: "team-a", UID: "job-uid"}}
			objects := networkPolicyCacheObjects(job)
			if tc.mutate != nil {
				objects = tc.mutate(objects)
			}
			foreignPod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "foreign", Namespace: job.Namespace, Labels: map[string]string{cacheNameLabel: "alpha-cache"}}}
			otherNamespace := foreignPod.DeepCopy()
			otherNamespace.Namespace = "team-b"
			objects = append(objects, foreignPod, otherNamespace)
			mapper := meta.NewDefaultRESTMapper(nil)
			mapper.Add(cacheGVK, meta.RESTScopeNamespace)
			patches := 0
			c := utiltesting.NewClientBuilder().WithRESTMapper(mapper).WithObjects(objects...).WithInterceptorFuncs(interceptor.Funcs{
				Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
					patches++
					return c.Patch(ctx, obj, patch, opts...)
				},
			}).Build()
			p := &NetworkPolicy{client: c}
			if len(p.ReconcilerBuilders()) != 2 {
				t.Fatal("installed LWS must enable cache watches")
			}
			if _, err := p.Build(ctx, nil, job); err != nil {
				t.Fatal(err)
			}
			for podName, wantUID := range map[string]string{"alpha-cache-0": tc.leader, "alpha-cache-0-1": tc.worker, "foreign": ""} {
				pod := &corev1.Pod{}
				if err := c.Get(ctx, client.ObjectKey{Namespace: job.Namespace, Name: podName}, pod); err != nil {
					t.Fatal(err)
				}
				if got := pod.Labels[constants.LabelTrainJobCacheUID]; got != wantUID {
					t.Fatalf("Pod %s cache UID = %q, want %q", podName, got, wantUID)
				}
				if podName != "foreign" && pod.Labels["external"] != "preserve" {
					t.Fatal("labeling lost unrelated Pod metadata")
				}
			}
			got := &corev1.Pod{}
			if err := c.Get(ctx, client.ObjectKeyFromObject(otherNamespace), got); err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(otherNamespace.Labels, got.Labels); diff != "" {
				t.Fatal(diff)
			}
			initialPatches := patches
			if _, err := p.Build(ctx, nil, job); err != nil {
				t.Fatal(err)
			}
			if patches != initialPatches {
				t.Fatal("unchanged cache caused another Pod patch")
			}
		})
	}
}

func TestNetworkPolicyCacheClientErrors(t *testing.T) {
	for _, operation := range []string{"LWS get", "StatefulSet get", "leader Pod get", "list", "patch"} {
		t.Run(operation, func(t *testing.T) {
			ctx := context.Background()
			job := &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "alpha", Namespace: "team-a", UID: "job-uid"}}
			mapper := meta.NewDefaultRESTMapper(nil)
			mapper.Add(cacheGVK, meta.RESTScopeNamespace)
			denied := errors.New("forbidden")
			c := utiltesting.NewClientBuilder().WithRESTMapper(mapper).WithObjects(networkPolicyCacheObjects(job)...).WithInterceptorFuncs(interceptor.Funcs{
				Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					kind := obj.GetObjectKind().GroupVersionKind().Kind
					if (operation == "LWS get" && kind == cacheGVK.Kind) ||
						(operation == "StatefulSet get" && kind == "StatefulSet") ||
						(operation == "leader Pod get" && kind == "Pod") {
						return denied
					}
					return c.Get(ctx, key, obj, opts...)
				},
				List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
					if operation == "list" {
						return denied
					}
					return c.List(ctx, list, opts...)
				},
				Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
					if operation == "patch" {
						return denied
					}
					return c.Patch(ctx, obj, patch, opts...)
				},
			}).Build()
			p := &NetworkPolicy{client: c}
			if _, err := p.Build(ctx, nil, job); !errors.Is(err, denied) {
				t.Fatalf("cache error = %v, want %v", err, denied)
			}
		})
	}
}

func TestNetworkPolicyCacheTrainJob(t *testing.T) {
	for name, want := range map[string][]reconcile.Request{
		"alpha-cache": {{NamespacedName: types.NamespacedName{Namespace: "team-a", Name: "alpha"}}},
		"alpha":       nil,
		"-cache":      nil,
		"":            nil,
	} {
		t.Run(name, func(t *testing.T) {
			obj := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Labels: map[string]string{cacheNameLabel: name}}}
			if diff := cmp.Diff(want, cacheTrainJob(context.Background(), obj)); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func networkPolicyCacheObjects(job *trainer.TrainJob) []client.Object {
	lws := &unstructured.Unstructured{}
	lws.SetGroupVersionKind(cacheGVK)
	lws.SetName(job.Name + "-cache")
	lws.SetNamespace(job.Namespace)
	lws.SetUID("cache-uid")
	lws.SetOwnerReferences([]metav1.OwnerReference{*metav1.NewControllerRef(job, trainer.GroupVersion.WithKind(trainer.TrainJobKind))})
	leaderSet := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{
		Name: lws.GetName(), Namespace: job.Namespace, UID: "leader-set-uid",
		OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(lws, cacheGVK)},
	}}
	leader := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name: lws.GetName() + "-0", Namespace: job.Namespace, UID: "leader-uid",
		Labels:          map[string]string{cacheNameLabel: lws.GetName(), "external": "preserve"},
		OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(leaderSet, appsv1.SchemeGroupVersion.WithKind("StatefulSet"))},
	}}
	workerSet := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{
		Name: leader.Name, Namespace: job.Namespace, UID: "worker-set-uid",
		OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(leader, corev1.SchemeGroupVersion.WithKind("Pod"))},
	}}
	worker := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name: workerSet.Name + "-1", Namespace: job.Namespace, UID: "worker-uid",
		Labels:          map[string]string{cacheNameLabel: lws.GetName(), "external": "preserve"},
		OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(workerSet, appsv1.SchemeGroupVersion.WithKind("StatefulSet"))},
	}}
	return []client.Object{lws, leaderSet, leader, workerSet, worker}
}
