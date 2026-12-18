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

package flux

import (
	"cmp"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	gocmp "github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	apiruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	batchv1ac "k8s.io/client-go/applyconfigurations/batch/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	"k8s.io/klog/v2/ktesting"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/jobset/client-go/applyconfiguration/jobset/v1alpha2"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	"github.com/kubeflow/trainer/v2/pkg/runtime"
	"github.com/kubeflow/trainer/v2/pkg/runtime/framework"
	utiltesting "github.com/kubeflow/trainer/v2/pkg/util/testing"
)

func TestFlux(t *testing.T) {
	objCmpOpts := []gocmp.Option{
		cmpopts.SortSlices(func(a, b apiruntime.Object) int {
			return cmp.Compare(a.GetObjectKind().GroupVersionKind().String(), b.GetObjectKind().GroupVersionKind().String())
		}),
		cmpopts.SortSlices(func(a, b corev1.EnvVar) int { return cmp.Compare(a.Name, b.Name) }),
		cmpopts.IgnoreFields(corev1.ConfigMap{}, "Data"),
		cmpopts.IgnoreFields(corev1.Secret{}, "Data"),
	}

	var procs int32 = 1
	configMapName := "test-job-flux-entrypoint"
	curveSecretName := "test-job-flux-curve"

	cases := map[string]struct {
		info              *runtime.Info
		trainJob          *trainer.TrainJob
		wantInfo          *runtime.Info
		wantObjs          []apiruntime.Object
		wantMLPolicyError error // kept for MPI parity; Flux currently has no EnforceMLPolicy error paths
		wantBuildError    error // kept for MPI parity; Flux currently has no Build error paths
	}{
		"no action when flux policy is nil": {
			info: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{},
			},
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").Obj(),
			wantInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{},
			},
		},
		"flux mutations are applied correctly": {
			info: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					MLPolicySource: &trainer.MLPolicySource{
						Flux: &trainer.FluxMLPolicySource{
							NumProcPerNode: &procs,
						},
					},
				},
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: v1alpha2.JobSetSpec().
						WithReplicatedJobs(
							v1alpha2.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
					PodSets: []runtime.PodSet{
						{
							Name:       constants.Node,
							Ancestor:   ptr.To(constants.AncestorTrainer),
							Count:      ptr.To[int32](1),
							Containers: []runtime.Container{{Name: constants.Node}},
						},
					},
				},
			},
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				UID("test-uid").
				Trainer(utiltesting.MakeTrainJobTrainerWrapper().NumNodes(2).Obj()).
				Obj(),
			wantInfo: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					MLPolicySource: &trainer.MLPolicySource{
						Flux: &trainer.FluxMLPolicySource{
							NumProcPerNode: &procs,
						},
					},
				},
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: v1alpha2.JobSetSpec().
						WithReplicatedJobs(
							v1alpha2.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
					PodSets: []runtime.PodSet{
						{
							Name:     constants.Node,
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](1),
							InitContainers: []runtime.Container{{
								Name:    constants.FluxInstallerContainerName,
								Image:   constants.FluxInstallerImage,
								Command: []string{"/bin/bash", "/etc/flux-config/init.sh"},
								VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
									*corev1ac.VolumeMount().WithName(constants.FluxInstallVolumeName).WithMountPath(constants.FluxVolumePath),
									*corev1ac.VolumeMount().WithName(configMapName).WithMountPath(constants.FluxConfigVolumeName).WithReadOnly(true),
								},
							}},
							Containers: []runtime.Container{{
								Name: constants.Node,
								VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
									*corev1ac.VolumeMount().WithName(constants.FluxInstallVolumeName).WithMountPath(constants.FluxVolumePath),
									*corev1ac.VolumeMount().WithName(constants.FluxSpackViewVolumeName).WithMountPath(constants.FluxSpackViewVolumePath),
									*corev1ac.VolumeMount().WithName(configMapName).WithMountPath(constants.FluxConfigVolumeName).WithReadOnly(true),
									*corev1ac.VolumeMount().WithName(constants.FluxCurveVolumeName).WithMountPath(constants.FluxCurveVolumePath).WithReadOnly(true),
									*corev1ac.VolumeMount().WithName(constants.FluxMemoryVolumeName).WithMountPath(constants.FluxMemoryVolumePath).WithReadOnly(true),
								},
							}},
							Volumes: []corev1ac.VolumeApplyConfiguration{
								*corev1ac.Volume().WithName(constants.FluxSpackViewVolumeName).WithEmptyDir(corev1ac.EmptyDirVolumeSource()),
								*corev1ac.Volume().WithName(constants.FluxInstallVolumeName).WithEmptyDir(corev1ac.EmptyDirVolumeSource()),
								*corev1ac.Volume().WithName(configMapName).WithConfigMap(corev1ac.ConfigMapVolumeSource().WithName(configMapName).WithDefaultMode(0755)),
								*corev1ac.Volume().WithName(constants.FluxMemoryVolumeName).WithEmptyDir(corev1ac.EmptyDirVolumeSource().WithMedium(corev1.StorageMediumMemory)),
								*corev1ac.Volume().WithName(constants.FluxCurveVolumeName).WithSecret(corev1ac.SecretVolumeSource().WithSecretName(curveSecretName).WithDefaultMode(0400)),
							},
						},
					},
				},
			},
			wantObjs: []apiruntime.Object{
				utiltesting.MakeConfigMapWrapper(configMapName, metav1.NamespaceDefault).
					ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), "test-job", "test-uid").
					Obj(),
				utiltesting.MakeSecretWrapper(curveSecretName, metav1.NamespaceDefault).
					ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), "test-job", "test-uid").
					Obj(),
			},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			cli := utiltesting.NewClientBuilder().Build()
			p, err := New(ctx, cli, nil, nil)
			if err != nil {
				t.Fatalf("Failed to initialize Flux plugin: %v", err)
			}

			err = p.(framework.EnforceMLPolicyPlugin).EnforceMLPolicy(tc.info, tc.trainJob)
			if diff := gocmp.Diff(tc.wantMLPolicyError, err, cmpopts.EquateErrors()); len(diff) != 0 {
				t.Errorf("Unexpected error from EnforceMLPolicy (-want, +got): %s", diff)
			}
			if err == nil {
				if diff := gocmp.Diff(tc.wantInfo, tc.info,
					utiltesting.PodSetEndpointsCmpOpts,
				); len(diff) != 0 {
					t.Errorf("Unexpected info from EnforceMLPolicy (-want, +got): %s", diff)
				}
			}

			var objs []apiruntime.ApplyConfiguration
			objs, err = p.(framework.ComponentBuilderPlugin).Build(ctx, tc.info, tc.trainJob)
			if diff := gocmp.Diff(tc.wantBuildError, err, cmpopts.EquateErrors()); len(diff) != 0 {
				t.Errorf("Unexpected error from Build (-want, +got): %s", diff)
			}
			if err != nil {
				return
			}
			var typedObjs []apiruntime.Object
			typedObjs, err = utiltesting.ToObject(cli.Scheme(), objs...)
			if err != nil {
				t.Fatalf("Failed to convert objects: %v", err)
			}
			if diff := gocmp.Diff(tc.wantObjs, typedObjs, objCmpOpts...); len(diff) != 0 {
				t.Errorf("Unexpected objects from Build (-want, +got): %s", diff)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	cases := map[string]struct {
		info      *runtime.Info
		newObj    *trainer.TrainJob
		wantError field.ErrorList
	}{
		"valid when flux policy is nil": {
			info:   &runtime.Info{},
			newObj: &trainer.TrainJob{},
		},
		"valid when flux policy is present": {
			info: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					MLPolicySource: &trainer.MLPolicySource{
						Flux: &trainer.FluxMLPolicySource{},
					},
				},
			},
			newObj: &trainer.TrainJob{},
		},
		"invalid when trainer replicatedJob has multiple replicas": {
			info: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					MLPolicySource: &trainer.MLPolicySource{
						Flux: &trainer.FluxMLPolicySource{},
					},
				},
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: v1alpha2.JobSetSpec().
						WithReplicatedJobs(v1alpha2.ReplicatedJob().
							WithName(constants.Node).
							WithReplicas(2).
							WithTemplate(batchv1ac.JobTemplateSpec().
								WithLabels(map[string]string{constants.LabelTrainJobAncestor: constants.AncestorTrainer}),
							),
						),
				},
			},
			newObj: &trainer.TrainJob{},
			wantError: field.ErrorList{
				field.Invalid(field.NewPath("spec", "runtimeRef"), int32(2),
					"trainer replicatedJob replicas must be 1 for the Flux runtime"),
			},
		},
		"invalid when node podSet includes reserved flux installer init container": {
			info: &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					MLPolicySource: &trainer.MLPolicySource{
						Flux: &trainer.FluxMLPolicySource{},
					},
				},
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name: constants.Node,
							InitContainers: []runtime.Container{
								{Name: constants.FluxInstallerContainerName},
							},
						},
					},
				},
			},
			newObj: &trainer.TrainJob{},
			wantError: field.ErrorList{
				field.Invalid(
					field.NewPath("spec", "trainer", "initContainers"),
					constants.FluxInstallerContainerName,
					"InitContainer 'flux-installer' is reserved",
				),
			},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			p, _ := New(ctx, utiltesting.NewClientBuilder().Build(), nil, nil)

			_, gotError := p.(framework.CustomValidationPlugin).Validate(ctx, tc.info, nil, tc.newObj)
			if diff := gocmp.Diff(tc.wantError, gotError); diff != "" {
				t.Errorf("Unexpected validation errors (-want, +got): %s", diff)
			}
		})
	}
}

