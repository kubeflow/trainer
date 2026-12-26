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

package trainjobstatus

import (
	"cmp"
	"context"
	"fmt"
	"testing"

	gocmp "github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	apiruntime "k8s.io/apimachinery/pkg/runtime"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	"k8s.io/klog/v2/ktesting"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	configapi "github.com/kubeflow/trainer/v2/pkg/apis/config/v1alpha1"
	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	"github.com/kubeflow/trainer/v2/pkg/runtime"
	"github.com/kubeflow/trainer/v2/pkg/runtime/framework"
	utiltesting "github.com/kubeflow/trainer/v2/pkg/util/testing"
)

func singleNodeTrainerInfo() *runtime.Info {
	return &runtime.Info{
		TemplateSpec: runtime.TemplateSpec{
			PodSets: []runtime.PodSet{
				{
					Name:     "trainer",
					Ancestor: ptr.To(constants.AncestorTrainer),
					Count:    ptr.To[int32](1),
					Containers: []runtime.Container{
						{Name: constants.Node},
					},
				},
			},
		},
	}
}

func TestEnforcePodSpec(t *testing.T) {
	cases := map[string]struct {
		cfgOverride func(*configapi.Configuration) *configapi.Configuration
		info        *runtime.Info
		trainJob    *trainer.TrainJob
		wantInfo    *runtime.Info
		wantError   error
	}{
		"returns error when configuration is nil": {
			cfgOverride: func(*configapi.Configuration) *configapi.Configuration { return nil },
			info:        singleNodeTrainerInfo(),
			trainJob:    utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").Obj(),
			wantInfo:    singleNodeTrainerInfo(),
			wantError:   errMissingStatusServerPort,
		},
		"returns error when StatusServer configuration is nil": {
			cfgOverride: func(cfg *configapi.Configuration) *configapi.Configuration {
				cfg.StatusServer = nil
				return cfg
			},
			info:      singleNodeTrainerInfo(),
			trainJob:  utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").Obj(),
			wantInfo:  singleNodeTrainerInfo(),
			wantError: errMissingStatusServerPort,
		},
		"returns error when CertManagement configuration is nil": {
			cfgOverride: func(cfg *configapi.Configuration) *configapi.Configuration {
				cfg.CertManagement = nil
				return cfg
			},
			info:      singleNodeTrainerInfo(),
			trainJob:  utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").Obj(),
			wantInfo:  singleNodeTrainerInfo(),
			wantError: errMissingCertManagementService,
		},
		"does nothing if no trainer pods": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  "launcher",
							Count: ptr.To[int32](1),
							Containers: []runtime.Container{
								{Name: "launcher"},
							},
						},
					},
				},
			},
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				Trainer(utiltesting.MakeTrainJobTrainerWrapper().NumNodes(1).Obj()).
				Obj(),
			wantInfo: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:  "launcher",
							Count: ptr.To[int32](1),
							Containers: []runtime.Container{
								{Name: "launcher"},
							},
						},
					},
				},
			},
		},
		"injects runtime configuration into trainer containers": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     "trainer",
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](2),
							Containers: []runtime.Container{
								{Name: constants.Node},
							},
						},
					},
				},
			},
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				UID("test-uid").
				Trainer(utiltesting.MakeTrainJobTrainerWrapper().NumNodes(2).Obj()).
				Obj(),
			wantInfo: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     "trainer",
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](2),
							Containers: []runtime.Container{
								{
									Name: constants.Node,
									Env: []corev1ac.EnvVarApplyConfiguration{
										*corev1ac.EnvVar().
											WithName(envNameStatusURL).
											WithValue("https://kubeflow-trainer-controller-manager.kubeflow-system.svc:10443/apis/trainer.kubeflow.org/v1alpha1/namespaces/default/trainjobs/test-job/status"),
										*corev1ac.EnvVar().
											WithName(envNameCACert).
											WithValue(fmt.Sprintf("%s/%s", configMountPath, caCertFileName)),
										*corev1ac.EnvVar().
											WithName(envNameToken).
											WithValue(fmt.Sprintf("%s/%s", configMountPath, tokenFileName)),
									},
									VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
										*corev1ac.VolumeMount().
											WithName(tokenVolumeName).
											WithMountPath(configMountPath).
											WithReadOnly(true),
									},
								},
							},
							Volumes: []corev1ac.VolumeApplyConfiguration{
								*corev1ac.Volume().
									WithName(tokenVolumeName).
									WithProjected(
										corev1ac.ProjectedVolumeSource().
											WithSources(
												corev1ac.VolumeProjection().
													WithServiceAccountToken(
														corev1ac.ServiceAccountTokenProjection().
															WithAudience("trainer.kubeflow.org/v1alpha1/namespaces/default/trainjobs/test-job/status").
															WithExpirationSeconds(tokenExpirySeconds).
															WithPath(tokenFileName),
													),
												corev1ac.VolumeProjection().
													WithConfigMap(
														corev1ac.ConfigMapProjection().
															WithName("test-job-tls-config").
															WithItems(
																corev1ac.KeyToPath().
																	WithKey(caCertKey).
																	WithPath(caCertFileName),
															),
													),
											),
									),
							},
						},
					},
				},
			},
		},
		"injects runtime configuration into multiple containers": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     "trainer",
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](1),
							Containers: []runtime.Container{
								{Name: constants.Node},
								{Name: "sidecar"},
							},
						},
					},
				},
			},
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				UID("test-uid").
				Trainer(utiltesting.MakeTrainJobTrainerWrapper().NumNodes(1).Obj()).
				Obj(),
			wantInfo: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     "trainer",
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](1),
							Containers: []runtime.Container{
								{
									Name: constants.Node,
									Env: []corev1ac.EnvVarApplyConfiguration{
										*corev1ac.EnvVar().
											WithName(envNameStatusURL).
											WithValue("https://kubeflow-trainer-controller-manager.kubeflow-system.svc:10443/apis/trainer.kubeflow.org/v1alpha1/namespaces/default/trainjobs/test-job/status"),
										*corev1ac.EnvVar().
											WithName(envNameCACert).
											WithValue(fmt.Sprintf("%s/%s", configMountPath, caCertFileName)),
										*corev1ac.EnvVar().
											WithName(envNameToken).
											WithValue(fmt.Sprintf("%s/%s", configMountPath, tokenFileName)),
									},
									VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
										*corev1ac.VolumeMount().
											WithName(tokenVolumeName).
											WithMountPath(configMountPath).
											WithReadOnly(true),
									},
								},
								{
									Name: "sidecar",
									Env: []corev1ac.EnvVarApplyConfiguration{
										*corev1ac.EnvVar().
											WithName(envNameStatusURL).
											WithValue("https://kubeflow-trainer-controller-manager.kubeflow-system.svc:10443/apis/trainer.kubeflow.org/v1alpha1/namespaces/default/trainjobs/test-job/status"),
										*corev1ac.EnvVar().
											WithName(envNameCACert).
											WithValue(fmt.Sprintf("%s/%s", configMountPath, caCertFileName)),
										*corev1ac.EnvVar().
											WithName(envNameToken).
											WithValue(fmt.Sprintf("%s/%s", configMountPath, tokenFileName)),
									},
									VolumeMounts: []corev1ac.VolumeMountApplyConfiguration{
										*corev1ac.VolumeMount().
											WithName(tokenVolumeName).
											WithMountPath(configMountPath).
											WithReadOnly(true),
									},
								},
							},
							Volumes: []corev1ac.VolumeApplyConfiguration{
								*corev1ac.Volume().
									WithName(tokenVolumeName).
									WithProjected(
										corev1ac.ProjectedVolumeSource().
											WithSources(
												corev1ac.VolumeProjection().
													WithServiceAccountToken(
														corev1ac.ServiceAccountTokenProjection().
															WithAudience("trainer.kubeflow.org/v1alpha1/namespaces/default/trainjobs/test-job/status").
															WithExpirationSeconds(tokenExpirySeconds).
															WithPath(tokenFileName),
													),
												corev1ac.VolumeProjection().
													WithConfigMap(
														corev1ac.ConfigMapProjection().
															WithName("test-job-tls-config").
															WithItems(
																corev1ac.KeyToPath().
																	WithKey(caCertKey).
																	WithPath(caCertFileName),
															),
													),
											),
									),
							},
						},
					},
				},
			},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			var cancel func()
			ctx, cancel = context.WithCancel(ctx)
			t.Cleanup(cancel)

			cli := utiltesting.NewClientBuilder().Build()
			cfg := &configapi.Configuration{
				CertManagement: &configapi.CertManagement{
					ServiceName: "kubeflow-trainer-controller-manager",
					SecretName:  "kubeflow-trainer-webhook-cert",
				},
				StatusServer: &configapi.StatusServer{
					Port:  ptr.To[int32](10443),
					QPS:   ptr.To[float32](5),
					Burst: ptr.To[int32](10),
				},
			}
			if tc.cfgOverride != nil {
				cfg = tc.cfgOverride(cfg)
			}

			p, err := New(ctx, cli, nil, cfg)
			if err != nil {
				t.Fatalf("Failed to initialize Status plugin: %v", err)
			}

			err = p.(framework.EnforcePodSpecPlugin).EnforcePodSpec(tc.info.TemplateSpec.PodSets, tc.trainJob)
			if diff := gocmp.Diff(tc.wantError, err, cmpopts.EquateErrors()); len(diff) != 0 {
				t.Errorf("Unexpected error from EnforcePodSpec (-want, +got): %s", diff)
			}

			if diff := gocmp.Diff(tc.wantInfo, tc.info,
				cmpopts.SortSlices(func(a, b string) bool { return a < b }),
				cmpopts.SortMaps(func(a, b int) bool { return a < b }),
			); len(diff) != 0 {
				t.Errorf("Unexpected info from EnforcePodSpec (-want, +got): %s", diff)
			}
		})
	}
}

