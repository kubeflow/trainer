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

package torch

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"
	batchv1ac "k8s.io/client-go/applyconfigurations/batch/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	"k8s.io/utils/ptr"
	jobsetv1alpha2ac "sigs.k8s.io/jobset/client-go/applyconfiguration/jobset/v1alpha2"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	"github.com/kubeflow/trainer/v2/pkg/runtime"
	"github.com/kubeflow/trainer/v2/pkg/runtime/framework"
	utiltesting "github.com/kubeflow/trainer/v2/pkg/util/testing"
)

// TestTorchEnforceMLPolicyTrainerPort verifies that PET_MASTER_PORT, the torchtune rendezvous
// endpoint and the containerPort all follow constants.TrainerPortAnnotation.
func TestTorchEnforceMLPolicyTrainerPort(t *testing.T) {
	const uid = "83c368b3-3aca-4223-9cae-64bb23cf1303"
	cases := map[string]struct {
		annotation             string
		numProcPerNode         int32
		torchTune              bool
		predeclaredDefaultPort bool
		templateCommand        []string
		wantRdzvEndpoint       string
		wantPort               int32
		wantErr                bool
	}{
		"auto annotation drives PET_MASTER_PORT and containerPort": {
			annotation: constants.TrainerPortAuto,
			wantPort:   21041, // golden FNV-32a value for uid, see TestAutoTrainerPort.
		},
		"explicit annotation drives PET_MASTER_PORT and containerPort": {
			annotation: "29501",
			wantPort:   29501,
		},
		"torchtune rendezvous endpoint uses the resolved port": {
			annotation:     "29501",
			numProcPerNode: 2,
			torchTune:      true,
			wantPort:       29501,
		},
		"torchtune runtime without the trainer entrypoint repoints the template rendezvous endpoint": {
			annotation:       "29501",
			templateCommand:  []string{"tune", "run", "--rdzv_endpoint=localhost:29500", "full_finetune_distributed"},
			wantRdzvEndpoint: "--rdzv_endpoint=localhost:29501",
			wantPort:         29501,
		},
		"torchtune template rendezvous endpoint keeps a bracketed IPv6 host": {
			annotation:       "29501",
			templateCommand:  []string{"tune", "run", "--rdzv_endpoint=[::1]:29500", "full_finetune_distributed"},
			wantRdzvEndpoint: "--rdzv_endpoint=[::1]:29501",
			wantPort:         29501,
		},
		"torchtune template rendezvous endpoint without a port gets the resolved port appended": {
			annotation:       "29501",
			templateCommand:  []string{"tune", "run", "--rdzv_endpoint=localhost", "full_finetune_distributed"},
			wantRdzvEndpoint: "--rdzv_endpoint=localhost:29501",
			wantPort:         29501,
		},
		"torchtune template rendezvous endpoint accepts the hyphenated spelling": {
			annotation:       "29501",
			templateCommand:  []string{"tune", "run", "--rdzv-endpoint=localhost:29500", "full_finetune_distributed"},
			wantRdzvEndpoint: "--rdzv-endpoint=localhost:29501",
			wantPort:         29501,
		},
		"torchtune template rendezvous endpoint given as the next argument is repointed": {
			annotation:       "29501",
			templateCommand:  []string{"tune", "run", "--rdzv_endpoint", "localhost:29500", "full_finetune_distributed"},
			wantRdzvEndpoint: "localhost:29501",
			wantPort:         29501,
		},
		"runtime template pre-declaring the default port is migrated, not duplicated": {
			annotation:             "29501",
			predeclaredDefaultPort: true,
			wantPort:               29501,
		},
		"invalid annotation fails closed": {
			annotation: "abc",
			wantErr:    true,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			trainerWrapper := utiltesting.MakeTrainJobTrainerWrapper().NumNodes(1)
			if tc.numProcPerNode > 0 {
				trainerWrapper = trainerWrapper.NumProcPerNode(tc.numProcPerNode)
			}
			if tc.torchTune {
				trainerWrapper = trainerWrapper.Container(
					"ghcr.io/kubeflow/trainer/torchtune-trainer", constants.TorchTuneEntrypoint,
					[]string{"dtype=fp16"}, corev1.ResourceList{},
				)
			}
			jobWrapper := utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "trainJob").UID(uid).Trainer(trainerWrapper.Obj())
			if tc.torchTune {
				jobWrapper = jobWrapper.RuntimeRef(
					trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "torchtune-llama3.2-1b",
				)
			}
			trainJob := jobWrapper.Obj()
			trainJob.Annotations = map[string]string{constants.TrainerPortAnnotation: tc.annotation}

			nodeContainer := corev1ac.Container().WithName(constants.Node)
			if tc.predeclaredDefaultPort {
				nodeContainer = nodeContainer.WithPorts(corev1ac.ContainerPort().WithContainerPort(constants.ContainerTrainerPort))
			}
			if len(tc.templateCommand) > 0 {
				nodeContainer = nodeContainer.WithCommand(tc.templateCommand...)
			}
			info := runtime.NewInfo(
				runtime.WithMLPolicySource(
					utiltesting.MakeMLPolicyWrapper().
						WithMLPolicySource(*utiltesting.MakeMLPolicySourceWrapper().TorchPolicy().Obj()).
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
				t.Fatalf("Failed to initialize Torch plugin: %v", err)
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
			// torchtune rendezvous happens on the command line, so the main container
			// only carries PET_* and the port; torchrun also gets PET_MASTER_PORT.
			if !tc.torchTune {
				if got := utiltesting.EnvValue(container.Env, constants.TorchEnvMasterPort); got != strconv.Itoa(int(tc.wantPort)) {
					t.Errorf("PET_MASTER_PORT = %q, want %d", got, tc.wantPort)
				}
				if tc.wantRdzvEndpoint != "" && !slices.Contains(container.Command, tc.wantRdzvEndpoint) {
					t.Errorf("command %v does not contain %q", container.Command, tc.wantRdzvEndpoint)
				}
			}
			if got := utiltesting.ContainerPorts(container.Ports); !slices.Equal(got, []int32{tc.wantPort}) {
				t.Errorf("containerPorts = %v, want [%d]", got, tc.wantPort)
			}
			if tc.torchTune {
				want := fmt.Sprintf("%s=trainJob-node-0-0.trainJob:%d", constants.TorchTuneArgRdzvEndpoint, tc.wantPort)
				if !slices.Contains(trainJob.Spec.Trainer.Command, want) {
					t.Errorf("command %v does not contain %q", trainJob.Spec.Trainer.Command, want)
				}
			}
		})
	}
}

