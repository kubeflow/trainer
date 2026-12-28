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
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	jobset "sigs.k8s.io/jobset/api/jobset/v1alpha2"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	utiltesting "github.com/kubeflow/trainer/v2/pkg/util/testing"
)

func TestNetworkPolicyBuild(t *testing.T) {
	for name, tc := range map[string]struct {
		jobName string
		count   int
	}{
		"job and private cache": {jobName: "alpha", count: 2},
		"long valid job name":   {jobName: strings.Repeat("a", 63), count: 1},
	} {
		t.Run(name, func(t *testing.T) {
			c := utiltesting.NewClientBuilder().Build()
			plugin, err := New(context.Background(), c, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			job := &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: tc.jobName, Namespace: "team-a", UID: "job-uid"}}
			objects, err := plugin.(*NetworkPolicy).Build(context.Background(), nil, job)
			if err != nil {
				t.Fatal(err)
			}
			if len(objects) != 0 {
				t.Fatal("policies must be reconciled before returning workload objects")
			}
			peers := []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{jobset.JobSetNameKey: job.Name}}}}
			if tc.count == 2 {
				peers = append(peers, networkingv1.NetworkPolicyPeer{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{constants.LabelTrainJobCacheUID: string(job.UID)}}})
			}
			for i, name := range policyNames(job)[:tc.count] {
				policy := &networkingv1.NetworkPolicy{}
				if err := c.Get(context.Background(), client.ObjectKey{Namespace: job.Namespace, Name: name}, policy); err != nil {
					t.Fatal(err)
				}
				if !metav1.IsControlledBy(policy, job) {
					t.Fatal("policy has incorrect ownership")
				}
				want := networkingv1.NetworkPolicySpec{
					PodSelector: *peers[i].PodSelector,
					PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
					Ingress:     []networkingv1.NetworkPolicyIngressRule{{From: peers}},
				}
				if diff := cmp.Diff(want, policy.Spec); diff != "" {
					t.Fatal(diff)
				}
			}
			policies := &networkingv1.NetworkPolicyList{}
			if err := c.List(context.Background(), policies); err != nil {
				t.Fatal(err)
			}
			if len(policies.Items) != tc.count {
				t.Fatalf("policies = %d, want %d", len(policies.Items), tc.count)
			}
		})
	}
}

func TestNetworkPolicyRepair(t *testing.T) {
	ctx := context.Background()
	job := &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "alpha", Namespace: "team-a", UID: "uid"}}
	updates := 0
	c := utiltesting.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
		Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			updates++
			return c.Update(ctx, obj, opts...)
		},
	}).Build()
	p := &NetworkPolicy{client: c}
	if _, err := p.Build(ctx, nil, job); err != nil {
		t.Fatal(err)
	}
	policy := &networkingv1.NetworkPolicy{}
	key := client.ObjectKey{Namespace: job.Namespace, Name: policyNames(job)[0]}
	if err := c.Get(ctx, key, policy); err != nil {
		t.Fatal(err)
	}
	original := policy.DeepCopy().Spec
	policy.Annotations = map[string]string{"external": "preserve"}
	policy.Spec.Ingress = []networkingv1.NetworkPolicyIngressRule{{}}
	if err := c.Update(ctx, policy); err != nil {
		t.Fatal(err)
	}
	updates = 0
	if _, err := p.Build(ctx, nil, job); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, key, policy); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(original, policy.Spec); diff != "" {
		t.Fatal(diff)
	}
	if policy.Annotations["external"] != "preserve" {
		t.Fatal("repair removed unrelated metadata")
	}
	if _, err := p.Build(ctx, nil, job); err != nil {
		t.Fatal(err)
	}
	if updates != 1 {
		t.Fatalf("updates = %d, want one repair and no no-op writes", updates)
	}
}

func TestNetworkPolicyRejectsForeignPolicy(t *testing.T) {
	ctx := context.Background()
	job := &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "alpha", Namespace: "team-a", UID: "uid"}}
	foreign := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: policyNames(job)[0], Namespace: job.Namespace}, Spec: networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": "foreign"}}}}
	c := utiltesting.NewClientBuilder().WithObjects(foreign).Build()
	p := &NetworkPolicy{client: c}
	if _, err := p.Build(ctx, nil, job); err == nil || err.Error() != "NetworkPolicy team-a/trainjob-uid is not owned by TrainJob alpha" {
		t.Fatalf("ownership error = %v", err)
	}
	got := &networkingv1.NetworkPolicy{}
	if err := c.Get(ctx, client.ObjectKeyFromObject(foreign), got); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(foreign.Spec, got.Spec); diff != "" {
		t.Fatal(diff)
	}
	if len(got.OwnerReferences) != 0 {
		t.Fatal("foreign policy was adopted")
	}
}

