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

package config

import (
	"crypto/tls"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	componentconfigv1alpha1 "k8s.io/component-base/config/v1alpha1"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	runtimeconfig "sigs.k8s.io/controller-runtime/pkg/config"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	configapi "github.com/kubeflow/trainer/v2/pkg/apis/config/v1alpha1"
)

func TestLoad(t *testing.T) {
	testScheme := runtime.NewScheme()
	if err := configapi.AddToScheme(testScheme); err != nil {
		t.Fatal(err)
	}

	tmpDir := t.TempDir()

	emptyConfig := filepath.Join(tmpDir, "empty.yaml")
	if err := os.WriteFile(emptyConfig, []byte(`
apiVersion: config.trainer.kubeflow.org/v1alpha1
kind: Configuration
`), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	customOverwriteConfig := filepath.Join(tmpDir, "custom-overwrite.yaml")
	if err := os.WriteFile(customOverwriteConfig, []byte(`
apiVersion: config.trainer.kubeflow.org/v1alpha1
kind: Configuration
health:
  healthProbeBindAddress: :8082
metrics:
  bindAddress: :9443
webhook:
  port: 9444
clientConnection:
  qps: 100
  burst: 200
`), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	certManagementCustomConfig := filepath.Join(tmpDir, "cert-custom.yaml")
	if err := os.WriteFile(certManagementCustomConfig, []byte(`
apiVersion: config.trainer.kubeflow.org/v1alpha1
kind: Configuration
certManagement:
  enable: true
  serviceName: custom-webhook-service
  secretName: custom-webhook-secret
`), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	certManagementDisabledConfig := filepath.Join(tmpDir, "cert-disabled.yaml")
	if err := os.WriteFile(certManagementDisabledConfig, []byte(`
apiVersion: config.trainer.kubeflow.org/v1alpha1
kind: Configuration
certManagement:
  enable: false
`), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	leaderElectionConfig := filepath.Join(tmpDir, "leader-election.yaml")
	if err := os.WriteFile(leaderElectionConfig, []byte(`
apiVersion: config.trainer.kubeflow.org/v1alpha1
kind: Configuration
leaderElection:
  leaderElect: true
  resourceName: trainer-leader
  resourceNamespace: kubeflow
  resourceLock: leases
  leaseDuration: 15s
  renewDeadline: 10s
  retryPeriod: 2s
`), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	controllerConcurrencyConfig := filepath.Join(tmpDir, "controller-concurrency.yaml")
	if err := os.WriteFile(controllerConcurrencyConfig, []byte(`
apiVersion: config.trainer.kubeflow.org/v1alpha1
kind: Configuration
controller:
  groupKindConcurrency:
    TrainJob.trainer.kubeflow.org: 10
    TrainingRuntime.trainer.kubeflow.org: 5
    ClusterTrainingRuntime.trainer.kubeflow.org: 3
`), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	insecureMetricsConfig := filepath.Join(tmpDir, "insecure-metrics.yaml")
	if err := os.WriteFile(insecureMetricsConfig, []byte(`
apiVersion: config.trainer.kubeflow.org/v1alpha1
kind: Configuration
metrics:
  bindAddress: :8080
  secureServing: false
`), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	webhookHostConfig := filepath.Join(tmpDir, "webhook-host.yaml")
	if err := os.WriteFile(webhookHostConfig, []byte(`
apiVersion: config.trainer.kubeflow.org/v1alpha1
kind: Configuration
webhook:
  port: 9443
  host: localhost
`), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	healthConfig := filepath.Join(tmpDir, "health.yaml")
	if err := os.WriteFile(healthConfig, []byte(`
apiVersion: config.trainer.kubeflow.org/v1alpha1
kind: Configuration
health:
  healthProbeBindAddress: :9090
  readinessEndpointName: ready
  livenessEndpointName: alive
`), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	statusServerConfig := filepath.Join(tmpDir, "statusServer.yaml")
	if err := os.WriteFile(statusServerConfig, []byte(`
apiVersion: config.trainer.kubeflow.org/v1alpha1
kind: Configuration
statusServer:
  port: 12443
  qps: 1
  burst: 2
`), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	searchAlgorithmConfig := filepath.Join(tmpDir, "search-algorithm.yaml")
	if err := os.WriteFile(searchAlgorithmConfig, []byte(`
apiVersion: config.trainer.kubeflow.org/v1alpha1
kind: Configuration
optimizationJob:
  searchAlgorithm:
    resources:
      requests:
        cpu: 200m
    nodeSelector:
      pool: cpu
    affinity:
      nodeAffinity:
        requiredDuringSchedulingIgnoredDuringExecution:
          nodeSelectorTerms:
          - matchExpressions:
            - key: kubernetes.io/arch
              operator: In
              values: ["amd64"]
    tolerations:
    - key: dedicated
      operator: Equal
      value: training
      effect: NoSchedule
`), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	emptySearchAlgorithmResourcesConfig := filepath.Join(tmpDir, "empty-search-algorithm-resources.yaml")
	if err := os.WriteFile(emptySearchAlgorithmResourcesConfig, []byte(`
apiVersion: config.trainer.kubeflow.org/v1alpha1
kind: Configuration
optimizationJob:
  searchAlgorithm:
    resources: {}
`), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	completeConfig := filepath.Join(tmpDir, "complete.yaml")
	if err := os.WriteFile(completeConfig, []byte(`
apiVersion: config.trainer.kubeflow.org/v1alpha1
kind: Configuration
webhook:
  port: 9443
  host: 0.0.0.0
metrics:
  bindAddress: :8443
  secureServing: true
health:
  healthProbeBindAddress: :8081
  readinessEndpointName: readyz
  livenessEndpointName: healthz
leaderElection:
  leaderElect: true
  resourceName: trainer.kubeflow.org
  resourceNamespace: kubeflow
  resourceLock: leases
  leaseDuration: 15s
  renewDeadline: 10s
  retryPeriod: 2s
controller:
  groupKindConcurrency:
    TrainJob.trainer.kubeflow.org: 5
    TrainingRuntime.trainer.kubeflow.org: 1
certManagement:
  enable: true
  serviceName: kubeflow-trainer-controller-manager
  secretName: kubeflow-trainer-webhook-cert
clientConnection:
  qps: 50
  burst: 100
statusServer:
  port: 12443
  qps: 1
  burst: 2
`), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	wrongAPIVersionConfig := filepath.Join(tmpDir, "wrong-apiversion.yaml")
	if err := os.WriteFile(wrongAPIVersionConfig, []byte(`
apiVersion: config.wrong.group/v1
kind: Configuration
`), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	wrongKindConfig := filepath.Join(tmpDir, "wrong-kind.yaml")
	if err := os.WriteFile(wrongKindConfig, []byte(`
apiVersion: config.trainer.kubeflow.org/v1alpha1
kind: WrongKind
`), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	unknownFieldsConfig := filepath.Join(tmpDir, "unknown-fields.yaml")
	if err := os.WriteFile(unknownFieldsConfig, []byte(`
apiVersion: config.trainer.kubeflow.org/v1alpha1
kind: Configuration
unknownField: value
webhook:
  port: 9443
  unknownWebhookField: value
`), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	invalidWebhookPortConfig := filepath.Join(tmpDir, "invalid-port.yaml")
	if err := os.WriteFile(invalidWebhookPortConfig, []byte(`
apiVersion: config.trainer.kubeflow.org/v1alpha1
kind: Configuration
webhook:
  port: 99999
`), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	negativeQPSConfig := filepath.Join(tmpDir, "negative-qps.yaml")
	if err := os.WriteFile(negativeQPSConfig, []byte(`
apiVersion: config.trainer.kubeflow.org/v1alpha1
kind: Configuration
clientConnection:
  qps: -10
`), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	malformedYAMLConfig := filepath.Join(tmpDir, "malformed.yaml")
	if err := os.WriteFile(malformedYAMLConfig, []byte(`
this is not: valid: yaml: content
`), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	// Default expected values.
	typeMeta := metav1.TypeMeta{
		APIVersion: configapi.GroupVersion.String(),
		Kind:       "Configuration",
	}

	defaultCertManagement := &configapi.CertManagement{
		Enable:      ptr.To(true),
		ServiceName: "kubeflow-trainer-controller-manager",
		SecretName:  "kubeflow-trainer-webhook-cert",
	}

	defaultClientConnection := &configapi.ClientConnection{
		QPS:   ptr.To[float32](50),
		Burst: ptr.To[int32](100),
	}

	defaultStatusServer := &configapi.StatusServer{
		Port:  ptr.To[int32](10443),
		QPS:   ptr.To[float32](5),
		Burst: ptr.To[int32](10),
	}

	defaultOptimizationJob := &configapi.OptimizationJobConfig{
		SearchAlgorithm: &configapi.SearchAlgorithmConfig{
			Resources: &corev1.ResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("50m"),
					corev1.ResourceMemory: resource.MustParse("100Mi"),
				},
				Limits: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("500m"),
					corev1.ResourceMemory: resource.MustParse("256Mi"),
				},
			},
		},
	}

	defaultWebhook := configapi.ControllerWebhook{
		Port: ptr.To[int32](9443),
	}

	defaultMetrics := configapi.ControllerMetrics{
		BindAddress:   ":8443",
		SecureServing: ptr.To(true),
		Auth:          &configapi.MetricsAuthConfig{Enabled: ptr.To(false)},
	}

	defaultHealth := configapi.ControllerHealth{
		HealthProbeBindAddress: ":8081",
		ReadinessEndpointName:  "readyz",
		LivenessEndpointName:   "healthz",
	}

	// When SecureServing is true the built-in metrics server is disabled (BindAddress="0")
	// and a manual TLS server is started later in setupManagerComponents.
	defaultOptions := ctrl.Options{
		HealthProbeBindAddress: ":8081",
		ReadinessEndpointName:  "/readyz",
		LivenessEndpointName:   "/healthz",
		Metrics: metricsserver.Options{
			BindAddress: "0",
		},
		WebhookServer: &webhook.DefaultServer{
			Options: webhook.Options{
				Port: 9443,
			},
		},
	}

	// Comparison options.
	ctrlOptsCmpOpts := []cmp.Option{
		cmpopts.IgnoreUnexported(ctrl.Options{}, webhook.DefaultServer{}, net.ListenConfig{}),
		cmpopts.IgnoreFields(ctrl.Options{}, "Scheme", "Logger", "Cache"),
		cmpopts.IgnoreFields(runtimeconfig.Controller{}, "Logger"),
		cmpopts.IgnoreFields(client.Options{}, "Log"),
		cmpopts.IgnoreFields(metricsserver.Options{}, "TLSOpts"),
		cmpopts.IgnoreFields(webhook.Options{}, "TLSOpts"),
	}

	testcases := []struct {
		name              string
		configFile        string
		wantConfiguration configapi.Configuration
		wantOptions       ctrl.Options
		wantErr           bool
	}{
		{
			name:       "default config",
			configFile: "",
			wantConfiguration: configapi.Configuration{
				Webhook:          defaultWebhook,
				Metrics:          defaultMetrics,
				Health:           defaultHealth,
				CertManagement:   defaultCertManagement,
				ClientConnection: defaultClientConnection,
				StatusServer:     defaultStatusServer,
				OptimizationJob:  defaultOptimizationJob,
			},
			wantOptions: defaultOptions,
		},
		{
			name:       "empty config file",
			configFile: emptyConfig,
			wantConfiguration: configapi.Configuration{
				TypeMeta:         typeMeta,
				Webhook:          defaultWebhook,
				Metrics:          defaultMetrics,
				Health:           defaultHealth,
				CertManagement:   defaultCertManagement,
				ClientConnection: defaultClientConnection,
				StatusServer:     defaultStatusServer,
				OptimizationJob:  defaultOptimizationJob,
			},
			wantOptions: defaultOptions,
		},
		{
			name:       "bad path",
			configFile: ".",
			wantErr:    true,
		},
		{
			name:       "nonexistent file",
			configFile: "/nonexistent/file.yaml",
			wantErr:    true,
		},
		{
			name:       "malformed YAML",
			configFile: malformedYAMLConfig,
			wantErr:    true,
		},
		{
			name:       "custom overwrite config",
			configFile: customOverwriteConfig,
			wantConfiguration: configapi.Configuration{
				TypeMeta: typeMeta,
				Webhook: configapi.ControllerWebhook{
					Port: ptr.To[int32](9444),
				},
				Metrics: configapi.ControllerMetrics{
					BindAddress:   ":9443",
					SecureServing: ptr.To(true),
					Auth:          &configapi.MetricsAuthConfig{Enabled: ptr.To(false)},
				},
				Health: configapi.ControllerHealth{
					HealthProbeBindAddress: ":8082",
					ReadinessEndpointName:  "readyz",
					LivenessEndpointName:   "healthz",
				},
				CertManagement: defaultCertManagement,
				ClientConnection: &configapi.ClientConnection{
					QPS:   ptr.To[float32](100),
					Burst: ptr.To[int32](200),
				},
				StatusServer:    defaultStatusServer,
				OptimizationJob: defaultOptimizationJob,
			},
			wantOptions: ctrl.Options{
				HealthProbeBindAddress: ":8082",
				ReadinessEndpointName:  "/readyz",
				LivenessEndpointName:   "/healthz",
				Metrics: metricsserver.Options{
					BindAddress: "0",
				},
				WebhookServer: &webhook.DefaultServer{
					Options: webhook.Options{
						Port: 9444,
					},
				},
			},
		},
		{
			name:       "leader election config",
			configFile: leaderElectionConfig,
			wantConfiguration: configapi.Configuration{
				TypeMeta:         typeMeta,
				Webhook:          defaultWebhook,
				Metrics:          defaultMetrics,
				Health:           defaultHealth,
				CertManagement:   defaultCertManagement,
				ClientConnection: defaultClientConnection,
				StatusServer:     defaultStatusServer,
				OptimizationJob:  defaultOptimizationJob,
				LeaderElection: &componentconfigv1alpha1.LeaderElectionConfiguration{
					LeaderElect:       ptr.To(true),
					ResourceName:      "trainer-leader",
					ResourceNamespace: "kubeflow",
					ResourceLock:      "leases",
					LeaseDuration:     metav1.Duration{Duration: 15 * time.Second},
					RenewDeadline:     metav1.Duration{Duration: 10 * time.Second},
					RetryPeriod:       metav1.Duration{Duration: 2 * time.Second},
				},
			},
			wantOptions: ctrl.Options{
				HealthProbeBindAddress: ":8081",
				ReadinessEndpointName:  "/readyz",
				LivenessEndpointName:   "/healthz",
				Metrics: metricsserver.Options{
					BindAddress: "0",
				},
				WebhookServer: &webhook.DefaultServer{
					Options: webhook.Options{
						Port: 9443,
					},
				},
				LeaderElection:             true,
				LeaderElectionID:           "trainer-leader",
				LeaderElectionNamespace:    "kubeflow",
				LeaderElectionResourceLock: "leases",
				LeaseDuration:              ptr.To(15 * time.Second),
				RenewDeadline:              ptr.To(10 * time.Second),
				RetryPeriod:                ptr.To(2 * time.Second),
			},
		},
		{
			name:       "controller concurrency config",
			configFile: controllerConcurrencyConfig,
			wantConfiguration: configapi.Configuration{
				TypeMeta:         typeMeta,
				Webhook:          defaultWebhook,
				Metrics:          defaultMetrics,
				Health:           defaultHealth,
				CertManagement:   defaultCertManagement,
				ClientConnection: defaultClientConnection,
				StatusServer:     defaultStatusServer,
				OptimizationJob:  defaultOptimizationJob,
				Controller: &configapi.ControllerConfigurationSpec{
					GroupKindConcurrency: map[string]int32{
						"TrainJob.trainer.kubeflow.org":               10,
						"TrainingRuntime.trainer.kubeflow.org":        5,
						"ClusterTrainingRuntime.trainer.kubeflow.org": 3,
					},
				},
			},
			wantOptions: ctrl.Options{
				HealthProbeBindAddress: ":8081",
				ReadinessEndpointName:  "/readyz",
				LivenessEndpointName:   "/healthz",
				Metrics: metricsserver.Options{
					BindAddress: "0",
				},
				WebhookServer: &webhook.DefaultServer{
					Options: webhook.Options{
						Port: 9443,
					},
				},
				Controller: runtimeconfig.Controller{
					GroupKindConcurrency: map[string]int{
						"TrainJob.trainer.kubeflow.org":               10,
						"TrainingRuntime.trainer.kubeflow.org":        5,
						"ClusterTrainingRuntime.trainer.kubeflow.org": 3,
					},
				},
			},
		},
		{
			name:       "cert management with custom names",
			configFile: certManagementCustomConfig,
			wantConfiguration: configapi.Configuration{
				TypeMeta:         typeMeta,
				Webhook:          defaultWebhook,
				Metrics:          defaultMetrics,
				Health:           defaultHealth,
				ClientConnection: defaultClientConnection,
				StatusServer:     defaultStatusServer,
				OptimizationJob:  defaultOptimizationJob,
				CertManagement: &configapi.CertManagement{
					Enable:      ptr.To(true),
					ServiceName: "custom-webhook-service",
					SecretName:  "custom-webhook-secret",
				},
			},
			wantOptions: defaultOptions,
		},
		{
			name:       "cert management disabled",
			configFile: certManagementDisabledConfig,
			wantConfiguration: configapi.Configuration{
				TypeMeta:         typeMeta,
				Webhook:          defaultWebhook,
				Metrics:          defaultMetrics,
				Health:           defaultHealth,
				ClientConnection: defaultClientConnection,
				StatusServer:     defaultStatusServer,
				OptimizationJob:  defaultOptimizationJob,
				CertManagement: &configapi.CertManagement{
					Enable:      ptr.To(false),
					ServiceName: "kubeflow-trainer-controller-manager",
					SecretName:  "kubeflow-trainer-webhook-cert",
				},
			},
			wantOptions: defaultOptions,
		},
		{
			name:       "insecure metrics config",
			configFile: insecureMetricsConfig,
			wantConfiguration: configapi.Configuration{
				TypeMeta: typeMeta,
				Webhook:  defaultWebhook,
				Metrics: configapi.ControllerMetrics{
					BindAddress:   ":8080",
					SecureServing: ptr.To(false),
					Auth:          &configapi.MetricsAuthConfig{Enabled: ptr.To(false)},
				},
				Health:           defaultHealth,
				CertManagement:   defaultCertManagement,
				ClientConnection: defaultClientConnection,
				StatusServer:     defaultStatusServer,
				OptimizationJob:  defaultOptimizationJob,
			},
			wantOptions: ctrl.Options{
				HealthProbeBindAddress: ":8081",
				ReadinessEndpointName:  "/readyz",
				LivenessEndpointName:   "/healthz",
				Metrics: metricsserver.Options{
					BindAddress: "0",
				},
				WebhookServer: &webhook.DefaultServer{
					Options: webhook.Options{
						Port: 9443,
					},
				},
			},
		},
		{
			name:       "webhook host config",
			configFile: webhookHostConfig,
			wantConfiguration: configapi.Configuration{
				TypeMeta: typeMeta,
				Webhook: configapi.ControllerWebhook{
					Port: ptr.To[int32](9443),
					Host: ptr.To("localhost"),
				},
				Metrics:          defaultMetrics,
				Health:           defaultHealth,
				CertManagement:   defaultCertManagement,
				ClientConnection: defaultClientConnection,
				StatusServer:     defaultStatusServer,
				OptimizationJob:  defaultOptimizationJob,
			},
			wantOptions: ctrl.Options{
				HealthProbeBindAddress: ":8081",
				ReadinessEndpointName:  "/readyz",
				LivenessEndpointName:   "/healthz",
				Metrics: metricsserver.Options{
					BindAddress: "0",
				},
				WebhookServer: &webhook.DefaultServer{
					Options: webhook.Options{
						Port: 9443,
						Host: "localhost",
					},
				},
			},
		},
		{
			name:       "status server config",
			configFile: statusServerConfig,
			wantConfiguration: configapi.Configuration{
				TypeMeta:         typeMeta,
				Webhook:          defaultWebhook,
				Metrics:          defaultMetrics,
				Health:           defaultHealth,
				CertManagement:   defaultCertManagement,
				ClientConnection: defaultClientConnection,
				StatusServer: &configapi.StatusServer{
					Port:  ptr.To[int32](12443),
					QPS:   ptr.To[float32](1),
					Burst: ptr.To[int32](2),
				},
				OptimizationJob: defaultOptimizationJob,
			},
			wantOptions: ctrl.Options{
				HealthProbeBindAddress: ":8081",
				ReadinessEndpointName:  "/readyz",
				LivenessEndpointName:   "/healthz",
				Metrics: metricsserver.Options{
					BindAddress: "0",
				},
				WebhookServer: &webhook.DefaultServer{
					Options: webhook.Options{
						Port: 9443,
					},
				},
			},
		},
		{
			name:       "health config with custom endpoints",
			configFile: healthConfig,
			wantConfiguration: configapi.Configuration{
				TypeMeta: typeMeta,
				Webhook:  defaultWebhook,
				Metrics:  defaultMetrics,
				Health: configapi.ControllerHealth{
					HealthProbeBindAddress: ":9090",
					ReadinessEndpointName:  "ready",
					LivenessEndpointName:   "alive",
				},
				CertManagement:   defaultCertManagement,
				ClientConnection: defaultClientConnection,
				StatusServer:     defaultStatusServer,
				OptimizationJob:  defaultOptimizationJob,
			},
			wantOptions: ctrl.Options{
				HealthProbeBindAddress: ":9090",
				ReadinessEndpointName:  "/ready",
				LivenessEndpointName:   "/alive",
				Metrics: metricsserver.Options{
					BindAddress: "0",
				},
				WebhookServer: &webhook.DefaultServer{
					Options: webhook.Options{
						Port: 9443,
					},
				},
			},
		},
		{
			name:       "search algorithm config",
			configFile: searchAlgorithmConfig,
			wantConfiguration: configapi.Configuration{
				TypeMeta:         typeMeta,
				Webhook:          defaultWebhook,
				Metrics:          defaultMetrics,
				Health:           defaultHealth,
				CertManagement:   defaultCertManagement,
				ClientConnection: defaultClientConnection,
				StatusServer:     defaultStatusServer,
				OptimizationJob: &configapi.OptimizationJobConfig{
					SearchAlgorithm: &configapi.SearchAlgorithmConfig{
						Resources: &corev1.ResourceRequirements{
							Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("200m")},
						},
						NodeSelector: map[string]string{"pool": "cpu"},
						Affinity: &corev1.Affinity{
							NodeAffinity: &corev1.NodeAffinity{
								RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
									NodeSelectorTerms: []corev1.NodeSelectorTerm{{
										MatchExpressions: []corev1.NodeSelectorRequirement{{
											Key:      "kubernetes.io/arch",
											Operator: corev1.NodeSelectorOpIn,
											Values:   []string{"amd64"},
										}},
									}},
								},
							},
						},
						Tolerations: []corev1.Toleration{{
							Key:      "dedicated",
							Operator: corev1.TolerationOpEqual,
							Value:    "training",
							Effect:   corev1.TaintEffectNoSchedule,
						}},
					},
				},
			},
			wantOptions: defaultOptions,
		},
		{
			name:       "empty search algorithm resources disable the default",
			configFile: emptySearchAlgorithmResourcesConfig,
			wantConfiguration: configapi.Configuration{
				TypeMeta:         typeMeta,
				Webhook:          defaultWebhook,
				Metrics:          defaultMetrics,
				Health:           defaultHealth,
				CertManagement:   defaultCertManagement,
				ClientConnection: defaultClientConnection,
				StatusServer:     defaultStatusServer,
				OptimizationJob: &configapi.OptimizationJobConfig{
					SearchAlgorithm: &configapi.SearchAlgorithmConfig{
						Resources: &corev1.ResourceRequirements{},
					},
				},
			},
			wantOptions: defaultOptions,
		},
		{
			name:       "complete configuration",
			configFile: completeConfig,
			wantConfiguration: configapi.Configuration{
				TypeMeta: typeMeta,
				Webhook: configapi.ControllerWebhook{
					Port: ptr.To[int32](9443),
					Host: ptr.To("0.0.0.0"),
				},
				Metrics: defaultMetrics,
				Health:  defaultHealth,
				LeaderElection: &componentconfigv1alpha1.LeaderElectionConfiguration{
					LeaderElect:       ptr.To(true),
					ResourceName:      "trainer.kubeflow.org",
					ResourceNamespace: "kubeflow",
					ResourceLock:      "leases",
					LeaseDuration:     metav1.Duration{Duration: 15 * time.Second},
					RenewDeadline:     metav1.Duration{Duration: 10 * time.Second},
					RetryPeriod:       metav1.Duration{Duration: 2 * time.Second},
				},
				Controller: &configapi.ControllerConfigurationSpec{
					GroupKindConcurrency: map[string]int32{
						"TrainJob.trainer.kubeflow.org":        5,
						"TrainingRuntime.trainer.kubeflow.org": 1,
					},
				},
				CertManagement:   defaultCertManagement,
				ClientConnection: defaultClientConnection,
				StatusServer: &configapi.StatusServer{
					Port:  ptr.To[int32](12443),
					QPS:   ptr.To[float32](1),
					Burst: ptr.To[int32](2),
				},
				OptimizationJob: defaultOptimizationJob,
			},
			wantOptions: ctrl.Options{
				HealthProbeBindAddress: ":8081",
				ReadinessEndpointName:  "/readyz",
				LivenessEndpointName:   "/healthz",
				Metrics: metricsserver.Options{
					BindAddress: "0",
				},
				WebhookServer: &webhook.DefaultServer{
					Options: webhook.Options{
						Port: 9443,
						Host: "0.0.0.0",
					},
				},
				LeaderElection:             true,
				LeaderElectionID:           "trainer.kubeflow.org",
				LeaderElectionNamespace:    "kubeflow",
				LeaderElectionResourceLock: "leases",
				LeaseDuration:              ptr.To(15 * time.Second),
				RenewDeadline:              ptr.To(10 * time.Second),
				RetryPeriod:                ptr.To(2 * time.Second),
				Controller: runtimeconfig.Controller{
					GroupKindConcurrency: map[string]int{
						"TrainJob.trainer.kubeflow.org":        5,
						"TrainingRuntime.trainer.kubeflow.org": 1,
					},
				},
			},
		},
		{
			name:       "wrong API version",
			configFile: wrongAPIVersionConfig,
			wantErr:    true,
		},
		{
			name:       "wrong kind",
			configFile: wrongKindConfig,
			wantErr:    true,
		},
		{
			name:       "unknown fields",
			configFile: unknownFieldsConfig,
			wantErr:    true,
		},
		{
			name:       "invalid webhook port",
			configFile: invalidWebhookPortConfig,
			wantErr:    true,
		},
		{
			name:       "negative QPS",
			configFile: negativeQPSConfig,
			wantErr:    true,
		},
	}

	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			options, cfg, err := Load(testScheme, tc.configFile)
			if tc.wantErr {
				if err == nil {
					t.Fatal("Expected error but got none")
				}
				return
			}
			if err != nil {
				t.Fatalf("Unexpected error: %v", err)
			}
			if diff := cmp.Diff(tc.wantConfiguration, cfg); diff != "" {
				t.Errorf("Unexpected config (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.wantOptions, options, ctrlOptsCmpOpts...); diff != "" {
				t.Errorf("Unexpected options (-want +got):\n%s", diff)
			}
		})
	}
}

func TestHealthEndpointPath(t *testing.T) {
	testcases := map[string]struct {
		endpointName string
		want         string
	}{
		"name without leading slash": {
			endpointName: "readyz",
			want:         "/readyz",
		},
		"name with leading slash": {
			endpointName: "/readyz",
			want:         "/readyz",
		},
		"empty name is left to controller-runtime defaulting": {
			endpointName: "",
			want:         "",
		},
	}

	for name, tc := range testcases {
		t.Run(name, func(t *testing.T) {
			if got := healthEndpointPath(tc.endpointName); got != tc.want {
				t.Errorf("healthEndpointPath(%q) = %q, want %q", tc.endpointName, got, tc.want)
			}
		})
	}
}

func TestIsCertManagementEnabled(t *testing.T) {
	testcases := []struct {
		name string
		cfg  configapi.Configuration
		want bool
	}{
		{
			name: "CertManagement is nil",
			cfg:  configapi.Configuration{},
			want: true,
		},
		{
			name: "CertManagement.Enable is nil",
			cfg: configapi.Configuration{
				CertManagement: &configapi.CertManagement{},
			},
			want: true,
		},
		{
			name: "CertManagement.Enable is true",
			cfg: configapi.Configuration{
				CertManagement: &configapi.CertManagement{
					Enable: ptr.To(true),
				},
			},
			want: true,
		},
		{
			name: "CertManagement.Enable is false",
			cfg: configapi.Configuration{
				CertManagement: &configapi.CertManagement{
					Enable: ptr.To(false),
				},
			},
			want: false,
		},
	}

	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			got := IsCertManagementEnabled(&tc.cfg)
			if got != tc.want {
				t.Errorf("IsCertManagementEnabled() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestApplyClientConnection(t *testing.T) {
	testcases := map[string]struct {
		cfg          configapi.Configuration
		initialQPS   float32
		initialBurst int
		wantQPS      float32
		wantBurst    int
	}{
		"nil ClientConnection keeps rest.Config defaults": {
			cfg:          configapi.Configuration{},
			initialQPS:   5,
			initialBurst: 10,
			wantQPS:      5,
			wantBurst:    10,
		},
		"default values override client-go defaults": {
			cfg: configapi.Configuration{
				ClientConnection: &configapi.ClientConnection{
					QPS:   ptr.To[float32](50),
					Burst: ptr.To[int32](100),
				},
			},
			initialQPS:   5,
			initialBurst: 10,
			wantQPS:      50,
			wantBurst:    100,
		},
		"custom values applied": {
			cfg: configapi.Configuration{
				ClientConnection: &configapi.ClientConnection{
					QPS:   ptr.To[float32](200),
					Burst: ptr.To[int32](400),
				},
			},
			wantQPS:   200,
			wantBurst: 400,
		},
		"only QPS set preserves existing burst": {
			cfg: configapi.Configuration{
				ClientConnection: &configapi.ClientConnection{
					QPS: ptr.To[float32](75),
				},
			},
			initialBurst: 10,
			wantQPS:      75,
			wantBurst:    10,
		},
		"only burst set preserves existing QPS": {
			cfg: configapi.Configuration{
				ClientConnection: &configapi.ClientConnection{
					Burst: ptr.To[int32](150),
				},
			},
			initialQPS: 5,
			wantQPS:    5,
			wantBurst:  150,
		},
		"zero QPS is valid and applied": {
			cfg: configapi.Configuration{
				ClientConnection: &configapi.ClientConnection{
					QPS:   ptr.To[float32](0),
					Burst: ptr.To[int32](0),
				},
			},
			initialQPS:   5,
			initialBurst: 10,
			wantQPS:      0,
			wantBurst:    0,
		},
		"empty ClientConnection struct preserves existing values": {
			cfg: configapi.Configuration{
				ClientConnection: &configapi.ClientConnection{},
			},
			initialQPS:   5,
			initialBurst: 10,
			wantQPS:      5,
			wantBurst:    10,
		},
	}

	for name, tc := range testcases {
		t.Run(name, func(t *testing.T) {
			restCfg := &rest.Config{
				QPS:   tc.initialQPS,
				Burst: tc.initialBurst,
			}
			ApplyClientConnection(restCfg, &tc.cfg)
			if restCfg.QPS != tc.wantQPS {
				t.Errorf("QPS = %v, want %v", restCfg.QPS, tc.wantQPS)
			}
			if restCfg.Burst != tc.wantBurst {
				t.Errorf("Burst = %v, want %v", restCfg.Burst, tc.wantBurst)
			}
		})
	}
}

func TestLoadTLS(t *testing.T) {
	testScheme := runtime.NewScheme()
	if err := configapi.AddToScheme(testScheme); err != nil {
		t.Fatal(err)
	}

	tmpDir := t.TempDir()

	writeConfig := func(name, tlsSection string) string {
		path := filepath.Join(tmpDir, name)
		content := `
apiVersion: config.trainer.kubeflow.org/v1alpha1
kind: Configuration
` + tlsSection
		if err := os.WriteFile(path, []byte(content), os.FileMode(0600)); err != nil {
			t.Fatal(err)
		}
		return path
	}

	http2Config := writeConfig("http2.yaml", `
tls:
  nextProtos: ["h2", "http/1.1"]
`)
	minVersionConfig := writeConfig("min-version.yaml", `
tls:
  minVersion: "1.3"
`)
	cipherSuitesConfig := writeConfig("cipher-suites.yaml", `
tls:
  cipherSuites:
    - TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256
    - TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384
`)
	curvePreferencesConfig := writeConfig("curve-preferences.yaml", `
tls:
  curvePreferences: [29, 23]
`)
	unknownConfig := writeConfig("unknown.yaml", `
tls:
  minVersion: "1.3"
  cipherSuites: ["TLS_NOT_A_REAL_SUITE"]
`)
	unknownCurveConfig := writeConfig("unknown-curve.yaml", `
tls:
  curvePreferences: [9999]
`)

	testcases := map[string]struct {
		configFile       string
		wantNextProtos   []string
		wantMinVersion   uint16
		wantCipherSuites []uint16
		wantCurvePrefs   []tls.CurveID
		wantLoadErr      bool
		wantLoadErrText  string
	}{
		"HTTP/2 is disabled by default": {
			configFile:     "",
			wantNextProtos: []string{"http/1.1"},
		},
		"nextProtos enables HTTP/2": {
			configFile:     http2Config,
			wantNextProtos: []string{"h2", "http/1.1"},
		},
		"minVersion is applied and HTTP/2 stays disabled": {
			configFile:     minVersionConfig,
			wantNextProtos: []string{"http/1.1"},
			wantMinVersion: tls.VersionTLS13,
		},
		"cipherSuites are resolved to their IDs": {
			configFile:     cipherSuitesConfig,
			wantNextProtos: []string{"http/1.1"},
			wantCipherSuites: []uint16{
				tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
				tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
			},
		},
		"curvePreferences are resolved to their IDs": {
			configFile:     curvePreferencesConfig,
			wantNextProtos: []string{"http/1.1"},
			wantCurvePrefs: []tls.CurveID{tls.X25519, tls.CurveP256},
		},
		"unrecognized cipher suite fails configuration loading": {
			configFile:      unknownConfig,
			wantLoadErr:     true,
			wantLoadErrText: "tls.cipherSuites[0]",
		},
		"unsupported curve ID fails configuration loading": {
			configFile:      unknownCurveConfig,
			wantLoadErr:     true,
			wantLoadErrText: "tls.curvePreferences",
		},
	}

	for name, tc := range testcases {
		t.Run(name, func(t *testing.T) {
			options, _, err := Load(testScheme, tc.configFile)
			if tc.wantLoadErr {
				if err == nil {
					t.Fatal("Expected load error, got nil")
				}
				if tc.wantLoadErrText != "" && !strings.Contains(err.Error(), tc.wantLoadErrText) {
					t.Errorf("Load() error %q does not contain %q", err, tc.wantLoadErrText)
				}
				return
			}
			if err != nil {
				t.Fatalf("Unexpected error: %v", err)
			}

			// TLS options from the config file are applied to the webhook server.
			// The metrics server receives its TLS config via tlsconfig.Apply inside
			// SetupServer, called after certs are guaranteed present.
			webhookSrv, ok := options.WebhookServer.(*webhook.DefaultServer)
			if !ok {
				t.Fatal("Expected WebhookServer to be a *webhook.DefaultServer")
			}
			if len(webhookSrv.Options.TLSOpts) == 0 {
				t.Fatal("Expected TLSOpts to be set on the webhook server")
			}

			got := &tls.Config{}
			for _, apply := range webhookSrv.Options.TLSOpts {
				apply(got)
			}

			if diff := cmp.Diff(tc.wantNextProtos, got.NextProtos); len(diff) != 0 {
				t.Errorf("Unexpected NextProtos (-want,+got):\n%s", diff)
			}
			if got.MinVersion != tc.wantMinVersion {
				t.Errorf("MinVersion = %v, want %v", got.MinVersion, tc.wantMinVersion)
			}
			if diff := cmp.Diff(tc.wantCipherSuites, got.CipherSuites, cmpopts.EquateEmpty()); len(diff) != 0 {
				t.Errorf("Unexpected CipherSuites (-want,+got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.wantCurvePrefs, got.CurvePreferences, cmpopts.EquateEmpty()); len(diff) != 0 {
				t.Errorf("Unexpected CurvePreferences (-want,+got):\n%s", diff)
			}
		})
	}
}
