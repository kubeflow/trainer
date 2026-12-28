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
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	"github.com/kubeflow/trainer/v2/pkg/runtime"
)

const cacheNameLabel = "leaderworkerset.sigs.k8s.io/name"

var cacheGVK = schema.GroupVersionKind{Group: "leaderworkerset.x-k8s.io", Version: "v1", Kind: "LeaderWorkerSet"}

// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch;patch
// +kubebuilder:rbac:groups=apps,resources=statefulsets,verbs=get;list;watch
// +kubebuilder:rbac:groups=leaderworkerset.x-k8s.io,resources=leaderworkersets,verbs=get;list;watch

func (p *NetworkPolicy) cacheReconcilerBuilder() runtime.ReconcilerBuilder {
	return func(b *builder.Builder, _ client.Client, _ cache.Cache) *builder.Builder {
		lws := &metav1.PartialObjectMetadata{}
		lws.SetGroupVersionKind(cacheGVK)
		return b.Watches(lws, handler.EnqueueRequestForOwner(
			p.client.Scheme(), p.client.RESTMapper(), &trainer.TrainJob{}, handler.OnlyControllerOwner()), builder.OnlyMetadata).
			Watches(&corev1.Pod{}, handler.EnqueueRequestsFromMapFunc(cacheTrainJob), builder.OnlyMetadata).
			Watches(&appsv1.StatefulSet{}, handler.EnqueueRequestsFromMapFunc(cacheTrainJob), builder.OnlyMetadata)
	}
}

func cacheTrainJob(_ context.Context, obj client.Object) []reconcile.Request {
	name, ok := strings.CutSuffix(obj.GetLabels()[cacheNameLabel], "-cache")
	if !ok || name == "" {
		return nil
	}
	// Names route events only; reconciliation verifies ownership before granting access.
	return []reconcile.Request{{NamespacedName: client.ObjectKey{Namespace: obj.GetNamespace(), Name: name}}}
}

func (p *NetworkPolicy) reconcileCachePodLabels(ctx context.Context, job *trainer.TrainJob) error {
	if _, err := p.client.RESTMapper().RESTMapping(cacheGVK.GroupKind(), cacheGVK.Version); err != nil {
		if meta.IsNoMatchError(err) {
			return nil
		}
		return err
	}
	lws := &metav1.PartialObjectMetadata{}
	lws.SetGroupVersionKind(cacheGVK)
	err := p.client.Get(ctx, client.ObjectKey{Namespace: job.Namespace, Name: job.Name + "-cache"}, lws)
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	owner := metav1.GetControllerOf(lws)
	ownedCache := err == nil && owner != nil && owner.APIVersion == trainer.GroupVersion.String() &&
		owner.Kind == trainer.TrainJobKind && owner.Name == job.Name && metav1.IsControlledBy(lws, job)
	// shortcut: legacy templates stay unchanged to avoid cache rollouts; migrate them before disabling backfill.
	pods := &metav1.PartialObjectMetadataList{}
	pods.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("PodList"))
	if err := p.client.List(ctx, pods, client.InNamespace(job.Namespace), client.MatchingLabels{cacheNameLabel: job.Name + "-cache"}); err != nil {
		return err
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		owned := false
		if ownedCache {
			owned, err = p.cachePodOwnedBy(ctx, pod, lws)
			if err != nil {
				return err
			}
		}
		uid := pod.Labels[constants.LabelTrainJobCacheUID]
		if (owned && uid == string(job.UID)) || (!owned && uid != string(job.UID)) {
			continue
		}
		before := pod.DeepCopy()
		if owned {
			pod.Labels[constants.LabelTrainJobCacheUID] = string(job.UID)
		} else {
			delete(pod.Labels, constants.LabelTrainJobCacheUID)
		}
		// A stale read must not label a replacement Pod or overwrite a concurrent edit.
		if err := p.client.Patch(ctx, pod, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
			return err
		}
	}
	return nil
}

func (p *NetworkPolicy) cachePodOwnedBy(ctx context.Context, pod, lws *metav1.PartialObjectMetadata) (bool, error) {
	current := pod
	// LWS leaders are owned by a StatefulSet; workers by a StatefulSet owned by the leader Pod.
	for _, gvk := range []schema.GroupVersionKind{
		appsv1.SchemeGroupVersion.WithKind("StatefulSet"),
		corev1.SchemeGroupVersion.WithKind("Pod"),
		appsv1.SchemeGroupVersion.WithKind("StatefulSet"),
	} {
		owner := metav1.GetControllerOf(current)
		if owner == nil || owner.APIVersion != gvk.GroupVersion().String() || owner.Kind != gvk.Kind {
			return false, nil
		}
		parent := &metav1.PartialObjectMetadata{}
		parent.SetGroupVersionKind(gvk)
		if err := p.client.Get(ctx, client.ObjectKey{Namespace: pod.Namespace, Name: owner.Name}, parent); err != nil {
			return false, client.IgnoreNotFound(err)
		}
		if !metav1.IsControlledBy(current, parent) {
			return false, nil
		}
		if owner := metav1.GetControllerOf(parent); gvk.Kind == "StatefulSet" && owner != nil &&
			owner.APIVersion == cacheGVK.GroupVersion().String() && owner.Kind == cacheGVK.Kind &&
			metav1.IsControlledBy(parent, lws) {
			return true, nil
		}
		current = parent
	}
	return false, nil
}
