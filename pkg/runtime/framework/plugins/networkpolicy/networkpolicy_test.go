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
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	jobset "sigs.k8s.io/jobset/api/jobset/v1alpha2"

	configapi "github.com/kubeflow/trainer/v2/pkg/apis/config/v1alpha1"
	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	utiltesting "github.com/kubeflow/trainer/v2/pkg/util/testing"
)

func TestNetworkPolicyBuild(t *testing.T) {
	for name, tc := range map[string]struct {
		config  *configapi.Configuration
		jobName string
		count   int
	}{
		"omitted":             {jobName: "alpha"},
		"disabled":            {config: &configapi.Configuration{NetworkPolicy: &configapi.NetworkPolicyConfig{}}, jobName: "alpha"},
		"enabled":             {config: &configapi.Configuration{NetworkPolicy: &configapi.NetworkPolicyConfig{Enabled: ptr.To(true)}}, jobName: "alpha", count: 2},
		"long valid job name": {config: &configapi.Configuration{NetworkPolicy: &configapi.NetworkPolicyConfig{Enabled: ptr.To(true)}}, jobName: strings.Repeat("a", 63), count: 1},
	} {
		t.Run(name, func(t *testing.T) {
			c := utiltesting.NewClientBuilder().Build()
			plugin, err := New(context.Background(), c, nil, tc.config)
			if err != nil {
				t.Fatal(err)
			}
			job := &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: tc.jobName, Namespace: "team-a", UID: "job-uid"}}
			objects, err := plugin.(*NetworkPolicy).Build(context.Background(), nil, job)
			if err != nil {
				t.Fatal(err)
			}
			if len(objects) != tc.count {
				t.Fatalf("policies = %d, want %d", len(objects), tc.count)
			}
			typed, err := utiltesting.ToObject(c.Scheme(), objects...)
			if err != nil {
				t.Fatal(err)
			}
			peers := []networkingv1.NetworkPolicyPeer{
				{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{jobset.JobSetNameKey: job.Name}}},
			}
			if tc.count == 2 {
				peers = append(peers, networkingv1.NetworkPolicyPeer{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{cacheNameLabel: job.Name + "-cache"}}})
			}
			for i, object := range typed {
				policy := object.(*networkingv1.NetworkPolicy)
				if !metav1.IsControlledBy(policy, job) || policy.Namespace != job.Namespace {
					t.Fatal("policy has incorrect ownership or namespace")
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
		})
	}
}

func TestNetworkPolicyOwnershipAndOptOut(t *testing.T) {
	job := &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "alpha", Namespace: "team-a", UID: "uid"}}
	c := utiltesting.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, object client.Object, opts ...client.GetOption) error {
			if strings.HasPrefix(key.Name, "trainjob-") {
				if _, ok := object.(*metav1.PartialObjectMetadata); !ok {
					t.Errorf("policy ownership and cleanup must use metadata reads, got %T", object)
				}
			}
			return c.Get(ctx, key, object, opts...)
		},
	}).Build()
	enabled := &NetworkPolicy{client: c, config: configapi.NetworkPolicyConfig{Enabled: ptr.To(true)}}
	objects, err := enabled.Build(context.Background(), nil, job)
	if err != nil {
		t.Fatal(err)
	}
	typed, err := utiltesting.ToObject(c.Scheme(), objects...)
	if err != nil {
		t.Fatal(err)
	}
	for _, object := range typed {
		if err := c.Create(context.Background(), object.(client.Object)); err != nil {
			t.Fatal(err)
		}
	}
	// Completion must not remove isolation while the job's pods still exist.
	job.Status.Conditions = []metav1.Condition{{Type: trainer.TrainJobComplete, Status: metav1.ConditionTrue}}
	if got, err := enabled.Delete(context.Background(), job); err != nil || len(got) != 0 {
		t.Fatalf("enabled cleanup: %v, %v", got, err)
	}
	disabled := &NetworkPolicy{client: c}
	got, err := disabled.Delete(context.Background(), job)
	if err != nil || len(got) != 2 {
		t.Fatalf("opt-out cleanup: %v, %v", got, err)
	}
	foreign := typed[0].(*networkingv1.NetworkPolicy)
	foreign.OwnerReferences = nil
	if err := c.Update(context.Background(), foreign); err != nil {
		t.Fatal(err)
	}
	if _, err := enabled.Build(context.Background(), nil, job); err == nil || err.Error() != "NetworkPolicy team-a/trainjob-uid is not owned by TrainJob alpha" {
		t.Fatalf("unexpected ownership error: %v", err)
	}
	got, err = disabled.Delete(context.Background(), job)
	if err != nil || len(got) != 1 {
		t.Fatalf("foreign policy must survive opt-out: %v, %v", got, err)
	}
	if err := c.Delete(context.Background(), typed[1].(client.Object)); err != nil {
		t.Fatal(err)
	}
	if got, err := disabled.Delete(context.Background(), job); err != nil || len(got) != 0 {
		t.Fatalf("missing policies: %v, %v", got, err)
	}
}

func TestNetworkPolicyClientErrors(t *testing.T) {
	denied := errors.New("forbidden")
	c := utiltesting.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
		Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
			return denied
		},
	}).Build()
	p := &NetworkPolicy{client: c, config: configapi.NetworkPolicyConfig{Enabled: ptr.To(true)}}
	job := &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "alpha", Namespace: "team-a", UID: "uid"}}
	if _, err := p.Build(context.Background(), nil, job); !errors.Is(err, denied) {
		t.Fatalf("build error = %v", err)
	}
	p.config.Enabled = ptr.To(false)
	if _, err := p.Delete(context.Background(), job); !errors.Is(err, denied) {
		t.Fatalf("delete error = %v", err)
	}
}

func TestNetworkPolicyDoesNotDiscoverInfrastructure(t *testing.T) {
	c := utiltesting.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, object client.Object, opts ...client.GetOption) error {
			if _, ok := object.(*metav1.PartialObjectMetadata); !ok {
				t.Fatalf("unexpected infrastructure lookup for %s: %T", key, object)
			}
			return c.Get(ctx, key, object, opts...)
		},
		List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
			t.Fatal("policy construction must not list infrastructure endpoints")
			return nil
		},
	}).Build()
	p := &NetworkPolicy{client: c, config: configapi.NetworkPolicyConfig{Enabled: ptr.To(true)}}
	objects, err := p.Build(context.Background(), nil, &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "alpha", Namespace: "team-a", UID: "uid"}})
	if err != nil || len(objects) != 2 {
		t.Fatalf("build without infrastructure discovery: %v, %v", objects, err)
	}
}

func TestNetworkPolicyReconcilerBuilders(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			p := &NetworkPolicy{config: configapi.NetworkPolicyConfig{Enabled: ptr.To(enabled)}}
			if got := len(p.ReconcilerBuilders()); got != 1 {
				t.Fatalf("watch builders = %d, want 1 for policy repair or opt-out cleanup", got)
			}
		})
	}
}
