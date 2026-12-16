/*
Copyright 2026 The Kubeflow Authors.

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

package runtime

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	apiruntime "k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/kubeflow/trainer/v2/pkg/constants"
)

func TestWithAPIReaderAndUncachedReader(t *testing.T) {
	baseClient := fake.NewClientBuilder().Build()
	apiReader := fake.NewClientBuilder().Build()

	if got := UncachedReader(baseClient); got != nil {
		t.Fatalf("UncachedReader(baseClient) = %v, want nil", got)
	}
	if got := WithAPIReader(baseClient, nil); got != baseClient {
		t.Fatalf("WithAPIReader(baseClient, nil) did not return original client")
	}

	wrapped := WithAPIReader(baseClient, apiReader)
	if got := UncachedReader(wrapped); got != apiReader {
		t.Fatalf("UncachedReader(wrapped) = %v, want %v", got, apiReader)
	}
}

func TestEnsureTrainJobLabel(t *testing.T) {
	scheme := apiruntime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-job-runtime-snapshot",
			Namespace: metav1.NamespaceDefault,
			Labels: map[string]string{
				"existing": "value",
			},
		},
		Data: map[string]string{
			"runtime": "preserved",
		},
	}

	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(cm).Build()
	ctx := context.Background()

	if err := EnsureTrainJobLabel(ctx, c, cm.DeepCopy(), "test-job"); err != nil {
		t.Fatalf("EnsureTrainJobLabel() unexpected error: %v", err)
	}

	got := &corev1.ConfigMap{}
	if err := c.Get(ctx, client.ObjectKeyFromObject(cm), got); err != nil {
		t.Fatalf("Get() unexpected error: %v", err)
	}
	if got.Labels[constants.LabelTrainJobName] != "test-job" {
		t.Errorf("Label %q = %q, want %q", constants.LabelTrainJobName, got.Labels[constants.LabelTrainJobName], "test-job")
	}
	if got.Labels["existing"] != "value" {
		t.Errorf("Existing label \"existing\" = %q, want \"value\"", got.Labels["existing"])
	}
	if got.Data["runtime"] != "preserved" {
		t.Errorf("Data[\"runtime\"] = %q, want \"preserved\"", got.Data["runtime"])
	}

	// Idempotent when label already matches.
	if err := EnsureTrainJobLabel(ctx, c, got, "test-job"); err != nil {
		t.Fatalf("EnsureTrainJobLabel() second call unexpected error: %v", err)
	}
}
