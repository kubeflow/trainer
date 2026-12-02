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

package runtime

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	"k8s.io/utils/ptr"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	utiltesting "github.com/kubeflow/trainer/v2/pkg/util/testing"
)

// The golden values pin AutoTrainerPort to its exact FNV-32a mapping. The resolved port is
// written into the immutable JobSet of running TrainJobs, so changing the hash or the range
// must be a deliberate decision, not a silent side effect.
const (
	goldenUID      = "83c368b3-3aca-4223-9cae-64bb23cf1303"
	goldenName     = "pod-72q2rxkah"
	goldenPort     = 21041
	goldenNamePort = 25857

	validForms = `must be "auto" or an integer in [1024, 65535]`
)

func TestTrainerPort(t *testing.T) {
	cases := map[string]struct {
		annotations map[string]string
		uid         string
		nilTrainJob bool
		wantPort    int32
		wantErr     string // substring of the error; empty means no error is expected
	}{
		"nil TrainJob is rejected": {
			nilTrainJob: true,
			wantErr:     "must not be nil",
		},
		"no annotation keeps the upstream default": {
			wantPort: constants.ContainerTrainerPort,
		},
		"blank annotation keeps the upstream default": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "  "},
			wantPort:    constants.ContainerTrainerPort,
		},
		"explicit port is honored": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "29501"},
			wantPort:    29501,
		},
		"explicit port with surrounding spaces is honored": {
			annotations: map[string]string{constants.TrainerPortAnnotation: " 22921 "},
			wantPort:    22921,
		},
		"minimum port is honored": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "1024"},
			wantPort:    1024,
		},
		"maximum port is honored": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "65535"},
			wantPort:    65535,
		},
		"auto resolves to the stable hash of the UID": {
			annotations: map[string]string{constants.TrainerPortAnnotation: constants.TrainerPortAuto},
			uid:         goldenUID,
			wantPort:    goldenPort,
		},
		"auto with surrounding spaces is honored": {
			annotations: map[string]string{constants.TrainerPortAnnotation: " auto "},
			uid:         goldenUID,
			wantPort:    goldenPort,
		},
		"auto falls back to the name when the UID is empty": {
			annotations: map[string]string{constants.TrainerPortAnnotation: constants.TrainerPortAuto},
			wantPort:    goldenNamePort,
		},
		"non-numeric annotation is rejected": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "abc"},
			wantErr:     `invalid value "abc" for annotation "trainer.kubeflow.org/trainer-port"`,
		},
		"port below the minimum is rejected": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "1023"},
			wantErr:     validForms,
		},
		"port above the maximum is rejected": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "65536"},
			wantErr:     validForms,
		},
		"overflowing annotation is rejected": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "99999999999999"},
			wantErr:     validForms,
		},
		"uppercase AUTO is rejected": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "AUTO"},
			wantErr:     validForms,
		},
		"signed port is honored": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "+29500"},
			wantPort:    29500,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var trainJob *trainer.TrainJob
			if !tc.nilTrainJob {
				trainJob = utiltesting.MakeTrainJobWrapper("default", goldenName).UID(tc.uid).Obj()
				trainJob.Annotations = tc.annotations
			}

			port, err := TrainerPort(trainJob)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if port != tc.wantPort {
				t.Fatalf("expected port %d, got %d", tc.wantPort, port)
			}
		})
	}
}