func TestDeterministicCurve(t *testing.T) {
	p := &Flux{}
	job1 := &trainer.TrainJob{
		ObjectMeta: metav1.ObjectMeta{Name: "job", Namespace: "ns", UID: "uid-123"},
	}
	job2 := &trainer.TrainJob{
		ObjectMeta: metav1.ObjectMeta{Name: "job", Namespace: "ns", UID: "uid-123"},
	}

	sec1, err := p.buildCurveSecret(job1)
	if err != nil {
		t.Fatalf("Failed to build secret 1: %v", err)
	}
	sec2, err := p.buildCurveSecret(job2)
	if err != nil {
		t.Fatalf("Failed to build secret 2: %v", err)
	}

	data1 := string(sec1.Data["curve.cert"])
	data2 := string(sec2.Data["curve.cert"])

	if data1 != data2 {
		t.Error("Deterministic curve generation failed: secrets are not identical for the same UID")
	}

	if !strings.Contains(data1, "curve") || !strings.Contains(data1, "public-key") {
		t.Error("Secret data missing expected CZMQ headers or fields")
	}
}

func TestGenerateRange(t *testing.T) {
	cases := []struct {
		name  string
		size  int32
		start int32
		want  string
	}{
		{
			name:  "single node",
			size:  1,
			start: 0,
			want:  "0",
		},
		{
			name:  "multiple nodes starting at zero",
			size:  4,
			start: 0,
			want:  "0-3",
		},
		{
			name:  "multiple nodes with offset start",
			size:  3,
			start: 10,
			want:  "10-12",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := generateRange(tc.size, tc.start)
			if got != tc.want {
				t.Errorf("generateRange(%d, %d) = %q; want %q", tc.size, tc.start, got, tc.want)
			}
		})
	}
}

