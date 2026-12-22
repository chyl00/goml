{{/* 模板辅助函数 */}}

{{/* 全名 */}}
{{- define "mini-compute-platform.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/* 全名（含 release 前缀）*/}}
{{- define "mini-compute-platform.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{/* Chart 标签 */}}
{{- define "mini-compute-platform.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version -}}
{{- end -}}

{{/* 通用标签 */}}
{{- define "mini-compute-platform.labels" -}}
helm.sh/chart: {{ include "mini-compute-platform.chart" . }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{/* Server 选择器标签 */}}
{{- define "mini-compute-platform.server.selectorLabels" -}}
app.kubernetes.io/name: {{ include "mini-compute-platform.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}