func TestBuild(t *testing.T) {
	objCmpOpts := []gocmp.Option{
		cmpopts.SortSlices(func(a, b apiruntime.Object) int {
			return cmp.Compare(a.GetObjectKind().GroupVersionKind().String(), b.GetObjectKind().GroupVersionKind().String())
		}),
	}

	cases := map[string]struct {
		cfgOverride func(*configapi.Configuration) *configapi.Configuration
		info        *runtime.Info
		trainJob    *trainer.TrainJob
		objs        []client.Object
		wantObjs    []apiruntime.Object
		wantError   string
	}{
		"returns error when configuration is nil": {
			cfgOverride: func(*configapi.Configuration) *configapi.Configuration { return nil },
			info:        &runtime.Info{},
			trainJob:    utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").Obj(),
			wantError:   "missing cert management secret name",
		},
		"returns error when CertManagement configuration is nil": {
			cfgOverride: func(cfg *configapi.Configuration) *configapi.Configuration {
				cfg.CertManagement = nil
				return cfg
			},
			info:      &runtime.Info{},
			trainJob:  utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").Obj(),
			wantError: "missing cert management secret name",
		},
		"no action when info is nil": {
			info:     nil,
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").Obj(),
			wantObjs: nil,
		},
		"no action when trainJob is nil": {
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     "trainer",
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](1),
							Containers: []runtime.Container{
								{Name: constants.Node},
							},
						},
					},
				},
			},
			trainJob: nil,
			wantObjs: nil,
		},
		"creates ConfigMap with CA cert from secret": {
			objs: []client.Object{
				&corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "kubeflow-trainer-webhook-cert",
						Namespace: "kubeflow-system", // Webhook secret is in operator namespace
					},
					Data: map[string][]byte{
						caCertKey: []byte("test-ca-cert-data"),
					},
				},
			},
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     "trainer",
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](2),
							Containers: []runtime.Container{
								{Name: constants.Node},
							},
						},
					},
				},
			},
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				UID("test-uid").
				Trainer(utiltesting.MakeTrainJobTrainerWrapper().NumNodes(2).Obj()).
				Obj(),
			wantObjs: []apiruntime.Object{
				&corev1.ConfigMap{
					TypeMeta: metav1.TypeMeta{
						APIVersion: "v1",
						Kind:       "ConfigMap",
					},
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-job-tls-config",
						Namespace: metav1.NamespaceDefault,
						OwnerReferences: []metav1.OwnerReference{
							{
								APIVersion:         trainer.GroupVersion.String(),
								Kind:               trainer.TrainJobKind,
								Name:               "test-job",
								UID:                "test-uid",
								Controller:         ptr.To(true),
								BlockOwnerDeletion: ptr.To(true),
							},
						},
					},
					Data: map[string]string{
						caCertKey: "test-ca-cert-data",
					},
				},
			},
		},
		"returns error when webhook secret not found": {
			objs: []client.Object{},
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     "trainer",
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](1),
							Containers: []runtime.Container{
								{Name: constants.Node},
							},
						},
					},
				},
			},
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				UID("test-uid").
				Trainer(utiltesting.MakeTrainJobTrainerWrapper().NumNodes(1).Obj()).
				Obj(),
			wantError: "failed to look up status server tls secret",
		},
		"returns error when CA cert is missing in secret": {
			objs: []client.Object{
				&corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "kubeflow-trainer-webhook-cert",
						Namespace: "kubeflow-system",
					},
					Data: map[string][]byte{
						// No ca.crt key
						"other-key": []byte("other-data"),
					},
				},
			},
			info: &runtime.Info{
				TemplateSpec: runtime.TemplateSpec{
					PodSets: []runtime.PodSet{
						{
							Name:     "trainer",
							Ancestor: ptr.To(constants.AncestorTrainer),
							Count:    ptr.To[int32](1),
							Containers: []runtime.Container{
								{Name: constants.Node},
							},
						},
					},
				},
			},
			trainJob: utiltesting.MakeTrainJobWrapper(metav1.NamespaceDefault, "test-job").
				UID("test-uid").
				Trainer(utiltesting.MakeTrainJobTrainerWrapper().NumNodes(1).Obj()).
				Obj(),
			wantError: "failed to find status server ca.crt in tls secret",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, ctx := ktesting.NewTestContext(t)
			var cancel func()
			ctx, cancel = context.WithCancel(ctx)
			t.Cleanup(cancel)

			b := utiltesting.NewClientBuilder().WithObjects(tc.objs...)
			cli := b.Build()

			cfg := &configapi.Configuration{
				CertManagement: &configapi.CertManagement{
					ServiceName: "kubeflow-trainer-controller-manager",
					SecretName:  "kubeflow-trainer-webhook-cert",
				},
				StatusServer: &configapi.StatusServer{
					Port:  ptr.To[int32](10443),
					QPS:   ptr.To[float32](5),
					Burst: ptr.To[int32](10),
				},
			}
			if tc.cfgOverride != nil {
				cfg = tc.cfgOverride(cfg)
			}

			p, err := New(ctx, cli, nil, cfg)
			if err != nil {
				t.Fatalf("Failed to initialize Status plugin: %v", err)
			}

			var objs []apiruntime.ApplyConfiguration
			objs, err = p.(framework.ComponentBuilderPlugin).Build(ctx, tc.info, tc.trainJob)

			if tc.wantError != "" {
				if err == nil {
					t.Errorf("Expected error containing %q, got nil", tc.wantError)
				} else if len(err.Error()) < len(tc.wantError) || err.Error()[:len(tc.wantError)] != tc.wantError {
					t.Errorf("Expected error containing %q, got %q", tc.wantError, err.Error())
				}
				return
			}

			if err != nil {
				t.Errorf("Unexpected error from Build: %v", err)
			}

			var typedObjs []apiruntime.Object
			typedObjs, err = utiltesting.ToObject(cli.Scheme(), objs...)
			if err != nil {
				t.Errorf("Failed to convert object: %v", err)
			}

			if diff := gocmp.Diff(tc.wantObjs, typedObjs, objCmpOpts...); len(diff) != 0 {
				t.Errorf("Unexpected objects from Build (-want, +got): %s", diff)
			}
		})
	}
}