func TestGenerateHostlist(t *testing.T) {
	cases := []struct {
		name   string
		prefix string
		size   int32
		want   string
	}{
		{
			name:   "prefix with one node",
			prefix: "lammps-job",
			size:   1,
			want:   fmt.Sprintf("lammps-job-%s-0-[0]", constants.Node),
		},
		{
			name:   "prefix with four nodes",
			prefix: "flux-cluster",
			size:   4,
			want:   fmt.Sprintf("flux-cluster-%s-0-[0-3]", constants.Node),
		},
		{
			name:   "empty prefix handled",
			prefix: "",
			size:   2,
			want:   fmt.Sprintf("-%s-0-[0-1]", constants.Node),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := generateHostlist(tc.prefix, tc.size)
			if got != tc.want {
				t.Errorf("generateHostlist(%q, %d) = %q; want %q", tc.prefix, tc.size, got, tc.want)
			}
		})
	}
}

func TestEncodeZ85(t *testing.T) {
	cases := []struct {
		name     string
		input    []byte
		wantLen  int
		expected string
	}{
		{
			name:    "32 bytes produces 40 characters",
			input:   make([]byte, 32),
			wantLen: 40,
		},
		{
			name:    "invalid length returns empty string",
			input:   []byte{1, 2, 3}, // Not a multiple of 4
			wantLen: 0,
		},
		{
			name:     "all zeros produces zeros in Z85",
			input:    []byte{0, 0, 0, 0},
			wantLen:  5,
			expected: "00000",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := encodeZ85(tc.input)
			if len(got) != tc.wantLen {
				t.Errorf("encodeZ85() length = %d; want %d", len(got), tc.wantLen)
			}
			if tc.expected != "" && got != tc.expected {
				t.Errorf("encodeZ85() = %q; want %q", got, tc.expected)
			}
		})
	}
}

func TestBuildCurveSecret(t *testing.T) {
	f := &Flux{}
	trainJob := &trainer.TrainJob{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-job",
			Namespace: "default",
			UID:       types.UID("12345-67890"),
		},
	}

	// Check generation
	secretApply, err := f.buildCurveSecret(trainJob)
	if err != nil {
		t.Fatalf("buildCurveSecret failed: %v", err)
	}

	if *secretApply.Name != "test-job-flux-curve" {
		t.Errorf("Expected secret name test-job-flux-curve, got %s", *secretApply.Name)
	}

	// Check format of the certificate content
	certBytes, ok := secretApply.Data["curve.cert"]
	if !ok {
		t.Fatal("curve.cert key missing from secret data")
	}
	certContent := string(certBytes)

	requiredHeaders := []string{"metadata", "curve", "public-key =", "secret-key =", "name = \"test-job\""}
	for _, header := range requiredHeaders {
		if !strings.Contains(certContent, header) {
			t.Errorf("certContent missing required header/field: %q", header)
		}
	}

	// Check Determinism: Same UID must produce same keys
	secretApply2, _ := f.buildCurveSecret(trainJob)
	if string(secretApply.Data["curve.cert"]) != string(secretApply2.Data["curve.cert"]) {
		t.Error("buildCurveSecret is not deterministic; generated different certs for the same UID")
	}

	// Check Uniqueness: Different UID must produce different keys
	trainJob.UID = types.UID("different-uid")
	secretApply3, _ := f.buildCurveSecret(trainJob)
	if string(secretApply.Data["curve.cert"]) == string(secretApply3.Data["curve.cert"]) {
		t.Error("buildCurveSecret produced the same cert for different UIDs")
	}

	// Verify indentation (Flux/CZMQ requires 4 spaces)
	if !strings.Contains(certContent, "    public-key =") {
		t.Error("certContent does not use the required 4-space indentation for key fields")
	}
}

