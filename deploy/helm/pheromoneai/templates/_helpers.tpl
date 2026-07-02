{{/*
Common labels for every pheromoneai resource. app=pheromoneai + component=<binary>
so Loki/Prometheus can slice by process; the chart name + release let Helm
distinguish installs.
*/}}
{{- define "pheromoneai.labels" -}}
app.kubernetes.io/name: {{ include "pheromoneai.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: pheromoneai
app: pheromoneai
{{- end -}}

{{/*
Pod-level labels add the component label (admin/gateway/worker/cronjob) used by
Promtail/Loki for log slicing and by Service selectors.
*/}}
{{- define "pheromoneai.podLabels" -}}
{{ include "pheromoneai.labels" . }}
{{- end -}}

{{/*
chart label (version of the chart, not the app).
*/}}
{{- define "pheromoneai.chartLabel" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end -}}

{{- define "pheromoneai.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "pheromoneai.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := include "pheromoneai.name" . -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
Resolve a binary's image: per-binary repository/tag override, else global.
This is the core of the independent-release-cadence support (design.md
"独立发布节奏支持"): admin can pin a rc tag while gateway/worker keep stable.
*/}}
{{- define "pheromoneai.image" -}}
{{- $global := .root.Values.image -}}
{{- $repo := .binary.image.repository | default $global.repository -}}
{{- $tag := .binary.image.tag | default $global.tag -}}
{{- printf "%s:%s" $repo $tag -}}
{{- end -}}

{{/*
Shared securityContext for every pheromoneai Pod (distroless nonroot baseline).
*/}}
{{- define "pheromoneai.podSecurityContext" -}}
runAsNonRoot: {{ .Values.securityContext.runAsNonRoot }}
runAsUser: {{ .Values.securityContext.runAsUser }}
runAsGroup: {{ .Values.securityContext.runAsGroup }}
fsGroup: {{ .Values.securityContext.fsGroup }}
{{- end -}}

{{- define "pheromoneai.containerSecurityContext" -}}
allowPrivilegeEscalation: {{ .Values.containerSecurityContext.allowPrivilegeEscalation }}
readOnlyRootFilesystem: {{ .Values.containerSecurityContext.readOnlyRootFilesystem }}
capabilities:
  drop:
{{- range .Values.containerSecurityContext.capabilities.drop }}
    - {{ . }}
{{- end }}
seccompProfile:
  type: {{ .Values.containerSecurityContext.seccompProfile.type }}
{{- end -}}

{{/*
ServiceAccount name: per-binary override, else a derived default.
*/}}
{{- define "pheromoneai.serviceAccountName" -}}
{{- if .binary.serviceAccount.name -}}
{{- .binary.serviceAccount.name -}}
{{- else -}}
{{- printf "%s-%s" (include "pheromoneai.fullname" .root) .component -}}
{{- end -}}
{{- end -}}

{{/*
Common env vars shared by all four binaries: config path + secrets. The
configmap.yaml renders config.yaml; secrets are env-injected per the
PHEROMONEAI_* convention (see configs/default.yaml).
*/}}
{{- define "pheromoneai.commonEnv" -}}
- name: PHEROMONEAI_APP_COMPONENT
  value: {{ .component }}
- name: PHEROMONEAI_APP_NAME
  value: pheromoneai
- name: PHEROMONEAI_APP_ENV
  value: {{ .root.Values.appEnv | default "prod" }}
- name: PHEROMONEAI_CONFIG
  value: /etc/pheromoneai/config.yaml
# Secrets (shared across binaries; the binary reads only the ones it needs).
- name: PHEROMONEAI_JWT_SECRET
  valueFrom:
    secretKeyRef:
      name: {{ include "pheromoneai.fullname" .root }}-secret
      key: jwt_secret
- name: PHEROMONEAI_CRYPTO_ENCRYPTION_KEY
  valueFrom:
    secretKeyRef:
      name: {{ include "pheromoneai.fullname" .root }}-secret
      key: model_encryption_key
- name: PHEROMONEAI_DATABASE_PASSWORD
  valueFrom:
    secretKeyRef:
      name: {{ include "pheromoneai.fullname" .root }}-secret
      key: database_password
- name: PHEROMONEAI_REDIS_PASSWORD
  valueFrom:
    secretKeyRef:
      name: {{ include "pheromoneai.fullname" .root }}-secret
      key: redis_password
- name: PHEROMONEAI_OBJECT_STORE_ACCESS_KEY
  valueFrom:
    secretKeyRef:
      name: {{ include "pheromoneai.fullname" .root }}-secret
      key: object_store_access_key
- name: PHEROMONEAI_OBJECT_STORE_SECRET_KEY
  valueFrom:
    secretKeyRef:
      name: {{ include "pheromoneai.fullname" .root }}-secret
      key: object_store_secret_key
{{- end -}}

{{/*
Resolve the Postgres host: bundled chart service or external.
*/}}
{{- define "pheromoneai.postgresHost" -}}
{{- if .Values.postgresql.enabled -}}
{{- printf "%s-postgresql" (include "pheromoneai.fullname" .) -}}
{{- else -}}
{{- required "externalPostgres.host required when postgresql.enabled=false" .Values.externalPostgres.host -}}
{{- end -}}
{{- end -}}

{{/*
Resolve the Redis URL: bundled chart service or external.
*/}}
{{- define "pheromoneai.redisURL" -}}
{{- if .Values.redis.enabled -}}
{{- printf "redis://:%s@%s-redis-master:6379/0" .Values.secrets.redis_password (include "pheromoneai.fullname" .) -}}
{{- else -}}
{{- required "externalRedis.url required when redis.enabled=false" .Values.externalRedis.url -}}
{{- end -}}
{{- end -}}

{{/*
Resolve the object store endpoint: bundled MinIO or external.
*/}}
{{- define "pheromoneai.objectStoreEndpoint" -}}
{{- if .Values.minio.enabled -}}
{{- printf "%s-minio:9000" (include "pheromoneai.fullname" .) -}}
{{- else -}}
{{- required "externalObjectStore.endpoint required when minio.enabled=false" .Values.externalObjectStore.endpoint -}}
{{- end -}}
{{- end -}}