func TestAutoTrainerPort(t *testing.T) {
	cases := map[string]struct {
		uid      string
		name     string
		wantPort int32
	}{
		"golden value for a UID": {
			uid:      goldenUID,
			name:     goldenName,
			wantPort: goldenPort,
		},
		"golden value for the name fallback": {
			name:     goldenName,
			wantPort: goldenNamePort,
		},
		"the name is ignored once the UID is set": {
			uid:      goldenUID,
			name:     "renamed",
			wantPort: goldenPort,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := AutoTrainerPort(tc.uid, tc.name); got != tc.wantPort {
				t.Fatalf("expected port %d, got %d", tc.wantPort, got)
			}
		})
	}

	// Distinct inputs must spread across the range instead of collapsing onto a handful of ports.
	distinct := map[int32]struct{}{}
	for i := range 200 {
		distinct[AutoTrainerPort(fmt.Sprintf("uid-%d", i), "")] = struct{}{}
	}
	if len(distinct) < 190 {
		t.Fatalf("expected hashed ports to spread across the range, got only %d distinct values", len(distinct))
	}

	// Every hashed port must land inside the configured range.
	for i := range 1000 {
		if p := AutoTrainerPort(fmt.Sprintf("uid-%d", i), ""); p < constants.TrainerPortRangeStart || p >= constants.TrainerPortRangeStart+constants.TrainerPortRangeSize {
			t.Fatalf("port %d for uid-%d is outside [%d, %d)", p, i, constants.TrainerPortRangeStart, constants.TrainerPortRangeStart+constants.TrainerPortRangeSize)
		}
	}

	// The hashed range must stay below the default NodePort range (30000-32767), see TrainerPortRangeStart.
	if end := constants.TrainerPortRangeStart + constants.TrainerPortRangeSize; end > 30000 {
		t.Fatalf("hashed port range ends at %d, which overlaps the NodePort range", end)
	}
}

func TestValidateTrainerPort(t *testing.T) {
	annotationPath := field.NewPath("metadata", "annotations").Key(constants.TrainerPortAnnotation)
	cases := map[string]struct {
		annotations map[string]string
		nilTrainJob bool
		wantErrs    field.ErrorList
	}{
		"nil TrainJob is accepted": {
			nilTrainJob: true,
		},
		"no annotation is accepted": {},
		"blank annotation is accepted": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "  "},
		},
		"auto is accepted": {
			annotations: map[string]string{constants.TrainerPortAnnotation: constants.TrainerPortAuto},
		},
		"explicit port is accepted": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "29501"},
		},
		"typo is rejected with the valid forms": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "2950x"},
			wantErrs:    field.ErrorList{field.Invalid(annotationPath, "2950x", validForms)},
		},
		"out-of-range port is rejected with the valid forms": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "80"},
			wantErrs:    field.ErrorList{field.Invalid(annotationPath, "80", validForms)},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var trainJob *trainer.TrainJob
			if !tc.nilTrainJob {
				trainJob = utiltesting.MakeTrainJobWrapper("default", "test").Obj()
				trainJob.Annotations = tc.annotations
			}

			if diff := cmp.Diff(tc.wantErrs, ValidateTrainerPort(trainJob)); diff != "" {
				t.Errorf("unexpected errors from ValidateTrainerPort (-want, +got): %s", diff)
			}
		})
	}
}