func TestReconcilerBuilders(t *testing.T) {
	cases := map[string]struct {
		cfg          *configapi.Configuration
		wantBuilders int
	}{
		"no watch when configuration is nil": {},
		"no watch when CertManagement configuration is nil": {
			cfg: &configapi.Configuration{},
		},
		"no watch when the secret name is empty": {
			cfg: &configapi.Configuration{CertManagement: &configapi.CertManagement{}},
		},
		"watches the TLS secret": {
			cfg:          utiltesting.DefaultTestConfiguration(),
			wantBuilders: 1,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			p := &Status{cfg: tc.cfg}
			if got := len(p.ReconcilerBuilders()); got != tc.wantBuilders {
				t.Errorf("Unexpected number of reconciler builders: got %d, want %d", got, tc.wantBuilders)
			}
		})
	}
}

func TestCACertChanged(t *testing.T) {
	secretKey := client.ObjectKeyFromObject(utiltesting.MakeWebhookCertSecret("ca"))
	otherSecret := func(caCert string) *corev1.Secret {
		secret := utiltesting.MakeWebhookCertSecret(caCert)
		secret.Name = "other"
		return secret
	}
	otherNamespaceSecret := utiltesting.MakeWebhookCertSecret("ca")
	otherNamespaceSecret.Namespace = "other"
	renewedServerCert := utiltesting.MakeWebhookCertSecret("ca")
	renewedServerCert.Data[corev1.TLSCertKey] = []byte("renewed")

	createCases := map[string]struct {
		secret *corev1.Secret
		want   bool
	}{
		"TLS secret with a CA certificate":               {secret: utiltesting.MakeWebhookCertSecret("ca"), want: true},
		"TLS secret without a CA certificate":            {secret: utiltesting.MakeWebhookCertSecret("")},
		"secret with a different name":                   {secret: otherSecret("ca")},
		"secret with the same name in another namespace": {secret: otherNamespaceSecret},
	}
	for name, tc := range createCases {
		t.Run("create/"+name, func(t *testing.T) {
			if got := caCertChanged(secretKey).Create(event.CreateEvent{Object: tc.secret}); got != tc.want {
				t.Errorf("Create() = %v, want %v", got, tc.want)
			}
		})
	}

	updateCases := map[string]struct {
		oldSecret *corev1.Secret
		newSecret *corev1.Secret
		want      bool
	}{
		"CA certificate is rotated": {
			oldSecret: utiltesting.MakeWebhookCertSecret("ca"),
			newSecret: utiltesting.MakeWebhookCertSecret("rotated"),
			want:      true,
		},
		"CA certificate is added": {
			oldSecret: utiltesting.MakeWebhookCertSecret(""),
			newSecret: utiltesting.MakeWebhookCertSecret("ca"),
			want:      true,
		},
		"CA certificate is removed": {
			oldSecret: utiltesting.MakeWebhookCertSecret("ca"),
			newSecret: utiltesting.MakeWebhookCertSecret(""),
		},
		"only the server certificate is renewed": {
			oldSecret: utiltesting.MakeWebhookCertSecret("ca"),
			newSecret: renewedServerCert,
		},
		"CA certificate of a different secret is rotated": {
			oldSecret: otherSecret("ca"),
			newSecret: otherSecret("rotated"),
		},
	}
	for name, tc := range updateCases {
		t.Run("update/"+name, func(t *testing.T) {
			if got := caCertChanged(secretKey).Update(event.UpdateEvent{ObjectOld: tc.oldSecret, ObjectNew: tc.newSecret}); got != tc.want {
				t.Errorf("Update() = %v, want %v", got, tc.want)
			}
		})
	}

	t.Run("delete", func(t *testing.T) {
		if caCertChanged(secretKey).Delete(event.DeleteEvent{Object: utiltesting.MakeWebhookCertSecret("ca")}) {
			t.Error("Delete() = true, want false")
		}
	})
}

