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
	"context"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	"github.com/kubeflow/trainer/v2/pkg/runtime/framework/plugins/networkpolicy"
	"github.com/kubeflow/trainer/v2/test/integration/framework"
)

var _ = ginkgo.Describe("NetworkPolicy ownership races", ginkgo.Ordered, func() {
	var apiClient client.WithWatch
	var testFramework *framework.Framework
	var namespace *corev1.Namespace
	var job *trainer.TrainJob
	ctx := context.Background()

	ginkgo.BeforeAll(func() {
		testFramework = &framework.Framework{}
		cfg := testFramework.Init()
		var err error
		apiClient, err = client.NewWithWatch(cfg, client.Options{})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(apiextensionsv1.AddToScheme(apiClient.Scheme())).To(gomega.Succeed())
		// Only metadata is used; the native LWS controller and schema are exercised by E2E.
		crd := &apiextensionsv1.CustomResourceDefinition{
			ObjectMeta: metav1.ObjectMeta{Name: "leaderworkersets.leaderworkerset.x-k8s.io"},
			Spec: apiextensionsv1.CustomResourceDefinitionSpec{
				Group: "leaderworkerset.x-k8s.io", Scope: apiextensionsv1.NamespaceScoped,
				Names: apiextensionsv1.CustomResourceDefinitionNames{Plural: "leaderworkersets", Singular: "leaderworkerset", Kind: "LeaderWorkerSet", ListKind: "LeaderWorkerSetList"},
				Versions: []apiextensionsv1.CustomResourceDefinitionVersion{{
					Name: "v1", Served: true, Storage: true,
					Schema: &apiextensionsv1.CustomResourceValidation{OpenAPIV3Schema: &apiextensionsv1.JSONSchemaProps{Type: "object", XPreserveUnknownFields: ptr.To(true)}},
				}},
			},
		}
		gomega.Expect(apiClient.Create(ctx, crd)).To(gomega.Succeed())
		gomega.Eventually(func(g gomega.Gomega) {
			g.Expect(apiClient.Get(ctx, client.ObjectKeyFromObject(crd), crd)).To(gomega.Succeed())
			g.Expect(crd.Status.Conditions).To(gomega.ContainElement(gomega.HaveField("Type", apiextensionsv1.Established)))
		}).Should(gomega.Succeed())
	})
	ginkgo.AfterAll(func() { testFramework.Teardown() })
	ginkgo.BeforeEach(func() {
		namespace = &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "networkpolicy-race-"}}
		gomega.Expect(apiClient.Create(ctx, namespace)).To(gomega.Succeed())
		job = &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "alpha", Namespace: namespace.Name, UID: "job-uid"}}
	})
	ginkgo.AfterEach(func() { gomega.Expect(apiClient.Delete(ctx, namespace)).To(gomega.Succeed()) })

	ginkgo.It("does not adopt a foreign policy created after a missing-policy read", func() {
		var foreign *networkingv1.NetworkPolicy
		c := interceptor.NewClient(apiClient, interceptor.Funcs{
			Create: func(ctx context.Context, _ client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
				foreign = obj.(*networkingv1.NetworkPolicy).DeepCopy()
				foreign.OwnerReferences = nil
				foreign.Spec.PodSelector.MatchLabels = map[string]string{"app": "foreign"}
				if err := apiClient.Create(ctx, foreign); err != nil {
					return err
				}
				return apiClient.Create(ctx, obj, opts...)
			},
		})
		plugin, err := networkpolicy.New(ctx, c, nil, nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = plugin.(*networkpolicy.NetworkPolicy).Build(ctx, nil, job)
		gomega.Expect(apierrors.IsAlreadyExists(err)).To(gomega.BeTrue(), "%v", err)
		got := &networkingv1.NetworkPolicy{}
		gomega.Expect(apiClient.Get(ctx, client.ObjectKeyFromObject(foreign), got)).To(gomega.Succeed())
		gomega.Expect(got.UID).To(gomega.Equal(foreign.UID))
		gomega.Expect(got.OwnerReferences).To(gomega.BeEmpty())
		gomega.Expect(got.Spec).To(gomega.Equal(foreign.Spec))
	})

	ginkgo.DescribeTable("rejects a stale owned-policy update", func(replace bool) {
		plugin, err := networkpolicy.New(ctx, apiClient, nil, nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = plugin.(*networkpolicy.NetworkPolicy).Build(ctx, nil, job)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		key := client.ObjectKey{Namespace: namespace.Name, Name: "trainjob-" + string(job.UID)}
		policy := &networkingv1.NetworkPolicy{}
		gomega.Expect(apiClient.Get(ctx, key, policy)).To(gomega.Succeed())
		policy.Spec.Ingress = []networkingv1.NetworkPolicyIngressRule{{}}
		gomega.Expect(apiClient.Update(ctx, policy)).To(gomega.Succeed())
		var concurrent *networkingv1.NetworkPolicy
		c := interceptor.NewClient(apiClient, interceptor.Funcs{
			Update: func(ctx context.Context, _ client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
				concurrent = &networkingv1.NetworkPolicy{}
				if err := apiClient.Get(ctx, client.ObjectKeyFromObject(obj), concurrent); err != nil {
					return err
				}
				if replace {
					if err := apiClient.Delete(ctx, concurrent); err != nil {
						return err
					}
					concurrent.ResourceVersion = ""
					concurrent.UID = ""
					concurrent.OwnerReferences = nil
					concurrent.Spec.PodSelector.MatchLabels = map[string]string{"app": "foreign"}
					if err := apiClient.Create(ctx, concurrent); err != nil {
						return err
					}
				} else {
					concurrent.Annotations = map[string]string{"concurrent": "preserve"}
					if err := apiClient.Update(ctx, concurrent); err != nil {
						return err
					}
				}
				return apiClient.Update(ctx, obj, opts...)
			},
		})
		plugin, err = networkpolicy.New(ctx, c, nil, nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = plugin.(*networkpolicy.NetworkPolicy).Build(ctx, nil, job)
		gomega.Expect(apierrors.IsConflict(err)).To(gomega.BeTrue(), "%v", err)
		got := &networkingv1.NetworkPolicy{}
		gomega.Expect(apiClient.Get(ctx, key, got)).To(gomega.Succeed())
		gomega.Expect(got.UID).To(gomega.Equal(concurrent.UID))
		gomega.Expect(got.Spec).To(gomega.Equal(concurrent.Spec))
		gomega.Expect(got.OwnerReferences).To(gomega.Equal(concurrent.OwnerReferences))
		gomega.Expect(got.Annotations).To(gomega.Equal(concurrent.Annotations))
	},
		ginkgo.Entry("when another writer edits the policy", false),
		ginkgo.Entry("when another writer replaces it with a foreign policy", true),
	)

	ginkgo.DescribeTable("rejects a stale cache identity patch", func(replace bool) {
		lws := &unstructured.Unstructured{}
		lws.SetAPIVersion("leaderworkerset.x-k8s.io/v1")
		lws.SetKind("LeaderWorkerSet")
		lws.SetName(job.Name + "-cache")
		lws.SetNamespace(namespace.Name)
		lws.SetOwnerReferences([]metav1.OwnerReference{*metav1.NewControllerRef(job, trainer.GroupVersion.WithKind(trainer.TrainJobKind))})
		gomega.Expect(apiClient.Create(ctx, lws)).To(gomega.Succeed())
		set := &appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: lws.GetName(), Namespace: namespace.Name, OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(lws, lws.GroupVersionKind())}},
			Spec: appsv1.StatefulSetSpec{
				ServiceName: "cache", Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "cache"}},
				Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "cache"}}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "cache", Image: "busybox:1.37.0"}}}},
			},
		}
		gomega.Expect(apiClient.Create(ctx, set)).To(gomega.Succeed())
		pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
			Name: set.Name + "-0", Namespace: namespace.Name,
			Labels:          map[string]string{"leaderworkerset.sigs.k8s.io/name": lws.GetName()},
			OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(set, appsv1.SchemeGroupVersion.WithKind("StatefulSet"))},
		}, Spec: set.Spec.Template.Spec}
		gomega.Expect(apiClient.Create(ctx, pod)).To(gomega.Succeed())
		var concurrent *corev1.Pod
		c := interceptor.NewClient(apiClient, interceptor.Funcs{
			Patch: func(ctx context.Context, _ client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
				concurrent = &corev1.Pod{}
				if err := apiClient.Get(ctx, client.ObjectKeyFromObject(obj), concurrent); err != nil {
					return err
				}
				if replace {
					if err := apiClient.Delete(ctx, concurrent, client.GracePeriodSeconds(0)); err != nil {
						return err
					}
					concurrent.UID, concurrent.ResourceVersion = "", ""
					concurrent.OwnerReferences = nil
					if err := apiClient.Create(ctx, concurrent); err != nil {
						return err
					}
				} else {
					concurrent.Annotations = map[string]string{"external": "preserve"}
					if err := apiClient.Update(ctx, concurrent); err != nil {
						return err
					}
				}
				return apiClient.Patch(ctx, obj, patch, opts...)
			},
		})
		plugin, err := networkpolicy.New(ctx, c, nil, nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = plugin.(*networkpolicy.NetworkPolicy).Build(ctx, nil, job)
		gomega.Expect(apierrors.IsConflict(err)).To(gomega.BeTrue(), "%v", err)
		got := &corev1.Pod{}
		gomega.Expect(apiClient.Get(ctx, client.ObjectKeyFromObject(pod), got)).To(gomega.Succeed())
		gomega.Expect(got.UID).To(gomega.Equal(concurrent.UID))
		gomega.Expect(got.OwnerReferences).To(gomega.Equal(concurrent.OwnerReferences))
		gomega.Expect(got.Annotations).To(gomega.Equal(concurrent.Annotations))
		gomega.Expect(got.Labels).NotTo(gomega.HaveKey(constants.LabelTrainJobCacheUID))
	},
		ginkgo.Entry("concurrent Pod edit", false),
		ginkgo.Entry("concurrent foreign Pod replacement", true),
	)

})