func TestGetOriginalCommand(t *testing.T) {
	cases := []struct {
		name     string
		trainJob *trainer.TrainJob
		info     *runtime.Info
		want     string
	}{
		{
			name: "full command and args",
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Trainer(utiltesting.MakeTrainJobTrainerWrapper().
					Container("image", []string{"python"}, []string{"train.py", "--epochs", "10"}, nil).
					Obj()).
				Obj(),
			info: &runtime.Info{},
			want: "python train.py --epochs 10",
		},
		{
			name: "command and args with extra spaces",
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test").
				Trainer(utiltesting.MakeTrainJobTrainerWrapper().
					Container("image", []string{"  python  "}, []string{" script.py "}, nil).
					Obj()).
				Obj(),
			info: &runtime.Info{},
			want: "python    script.py",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := getOriginalCommand(tc.trainJob, tc.info)
			if got != tc.want {
				t.Errorf("getOriginalCommand() = %q; want %q", got, tc.want)
			}
		})
	}
}

func TestOptionalTrainerFields(t *testing.T) {
	cases := map[string]struct {
		podSetCount int32
		// fluxPolicy overrides the runtime's FluxMLPolicySource; defaults to numProcPerNode=1.
		fluxPolicy *trainer.FluxMLPolicySource
		jobTrainer *trainer.Trainer
		// wantCommand is only asserted when set.
		wantCommand []string
		wantFlags   string
		// wantViewImage defaults to constants.FluxInstallerImage when empty.
		wantViewImage string
		wantHostlist  string
		// wantImage is the image of the trainer container, and defaults to the runtime image when empty.
		wantImage string
	}{
		"trainer is not set": {
			podSetCount:  3,
			wantCommand:  []string{"/bin/bash", "/etc/flux-config/entrypoint.sh", "python train.py"},
			wantFlags:    "-N 3 -n 3",
			wantHostlist: "test-job-node-0-[0-2]",
		},
		"num nodes is not set": {
			podSetCount:  2,
			jobTrainer:   utiltesting.MakeTrainJobTrainerWrapper().Container("image", []string{"python", "train.py"}, nil, nil).Obj(),
			wantFlags:    "-N 2 -n 2",
			wantHostlist: "test-job-node-0-[0-1]",
			wantImage:    "image",
		},
		"numProcPerNode is not set in the runtime and TrainJob": {
			podSetCount:  2,
			fluxPolicy:   &trainer.FluxMLPolicySource{},
			wantFlags:    "-N 2 -n 2",
			wantHostlist: "test-job-node-0-[0-1]",
		},
		"env and num proc per node from the TrainJob are applied": {
			podSetCount: 3,
			jobTrainer: utiltesting.MakeTrainJobTrainerWrapper().
				NumProcPerNode(2).
				Env(corev1.EnvVar{Name: "FLUX_VIEW_IMAGE", Value: "example.com/flux-view:test"}).
				Obj(),
			wantFlags:     "-N 3 -n 6",
			wantViewImage: "example.com/flux-view:test",
			wantHostlist:  "test-job-node-0-[0-2]",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			cli := utiltesting.NewClientBuilder().Build()
			p, err := New(ctx, cli, nil, nil)
			if err != nil {
				t.Fatalf("Failed to initialize Flux plugin: %v", err)
			}

			info := &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					MLPolicySource: &trainer.MLPolicySource{
						Flux: cmp.Or(tc.fluxPolicy, &trainer.FluxMLPolicySource{
							NumProcPerNode: ptr.To[int32](1),
						}),
					},
				},
				TemplateSpec: runtime.TemplateSpec{
					ObjApply: v1alpha2.JobSetSpec().
						WithReplicatedJobs(
							v1alpha2.ReplicatedJob().
								WithName(constants.Node).
								WithTemplate(batchv1ac.JobTemplateSpec().
									WithSpec(batchv1ac.JobSpec().
										WithTemplate(corev1ac.PodTemplateSpec().
											WithSpec(corev1ac.PodSpec().
												WithContainers(
													corev1ac.Container().WithName(constants.Node),
												),
											),
										),
									),
								),
						),
					PodSets: []runtime.PodSet{
						{
							Name:       constants.Node,
							Ancestor:   ptr.To(constants.AncestorTrainer),
							Count:      ptr.To(tc.podSetCount),
							Containers: []runtime.Container{{Name: constants.Node, Image: "test:runtime", Command: []string{"python", "train.py"}}},
						},
					},
				},
			}
			trainJob := utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				UID("test-uid").
				Trainer(tc.jobTrainer).
				Obj()

			if err = p.(framework.EnforceMLPolicyPlugin).EnforceMLPolicy(info, trainJob); err != nil {
				t.Fatalf("Unexpected error from EnforceMLPolicy: %v", err)
			}

			// The Flux entrypoint has to wrap the runtime's command even when the TrainJob
			// carried no trainer of its own.
			if tc.wantCommand != nil {
				if diff := gocmp.Diff(tc.wantCommand, trainJob.Spec.Trainer.Command); len(diff) != 0 {
					t.Errorf("Unexpected trainer command (-want, +got): %s", diff)
				}
			}

			var viewImage string
			for _, ic := range info.FindPodSetByAncestor(constants.AncestorTrainer).InitContainers {
				if ic.Name == constants.FluxInstallerContainerName {
					viewImage = ic.Image
				}
			}
			if want := cmp.Or(tc.wantViewImage, constants.FluxInstallerImage); viewImage != want {
				t.Errorf("flux-installer image = %q; want %q", viewImage, want)
			}
			if got, want := info.FindContainerByPodSetAncestorContainerName(constants.AncestorTrainer, constants.Node).Image, cmp.Or(tc.wantImage, "test:runtime"); got != want {
				t.Errorf("trainer image = %q; want %q", got, want)
			}

			var objs []apiruntime.ApplyConfiguration
			if objs, err = p.(framework.ComponentBuilderPlugin).Build(ctx, info, trainJob); err != nil {
				t.Fatalf("Unexpected error from Build: %v", err)
			}
			typedObjs, err := utiltesting.ToObject(cli.Scheme(), objs...)
			if err != nil {
				t.Fatalf("Failed to convert objects: %v", err)
			}

			var configMap *corev1.ConfigMap
			for _, obj := range typedObjs {
				if cm, ok := obj.(*corev1.ConfigMap); ok {
					configMap = cm
				}
			}
			if configMap == nil {
				t.Fatal("Build did not return the Flux entrypoint ConfigMap")
			}
			if !strings.Contains(configMap.Data["entrypoint.sh"], tc.wantFlags) {
				t.Errorf("entrypoint.sh does not contain the Flux flags %q", tc.wantFlags)
			}
			if !strings.Contains(configMap.Data["init.sh"], tc.wantHostlist) {
				t.Errorf("init.sh does not contain the hostlist %q", tc.wantHostlist)
			}
		})
	}
}

