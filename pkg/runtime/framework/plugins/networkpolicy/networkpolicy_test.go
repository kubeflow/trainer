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
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	jobset "sigs.k8s.io/jobset/api/jobset/v1alpha2"

	configapi "github.com/kubeflow/trainer/v2/pkg/apis/config/v1alpha1"
	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/features"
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
			c := utiltesting.NewClientBuilder().WithObjects(statusDependencies()...).Build()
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
					PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
					Ingress:     []networkingv1.NetworkPolicyIngressRule{{From: peers}},
					Egress:      []networkingv1.NetworkPolicyEgressRule{{To: peers}},
				}
				infrastructure, err := plugin.(*NetworkPolicy).infrastructureEgress(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				want.Egress = append(want.Egress, infrastructure...)
				if diff := cmp.Diff(want, policy.Spec); diff != "" {
					t.Fatal(diff)
				}
			}
		})
	}
}

func TestNetworkPolicyConfiguredRules(t *testing.T) {
	cfg := &configapi.Configuration{NetworkPolicy: &configapi.NetworkPolicyConfig{
		Enabled: ptr.To(true),
		Ingress: []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"name": "monitoring"}}}}}},
		Egress:  []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "192.0.2.0/24"}}}}},
	}}
	c := utiltesting.NewClientBuilder().WithObjects(statusDependencies()...).Build()
	p, err := New(context.Background(), c, nil, cfg)
	if err != nil {
		t.Fatal(err)
	}
	// The plugin must not retain mutable pointers into the caller's configuration.
	cfg.NetworkPolicy.Egress[0].To[0].IPBlock.CIDR = "0.0.0.0/0"
	objects, err := p.(*NetworkPolicy).Build(context.Background(), nil, &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "alpha", Namespace: "team-a", UID: "uid"}})
	if err != nil {
		t.Fatal(err)
	}
	typed, err := utiltesting.ToObject(c.Scheme(), objects...)
	if err != nil {
		t.Fatal(err)
	}
	for _, object := range typed {
		policy := object.(*networkingv1.NetworkPolicy)
		if diff := cmp.Diff(cfg.NetworkPolicy.Ingress, policy.Spec.Ingress[1:]); diff != "" {
			t.Fatal(diff)
		}
		if got := policy.Spec.Egress[len(policy.Spec.Egress)-1].To[0].IPBlock.CIDR; got != "192.0.2.0/24" {
			t.Fatalf("egress CIDR = %s", got)
		}
	}
}

func TestNetworkPolicyOwnershipAndOptOut(t *testing.T) {
	job := &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "alpha", Namespace: "team-a", UID: "uid"}}
	c := utiltesting.NewClientBuilder().WithObjects(statusDependencies()...).WithInterceptorFuncs(interceptor.Funcs{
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

func statusDependencies() []client.Object {
	return []client.Object{
		&corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "kubeflow-system", Name: "custom-trainer"}, Spec: corev1.ServiceSpec{Selector: map[string]string{"app": "custom-trainer"}, Ports: []corev1.ServicePort{{Name: "status-server", Port: 10443, TargetPort: intstr.FromInt32(11443)}, {Name: "webhook", Port: 443}}}},
	}
}

