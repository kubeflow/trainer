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

package jax

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	"k8s.io/utils/ptr"

	"github.com/kubeflow/trainer/v2/pkg/constants"
	"github.com/kubeflow/trainer/v2/pkg/runtime"
	"github.com/kubeflow/trainer/v2/pkg/runtime/framework"
	utiltesting "github.com/kubeflow/trainer/v2/pkg/util/testing"
)

// TestJAXEnforceMLPolicyTrainerPort verifies that JAX_COORDINATOR_ADDRESS and the containerPort
// both follow constants.TrainerPortAnnotation.
func TestJAXEnforceMLPolicyTrainerPort(t *testing.T) {
	const uid = "83c368b3-3aca-4223-9cae-64bb23cf1303"
	cases := map[string]struct {
		annotation             string
		predeclaredDefaultPort bool
		wantPort               int32
		wantErr                bool
	}{
		"auto annotation drives JAX_COORDINATOR_ADDRESS and containerPort": {
			annotation: constants.TrainerPortAuto,
			wantPort:   21041, // golden FNV-32a value for uid, see TestAutoTrainerPort.
		},
		"explicit annotation drives JAX_COORDINATOR_ADDRESS and containerPort": {
			annotation: "29501",
			wantPort:   29501,
		},
		"runtime template pre-declaring the default port is migrated, not duplicated": {
			annotation:             "29501",
			predeclaredDefaultPort: true,
			wantPort:               29501,
		},
		"invalid annotation fails closed": {
			annotation: "70000",
			wantErr:    true,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			trainJob := utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "trainJob").UID(uid).Obj()
			trainJob.Annotations = map[string]string{constants.TrainerPortAnnotation: tc.annotation}

			nodeContainer := corev1ac.Container().WithName(constants.Node)
			if tc.predeclaredDefaultPort {
				nodeContainer = nodeContainer.WithPorts(corev1ac.ContainerPort().WithContainerPort(constants.ContainerTrainerPort))
			}
			info := runtime.NewInfo(
				runtime.WithMLPolicySource(
					utiltesting.MakeMLPolicyWrapper().
						WithMLPolicySource(*utiltesting.MakeMLPolicySourceWrapper().JAXPolicy().Obj()).
						Obj(),
				),
				runtime.WithPodSet(constants.Node, ptr.To(constants.AncestorTrainer), 1, corev1.PodSpec{}, corev1ac.PodSpec().
					WithContainers(nodeContainer),
				),
			)

			ctx, cancel := context.WithCancel(context.TODO())
			t.Cleanup(cancel)
			p, err := New(ctx, utiltesting.NewClientBuilder().Build(), nil, nil)
			if err != nil {
				t.Fatalf("Failed to initialize JAX plugin: %v", err)
			}

			err = p.(framework.EnforceMLPolicyPlugin).EnforceMLPolicy(info, trainJob)
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), constants.TrainerPortAnnotation) {
					t.Fatalf("expected an error mentioning %q, got %v", constants.TrainerPortAnnotation, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			container := info.TemplateSpec.PodSets[0].Containers[0]
			wantAddr := fmt.Sprintf("trainJob-node-0-0.trainJob:%d", tc.wantPort)
			if got := utiltesting.EnvValue(container.Env, "JAX_COORDINATOR_ADDRESS"); got != wantAddr {
				t.Errorf("JAX_COORDINATOR_ADDRESS = %q, want %q", got, wantAddr)
			}
			if got := utiltesting.ContainerPorts(container.Ports); !slices.Equal(got, []int32{tc.wantPort}) {
				t.Errorf("containerPorts = %v, want [%d]", got, tc.wantPort)
			}
		})
	}
}