func TestGetNumNodes(t *testing.T) {
	cases := map[string]struct {
		podSets []runtime.PodSet
		want    int32
	}{
		"count of the trainer PodSet": {
			podSets: []runtime.PodSet{{
				Name:     constants.Node,
				Ancestor: ptr.To(constants.AncestorTrainer),
				Count:    ptr.To[int32](3),
			}},
			want: 3,
		},
		"trainer PodSet is matched by ancestor rather than by name": {
			podSets: []runtime.PodSet{{
				Name:     "worker",
				Ancestor: ptr.To(constants.AncestorTrainer),
				Count:    ptr.To[int32](5),
			}},
			want: 5,
		},
		"single node when the runtime has no trainer PodSet": {
			podSets: []runtime.PodSet{{Name: constants.DatasetInitializer}},
			want:    1,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			info := &runtime.Info{TemplateSpec: runtime.TemplateSpec{PodSets: tc.podSets}}
			if got := getNumNodes(info); got != tc.want {
				t.Errorf("getNumNodes() = %d; want %d", got, tc.want)
			}
		})
	}
}

// TestEntrypointReturnsCommandStatus runs the execution section of the generated
// entrypoint with stubs that fail, and asserts the script surfaces the failing
// status instead of the completion marker's. Regression test for the entrypoint
// masking a failed application with the exit status of the trailing touch.
func TestEntrypointReturnsCommandStatus(t *testing.T) {
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Fatalf("failed to find bash in PATH: %v. This can be ignored if running locally. Do not ignore in CI.", err)
	}

	// The script now fails closed: set -eu is what carries the application's status
	// out of the execution branch, so the harness has to run with it and the marker
	// has to be absent whenever the command failed.
	testCases := map[string]struct {
		stubs      map[string]string
		wantStatus int
		wantMarker bool
	}{
		"flux reports a failed application": {
			stubs:      map[string]string{"flux": "#!/bin/bash\nexit 3\n"},
			wantStatus: 3,
		},
		"completion marker fails after a successful application": {
			stubs: map[string]string{
				"flux":  "#!/bin/bash\nexit 0\n",
				"touch": "#!/bin/bash\nexit 1\n",
			},
			wantStatus: 1,
		},
		"successful application completes": {
			stubs:      map[string]string{"flux": "#!/bin/bash\nexit 0\n"},
			wantStatus: 0,
			wantMarker: true,
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			cli := utiltesting.NewClientBuilder().Build()
			p, err := New(ctx, cli, nil, nil)
			if err != nil {
				t.Fatalf("Failed to initialize Flux plugin: %v", err)
			}

			trainJob := utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				Obj()
			info := &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					MLPolicySource: &trainer.MLPolicySource{
						Flux: &trainer.FluxMLPolicySource{NumProcPerNode: ptr.To(int32(1))},
					},
				},
			}
			script := p.(*Flux).generateFluxEntrypoint(trainJob, info, 1)

			const branchMarker = "# Start flux with the original entrypoint"
			branch := script[strings.Index(script, branchMarker):]

			dir := t.TempDir()
			binDir := filepath.Join(dir, "bin")
			if err := os.MkdirAll(binDir, 0o755); err != nil {
				t.Fatalf("Failed to create stub bin dir: %v", err)
			}
			mainHost := "test-job-node-0-0"
			stubs := map[string]string{
				// hostname selects the lead branch; the case stubs decide how it fails.
				"hostname": "#!/bin/bash\necho " + mainHost + "\n",
			}
			for name, body := range tc.stubs {
				stubs[name] = body
			}
			for name, body := range stubs {
				if err := os.WriteFile(filepath.Join(binDir, name), []byte(body), 0o755); err != nil {
					t.Fatalf("Failed to write %s stub: %v", name, err)
				}
			}

			harness := strings.Join([]string{
				"#!/bin/bash",
				"set -eu",
				"viewbase=" + dir,
				"cfg=" + dir + "/config",
				"configroot=" + dir + "/config",
				`brokerOptions=""`,
				`command="python train.py"`,
				`mainHost="` + mainHost + `"`,
				branch,
			}, "\n")
			harnessPath := filepath.Join(dir, "harness.sh")
			if err := os.WriteFile(harnessPath, []byte(harness), 0o755); err != nil {
				t.Fatalf("Failed to write harness: %v", err)
			}

			cmd := exec.Command(bashPath, harnessPath)
			cmd.Env = append(os.Environ(), "PATH="+binDir+":"+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			exitCode := 0
			if err != nil {
				exitErr, ok := err.(*exec.ExitError)
				if !ok {
					t.Fatalf("Unexpected error running the entrypoint: %v output:\n%s", err, out)
				}
				exitCode = exitErr.ExitCode()
			}
			if exitCode != tc.wantStatus {
				t.Errorf("Expected the script to return status %d, got %d. Output:\n%s", tc.wantStatus, exitCode, out)
			}
			markerPath := filepath.Join(dir, "flux-operator-complete.txt")
			_, statErr := os.Stat(markerPath)
			if gotMarker := statErr == nil; gotMarker != tc.wantMarker {
				t.Errorf("Completion marker present = %v, want %v. Output:\n%s", gotMarker, tc.wantMarker, out)
			}
		})
	}
}

