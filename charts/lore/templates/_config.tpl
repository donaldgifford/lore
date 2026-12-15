{{/*
lore.hcl, rendered from .Values.lore, .Values.store and the fixed paths
the chart mounts secrets at. examples/lore.hcl is a complete file, and
`lore config validate` checks a rendered one.
*/}}

{{/*
An HCL literal for any value. JSON is valid HCL expression syntax; the
only difference that matters is template interpolation, so "${" and
"%{" are escaped.
*/}}
{{- define "lore.hclValue" -}}
{{- toRawJson . | replace "${" "$${" | replace "%{" "%%{" -}}
{{- end }}

{{/*
Optional attributes: (list <map> (list "valueKey:hcl_name" ...) <indent>).
A key that is absent, null, the empty string or an empty list is
omitted, so the service's own default applies; false and 0 are kept.
*/}}
{{- define "lore.hclAttrs" -}}
{{- $m := index . 0 | default dict -}}
{{- $pad := repeat (int (index . 2)) " " -}}
{{- range $pair := index . 1 -}}
{{- $k := first (splitList ":" $pair) -}}
{{- if hasKey $m $k -}}
{{- $v := get $m $k -}}
{{- if not (or (kindIs "invalid" $v) (and (kindIs "string" $v) (eq $v "")) (and (kindIs "slice" $v) (empty $v))) }}
{{ $pad }}{{ last (splitList ":" $pair) }} = {{ include "lore.hclValue" $v }}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end }}

{{- define "lore.configFile" -}}
{{- $c := .Values.lore -}}
{{- $dir := include "lore.secretsDir" . -}}
# Rendered by the lore chart from its values; see examples/lore.hcl.
{{- range $name, $a := $c.apps }}

app {{ include "lore.hclValue" $name }} {
{{- include "lore.hclAttrs" (list $a (list "appId:app_id" "clientId:client_id" "endpoint:endpoint") 2) }}
  private_key_file    = {{ include "lore.hclValue" (printf "%s/app/%s/private-key.pem" $dir $name) }}
  client_secret_file  = {{ include "lore.hclValue" (printf "%s/app/%s/client-secret" $dir $name) }}
  webhook_secret_file = {{ include "lore.hclValue" (printf "%s/app/%s/webhook-secret" $dir $name) }}
}
{{- end }}
{{- range $owner, $s := $c.scopes }}

scope {{ include "lore.hclValue" $owner }} {
{{- include "lore.hclAttrs" (list $s (list "app:app" "include:include" "exclude:exclude" "archived:archived" "forks:forks") 2) }}
}
{{- end }}
{{- with $c.sync }}

sync {
{{- include "lore.hclAttrs" (list . (list "backfillSince:backfill_since" "commentBodies:comment_bodies" "debounce:debounce" "repairEvery:repair_every" "gracePeriod:grace_period") 2) }}
}
{{- end }}
{{- with $c.visibility }}

visibility {
{{- include "lore.hclAttrs" (list . (list "maxAge:max_age") 2) }}
}
{{- end }}

store {
  migrator_dsn_file = {{ include "lore.hclValue" (printf "%s/store/migrator-dsn" $dir) }}
  writer_dsn_file   = {{ include "lore.hclValue" (printf "%s/store/writer-dsn" $dir) }}
  api_dsn_file      = {{ include "lore.hclValue" (printf "%s/store/api-dsn" $dir) }}
}
{{- with $c.retention }}

retention {
{{- include "lore.hclAttrs" (list . (list "deliveries:deliveries" "eventPayloads:event_payloads") 2) }}
}
{{- end }}

admins {
  logins = {{ include "lore.hclValue" ($c.admins.logins | default list) }}
}
{{- with $c.signin }}

signin {
{{- include "lore.hclAttrs" (list . (list "app:app" "logins:logins" "orgs:orgs" "sessionTTL:session_ttl") 2) }}
}
{{- end }}

tokens {
{{- $t := $c.tokens }}
{{- if $t.keySecret.name }}
  key_file = {{ include "lore.hclValue" (printf "%s/tokens/key" $dir) }}
{{- else }}
  transit {
    address    = {{ include "lore.hclValue" $t.transit.address }}
{{- include "lore.hclAttrs" (list $t.transit (list "mount:mount") 4) }}
    key        = {{ include "lore.hclValue" $t.transit.key }}
{{- if $t.transit.kubernetes.enabled }}
    kubernetes {
{{- include "lore.hclAttrs" (list $t.transit.kubernetes (list "mount:mount") 6) }}
      role     = {{ include "lore.hclValue" $t.transit.kubernetes.role }}
      jwt_file = {{ include "lore.hclValue" (printf "%s/token" (include "lore.openbaoJWTDir" $)) }}
    }
{{- else }}
    token_file = {{ include "lore.hclValue" (ternary (printf "%s/openbao/token" $dir) $t.transit.tokenFile (ne $t.transit.tokenSecret.name "")) }}
{{- end }}
{{- if $t.transit.caSecret.name }}
    ca_file    = {{ include "lore.hclValue" (printf "%s/openbao-ca/ca.crt" $dir) }}
{{- end }}
  }
{{- end }}
}

actions {
  enabled = {{ include "lore.hclValue" $c.actions.enabled }}
{{- if not (kindIs "invalid" $c.actions.reviewFooter) }}
  review_footer = {{ include "lore.hclValue" $c.actions.reviewFooter }}
{{- end }}
}
{{- if include "lore.search.enabled" . }}

search {
  url             = {{ include "lore.hclValue" (include "lore.search.url" .) }}
  search_key_file = {{ include "lore.hclValue" (printf "%s/search/search-key" $dir) }}
  index_key_file  = {{ include "lore.hclValue" (printf "%s/search/index-key" $dir) }}
}
{{- end }}
{{ end }}