func TestNetworkPolicyInfrastructureEgress(t *testing.T) {
	for _, statusEnabled := range []bool{false, true} {
		t.Run(fmt.Sprint(statusEnabled), func(t *testing.T) {
			c := utiltesting.NewClientBuilder().WithObjects(statusDependencies()...).Build()
			p := &NetworkPolicy{client: c}
			if statusEnabled {
				p.statusService = "custom-trainer"
			}
			rules, err := p.infrastructureEgress(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			want := []networkingv1.NetworkPolicyEgressRule{
				{To: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}}, PodSelector: &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "k8s-app", Operator: metav1.LabelSelectorOpIn, Values: []string{"kube-dns", "node-local-dns"}}}}}}, Ports: []networkingv1.NetworkPolicyPort{{Protocol: ptr.To(corev1.ProtocolUDP), Port: ptr.To(intstr.FromInt32(53))}, {Protocol: ptr.To(corev1.ProtocolTCP), Port: ptr.To(intstr.FromInt32(53))}}},
			}
			if statusEnabled {
				want = append(want, networkingv1.NetworkPolicyEgressRule{To: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kubeflow-system"}}, PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "custom-trainer"}}}}, Ports: []networkingv1.NetworkPolicyPort{{Protocol: ptr.To(corev1.ProtocolTCP), Port: ptr.To(intstr.FromInt32(11443))}}})
			}
			if diff := cmp.Diff(want, rules); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func TestNetworkPolicyDoesNotDiscoverControlPlane(t *testing.T) {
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
		t.Fatalf("build without control-plane discovery: %v, %v", objects, err)
	}
	typed, err := utiltesting.ToObject(c.Scheme(), objects...)
	if err != nil {
		t.Fatal(err)
	}
	for _, object := range typed {
		for _, rule := range object.(*networkingv1.NetworkPolicy).Spec.Egress {
			for _, peer := range rule.To {
				if peer.IPBlock != nil {
					t.Fatalf("unexpected automatic IP allowance: %v", peer.IPBlock)
				}
			}
		}
	}
}

func TestNetworkPolicyStatusServiceEgress(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate   func(*corev1.Service)
		wantPort intstr.IntOrString
		wantErr  string
	}{
		"numeric target port":  {wantPort: intstr.FromInt32(11443)},
		"named target port":    {mutate: func(s *corev1.Service) { s.Spec.Ports[0].TargetPort = intstr.FromString("status") }, wantPort: intstr.FromString("status")},
		"default target port":  {mutate: func(s *corev1.Service) { s.Spec.Ports[0].TargetPort = intstr.IntOrString{} }, wantPort: intstr.FromInt32(10443)},
		"missing status port":  {mutate: func(s *corev1.Service) { s.Spec.Ports = s.Spec.Ports[1:] }, wantErr: "no TCP port status-server found"},
		"non-TCP port":         {mutate: func(s *corev1.Service) { s.Spec.Ports[0].Protocol = corev1.ProtocolUDP }, wantErr: "no TCP port status-server found"},
		"selectorless service": {mutate: func(s *corev1.Service) { s.Spec.Selector = nil }, wantErr: "has no pod selector"},
	} {
		t.Run(name, func(t *testing.T) {
			service := statusDependencies()[0].(*corev1.Service)
			if tc.mutate != nil {
				tc.mutate(service)
			}
			c := utiltesting.NewClientBuilder().WithObjects(service).WithInterceptorFuncs(interceptor.Funcs{
				List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
					t.Fatal("status access must not discover endpoints")
					return nil
				},
			}).Build()
			p := &NetworkPolicy{client: c}
			rules, err := p.serviceEgress(context.Background(), client.ObjectKeyFromObject(service), "status-server")
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(rules) != 1 || len(rules[0].To) != 1 || rules[0].To[0].IPBlock != nil || rules[0].To[0].PodSelector == nil {
				t.Fatalf("expected selector-based status rule, got %v", rules)
			}
			if diff := cmp.Diff(tc.wantPort, *rules[0].Ports[0].Port); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func TestNetworkPolicyServiceDiscoveryErrors(t *testing.T) {
	denied := errors.New("get failed")
	c := utiltesting.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
		Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
			return denied
		},
	}).Build()
	p := &NetworkPolicy{client: c}
	if _, err := p.serviceEgress(context.Background(), client.ObjectKey{Namespace: "kubeflow-system", Name: "custom-trainer"}, "status-server"); !errors.Is(err, denied) {
		t.Fatalf("status discovery error = %v", err)
	}
}

func TestNetworkPolicyStatusServiceChanged(t *testing.T) {
	job := &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "alpha"}}
	c := utiltesting.NewClientBuilder().WithObjects(job).Build()
	p := &NetworkPolicy{client: c, config: configapi.NetworkPolicyConfig{Enabled: ptr.To(true)}, statusService: "custom-trainer"}
	service := statusDependencies()[0]
	if got := p.statusServiceChanged(context.Background(), service); len(got) != 1 || got[0].NamespacedName != client.ObjectKeyFromObject(job) {
		t.Fatal(got)
	}
	for _, key := range []client.ObjectKey{{Namespace: "default", Name: "kubernetes"}, {Namespace: "kubeflow-system", Name: "unrelated"}} {
		if got := p.statusServiceChanged(context.Background(), &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name}}); len(got) != 0 {
			t.Fatal(got)
		}
	}
	p.config.Enabled = ptr.To(false)
	if got := p.statusServiceChanged(context.Background(), service); len(got) != 0 {
		t.Fatal(got)
	}
	p.config.Enabled = ptr.To(true)
	p.statusService = ""
	if got := p.statusServiceChanged(context.Background(), service); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestNetworkPolicyStatusService(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, features.TrainJobStatus, enabled)
			c := utiltesting.NewClientBuilder().WithObjects(statusDependencies()...).Build()
			plugin, err := New(context.Background(), c, nil, &configapi.Configuration{CertManagement: &configapi.CertManagement{ServiceName: "custom-trainer"}})
			if err != nil {
				t.Fatal(err)
			}
			want := ""
			if enabled {
				want = "custom-trainer"
			}
			if got := plugin.(*NetworkPolicy).statusService; got != want {
				t.Fatalf("status service = %q, want %q", got, want)
			}
		})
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