func TestUpsertTrainerPort(t *testing.T) {
	const trainerPort = 23456
	udpDefault := *corev1ac.ContainerPort().WithContainerPort(constants.ContainerTrainerPort).WithProtocol(corev1.ProtocolUDP)
	cases := map[string]struct {
		template    []corev1ac.ContainerPortApplyConfiguration
		trainerPort int32
		want        []corev1ac.ContainerPortApplyConfiguration
		wantErr     string // substring of the error; empty means no error is expected
	}{
		"adds the port when the template declares none": {
			trainerPort: trainerPort,
			want:        []corev1ac.ContainerPortApplyConfiguration{*corev1ac.ContainerPort().WithContainerPort(trainerPort)},
		},
		"adds the default port when the template declares none": {
			trainerPort: constants.ContainerTrainerPort,
			want:        []corev1ac.ContainerPortApplyConfiguration{*corev1ac.ContainerPort().WithContainerPort(constants.ContainerTrainerPort)},
		},
		"replaces the default port declared by the runtime template": {
			template:    []corev1ac.ContainerPortApplyConfiguration{*corev1ac.ContainerPort().WithContainerPort(constants.ContainerTrainerPort)},
			trainerPort: trainerPort,
			want:        []corev1ac.ContainerPortApplyConfiguration{*corev1ac.ContainerPort().WithContainerPort(trainerPort)},
		},
		"migrates the hostPort together with the containerPort": {
			template: []corev1ac.ContainerPortApplyConfiguration{
				*corev1ac.ContainerPort().WithContainerPort(constants.ContainerTrainerPort).WithHostPort(constants.ContainerTrainerPort),
			},
			trainerPort: trainerPort,
			want: []corev1ac.ContainerPortApplyConfiguration{
				*corev1ac.ContainerPort().WithContainerPort(trainerPort).WithHostPort(trainerPort),
			},
		},
		"keeps a hostPort that does not map the default port": {
			template: []corev1ac.ContainerPortApplyConfiguration{
				*corev1ac.ContainerPort().WithContainerPort(constants.ContainerTrainerPort).WithHostPort(31000),
			},
			trainerPort: trainerPort,
			want: []corev1ac.ContainerPortApplyConfiguration{
				*corev1ac.ContainerPort().WithContainerPort(trainerPort).WithHostPort(31000),
			},
		},
		"keeps the port name and unrelated ports": {
			template: []corev1ac.ContainerPortApplyConfiguration{
				*corev1ac.ContainerPort().WithName("metrics").WithContainerPort(6000),
				*corev1ac.ContainerPort().WithName("rdzv").WithContainerPort(constants.ContainerTrainerPort),
			},
			trainerPort: trainerPort,
			want: []corev1ac.ContainerPortApplyConfiguration{
				*corev1ac.ContainerPort().WithName("metrics").WithContainerPort(6000),
				*corev1ac.ContainerPort().WithName("rdzv").WithContainerPort(trainerPort),
			},
		},
		"keeps a named default entry untouched": {
			template: []corev1ac.ContainerPortApplyConfiguration{
				*corev1ac.ContainerPort().WithName("rdzv").WithContainerPort(constants.ContainerTrainerPort).WithHostPort(constants.ContainerTrainerPort),
			},
			trainerPort: constants.ContainerTrainerPort,
			want: []corev1ac.ContainerPortApplyConfiguration{
				*corev1ac.ContainerPort().WithName("rdzv").WithContainerPort(constants.ContainerTrainerPort).WithHostPort(constants.ContainerTrainerPort),
			},
		},
		"keeps an already declared resolved port untouched": {
			template: []corev1ac.ContainerPortApplyConfiguration{
				*corev1ac.ContainerPort().WithName("rdzv").WithContainerPort(trainerPort),
			},
			trainerPort: trainerPort,
			want: []corev1ac.ContainerPortApplyConfiguration{
				*corev1ac.ContainerPort().WithName("rdzv").WithContainerPort(trainerPort),
			},
		},
		"does not mutate the caller's slice when dropping the default port": {
			template: []corev1ac.ContainerPortApplyConfiguration{
				*corev1ac.ContainerPort().WithContainerPort(constants.ContainerTrainerPort),
				*corev1ac.ContainerPort().WithContainerPort(trainerPort),
			},
			trainerPort: trainerPort,
			want:        []corev1ac.ContainerPortApplyConfiguration{*corev1ac.ContainerPort().WithContainerPort(trainerPort)},
		},
		"refuses to drop a named default port a probe or Service may refer to": {
			template: []corev1ac.ContainerPortApplyConfiguration{
				*corev1ac.ContainerPort().WithName("rdzv").WithContainerPort(constants.ContainerTrainerPort),
				*corev1ac.ContainerPort().WithName("metrics").WithContainerPort(trainerPort),
			},
			trainerPort: trainerPort,
			want: []corev1ac.ContainerPortApplyConfiguration{
				*corev1ac.ContainerPort().WithName("rdzv").WithContainerPort(constants.ContainerTrainerPort),
				*corev1ac.ContainerPort().WithName("metrics").WithContainerPort(trainerPort),
			},
			wantErr: fmt.Sprintf("next to the named default port %q", "rdzv"),
		},
		"migrates only the TCP default port and leaves a UDP entry alone": {
			template: []corev1ac.ContainerPortApplyConfiguration{
				*corev1ac.ContainerPort().WithContainerPort(constants.ContainerTrainerPort),
				udpDefault,
			},
			trainerPort: trainerPort,
			want: []corev1ac.ContainerPortApplyConfiguration{
				*corev1ac.ContainerPort().WithContainerPort(trainerPort),
				udpDefault,
			},
		},
		"adds a TCP port next to a UDP default port": {
			template:    []corev1ac.ContainerPortApplyConfiguration{udpDefault},
			trainerPort: trainerPort,
			want: []corev1ac.ContainerPortApplyConfiguration{
				udpDefault,
				*corev1ac.ContainerPort().WithContainerPort(trainerPort),
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// The PodSet slice may share its backing array with the runtime template until Build
			// copies it, so the caller's view must never be mutated in place.
			before := slices.Clone(tc.template)
			ports := tc.template
			err := UpsertTrainerPort(&ports, tc.trainerPort)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if diff := cmp.Diff(tc.want, ports); diff != "" {
				t.Errorf("unexpected ports after UpsertTrainerPort (-want, +got): %s", diff)
			}
			if diff := cmp.Diff(before, tc.template); diff != "" {
				t.Errorf("UpsertTrainerPort mutated the caller's slice (-before, +after): %s", diff)
			}
		})
	}
}

