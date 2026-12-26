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
{{- $annotations = merge $annotations . -}}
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
Port of a bind address such as ":8081" or "0.0.0.0:8081", or the given default when the
address has no port between 1 and 65535 (for example "0", which disables the server).
Usage: include "trainer.manager.portFromAddress" (list <address> <default>)
*/}}
{{- define "trainer.manager.portFromAddress" -}}
{{- $port := regexFind "[0-9]+$" (index . 0 | default "" | toString) -}}
{{- if and $port (gt (atoi $port) 0) (le (atoi $port) 65535) -}}
{{- atoi $port -}}
{{- else -}}
{{- index . 1 -}}
{{- end -}}
{{- end -}}

{{/*
Ports the manager serves on, taken from the same values that configure the controller.
*/}}
{{- define "trainer.manager.healthPort" -}}
{{- include "trainer.manager.portFromAddress" (list .Values.manager.config.health.healthProbeBindAddress 8081) -}}
{{- end -}}

{{- define "trainer.manager.metricsPort" -}}
{{- include "trainer.manager.portFromAddress" (list .Values.manager.config.metrics.bindAddress 8443) -}}
{{- end -}}

{{- define "trainer.manager.webhookPort" -}}
{{- .Values.manager.config.webhook.port | default 9443 -}}
{{- end -}}

{{- define "trainer.manager.statusServerPort" -}}
{{- .Values.manager.config.statusServer.port | default 10443 -}}
{{- end -}}