func TestRewriteRdzvEndpoint(t *testing.T) {
	cases := map[string]struct {
		command []string
		want    []string
	}{
		"inline endpoint with the underscore spelling": {
			command: []string{"tune", "run", "--rdzv_endpoint=localhost:29500"},
			want:    []string{"tune", "run", "--rdzv_endpoint=localhost:29501"},
		},
		"inline endpoint with the hyphenated spelling": {
			command: []string{"tune", "run", "--rdzv-endpoint=localhost:29500"},
			want:    []string{"tune", "run", "--rdzv-endpoint=localhost:29501"},
		},
		"endpoint given as the next argument": {
			command: []string{"tune", "run", "--rdzv_endpoint", "localhost:29500", "recipe"},
			want:    []string{"tune", "run", "--rdzv_endpoint", "localhost:29501", "recipe"},
		},
		"bracketed IPv6 host is preserved": {
			command: []string{"--rdzv_endpoint=[::1]:29500"},
			want:    []string{"--rdzv_endpoint=[::1]:29501"},
		},
		"port is appended to a host-only endpoint": {
			command: []string{"--rdzv_endpoint=localhost"},
			want:    []string{"--rdzv_endpoint=localhost:29501"},
		},
		"port is appended to a host-only bracketed IPv6 endpoint": {
			command: []string{"--rdzv_endpoint=[::1]"},
			want:    []string{"--rdzv_endpoint=[::1]:29501"},
		},
		"port is appended to a host-only bare IPv6 endpoint": {
			command: []string{"--rdzv_endpoint=::1"},
			want:    []string{"--rdzv_endpoint=[::1]:29501"},
		},
		"a flag following the endpoint flag is not taken as its value": {
			command: []string{"--rdzv_endpoint", "--config", "x"},
			want:    []string{"--rdzv_endpoint", "--config", "x"},
		},
		"the endpoint flag as the last argument is left alone": {
			command: []string{"tune", "run", "--rdzv_endpoint"},
			want:    []string{"tune", "run", "--rdzv_endpoint"},
		},
		"other arguments carrying a host:port are left alone": {
			command: []string{"--config=localhost:29500", "--rdzv_backend=c10d"},
			want:    []string{"--config=localhost:29500", "--rdzv_backend=c10d"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			container := &runtime.Container{Command: tc.command}
			rewriteRdzvEndpoint(container, 29501)
			if diff := cmp.Diff(tc.want, container.Command); diff != "" {
				t.Errorf("unexpected command after rewriteRdzvEndpoint (-want, +got): %s", diff)
			}
		})
	}
}