func TestUnfinishedTrainJobs(t *testing.T) {
	finished := func(conditionType string) metav1.Condition {
		return metav1.Condition{Type: conditionType, Status: metav1.ConditionTrue}
	}
	deleting := utiltesting.MakeTrainJobWrapper("ns-1", "deleting").Obj()
	deleting.DeletionTimestamp = ptr.To(metav1.Now())
	deleting.Finalizers = []string{metav1.FinalizerDeleteDependents}
	cli := utiltesting.NewClientBuilder().WithObjects(
		utiltesting.MakeTrainJobWrapper("ns-1", "running").Obj(),
		utiltesting.MakeTrainJobWrapper("ns-2", "suspended").Suspend(true).Obj(),
		utiltesting.MakeTrainJobWrapper("ns-1", "complete").Conditions(finished(trainer.TrainJobComplete)).Obj(),
		utiltesting.MakeTrainJobWrapper("ns-1", "failed").Conditions(finished(trainer.TrainJobFailed)).Obj(),
		deleting,
	).Build()
	p := &Status{client: cli, cfg: utiltesting.DefaultTestConfiguration()}

	got := p.unfinishedTrainJobs(context.Background(), utiltesting.MakeWebhookCertSecret("ca"))

	want := []reconcile.Request{
		{NamespacedName: client.ObjectKey{Namespace: "ns-1", Name: "running"}},
		{NamespacedName: client.ObjectKey{Namespace: "ns-2", Name: "suspended"}},
	}
	if diff := gocmp.Diff(want, got); diff != "" {
		t.Errorf("Unexpected requests (-want,+got):\n%s", diff)
	}
}