// TestEntrypointSetupOutcome covers the setup steps that run before the execution
// branch. A broken Flux configuration has to stop the pod with the failing step
// named, and a healthy or merely degraded configuration has to still complete.
func TestEntrypointSetupOutcome(t *testing.T) {
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Fatalf("failed to find bash in PATH: %v. This can be ignored if running locally. Do not ignore in CI.", err)
	}

	const setupMarker = "# Copy mount software to /opt/software"

	okFlux := "#!/bin/bash\nexit 0\n"
	failingFlux := "#!/bin/bash\nif [ \"$1\" = \"R\" ]; then echo 'hostlist parse error' >&2; exit 1; fi\nexit 0\n"

	testCases := map[string]struct {
		writeCurve   bool
		softwareFile bool
		// noOptDir leaves the software copy destination out of the temp dir, which
		// makes the copy fail for a reason other than an empty mount.
		noOptDir bool
		// noSoftwareDir leaves the mounted software directory itself out of the temp
		// dir, so the listing that decides whether to copy fails.
		noSoftwareDir bool
		// hiddenOnly puts a single hidden entry in the software directory. The glob
		// the copy uses does not match it, so the mount has nothing to copy.
		hiddenOnly  bool
		fluxStub    string
		wantStatus  int
		wantMessage string
		wantMarker  bool
	}{
		"resource spec generation fails": {
			writeCurve:   true,
			softwareFile: true,
			fluxStub:     failingFlux,
			wantStatus:   1,
			wantMessage:  "hostlist parse error",
		},
		"curve certificate is missing": {
			writeCurve:   false,
			softwareFile: true,
			fluxStub:     okFlux,
			wantStatus:   1,
			wantMessage:  "curve.cert",
		},
		"software copy fails for a reason other than an empty mount": {
			writeCurve:   true,
			softwareFile: true,
			noOptDir:     true,
			fluxStub:     okFlux,
			wantStatus:   1,
		},
		// ls reports 2 for a directory it cannot read. The pod only needs a non-zero
		// status here, and this pins the code the script actually exits with.
		"software listing fails when the mount is missing": {
			writeCurve:    true,
			softwareFile:  false,
			noSoftwareDir: true,
			fluxStub:      okFlux,
			wantStatus:    2,
		},
		"healthy setup completes": {
			writeCurve:   true,
			softwareFile: true,
			fluxStub:     okFlux,
			wantStatus:   0,
			wantMarker:   true,
		},
		"only hidden entries in the software directory are tolerated": {
			writeCurve:   true,
			softwareFile: false,
			hiddenOnly:   true,
			fluxStub:     okFlux,
			wantStatus:   0,
			wantMarker:   true,
		},
		"empty software directory and a missing python are tolerated": {
			writeCurve:   true,
			softwareFile: false,
			fluxStub:     okFlux,
			wantStatus:   0,
			wantMarker:   true,
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			cli := utiltesting.NewClientBuilder().Build()
			p, err := New(ctx, cli, nil, nil)
			if err != nil {
				t.Fatalf("Failed to initialize Flux plugin: %v", err)
			}

			trainJob := utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").Obj()
			info := &runtime.Info{
				RuntimePolicy: runtime.RuntimePolicy{
					MLPolicySource: &trainer.MLPolicySource{
						Flux: &trainer.FluxMLPolicySource{NumProcPerNode: ptr.To(int32(1))},
					},
				},
			}
			script := p.(*Flux).generateFluxEntrypoint(trainJob, info, 1)
			// The whole script from the software copy onward, so the success cases run the
			// execution branch and reach the completion marker.
			body := script[strings.Index(script, setupMarker):]

			dir := t.TempDir()
			binDir := filepath.Join(dir, "bin")
			paths := []string{
				binDir,
				filepath.Join(dir, "config", "etc", "flux", "system"),
				filepath.Join(dir, "config", "etc", "curve"),
				filepath.Join(dir, "view", "bin"),
			}
			if !tc.noSoftwareDir {
				paths = append(paths, filepath.Join(dir, "software"))
			}
			if !tc.noOptDir {
				paths = append(paths, filepath.Join(dir, "opt", "software"))
			} else if err := os.MkdirAll(filepath.Join(dir, "opt"), 0o755); err != nil {
				t.Fatalf("Failed to create %s: %v", filepath.Join(dir, "opt"), err)
			}
			for _, path := range paths {
				if err := os.MkdirAll(path, 0o755); err != nil {
					t.Fatalf("Failed to create %s: %v", path, err)
				}
			}
			if tc.softwareFile {
				if err := os.WriteFile(filepath.Join(dir, "software", "pkg.txt"), []byte("view\n"), 0o644); err != nil {
					t.Fatalf("Failed to write software view: %v", err)
				}
			}
			if tc.hiddenOnly {
				if err := os.WriteFile(filepath.Join(dir, "software", ".hidden"), []byte("view\n"), 0o644); err != nil {
					t.Fatalf("Failed to write hidden software entry: %v", err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "config", "etc", "flux", "system", "hostlist"), []byte("test-job-node-0\n"), 0o644); err != nil {
				t.Fatalf("Failed to write hostlist: %v", err)
			}
			if tc.writeCurve {
				if err := os.WriteFile(filepath.Join(dir, "curve.cert"), []byte("cert\n"), 0o644); err != nil {
					t.Fatalf("Failed to write curve cert: %v", err)
				}
			}
			mainHost := "test-job-node-0-0"
			stubs := map[string]string{
				"hostname": "#!/bin/bash\necho " + mainHost + "\n",
				"flux":     tc.fluxStub,
			}
			for name, body := range stubs {
				if err := os.WriteFile(filepath.Join(binDir, name), []byte(body), 0o755); err != nil {
					t.Fatalf("Failed to write %s stub: %v", name, err)
				}
			}

			// Every path the slice writes to has to live under dir: the harness must not
			// touch /opt/software or the shared /tmp files of the machine running the test.
			tmpDir := filepath.Join(dir, "tmp")
			if err := os.MkdirAll(tmpDir, 0o755); err != nil {
				t.Fatalf("Failed to create %s: %v", tmpDir, err)
			}
			body = strings.ReplaceAll(body, "cp /curve/curve.cert ", "cp "+filepath.Join(dir, "curve.cert")+" ")
			body = strings.ReplaceAll(body, " /opt/software/", " "+filepath.Join(dir, "opt", "software")+"/")
			for _, name := range []string{"load-fluxion.sh", "flux-view.sh", "R", "fluxout"} {
				body = strings.ReplaceAll(body, "/tmp/"+name, filepath.Join(tmpDir, name))
			}
			body = strings.ReplaceAll(body, "/mnt/flux", dir)

			harness := strings.Join([]string{
				"#!/bin/bash",
				"set -eu",
				"viewbase=" + dir,
				"viewroot=" + filepath.Join(dir, "view"),
				"configroot=" + filepath.Join(dir, "config"),
				"software=" + filepath.Join(dir, "software"),
				"viewbin=" + filepath.Join(dir, "view", "bin"),
				"fluxuid=$(id -u)",
				body,
			}, "\n")
			harnessPath := filepath.Join(dir, "harness.sh")
			if err := os.WriteFile(harnessPath, []byte(harness), 0o755); err != nil {
				t.Fatalf("Failed to write harness: %v", err)
			}

			cmd := exec.Command(bashPath, append([]string{harnessPath}, "python", "train.py")...)
			cmd.Env = append(os.Environ(), "PATH="+binDir+":"+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			output := string(out)

			exitCode := 0
			if err != nil {
				exitErr, ok := err.(*exec.ExitError)
				if !ok {
					t.Fatalf("Unexpected error running the entrypoint: %v output:\n%s", err, output)
				}
				exitCode = exitErr.ExitCode()
			}
			if exitCode != tc.wantStatus {
				t.Errorf("Expected exit status %d, got %d. Output:\n%s", tc.wantStatus, exitCode, output)
			}
			if tc.wantMessage != "" && !strings.Contains(output, tc.wantMessage) {
				t.Errorf("Expected the failure to name %q. Output:\n%s", tc.wantMessage, output)
			}
			markerPath := filepath.Join(dir, "flux-operator-complete.txt")
			_, statErr := os.Stat(markerPath)
			if gotMarker := statErr == nil; gotMarker != tc.wantMarker {
				t.Errorf("Completion marker present = %v, want %v. Output:\n%s", gotMarker, tc.wantMarker, output)
			}
		})
	}
}

