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
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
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
})
