{{- /*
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
*/ -}}

{{/*
Create the name of the manager.
*/}}
{{- define "trainer.manager.name" -}}
{{ include "trainer.fullname" . }}-controller-manager
{{- end -}}

{{/*
Common labels for the manager.
*/}}
{{- define "trainer.manager.labels" -}}
{{ include "trainer.labels" . }}
app.kubernetes.io/part-of: kubeflow
app.kubernetes.io/component: manager
{{- with .Values.manager.labels }}
{{- toYaml . | nindent 0 }}
{{- end }}
{{- end -}}

{{/*
Selector labels for the manager.
*/}}
{{- define "trainer.manager.selectorLabels" -}}
{{ include "trainer.selectorLabels" . }}
app.kubernetes.io/part-of: kubeflow
app.kubernetes.io/component: manager
{{- with .Values.manager.selectorLabels }}
{{- toYaml . | nindent 0 }}
{{- end }}
{{- end -}}

{{/*
Pod annotations for the manager.
*/}}
{{- define "trainer.manager.podAnnotations" -}}
{{- $annotations := dict -}}
{{- with .Values.manager.podAnnotations }}
{{- $annotations = merge $annotations (omit . "checksum/config") -}}
{{- end -}}
{{- if $annotations }}
{{- toYaml $annotations | nindent 0 }}
{{- end }}
{{- end -}}

{{/*
Create the name of the manager deployment.
*/}}
{{- define "trainer.manager.deployment.name" -}}
{{ include "trainer.manager.name" . }}
{{- end -}}

{{- define "trainer.manager.service.name" -}}
{{ include "trainer.manager.name" . }}
{{- end -}}

{{/*
Create the name of the manager configmap.
*/}}
{{- define "trainer.manager.configmap.name" -}}
{{ include "trainer.fullname" . }}-config
{{- end -}}

{{/*
Render the manager ConfigMap so both configmap.yaml and the Deployment's
checksum/config annotation use the exact same rendered manifest.
*/}}
{{- define "trainer.manager.configmap" -}}
{{- if and .Values.manager.config.metrics.auth.enabled (not .Values.manager.config.metrics.secureServing) }}
{{- fail "manager.config.metrics.auth.enabled requires manager.config.metrics.secureServing to be true" }}
{{- end }}
apiVersion: v1
kind: ConfigMap
metadata:
  name: {{ include "trainer.manager.configmap.name" . }}
  namespace: {{ .Release.Namespace }}
  labels:
    {{- include "trainer.manager.labels" . | nindent 4 }}
data:
  controller_manager_config.yaml: |
    apiVersion: config.trainer.kubeflow.org/v1alpha1
    kind: Configuration
    # Health configuration
    health:
      healthProbeBindAddress: {{ .Values.manager.config.health.healthProbeBindAddress | default ":8081" | quote }}
      readinessEndpointName: {{ .Values.manager.config.health.readinessEndpointName | default "readyz" }}
      livenessEndpointName: {{ .Values.manager.config.health.livenessEndpointName | default "healthz" }}

    # Metrics configuration
    metrics:
      bindAddress: {{ .Values.manager.config.metrics.bindAddress | default ":8443" | quote }}
      secureServing: {{ .Values.manager.config.metrics.secureServing }}
      auth:
        enabled: {{ .Values.manager.config.metrics.auth.enabled }}

    # Webhook configuration
    webhook:
      port: {{ .Values.manager.config.webhook.port | default 9443 }}
      host: {{ .Values.manager.config.webhook.host | default "\"\"" }}

    # Leader election configuration
    leaderElection:
      leaderElect: {{ .Values.manager.config.leaderElection.leaderElect }}
      resourceName: {{ .Values.manager.config.leaderElection.resourceName | default "trainer.kubeflow.org" }}
      resourceNamespace: {{ .Values.manager.config.leaderElection.resourceNamespace | default "\"\"" }}
      leaseDuration: {{ .Values.manager.config.leaderElection.leaseDuration | default "15s" }}
      renewDeadline: {{ .Values.manager.config.leaderElection.renewDeadline | default "10s" }}
      retryPeriod: {{ .Values.manager.config.leaderElection.retryPeriod | default "2s" }}

    # Controller configuration
    controller:
      groupKindConcurrency:
        TrainJob.trainer.kubeflow.org: {{ .Values.manager.config.controller.groupKindConcurrency.trainJob | default 5 }}
        TrainingRuntime.trainer.kubeflow.org: {{ .Values.manager.config.controller.groupKindConcurrency.trainingRuntime | default 1 }}
        ClusterTrainingRuntime.trainer.kubeflow.org: {{ .Values.manager.config.controller.groupKindConcurrency.clusterTrainingRuntime | default 1 }}

    # Certificate management configuration
    certManagement:
      enable: {{ .Values.manager.config.certManagement.enable }}
      serviceName: {{ if .Values.manager.config.certManagement.serviceName }}{{ .Values.manager.config.certManagement.serviceName }}{{ else }}{{ include "trainer.webhook.service.name" . }}{{ end }}
      secretName: {{ if .Values.manager.config.certManagement.secretName }}{{ .Values.manager.config.certManagement.secretName }}{{ else }}{{ include "trainer.webhook.secret.name" . }}{{ end }}

    # Client connection configuration
    clientConnection:
      qps: {{ .Values.manager.config.clientConnection.qps }}
      burst: {{ .Values.manager.config.clientConnection.burst }}

    statusServer:
      port: {{ .Values.manager.config.statusServer.port }}
      qps: {{ .Values.manager.config.statusServer.qps }}
      burst: {{ .Values.manager.config.statusServer.burst }}

    {{ with .Values.manager.config.featureGates }}
    # Feature gates
    featureGates: {{ toYaml . | nindent 6 }}
    {{ end }}
{{- end -}}
