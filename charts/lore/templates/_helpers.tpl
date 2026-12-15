{{/*
Expand the name of the chart.
*/}}
{{- define "lore.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
We truncate at 63 chars because some Kubernetes name fields are limited to this
(by the DNS naming spec). If release name contains chart name it will be used
as a full name.
*/}}
{{- define "lore.fullname" -}}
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

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "lore.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels.
*/}}
{{- define "lore.labels" -}}
helm.sh/chart: {{ include "lore.chart" . }}
{{ include "lore.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: {{ include "lore.name" . }}
{{- end }}

{{/*
Selector labels.
*/}}
{{- define "lore.selectorLabels" -}}
app.kubernetes.io/name: {{ include "lore.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Create the name of the service account to use.
*/}}
{{/*
The api role's ServiceAccount: its own, so OpenBao can tell it from the
other roles (lore.tokens.transit.kubernetes). Without serviceAccount.create
it is serviceAccount.api.name, or the shared one.
*/}}
{{- define "lore.apiServiceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (printf "%s-api" (include "lore.fullname" .)) .Values.serviceAccount.api.name }}
{{- else }}
{{- default (include "lore.serviceAccountName" .) .Values.serviceAccount.api.name }}
{{- end }}
{{- end }}

{{- define "lore.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "lore.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
Create the name of the secret the deployment consumes via envFrom.
*/}}
{{- define "lore.secretName" -}}
{{- if .Values.secrets.create }}
{{- include "lore.fullname" . }}
{{- else }}
{{- required "secrets.existingSecret is required when secrets.create is false" .Values.secrets.existingSecret }}
{{- end }}
{{- end }}

{{/*
Create the name of the ConfigMap the deployment consumes via envFrom.
*/}}
{{- define "lore.configMapName" -}}
{{- .Values.configMap.existingConfigMap | default (include "lore.fullname" .) -}}
{{- end }}

{{/*
Reserved env-var names — keys that the chart already manages on the
Deployment container env list. `extraEnv`, `configMap.data`, and
`secrets.stringData` may not redeclare any of these: the chart-emitted
entry would shadow the operator's attempt (explicit `env` beats
`envFrom`) and produce confusing behavior at runtime.

Returns a space-separated string for has-element style checks.
*/}}
{{- define "lore.reservedEnvVars" -}}
LISTEN_ADDR METRICS_ADDR LOG_LEVEL POD_NAME LORE_CONFIG TEMPORAL_ADDRESS TEMPORAL_NAMESPACE TEMPORAL_TASK_QUEUE TEMPORAL_BUILD_ID TEMPORAL_TLS_DISABLED TEMPORAL_TLS_CERT_PATH TEMPORAL_TLS_KEY_PATH TEMPORAL_TLS_CA_PATH TEMPORAL_TLS_SERVER_NAME TEMPORAL_OIDC_TOKEN_URL TEMPORAL_OIDC_CLIENT_ID TEMPORAL_OIDC_CLIENT_SECRET_PATH TEMPORAL_OIDC_SCOPES TEMPORAL_OIDC_AUDIENCE WORKER_ACTIVITY_CONCURRENCY
{{- if .Values.tracing.endpoint }} OTEL_EXPORTER_OTLP_ENDPOINT OTEL_TRACES_SAMPLER OTEL_TRACES_SAMPLER_ARG{{ end }}
{{- end }}

{{/*
The OTEL_* environment of the three roles and the UI, from tracing.*. It
is empty while tracing.endpoint is, so the chart renders as it did
before tracing existed, and those names are only reserved once it is
set.
*/}}
{{- define "lore.tracingEnv" -}}
{{- with .Values.tracing }}
{{- if .endpoint }}
- name: OTEL_EXPORTER_OTLP_ENDPOINT
  value: {{ .endpoint | quote }}
- name: OTEL_TRACES_SAMPLER
  value: {{ .sampler | default "parentbased_always_on" | quote }}
{{- with .samplerArg }}
- name: OTEL_TRACES_SAMPLER_ARG
  value: {{ . | quote }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Validates that no operator-supplied env source collides with the
chart-managed env vars. Calls `fail` with a clear list of offenders so
the helm-render step exits with a useful error instead of silently
shadowing the chart's own env entries.

Renders empty on success; failure aborts the entire template render.
*/}}
{{- define "lore.validateEnvCollisions" -}}
{{- $reserved := splitList " " (trim (include "lore.reservedEnvVars" .)) -}}
{{- $offenders := list -}}
{{- range .Values.extraEnv -}}
{{- if has .name $reserved -}}
{{- $offenders = append $offenders (printf "extraEnv[%s]" .name) -}}
{{- end -}}
{{- end -}}
{{- range $role := list "api" "ingest" "worker" -}}
{{- range (index $.Values $role).extraEnv -}}
{{- if has .name $reserved -}}
{{- $offenders = append $offenders (printf "%s.extraEnv[%s]" $role .name) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- range $k, $_ := .Values.configMap.data -}}
{{- if has $k $reserved -}}
{{- $offenders = append $offenders (printf "configMap.data[%s]" $k) -}}
{{- end -}}
{{- end -}}
{{- range $k, $_ := .Values.secrets.stringData -}}
{{- if has $k $reserved -}}
{{- $offenders = append $offenders (printf "secrets.stringData[%s]" $k) -}}
{{- end -}}
{{- end -}}
{{- if $offenders -}}
{{- fail (printf "chart-managed env vars are shadowed: %s (reserved: %s)" (join ", " $offenders) (join " " $reserved)) -}}
{{- end -}}
{{- end }}

{{/*
Fail render when a values file still sets a knob removed in a chart
upgrade. JSON Schema accepts unknown keys (there is no
additionalProperties: false on this chart), so without a guard a stale
values file renders happily and the operator silently loses the
behaviour they think they configured.

The chart was one Deployment before it was reshaped for the service's
roles; its per-Deployment knobs moved under each role.

Renders empty on success; failure aborts the entire template render.
*/}}
{{- define "lore.validateRemovedValues" -}}
{{- range $knob := list "replicaCount" "resources" "service" -}}
{{- if hasKey $.Values $knob -}}
{{- fail (printf "%s was removed when the chart was reshaped into one Deployment per role: set api.%s, ingest.%s, worker.%s or ui.%s instead. Delete the value." $knob $knob $knob $knob $knob) -}}
{{- end -}}
{{- end -}}
{{- end }}

{{/*
A role's names, labels and selector: (list <root> <role>). The roles
are api, ingest, worker, ui and migrate; each selects on its component
so no Service or Deployment takes another's pods.
*/}}
{{- define "lore.role.fullname" -}}
{{- printf "%s-%s" (include "lore.fullname" (index . 0) | trunc 54 | trimSuffix "-") (index . 1) -}}
{{- end }}

{{- define "lore.role.selectorLabels" -}}
{{ include "lore.selectorLabels" (index . 0) }}
app.kubernetes.io/component: {{ index . 1 }}
{{- end }}

{{- define "lore.role.labels" -}}
{{ include "lore.labels" (index . 0) }}
app.kubernetes.io/component: {{ index . 1 }}
{{- end }}

{{/*
The tag images are published under for this chart: the appVersion
without its leading v. The release train sets appVersion to the git tag
(v0.1.0) and tags the images by semver (0.1.0).
*/}}
{{- define "lore.defaultTag" -}}
{{- .Chart.AppVersion | trimPrefix "v" -}}
{{- end }}

{{/*
The image of the api, ingest and worker roles and the migrate hook:
image.tag, else the chart's own version.
*/}}
{{- define "lore.image" -}}
{{- printf "%s:%s" .Values.image.repository (.Values.image.tag | default (include "lore.defaultTag" .)) -}}
{{- end }}

{{/*
Where secrets are mounted. lore.hcl names files under it.
*/}}
{{- define "lore.secretsDir" -}}
/etc/lore/secrets
{{- end }}

{{/*
What a role reads of each App's Secret: "<key of lore.apps.*.keys>:<file>".
The api role exchanges sign-in codes, ingest verifies webhooks, the
worker mints installation tokens. Empty for a role that reads none.
*/}}
{{- define "lore.role.appFile" -}}
{{- get (dict "api" "clientSecret:client-secret" "ingest" "webhookSecret:webhook-secret" "worker" "privateKey:private-key.pem") . -}}
{{- end }}

{{/*
Which database role a role connects as: "<key of store.keys>:<file>".
*/}}
{{- define "lore.role.dsnFile" -}}
{{- get (dict "api" "api:api-dsn" "ingest" "writer:writer-dsn" "worker" "writer:writer-dsn" "migrate" "migrator:migrator-dsn") . -}}
{{- end }}

{{/*
The secret volumes of a role: (list <root> <role>). Each volume holds
the one key the role reads, so a role's pod cannot read another's
secret.
*/}}
{{/*
Where the api role's projected ServiceAccount token for OpenBao is
mounted: the default jwt_file of lore.hcl's kubernetes block.
*/}}
{{- define "lore.openbaoJWTDir" -}}/var/run/secrets/openbao/serviceaccount{{- end }}

{{- define "lore.role.secretVolumes" -}}
{{- $ := index . 0 -}}
{{- $role := index . 1 -}}
{{- $dsn := splitList ":" (include "lore.role.dsnFile" $role) -}}
- name: store-dsn
  secret:
    secretName: {{ $.Values.store.existingSecret }}
    defaultMode: 0440
    items:
      - key: {{ get $.Values.store.keys (first $dsn) }}
        path: {{ last $dsn }}
{{- with include "lore.role.appFile" $role }}
{{- $app := splitList ":" . }}
{{- $i := 0 }}
{{- range $name, $a := $.Values.lore.apps }}
- name: app-{{ $i }}
  secret:
    secretName: {{ $a.existingSecret }}
    defaultMode: 0440
    items:
      - key: {{ get ($a.keys | default dict) (first $app) | default (last $app) }}
        path: {{ last $app }}
{{- $i = add1 $i }}
{{- end }}
{{- end }}
{{- if eq $role "api" }}
{{- $t := $.Values.lore.tokens }}
{{- if $t.keySecret.name }}
- name: tokens-key
  secret:
    secretName: {{ $t.keySecret.name }}
    defaultMode: 0440
    items:
      - key: {{ $t.keySecret.key }}
        path: key
{{- end }}
{{- if $t.transit.tokenSecret.name }}
- name: openbao-token
  secret:
    secretName: {{ $t.transit.tokenSecret.name }}
    defaultMode: 0440
    items:
      - key: {{ $t.transit.tokenSecret.key }}
        path: token
{{- end }}
{{- if $t.transit.kubernetes.enabled }}
- name: openbao-serviceaccount
  projected:
    defaultMode: 0440
    sources:
      - serviceAccountToken:
          audience: {{ $t.transit.kubernetes.audience }}
          expirationSeconds: {{ int $t.transit.kubernetes.expirationSeconds }}
          path: token
{{- end }}
{{- if $t.transit.caSecret.name }}
- name: openbao-ca
  secret:
    secretName: {{ $t.transit.caSecret.name }}
    defaultMode: 0440
    items:
      - key: {{ $t.transit.caSecret.key }}
        path: ca.crt
{{- end }}
{{- end }}
{{- with include "lore.role.searchKey" $role }}
{{- if include "lore.search.enabled" $ }}
- name: search-key
  secret:
    secretName: {{ $.Values.search.existingSecret }}
    defaultMode: 0440
    items:
      - key: {{ include "lore.search.key" (list $ .) }}
        path: {{ . }}-key
{{- end }}
{{- end }}
{{- if ne $role "migrate" }}
{{- $tls := $.Values.temporal.tls }}
{{- if $tls.existingSecret }}
- name: temporal-tls
  secret:
    secretName: {{ $tls.existingSecret }}
    defaultMode: 0440
{{- else if $tls.caSecret }}
- name: temporal-ca
  secret:
    secretName: {{ $tls.caSecret }}
    defaultMode: 0440
    items:
      - key: ca.crt
        path: ca.crt
{{- end }}
{{- with $.Values.temporal.oidc }}
{{- if .existingSecret }}
- name: temporal-oidc
  secret:
    secretName: {{ .existingSecret }}
    defaultMode: 0440
    items:
      - key: {{ .secretKey }}
        path: client-secret
{{- end }}
{{- end }}
{{- end }}
{{- end }}

{{/*
The mounts for lore.role.secretVolumes: (list <root> <role>).
*/}}
{{- define "lore.role.secretMounts" -}}
{{- $ := index . 0 -}}
{{- $role := index . 1 -}}
{{- $dir := include "lore.secretsDir" $ -}}
- name: store-dsn
  mountPath: {{ $dir }}/store
  readOnly: true
{{- if include "lore.role.appFile" $role }}
{{- $i := 0 }}
{{- range $name, $a := $.Values.lore.apps }}
- name: app-{{ $i }}
  mountPath: {{ $dir }}/app/{{ $name }}
  readOnly: true
{{- $i = add1 $i }}
{{- end }}
{{- end }}
{{- if eq $role "api" }}
{{- $t := $.Values.lore.tokens }}
{{- if $t.keySecret.name }}
- name: tokens-key
  mountPath: {{ $dir }}/tokens
  readOnly: true
{{- end }}
{{- if $t.transit.tokenSecret.name }}
- name: openbao-token
  mountPath: {{ $dir }}/openbao
  readOnly: true
{{- end }}
{{- if $t.transit.kubernetes.enabled }}
- name: openbao-serviceaccount
  mountPath: {{ include "lore.openbaoJWTDir" $ }}
  readOnly: true
{{- end }}
{{- if $t.transit.caSecret.name }}
- name: openbao-ca
  mountPath: {{ $dir }}/openbao-ca
  readOnly: true
{{- end }}
{{- end }}
{{- if and (include "lore.role.searchKey" $role) (include "lore.search.enabled" $) }}
- name: search-key
  mountPath: {{ $dir }}/search
  readOnly: true
{{- end }}
{{- if ne $role "migrate" }}
{{- if $.Values.temporal.tls.existingSecret }}
- name: temporal-tls
  mountPath: /etc/lore/temporal-tls
  readOnly: true
{{- else if $.Values.temporal.tls.caSecret }}
- name: temporal-ca
  mountPath: /etc/lore/temporal-ca
  readOnly: true
{{- end }}
{{- if $.Values.temporal.oidc.existingSecret }}
- name: temporal-oidc
  mountPath: /etc/lore/temporal-oidc
  readOnly: true
{{- end }}
{{- end }}
{{- end }}

{{/*
The TEMPORAL_* environment of the api, ingest and worker roles.
*/}}
{{- define "lore.temporalEnv" -}}
{{- $t := .Values.temporal -}}
- name: TEMPORAL_ADDRESS
  value: {{ $t.address | quote }}
- name: TEMPORAL_NAMESPACE
  value: {{ $t.namespace | quote }}
{{- with $t.taskQueue }}
- name: TEMPORAL_TASK_QUEUE
  value: {{ . | quote }}
{{- end }}
{{- if $t.tls.disabled }}
- name: TEMPORAL_TLS_DISABLED
  value: "true"
{{- end }}
{{- if $t.tls.existingSecret }}
- name: TEMPORAL_TLS_CERT_PATH
  value: /etc/lore/temporal-tls/tls.crt
- name: TEMPORAL_TLS_KEY_PATH
  value: /etc/lore/temporal-tls/tls.key
- name: TEMPORAL_TLS_CA_PATH
  value: /etc/lore/temporal-tls/ca.crt
{{- else if $t.tls.caSecret }}
- name: TEMPORAL_TLS_CA_PATH
  value: /etc/lore/temporal-ca/ca.crt
{{- end }}
{{- with $t.tls.serverName }}
- name: TEMPORAL_TLS_SERVER_NAME
  value: {{ . | quote }}
{{- end }}
{{- if $t.oidc.tokenURL }}
- name: TEMPORAL_OIDC_TOKEN_URL
  value: {{ $t.oidc.tokenURL | quote }}
- name: TEMPORAL_OIDC_CLIENT_ID
  value: {{ $t.oidc.clientId | quote }}
- name: TEMPORAL_OIDC_CLIENT_SECRET_PATH
  value: /etc/lore/temporal-oidc/client-secret
{{- with $t.oidc.scopes }}
- name: TEMPORAL_OIDC_SCOPES
  value: {{ join " " . | quote }}
{{- end }}
{{- with $t.oidc.audience }}
- name: TEMPORAL_OIDC_AUDIENCE
  value: {{ . | quote }}
{{- end }}
{{- end }}
{{- end }}

{{/*
The annotations that make the migrate Job, and its copy of lore.hcl, a
hook: (list <root> <weight>). helm runs it before an install and before
an upgrade, Argo CD as a PreSync hook; either way the roles roll only
after it has succeeded, and the last run is kept until the next for its
logs.
*/}}
{{- define "lore.migrate.hook" -}}
{{- $ := index . 0 -}}
{{- if eq $.Values.store.migrate.hook "argocd" -}}
argocd.argoproj.io/hook: PreSync
argocd.argoproj.io/hook-delete-policy: BeforeHookCreation
argocd.argoproj.io/sync-wave: {{ index . 1 | quote }}
{{- else -}}
helm.sh/hook: pre-install,pre-upgrade
helm.sh/hook-weight: {{ index . 1 | quote }}
helm.sh/hook-delete-policy: before-hook-creation
{{- end -}}
{{- end }}

{{/*
The client id the UI sends people to GitHub with: ui.githubClientId,
else the clientId of lore.signin.app, else of the only app.
*/}}
{{- define "lore.ui.clientId" -}}
{{- $apps := .Values.lore.apps | default dict -}}
{{- $named := (.Values.lore.signin | default dict).app -}}
{{- if .Values.ui.githubClientId -}}
{{- .Values.ui.githubClientId -}}
{{- else if and $named (hasKey $apps $named) -}}
{{- (get $apps $named).clientId -}}
{{- else if eq (len $apps) 1 -}}
{{- range $apps }}{{ .clientId }}{{ end -}}
{{- end -}}
{{- end }}

{{/*
Fail the render for values the service would refuse to start with, or
that would start it without what it needs: a missing Secret name is a
pod stuck in ContainerCreating, and a missing App is a crash loop.
*/}}
{{- define "lore.validate" -}}
{{- $c := .Values.lore -}}
{{- $apps := $c.apps | default dict -}}
{{- if not $apps -}}
{{- fail "lore.apps needs at least one GitHub App: lore.apps.<name>.appId, .clientId and .existingSecret" -}}
{{- end -}}
{{- range $name, $a := $apps -}}
{{- if not $a.appId -}}
{{- fail (printf "lore.apps.%s.appId is required" $name) -}}
{{- end -}}
{{- if not $a.existingSecret -}}
{{- fail (printf "lore.apps.%s.existingSecret is required: the Secret with the App's private key, client secret and webhook secret" $name) -}}
{{- end -}}
{{- end -}}
{{- range $owner, $s := $c.scopes -}}
{{- if not (hasKey $apps ($s.app | default "")) -}}
{{- fail (printf "lore.scopes.%s.app names %q, which is not in lore.apps" $owner ($s.app | default "")) -}}
{{- end -}}
{{- end -}}
{{- if not .Values.store.existingSecret -}}
{{- fail "store.existingSecret is required: the Secret with the migrator, writer and api DSNs" -}}
{{- end -}}
{{- if not (has .Values.store.migrate.hook (list "helm" "argocd")) -}}
{{- fail (printf "store.migrate.hook is %q: it is helm or argocd" .Values.store.migrate.hook) -}}
{{- end -}}
{{- if not .Values.temporal.address -}}
{{- fail "temporal.address is required: the Temporal frontend, host:port" -}}
{{- end -}}
{{- with .Values.temporal.oidc -}}
{{- if and .tokenURL (not (and .clientId .existingSecret)) -}}
{{- fail "temporal.oidc.tokenURL needs temporal.oidc.clientId and temporal.oidc.existingSecret" -}}
{{- end -}}
{{- end -}}
{{- $t := $c.tokens -}}
{{- if and $t.transit.address $t.keySecret.name -}}
{{- fail "lore.tokens.transit.address and lore.tokens.keySecret.name are both set: tokens are sealed by one or the other" -}}
{{- end -}}
{{- if not (or $t.transit.address $t.keySecret.name) -}}
{{- fail "lore.tokens is required by the api role: set lore.tokens.transit (OpenBao), or lore.tokens.keySecret in a local cluster" -}}
{{- end -}}
{{- if $t.transit.address -}}
{{- if not $t.transit.key -}}
{{- fail "lore.tokens.transit.key is required: the transit key that seals tokens" -}}
{{- end -}}
{{- $k := $t.transit.kubernetes -}}
{{- if and $k.enabled (or $t.transit.tokenSecret.name $t.transit.tokenFile) -}}
{{- fail "lore.tokens.transit.kubernetes.enabled and a token (tokenSecret.name or tokenFile) are both set: the api role logs in, or reads a token, not both" -}}
{{- end -}}
{{- if and $k.enabled (not $k.role) -}}
{{- fail "lore.tokens.transit.kubernetes.role is required: the OpenBao role the api role logs in as" -}}
{{- end -}}
{{- if not (or $k.enabled $t.transit.tokenSecret.name $t.transit.tokenFile) -}}
{{- fail "lore.tokens.transit needs kubernetes.enabled, tokenSecret.name or tokenFile: how the api role gets its OpenBao token" -}}
{{- end -}}
{{- end -}}
{{- $s := .Values.search -}}
{{- if not (has $s.mode (list "disabled" "bundled" "external")) -}}
{{- fail (printf "search.mode is %q: it is disabled, bundled or external" $s.mode) -}}
{{- end -}}
{{- if and (include "lore.search.enabled" .) (not $s.existingSecret) -}}
{{- fail "search.existingSecret is required unless search.mode is disabled: the Secret with the Meilisearch keys" -}}
{{- end -}}
{{- if and (eq $s.mode "external") (not $s.url) -}}
{{- fail "search.url is required with search.mode external: Meilisearch's base URL" -}}
{{- end -}}
{{- if and (eq $s.mode "bundled") (not (regexMatch "^v?[0-9]+\\.[0-9]+" $s.bundled.image.tag)) -}}
{{- fail (printf "search.bundled.image.tag is %q: the volume is named after its minor version, so it starts with one (v1.60.1)" $s.bundled.image.tag) -}}
{{- end -}}
{{- range $role := list "ingest" "ui" -}}
{{- $r := index $.Values $role -}}
{{- if and $r.ingress.enabled (not $r.ingress.hosts) -}}
{{- fail (printf "%s.ingress.enabled needs %s.ingress.hosts" $role $role) -}}
{{- end -}}
{{- if and $r.httpRoute.enabled (not $r.httpRoute.parentRefs) -}}
{{- fail (printf "%s.httpRoute.enabled needs %s.httpRoute.parentRefs: the Gateway to attach to" $role $role) -}}
{{- end -}}
{{- end -}}
{{- if .Values.ui.enabled -}}
{{- if not .Values.ui.publicURL -}}
{{- fail "ui.publicURL is required with ui.enabled: the origin browsers use" -}}
{{- end -}}
{{- if not .Values.ui.existingSecret -}}
{{- fail "ui.existingSecret is required with ui.enabled: the Secret with the cookie-sealing keys" -}}
{{- end -}}
{{- if not (include "lore.ui.clientId" .) -}}
{{- fail "ui.githubClientId is required: no clientId could be taken from lore.signin.app or from a single app" -}}
{{- end -}}
{{- end -}}
{{- end }}

{{/*
Where GitHub delivers webhooks: the one path of the ingest role that is
routed from outside. internal/ingest serves it.
*/}}
{{- define "lore.ingest.path" -}}
/webhooks/github
{{- end }}

{{/*
Search (Meilisearch). The bundled one is named like a role, component
meilisearch.
*/}}
{{- define "lore.search.enabled" -}}
{{- if ne .Values.search.mode "disabled" }}true{{ end -}}
{{- end }}

{{- define "lore.search.bundled" -}}
{{- if eq .Values.search.mode "bundled" }}true{{ end -}}
{{- end }}

{{- define "lore.search.fullname" -}}
{{- include "lore.role.fullname" (list . "meilisearch") -}}
{{- end }}

{{/*
Meilisearch's URL: the bundled Service, or search.url.
*/}}
{{- define "lore.search.url" -}}
{{- if include "lore.search.bundled" . -}}
{{- printf "http://%s:7700" (include "lore.search.fullname" .) -}}
{{- else -}}
{{- .Values.search.url | trimSuffix "/" -}}
{{- end -}}
{{- end }}

{{/*
The Secret key a role's search key is read from: (list <root> <search|index>).
Bundled, both default to the master key (IMPL-0002 question 9).
*/}}
{{- define "lore.search.key" -}}
{{- $ := index . 0 -}}
{{- $which := index . 1 -}}
{{- $k := $.Values.search.keys -}}
{{- get $k $which | default (ternary $k.master (printf "%s-key" $which) (eq $.Values.search.mode "bundled")) -}}
{{- end }}

{{/*
The bundled index's volume claim, named after Meilisearch's minor
version: a new minor starts on an empty volume and lore rebuilds the
index, so there is no upgrade step to fail (IMPL-0002 question 8).
*/}}
{{- define "lore.search.claim" -}}
{{- $minor := regexFind "^v?[0-9]+\\.[0-9]+" .Values.search.bundled.image.tag | trimPrefix "v" | replace "." "-" -}}
{{- printf "%s-v%s" (include "lore.search.fullname" .) $minor -}}
{{- end }}

{{/*
Which search key a role reads: index for the worker, search for api.
*/}}
{{- define "lore.role.searchKey" -}}
{{- get (dict "api" "search" "worker" "index") . -}}
{{- end }}
