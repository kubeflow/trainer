{{- /*
Copyright The Kubeflow Authors.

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
Name of the resources used by the built-in runtimes installer.
*/}}
{{- define "trainer.runtimes.installer.name" -}}
{{ include "trainer.fullname" . }}-runtimes-installer
{{- end -}}

{{/*
Image of the built-in runtimes installer and cleanup Jobs.
*/}}
{{- define "trainer.runtimes.installer.image" -}}
{{- with .Values.runtimes.installer.image -}}
"{{ .registry }}/{{ .repository }}:{{ .tag }}"
{{- end -}}
{{- end -}}

{{/*
Name of the ConfigMap that holds the built-in runtimes. It includes the
revision, so a ConfigMap is never changed in place: an installer Pod from an
earlier revision (for example one still running while an upgrade is retried)
keeps reading the manifests that match its own prune selector.
*/}}
{{- define "trainer.runtimes.installer.configMapName" -}}
{{ include "trainer.runtimes.installer.name" . }}-{{ include "trainer.runtimes.revision" . }}
{{- end -}}

{{/*
Labels for the built-in runtimes installer resources.
*/}}
{{- define "trainer.runtimes.installer.labels" -}}
{{ include "trainer.labels" . }}
app.kubernetes.io/part-of: kubeflow
app.kubernetes.io/component: runtimes-installer
{{- end -}}

{{/*
Returns "true" if at least one built-in runtime is enabled. Used to gate the
installer resources (ConfigMap, RBAC and Job) so that a minimal control-plane
install does not create unused objects.
NOTE: disabling every runtime removes the installer, so the last built-in
runtimes are not removed automatically. Delete them manually if required.
*/}}
{{- define "trainer.runtimes.enabled" -}}
{{- or .Values.runtimes.defaultEnabled
       .Values.runtimes.torchDistributed.enabled
       .Values.runtimes.deepspeedDistributed.enabled
       .Values.runtimes.mlxDistributed.enabled
       .Values.runtimes.jaxDistributed.enabled
       .Values.runtimes.xgboostDistributed.enabled
       .Values.runtimes.torchtuneDistributed.llama3_2_1B.enabled
       .Values.runtimes.torchtuneDistributed.llama3_2_3B.enabled
       .Values.runtimes.torchtuneDistributed.qwen2_5_1_5B.enabled
       .Values.dataCache.runtimes.torchDistributedWithCache.enabled -}}
{{- end -}}

{{/*
Placeholder for the runtimes revision label value. It is replaced with the
real revision in "trainer.runtimes.manifests", after the revision has been
computed from the manifests that still contain the placeholder, so that the
revision never depends on itself.
*/}}
{{- define "trainer.runtimes.installer.revisionPlaceholder" -}}
__TRAINER_RUNTIMES_REVISION__
{{- end -}}

{{/*
The revision label line, for the revision given as context. Only this exact
line is substituted, so values that happen to contain the placeholder (image
tags, custom labels) are left as they are.
*/}}
{{- define "trainer.runtimes.installer.revisionLabel" -}}
trainer.kubeflow.org/runtimes-revision: {{ . | quote }}
{{- end -}}

{{/*
Labels added to every built-in runtime. The installer Job applies the runtimes
and then deletes the ones it manages (managed-by label) whose revision differs
from the current one, i.e. the runtimes that are no longer enabled.
*/}}
{{- define "trainer.runtimes.installer.runtimeLabels" -}}
trainer.kubeflow.org/managed-by: runtimes-installer
{{ include "trainer.runtimes.installer.revisionLabel" (include "trainer.runtimes.installer.revisionPlaceholder" .) }}
{{- end -}}

{{/*
Revision of the set of enabled built-in runtimes: a hash of their rendered
manifests. It changes when a runtime is enabled, disabled or changed, and stays
the same for identical values, including with `helm template`, where
.Release.Revision is always 1.
*/}}
{{- define "trainer.runtimes.revision" -}}
{{- include "trainer.runtimes.manifests.template" . | sha256sum | trunc 16 -}}
{{- end -}}

{{/*
Every enabled built-in runtime with the revision label set. The result is
embedded into the installer ConfigMap and applied by the installer Job.
*/}}
{{- define "trainer.runtimes.manifests" -}}
{{- $placeholder := include "trainer.runtimes.installer.revisionLabel" (include "trainer.runtimes.installer.revisionPlaceholder" .) -}}
{{- $revision := include "trainer.runtimes.installer.revisionLabel" (include "trainer.runtimes.revision" .) -}}
{{- include "trainer.runtimes.manifests.template" . | replace $placeholder $revision -}}
{{- end -}}

{{/*
Concatenates every enabled built-in runtime (sourced from files/runtimes/*.yaml)
into a multi-document YAML stream. Each file is rendered with `tpl` so that the
runtime image overrides resolve. The revision label still holds the placeholder;
use "trainer.runtimes.manifests" for the final manifests.
*/}}
{{- define "trainer.runtimes.manifests.template" -}}
{{- if and .Values.dataCache.runtimes.torchDistributedWithCache.enabled (not .Values.dataCache.enabled) }}
{{- fail "dataCache.runtimes.torchDistributedWithCache.enabled requires dataCache.enabled to be true" }}
{{- end }}
{{- if or .Values.runtimes.torchDistributed.enabled .Values.runtimes.defaultEnabled }}
---
{{ tpl (.Files.Get "files/runtimes/torch-distributed.yaml") . }}
{{- end }}
{{- if or .Values.runtimes.deepspeedDistributed.enabled .Values.runtimes.defaultEnabled }}
---
{{ tpl (.Files.Get "files/runtimes/deepspeed-distributed.yaml") . }}
{{- end }}
{{- if or .Values.runtimes.mlxDistributed.enabled .Values.runtimes.defaultEnabled }}
---
{{ tpl (.Files.Get "files/runtimes/mlx-distributed.yaml") . }}
{{- end }}
{{- if or .Values.runtimes.jaxDistributed.enabled .Values.runtimes.defaultEnabled }}
---
{{ tpl (.Files.Get "files/runtimes/jax-distributed.yaml") . }}
{{- end }}
{{- if or .Values.runtimes.xgboostDistributed.enabled .Values.runtimes.defaultEnabled }}
---
{{ tpl (.Files.Get "files/runtimes/xgboost-distributed.yaml") . }}
{{- end }}
{{- if or .Values.runtimes.torchtuneDistributed.llama3_2_1B.enabled .Values.runtimes.defaultEnabled }}
---
{{ tpl (.Files.Get "files/runtimes/torchtune-llama3.2-1b.yaml") . }}
{{- end }}
{{- if or .Values.runtimes.torchtuneDistributed.llama3_2_3B.enabled .Values.runtimes.defaultEnabled }}
---
{{ tpl (.Files.Get "files/runtimes/torchtune-llama3.2-3b.yaml") . }}
{{- end }}
{{- if or .Values.runtimes.torchtuneDistributed.qwen2_5_1_5B.enabled .Values.runtimes.defaultEnabled }}
---
{{ tpl (.Files.Get "files/runtimes/torchtune-qwen2.5-1.5b.yaml") . }}
{{- end }}
{{- if and .Values.dataCache.enabled .Values.dataCache.runtimes.torchDistributedWithCache.enabled }}
---
{{ tpl (.Files.Get "files/runtimes/torch-distributed-with-cache.yaml") . }}
{{- end }}
{{- end -}}