// TestEntrypointWorkerRetriesAfterAFailedStart covers the one tolerated failure in
// the execution branch. A worker that cannot reach the lead broker yet exits
// non-zero, and with set -eu that would end the script unless the loop handles it
// explicitly. The loop has to keep retrying and only a clean exit ends it.
func TestEntrypointWorkerRetriesAfterAFailedStart(t *testing.T) {
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Fatalf("failed to find bash in PATH: %v. This can be ignored if running locally. Do not ignore in CI.", err)
	}

	_, ctx := ktesting.NewTestContext(t)
	cli := utiltesting.NewClientBuilder().Build()
	p, err := New(ctx, cli, nil, nil)
	if err != nil {
		t.Fatalf("Failed to initialize Flux plugin: %v", err)
	}
	trainJob := utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").Obj()
	info := &runtime.Info{
		RuntimePolicy: runtime.RuntimePolicy{
			MLPolicySource: &trainer.MLPolicySource{
				Flux: &trainer.FluxMLPolicySource{NumProcPerNode: ptr.To(int32(1))},
			},
		},
	}
	script := p.(*Flux).generateFluxEntrypoint(trainJob, info, 1)

	const branchMarker = "# Start flux with the original entrypoint"
	branch := script[strings.Index(script, branchMarker):]
	// The retry sleep is what keeps the test fast; the retry itself is the behaviour.
	branch = strings.ReplaceAll(branch, "sleep 15", "sleep 0")

	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("Failed to create stub bin dir: %v", err)
	}
	attempts := filepath.Join(dir, "attempts")
	// The worker fails twice before it reaches the lead broker.
	fluxStub := "#!/bin/bash\nn=$(cat " + attempts + " 2>/dev/null || echo 0)\nn=$((n+1))\necho $n > " + attempts +
		"\nif [ \"$n\" -lt 3 ]; then echo 'cannot reach the lead broker yet' >&2; exit 1; fi\nexit 0\n"
	stubs := map[string]string{
		"hostname": "#!/bin/bash\necho test-job-node-0-1\n",
		"flux":     fluxStub,
	}
	for name, body := range stubs {
		if err := os.WriteFile(filepath.Join(binDir, name), []byte(body), 0o755); err != nil {
			t.Fatalf("Failed to write %s stub: %v", name, err)
		}
	}

	harness := strings.Join([]string{
		"#!/bin/bash",
		"set -eu",
		"viewbase=" + dir,
		"cfg=" + dir + "/config",
		"configroot=" + dir + "/config",
		`brokerOptions=""`,
		`command=""`,
		`mainHost="test-job-node-0-0"`,
		branch,
	}, "\n")
	harnessPath := filepath.Join(dir, "harness.sh")
	if err := os.WriteFile(harnessPath, []byte(harness), 0o755); err != nil {
		t.Fatalf("Failed to write harness: %v", err)
	}

	cmd := exec.Command(bashPath, harnessPath)
	cmd.Env = append(os.Environ(), "PATH="+binDir+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Expected the worker to exit cleanly after the retries, got %v. Output:\n%s", err, out)
	}
	raw, readErr := os.ReadFile(attempts)
	if readErr != nil {
		t.Fatalf("Expected the flux stub to run, got %v. Output:\n%s", readErr, out)
	}
	if got := strings.TrimSpace(string(raw)); got != "3" {
		t.Errorf("Expected 3 attempts before the worker exited cleanly, got %q. Output:\n%s", got, out)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "flux-operator-complete.txt")); statErr != nil {
		t.Errorf("Expected the completion marker after a clean worker exit, got %v. Output:\n%s", statErr, out)
	}
}
