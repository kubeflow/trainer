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

	"al.essio.dev/pkg/shellescape"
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

	testCases := map[string]struct {
		stubs      map[string]string
		wantStatus int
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
			exitErr, ok := err.(*exec.ExitError)
			if !ok {
				t.Fatalf("Expected the script to exit non-zero, got err=%v output:\n%s", err, out)
			}
			if code := exitErr.ExitCode(); code != tc.wantStatus {
				t.Errorf("Expected the script to return status %d, got %d. Output:\n%s", tc.wantStatus, code, out)
			}
		})
	}
}

// TestEntrypointRestoresPythonLinks covers the python the Flux view ships. The
// block deletes the view's stale links and recreates them, and the interpreter has
// to stay reachable from the bin directory the entrypoint puts on the PATH: the
// training command runs with that PATH, so a link written only into lib/ leaves it
// without a python3.
func TestEntrypointRestoresPythonLinks(t *testing.T) {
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

	const blockStart = "# Flux should use the Python with its install"
	const blockEnd = "# Ensure we have flux's python on the path"
	block := script[strings.Index(script, blockStart):strings.Index(script, blockEnd)]

	// The block runs under a path that contains a space on purpose: the entrypoint
	// passes viewroot to find, rm and ln, and an unquoted expansion there splits the
	// argument, leaves foundroot empty and skips the restoration.
	dir := filepath.Join(t.TempDir(), "temp root")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("Failed to create the temporary root: %v", err)
	}
	viewroot := filepath.Join(dir, "view")
	interpreter := filepath.Join(viewroot, "lib", "python3.11", "bin", "python3.11")
	if err := os.MkdirAll(filepath.Dir(interpreter), 0o755); err != nil {
		t.Fatalf("Failed to create the interpreter directory: %v", err)
	}
	if err := os.WriteFile(interpreter, []byte("#!/bin/bash\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("Failed to write the interpreter: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(viewroot, "bin"), 0o755); err != nil {
		t.Fatalf("Failed to create the view bin directory: %v", err)
	}
	// A spack view links every interpreter binary into bin/, so the block finds one.
	if err := os.Symlink(interpreter, filepath.Join(viewroot, "bin", "python3.11")); err != nil {
		t.Fatalf("Failed to write the view's interpreter link: %v", err)
	}
	// The stale link the block has to replace: it points at a path that is not there.
	if err := os.Symlink(filepath.Join(viewroot, "lib", "python3.11", "bin", "python3"), filepath.Join(viewroot, "bin", "python3")); err != nil {
		t.Fatalf("Failed to write the stale link: %v", err)
	}

	harnessPath := filepath.Join(dir, "harness.sh")
	// viewroot goes into a shell script, so a temp path with a space or a metacharacter
	// has to be quoted or the assignment splits.
	if err := os.WriteFile(harnessPath, []byte("#!/bin/bash\nviewroot="+shellescape.Quote(viewroot)+"\n"+block), 0o755); err != nil {
		t.Fatalf("Failed to write harness: %v", err)
	}
	cmd := exec.Command(bashPath, harnessPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Expected the python block to succeed, got %v. Output:\n%s", err, out)
	}

	// The interpreter has to be reachable through bin/, which is what the PATH holds.
	// Both sides are resolved: the temporary root can itself be a symlink, as on macOS
	// where t.TempDir sits under /var, and then only the resolved spellings match.
	link := filepath.Join(viewroot, "bin", "python3")
	resolved, err := filepath.EvalSymlinks(link)
	if err != nil {
		t.Fatalf("Expected %s to resolve to the interpreter, got %v. Output:\n%s", link, err, out)
	}
	want, err := filepath.EvalSymlinks(interpreter)
	if err != nil {
		t.Fatalf("Expected %s to resolve, got %v", interpreter, err)
	}
	if resolved != want {
		t.Errorf("Expected %s to resolve to %s, got %s. Output:\n%s", link, interpreter, resolved, out)
	}
	// The lib/ links point at the view's bin path, so lib/python3 is checked as a link and
	// not merely as an existing path: Lstat succeeds for a plain file too, and a symlink
	// whose target is gone still has the mode bit, so the target is resolved as well.
	libPython3 := filepath.Join(viewroot, "lib", "python3")
	libInfo, err := os.Lstat(libPython3)
	if err != nil {
		t.Errorf("Expected the view's lib/python3 link to be kept, got %v. Output:\n%s", err, out)
	} else if libInfo.Mode()&os.ModeSymlink == 0 {
		t.Errorf("Expected %s to be a symlink, got mode %v. Output:\n%s", libPython3, libInfo.Mode(), out)
	} else if libResolved, err := filepath.EvalSymlinks(libPython3); err != nil {
		t.Errorf("Expected %s to resolve to the interpreter, got %v. Output:\n%s", libPython3, err, out)
	} else if libResolved != want {
		t.Errorf("Expected %s to resolve to %s, got %s. Output:\n%s", libPython3, interpreter, libResolved, out)
	}
}
