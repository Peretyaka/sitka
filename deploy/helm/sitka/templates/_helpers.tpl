{{- define "sitka.name" -}}
{{- if contains "sitka" .Release.Name }}{{ .Release.Name | trunc 40 | trimSuffix "-" }}{{ else }}{{ printf "%s-sitka" (.Release.Name | trunc 34 | trimSuffix "-") }}{{ end }}
{{- end }}

{{/* list ROOT COMPONENT */}}
{{- define "sitka.selector" -}}
app.kubernetes.io/name: sitka
app.kubernetes.io/instance: {{ (index . 0).Release.Name }}
app.kubernetes.io/component: {{ index . 1 }}
{{- end }}

{{- define "sitka.labels" -}}
{{ include "sitka.selector" . }}
app.kubernetes.io/version: {{ (index . 0).Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ (index . 0).Release.Service }}
helm.sh/chart: {{ printf "%s-%s" (index . 0).Chart.Name (index . 0).Chart.Version }}
{{- end }}

{{- define "sitka.meta" -}}
name: {{ include "sitka.name" (index . 0) }}-{{ index . 1 }}
labels: {{- include "sitka.labels" . | nindent 2 }}
{{- end }}

{{/* list ROOT IMAGE */}}
{{- define "sitka.image" -}}
{{- $ := index . 0 -}}
{{ required "image.registry is required: push the images to your registry first" $.Values.image.registry | trimSuffix "/" }}/{{ index . 1 }}:{{ $.Values.image.tag | default $.Chart.AppVersion }}
{{- end }}

{{- define "sitka.publicUrl" -}}
{{ required "publicUrl is required, for example https://vpn.example.com" .Values.publicUrl | trimSuffix "/" }}
{{- end }}
{{- define "sitka.publicHost" -}}
{{ (urlParse (include "sitka.publicUrl" .)).host | splitList ":" | first }}
{{- end }}

{{- define "sitka.secret" -}}
{{ .Values.secrets.existingSecret | default (include "sitka.name" .) }}
{{- end }}

{{/* list ROOT ENV KEY */}}
{{- define "sitka.secretEnv" -}}
- name: {{ index . 1 }}
  valueFrom: {secretKeyRef: {name: {{ include "sitka.secret" (index . 0) }}, key: {{ index . 2 }}}}
{{- end }}

{{/* list ROOT ROLE: DATABASE_URL from a password in the environment */}}
{{- define "sitka.databaseEnv" -}}
{{- $ := index . 0 -}}{{- $role := index . 1 -}}
{{- $db := $.Values.database.external -}}
{{- $user := ternary (ternary "sitka" $db.owner $.Values.database.bundled) (printf "sitka_%s" $role) (eq $role "owner") -}}
{{ include "sitka.secretEnv" (list $ "DB_PASSWORD" (ternary "db-password" (printf "%s-db-password" $role) (eq $role "owner"))) }}
- name: DATABASE_URL
{{- if $.Values.database.bundled }}
  value: postgres://{{ $user }}:$(DB_PASSWORD)@{{ include "sitka.name" $ }}-db/sitka
{{- else }}
  value: postgres://{{ $user | urlquery }}:$(DB_PASSWORD)@{{ required "database.external.host is required" $db.host }}:{{ $db.port }}/{{ $db.name }}?sslmode={{ $db.sslmode }}
{{- if $db.caSecret }}
- {name: NODE_EXTRA_CA_CERTS, value: /etc/sitka-db/ca.crt}
{{- end }}
{{- end }}
{{- end }}

{{- define "sitka.databaseMounts" -}}
{{- if and (not .Values.database.bundled) .Values.database.external.caSecret }}
- {name: db-ca, mountPath: /etc/sitka-db, readOnly: true}
{{- end }}
{{- end }}
{{- define "sitka.databaseVolumes" -}}
{{- if and (not .Values.database.bundled) .Values.database.external.caSecret }}
- {name: db-ca, secret: {secretName: {{ .Values.database.external.caSecret }}}}
{{- end }}
{{- end }}

{{/* Service links would add variables such as RELAY_PORT. */}}
{{- define "sitka.pod" -}}
enableServiceLinks: false
automountServiceAccountToken: false
{{- with .Values.image.pullSecrets }}
imagePullSecrets: {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .Values.tolerations }}
tolerations: {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .Values.affinity }}
affinity: {{- toYaml . | nindent 2 }}
{{- end }}
{{- end }}

{{- define "sitka.user" -}}
{runAsNonRoot: true, runAsUser: {{ . }}, runAsGroup: {{ . }}, fsGroup: {{ . }}, seccompProfile: {type: RuntimeDefault}}
{{- end }}
{{- define "sitka.locked" -}}
{allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: [ALL]}}
{{- end }}