func TestValidateRdzvEndpointOwnership(t *testing.T) {
	annotationPath := field.NewPath("metadata", "annotations").Key(constants.TrainerPortAnnotation)
	const detail = "must be the only source of the rendezvous port: remove %s from the trainer command, the trainer args and the runtime template args"
	templateWithArgs := func(args ...string) *runtime.Info {
		return runtime.NewInfo(
			runtime.WithTemplateSpecObjApply(jobsetv1alpha2ac.JobSetSpec().
				WithReplicatedJobs(jobsetv1alpha2ac.ReplicatedJob().
					WithName(constants.Node).
					WithTemplate(batchv1ac.JobTemplateSpec().
						WithSpec(batchv1ac.JobSpec().
							WithTemplate(corev1ac.PodTemplateSpec().
								WithSpec(corev1ac.PodSpec().
									WithContainers(corev1ac.Container().WithName(constants.Node).WithArgs(args...)),
								),
							),
						),
					),
				),
			),
		)
	}
	cases := map[string]struct {
		annotations map[string]string
		trainer     *trainer.Trainer
		info        *runtime.Info
		wantErrs    field.ErrorList
	}{
		"no annotation is accepted": {
			trainer: utiltesting.MakeTrainJobTrainerWrapper().
				Container("", []string{"torchrun", "--rdzv_endpoint=localhost:29500"}, nil, corev1.ResourceList{}).
				Obj(),
		},
		"default port is accepted": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "29500"},
			trainer: utiltesting.MakeTrainJobTrainerWrapper().
				Container("", []string{"torchrun", "--rdzv_endpoint=localhost:29500"}, nil, corev1.ResourceList{}).
				Obj(),
		},
		"torchtune entrypoint is accepted because the plugin generates its endpoint": {
			annotations: map[string]string{constants.TrainerPortAnnotation: constants.TrainerPortAuto},
			trainer: utiltesting.MakeTrainJobTrainerWrapper().
				Container("", constants.TorchTuneEntrypoint, nil, corev1.ResourceList{}).
				Obj(),
		},
		"hardcoded endpoint in the trainer command is rejected": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "29501"},
			trainer: utiltesting.MakeTrainJobTrainerWrapper().
				Container("", []string{"torchrun", "--rdzv-endpoint=localhost:29500"}, nil, corev1.ResourceList{}).
				Obj(),
			wantErrs: field.ErrorList{field.Invalid(annotationPath, "29501", fmt.Sprintf(detail, "--rdzv-endpoint=localhost:29500"))},
		},
		"hardcoded endpoint in the trainer args is rejected": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "29501"},
			trainer: utiltesting.MakeTrainJobTrainerWrapper().
				Container("", nil, []string{"--rdzv_endpoint", "localhost:29500"}, corev1.ResourceList{}).
				Obj(),
			wantErrs: field.ErrorList{field.Invalid(annotationPath, "29501", fmt.Sprintf(detail, "--rdzv_endpoint localhost:29500"))},
		},
		"hardcoded endpoint in the runtime template args is rejected": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "29501"},
			info:        templateWithArgs("--rdzv_endpoint=localhost:29500"),
			wantErrs:    field.ErrorList{field.Invalid(annotationPath, "29501", fmt.Sprintf(detail, "--rdzv_endpoint=localhost:29500"))},
		},
		"all hardcoded endpoints are reported together": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "29501"},
			trainer: utiltesting.MakeTrainJobTrainerWrapper().
				Container("", []string{"torchrun", "--rdzv_endpoint=localhost:29500"}, []string{"--rdzv-endpoint=localhost:29500"}, corev1.ResourceList{}).
				Obj(),
			info:     templateWithArgs("--rdzv_endpoint=localhost:29500"),
			wantErrs: field.ErrorList{field.Invalid(annotationPath, "29501", fmt.Sprintf(detail, "--rdzv_endpoint=localhost:29500, --rdzv-endpoint=localhost:29500, --rdzv_endpoint=localhost:29500"))},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			trainJob := utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").Obj()
			trainJob.Annotations = tc.annotations
			trainJob.Spec.Trainer = tc.trainer
			if diff := cmp.Diff(tc.wantErrs, validateRdzvEndpointOwnership(tc.info, trainJob)); diff != "" {
				t.Errorf("unexpected errors from validateRdzvEndpointOwnership (-want, +got): %s", diff)
			}
		})
	}
}