func TestValidateTrainerPortTemplate(t *testing.T) {
	annotationPath := field.NewPath("metadata", "annotations").Key(constants.TrainerPortAnnotation)
	infoWithPorts := func(ports ...*corev1ac.ContainerPortApplyConfiguration) *Info {
		return NewInfo(WithPodSet(constants.Node, ptr.To(constants.AncestorTrainer), 1, corev1.PodSpec{},
			corev1ac.PodSpec().WithContainers(corev1ac.Container().WithName(constants.Node).WithPorts(ports...))))
	}
	cases := map[string]struct {
		annotations map[string]string
		uid         string
		info        *Info
		wantErrs    field.ErrorList
	}{
		"nil info is accepted": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "29501"},
		},
		"no annotation is accepted": {
			info: infoWithPorts(corev1ac.ContainerPort().WithContainerPort(constants.ContainerTrainerPort)),
		},
		"explicit default port is accepted": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "29500"},
			info:        infoWithPorts(corev1ac.ContainerPort().WithContainerPort(constants.ContainerTrainerPort)),
		},
		"template declaring only the default port is migrated, so it is accepted": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "29501"},
			info:        infoWithPorts(corev1ac.ContainerPort().WithContainerPort(constants.ContainerTrainerPort)),
		},
		"template declaring only the resolved port is accepted": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "29501"},
			info:        infoWithPorts(corev1ac.ContainerPort().WithContainerPort(29501)),
		},
		"a UDP default port does not count": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "29501"},
			info: infoWithPorts(
				corev1ac.ContainerPort().WithContainerPort(constants.ContainerTrainerPort).WithProtocol(corev1.ProtocolUDP),
				corev1ac.ContainerPort().WithContainerPort(29501),
			),
		},
		"template declaring both ports is rejected": {
			annotations: map[string]string{constants.TrainerPortAnnotation: "29501"},
			info: infoWithPorts(
				corev1ac.ContainerPort().WithContainerPort(constants.ContainerTrainerPort),
				corev1ac.ContainerPort().WithContainerPort(29501),
			),
			wantErrs: field.ErrorList{field.Invalid(annotationPath, "29501",
				"the runtime template already declares both port 29500 and port 29501; choose a different port")},
		},
		"auto with a persisted UID checks a template collision": {
			annotations: map[string]string{constants.TrainerPortAnnotation: constants.TrainerPortAuto},
			uid:         goldenUID,
			info: infoWithPorts(
				corev1ac.ContainerPort().WithContainerPort(constants.ContainerTrainerPort),
				corev1ac.ContainerPort().WithContainerPort(goldenPort),
			),
			wantErrs: field.ErrorList{field.Invalid(annotationPath, constants.TrainerPortAuto,
				fmt.Sprintf("the runtime template already declares both port %d and port %d; choose a different port",
					constants.ContainerTrainerPort, goldenPort))},
		},
		"a nil TrainJob is accepted": {},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			trainJob := utiltesting.MakeTrainJobWrapper("default", "test").UID(tc.uid).Obj()
			trainJob.Annotations = tc.annotations
			if diff := cmp.Diff(tc.wantErrs, ValidateTrainerPortTemplate(tc.info, trainJob)); diff != "" {
				t.Errorf("unexpected errors from ValidateTrainerPortTemplate (-want, +got): %s", diff)
			}
		})
	}
}
