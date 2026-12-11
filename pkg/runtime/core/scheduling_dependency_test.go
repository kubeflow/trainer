// Copyright 2026 The Kubeflow Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package core_test

import (
	"context"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	schedulingv1beta1 "k8s.io/api/scheduling/v1beta1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	"k8s.io/utils/ptr"
	jobset "sigs.k8s.io/jobset/api/jobset/v1alpha2"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	"github.com/kubeflow/trainer/v2/pkg/features"
	runtimecore "github.com/kubeflow/trainer/v2/pkg/runtime/core"
	testingutil "github.com/kubeflow/trainer/v2/pkg/util/testing"
)

func TestTrainingRuntimeTransitiveScheduling(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, features.TrainJobWorkloadAwareScheduling, true)
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, features.TrainJobStatus, false)
	cases := map[string]struct {
		groups  [][]string
		wantMin int32
	}{
		"chain leaves and reenters group": {groups: [][]string{{"prepare", "node"}, {"verify"}}, wantMin: 1},
		"chain entirely in one group":     {groups: [][]string{{"prepare", "verify", "node"}}, wantMin: 1},
		"one group per stage":             {groups: [][]string{{"prepare"}, {"verify"}, {"node"}}, wantMin: 1},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			rt := makeSequentialSchedulingRuntime(tc.groups)
			builder := testingutil.WithWorkloadRESTMapping(testingutil.NewClientBuilder()).WithObjects(rt)
			c := builder.Build()
			r, err := runtimecore.NewTrainingRuntime(ctx, c, testingutil.AsIndex(builder), nil)
			if err != nil {
				t.Fatal(err)
			}
			configs, err := r.NewObjects(ctx, makeSequentialTrainJob())
			if err != nil {
				t.Fatal(err)
			}
			objects, err := testingutil.ToObject(c.Scheme(), configs...)
			if err != nil {
				t.Fatal(err)
			}
			var js *jobset.JobSet
			for _, obj := range objects {
				if typed, ok := obj.(*jobset.JobSet); ok {
					js = typed
				}
			}
			if js == nil {
				t.Fatal("JobSet was not built")
			}
			groupName := ptr.Deref(js.Spec.ReplicatedJobs[0].Template.Spec.Template.Spec.SchedulingGroup.PodGroupName, "")
			var workloadCount, groupCount int
			for _, obj := range objects {
				switch typed := obj.(type) {
				case *schedulingv1beta1.PodGroup:
					if typed.Name == groupName {
						groupCount++
						if got := typed.Spec.SchedulingPolicy.Gang.MinCount; got != tc.wantMin {
							t.Errorf("PodGroup minCount = %d, want %d", got, tc.wantMin)
						}
					}
				case *schedulingv1beta1.Workload:
					if len(typed.Spec.PodGroupTemplates) != len(tc.groups) {
						t.Errorf("Workload has %d templates, want %d", len(typed.Spec.PodGroupTemplates), len(tc.groups))
					}
					for _, template := range typed.Spec.PodGroupTemplates {
						if template.SchedulingPolicy.Gang != nil && template.SchedulingPolicy.Gang.MinCount != tc.wantMin {
							t.Errorf("Workload template minCount = %d, want %d", template.SchedulingPolicy.Gang.MinCount, tc.wantMin)
						}
					}
					workloadCount++
				}
			}
			if workloadCount != 1 || groupCount != 1 {
				t.Fatalf("got %d Workloads and %d matching PodGroups", workloadCount, groupCount)
			}
		})
	}
}

func makeSequentialTrainJob() *trainer.TrainJob {
	return &trainer.TrainJob{
		TypeMeta:   metav1.TypeMeta{APIVersion: trainer.GroupVersion.String(), Kind: trainer.TrainJobKind},
		ObjectMeta: metav1.ObjectMeta{Name: "scheduling-repro", Namespace: "default", UID: types.UID("trainjob-uid")},
		Spec: trainer.TrainJobSpec{
			RuntimeRef: trainer.RuntimeRef{Name: "sequential-runtime", Kind: ptr.To(trainer.TrainingRuntimeKind), APIGroup: ptr.To(trainer.GroupVersion.Group)},
			Trainer:    &trainer.Trainer{NumNodes: ptr.To[int32](1)},
		},
	}
}

func makeSequentialSchedulingRuntime(groups [][]string) *trainer.TrainingRuntime {
	names := []string{"prepare", "verify", "node"}
	rt := &trainer.TrainingRuntime{
		TypeMeta:   metav1.TypeMeta{APIVersion: trainer.GroupVersion.String(), Kind: trainer.TrainingRuntimeKind},
		ObjectMeta: metav1.ObjectMeta{Name: "sequential-runtime", Namespace: "default"},
		Spec: trainer.TrainingRuntimeSpec{
			MLPolicy:   &trainer.MLPolicy{NumNodes: ptr.To[int32](1)},
			Scheduling: &trainer.TrainingRuntimeScheduling{},
		},
	}
	for _, targets := range groups {
		rt.Spec.Scheduling.ReplicatedJobs = append(rt.Spec.Scheduling.ReplicatedJobs, trainer.ReplicatedJobScheduling{TargetReplicatedJobs: targets})
	}
	for i, name := range names {
		labels := map[string]string{}
		if name == constants.Node {
			labels[constants.LabelTrainJobAncestor] = constants.AncestorTrainer
		}
		rj := jobset.ReplicatedJob{
			Name: name, Replicas: 1,
			Template: batchv1.JobTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: batchv1.JobSpec{
					Parallelism: ptr.To[int32](1), Completions: ptr.To[int32](1),
					CompletionMode: ptr.To(batchv1.IndexedCompletion),
					Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
						RestartPolicy: corev1.RestartPolicyNever,
						Containers:    []corev1.Container{{Name: name, Image: "busybox:1.37", Command: []string{"sh", "-c", "sleep 3600"}}},
					}},
				},
			},
		}
		if i > 0 {
			rj.DependsOn = []jobset.DependsOn{{Name: names[i-1], Status: jobset.DependencyReady}}
		}
		rt.Spec.Template.Spec.ReplicatedJobs = append(rt.Spec.Template.Spec.ReplicatedJobs, rj)
	}
	return rt
}