func TestNetworkPolicyConcurrentCreate(t *testing.T) {
	ctx := context.Background()
	job := &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "alpha", Namespace: "team-a", UID: "uid"}}
	c := utiltesting.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			foreign := obj.(*networkingv1.NetworkPolicy).DeepCopy()
			foreign.OwnerReferences = nil
			foreign.Spec.PodSelector.MatchLabels = map[string]string{"app": "foreign"}
			if err := c.Create(ctx, foreign); err != nil {
				return err
			}
			return c.Create(ctx, obj, opts...)
		},
	}).Build()
	p := &NetworkPolicy{client: c}
	if _, err := p.Build(ctx, nil, job); !apierrors.IsAlreadyExists(err) {
		t.Fatalf("concurrent create error = %v", err)
	}
	got := &networkingv1.NetworkPolicy{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: job.Namespace, Name: policyNames(job)[0]}, got); err != nil {
		t.Fatal(err)
	}
	if len(got.OwnerReferences) != 0 || got.Spec.PodSelector.MatchLabels["app"] != "foreign" {
		t.Fatal("concurrently created policy was modified or adopted")
	}
}

func TestNetworkPolicyClientErrors(t *testing.T) {
	for _, operation := range []string{"get", "create", "update"} {
		t.Run(operation, func(t *testing.T) {
			ctx := context.Background()
			job := &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "alpha", Namespace: "team-a", UID: "uid"}}
			denied := errors.New("forbidden")
			builder := utiltesting.NewClientBuilder()
			interceptors := interceptor.Funcs{}
			switch operation {
			case "get":
				interceptors.Get = func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
					return denied
				}
			case "create":
				interceptors.Create = func(context.Context, client.WithWatch, client.Object, ...client.CreateOption) error { return denied }
			case "update":
				builder = builder.WithObjects(&networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: policyNames(job)[0], Namespace: job.Namespace, OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(job, trainer.GroupVersion.WithKind(trainer.TrainJobKind))}}})
				interceptors.Update = func(context.Context, client.WithWatch, client.Object, ...client.UpdateOption) error { return denied }
			}
			p := &NetworkPolicy{client: builder.WithInterceptorFuncs(interceptors).Build()}
			if objects, err := p.Build(ctx, nil, job); !errors.Is(err, denied) || len(objects) != 0 {
				t.Fatalf("build error = %v, objects = %v", err, objects)
			}
		})
	}
}

func TestNetworkPolicyExcludesUnrelatedCache(t *testing.T) {
	ctx := context.Background()
	job := &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "alpha", Namespace: "team-a", UID: "uid"}}
	c := utiltesting.NewClientBuilder().Build()
	p := &NetworkPolicy{client: c}
	if _, err := p.Build(ctx, nil, job); err != nil {
		t.Fatal(err)
	}
	// A same-name LWS is not evidence that its pods belong to this TrainJob.
	foreignCache := labels.Set{"leaderworkerset.sigs.k8s.io/name": "alpha-cache"}
	for _, name := range policyNames(job) {
		policy := &networkingv1.NetworkPolicy{}
		if err := c.Get(ctx, client.ObjectKey{Namespace: job.Namespace, Name: name}, policy); err != nil {
			t.Fatal(err)
		}
		selectors := []*metav1.LabelSelector{&policy.Spec.PodSelector}
		for _, rule := range policy.Spec.Ingress {
			for _, peer := range rule.From {
				selectors = append(selectors, peer.PodSelector)
			}
		}
		for _, selector := range selectors {
			compiled, err := metav1.LabelSelectorAsSelector(selector)
			if err != nil {
				t.Fatal(err)
			}
			if compiled.Matches(foreignCache) {
				t.Fatalf("policy %s selects or trusts an unrelated alpha-cache", name)
			}
		}
	}
}
