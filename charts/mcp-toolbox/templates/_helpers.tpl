{{/*
Expand the name of the chart.
*/}}
{{- define "mcp-toolbox.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name, truncated to 63 characters.
*/}}
{{- define "mcp-toolbox.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{- define "mcp-toolbox.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "mcp-toolbox.labels" -}}
helm.sh/chart: {{ include "mcp-toolbox.chart" . }}
{{ include "mcp-toolbox.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{- define "mcp-toolbox.selectorLabels" -}}
app.kubernetes.io/name: {{ include "mcp-toolbox.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{- define "mcp-toolbox.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "mcp-toolbox.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
Name of the Secret holding tools.yaml, or empty when using prebuilt tools only.
*/}}
{{- define "mcp-toolbox.configSecretName" -}}
{{- if .Values.config.existingSecret }}
{{- .Values.config.existingSecret }}
{{- else if .Values.config.toolsYaml }}
{{- printf "%s-config" (include "mcp-toolbox.fullname" .) }}
{{- end }}
{{- end }}

{{/*
Fail early on an invalid tool configuration.
*/}}
{{- define "mcp-toolbox.validateConfig" -}}
{{- if and .Values.config.toolsYaml .Values.config.existingSecret }}
{{- fail "mcp-toolbox: config.toolsYaml and config.existingSecret are mutually exclusive" }}
{{- end }}
{{- /* Toolbox accepts only one of these. The chart passes --config itself when it mounts a Secret. */}}
{{- $configFlags := list }}
{{- range list "config" "configs" "config-folder" "tools-file" "tools-files" "tools-folder" }}
{{- if not (kindIs "invalid" (index $.Values.flags .)) }}
{{- $configFlags = append $configFlags . }}
{{- end }}
{{- end }}
{{- if and $configFlags (or .Values.config.toolsYaml .Values.config.existingSecret) }}
{{- fail (printf "mcp-toolbox: flags.%s cannot be combined with config.toolsYaml or config.existingSecret, which already pass --config" (first $configFlags)) }}
{{- end }}
{{- if not (or .Values.config.toolsYaml .Values.config.existingSecret $configFlags (index .Values.flags "prebuilt")) }}
{{- fail "mcp-toolbox: set config.toolsYaml, config.existingSecret, or flags.prebuilt" }}
{{- end }}
{{- end }}

{{/*
Render .Values.flags as Toolbox command-line arguments, in sorted order.
A null value omits the flag, a list repeats it, and everything else is passed
as --<name>=<value>.
*/}}
{{- define "mcp-toolbox.flagArgs" -}}
{{- range $name := keys .Values.flags | sortAlpha }}
{{- $val := index $.Values.flags $name }}
{{- if kindIs "slice" $val }}
{{- range $val }}
- {{ printf "--%s=%s" $name (include "mcp-toolbox.flagValue" .) | quote }}
{{- end }}
{{- else if not (kindIs "invalid" $val) }}
- {{ printf "--%s=%s" $name (include "mcp-toolbox.flagValue" $val) | quote }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Format one flag value. Values files parse numbers as floats, so whole numbers
are printed as integers (5000, not 5e+03).
*/}}
{{- define "mcp-toolbox.flagValue" -}}
{{- if and (kindIs "float64" .) (eq . (float64 (int64 .))) }}
{{- int64 . }}
{{- else }}
{{- . }}
{{- end }}
{{- end }}
