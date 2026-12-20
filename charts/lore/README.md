# lore

![Version: 0.0.0-dev](https://img.shields.io/badge/Version-0.0.0--dev-informational?style=flat-square) ![Type: application](https://img.shields.io/badge/Type-application-informational?style=flat-square) ![AppVersion: 0.0.0-dev](https://img.shields.io/badge/AppVersion-0.0.0--dev-informational?style=flat-square)

One review and history surface across GitHub orgs

## What it installs

One Deployment per role of the service, all from one image, plus the UI:

| Workload | Does | Reads |
| --- | --- | --- |
| `<release>-api` | The HTTP API the UI calls | The App's client secret, the `api` DSN, what seals people's tokens |
| `<release>-ingest` | Receives GitHub's webhooks at `/webhooks/github` | The App's webhook secret, the `writer` DSN |
| `<release>-worker` | The Temporal worker | The App's private key, the `writer` DSN |
| `<release>-ui` | The BFF and the SPA it serves | The cookie-sealing keys |
| `<release>-migrate` | A hook Job: `lore migrate`, before the roles roll | The `migrator` DSN |

Postgres, Temporal and OpenBao are not installed by this chart.

## Installing

The chart is published as an OCI artifact to GHCR alongside the two
images, all at one version:

```sh
helm install lore oci://ghcr.io/donaldgifford/charts/lore -f values.yaml
```

It does not render without values: a release needs a GitHub App, the
store's Secret, Temporal's address, what seals tokens, and the UI's
origin and keys. `tests/values/minimal.yaml` is the least of it:

```sh
helm template lore charts/lore -f charts/lore/tests/values/minimal.yaml
```

## Configuration

`lore.hcl` is rendered from the `lore` values into a ConfigMap and
mounted at `/etc/lore/lore.hcl` in every role; the keys follow the
file's blocks, and a key left out keeps the service's default. A change
to it rolls the Deployments.

Secrets are never values. Each is a key of a Secret that already exists
(`lore.apps.<name>.existingSecret`, `store.existingSecret`,
`lore.tokens.transit.tokenSecret`, `ui.existingSecret`), mounted as a
file under `/etc/lore/secrets` into the roles that read it and no
other: the worker is the only pod holding the App's private key.
`extraObjects` renders manifests with the release, for an
`ExternalSecret` that makes those Secrets.

| Secret | Keys |
| --- | --- |
| `lore.apps.<name>.existingSecret` | `private-key.pem`, `client-secret`, `webhook-secret` (or `lore.apps.<name>.keys`) |
| `store.existingSecret` | `migrator-dsn`, `writer-dsn`, `api-dsn` (or `store.keys`) |
| `lore.tokens.transit.tokenSecret.name` | `token`: the api role's OpenBao token |
| `ui.existingSecret` | `session-keys`: comma-separated, newest first, 32 bytes or more each |

The rest of the container environment:

- The chart manages `LISTEN_ADDR`, `METRICS_ADDR`, `LOG_LEVEL`,
  `POD_NAME`, `LORE_CONFIG` and the `TEMPORAL_*` variables (from the
  `config` and `temporal` values).
- `configMap.data` and `secrets.stringData` are projected into a
  chart-managed ConfigMap/Secret and injected into the three service
  roles via `envFrom`.
- `extraEnv` appends raw env entries, for every service role or for one
  (`api.extraEnv`). Collisions with the chart-managed names fail the
  render.

The store's schema is applied by a hook Job before the roles roll:
`pre-install,pre-upgrade` under Helm, `PreSync` with
`store.migrate.hook: argocd`.

## Ways in

Nothing is reachable from outside the cluster by default: every Service
is a ClusterIP. There are two ways in to turn on, each as an Ingress or
a Gateway API HTTPRoute:

- `ui.ingress` / `ui.httpRoute`: the UI, for people. The BFF serves the
  SPA, sign-in and `/api`, which it proxies to the api role.
- `ingest.ingress` / `ingest.httpRoute`: the webhook endpoint, for
  GitHub. Only `/webhooks/github` is routed.

The api and worker roles have neither in any configuration.
`networkPolicy.enabled` holds the cluster to the same shape: the api
role then answers the UI's pods only and the worker nobody, and
`networkPolicy.ingressFrom` limits the two ways in to the ingress
controller.

## Monitoring

All off by default. The first two need the Prometheus Operator's CRDs.

- `serviceMonitor.enabled` scrapes the metrics port of the three service
  roles.
- `prometheusRule.enabled` adds alerts: two generic ones, and lore's own
  on the metrics its roles serve.
- `dashboards.enabled` adds a ConfigMap with a Grafana dashboard of the
  same metrics, labelled for Grafana's dashboard sidecar.

| Alert | Fires when | Override key |
| --- | --- | --- |
| `LoreWebhookSignatureFailures` | Deliveries arrive whose signature does not check | `webhookUnverified` |
| `LoreWebhooksNotStored` | The store refuses deliveries | `webhookFailed` |
| `LoreWebhookDelayHigh` | 95% of deliveries are applied more than 60s after GitHub's event | `webhookDelay` |
| `LoreSyncLagHigh` | 95% of live syncs commit more than 120s after their oldest hint | `syncLag` |
| `LoreOutboxBacklog` | More than 100 outbox rows wait for Temporal | `outboxBacklog` |
| `LoreRateLimitBudgetLow` | An installation has under 10% of a rate limit left | `budgetLow` |

Each takes `enabled`, `for`, `severity` and `threshold` under
`prometheusRule.alerts.<key>`. The budget metrics carry Temporal's own
`namespace` label; with a ServiceMonitor's default `honorLabels: false`
Prometheus keeps the pod's namespace, which is what the alerts and the
dashboard select on.

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| affinity | object | `{}` | Affinity rules |
| api.extraEnv | list | `[]` | Environment variables for the api role only |
| api.extraVolumeMounts | list | `[]` | Volume mounts for the api role only |
| api.extraVolumes | list | `[]` | Volumes for the api role only |
| api.replicaCount | int | `1` | Replicas of the api role |
| api.resources | object | `{"limits":{"memory":"256Mi"},"requests":{"cpu":"100m","memory":"128Mi"}}` | Resources of the api container |
| api.service.port | int | `80` | Service port. The UI's BFF is the only caller. |
| api.service.type | string | `"ClusterIP"` | Service type |
| command | list | `[]` | Replaces the entrypoint and the role argument of the api, ingest and worker containers. For stand-in images in chart tests. |
| config.logLevel | string | `"info"` | Log level (published as LOG_LEVEL) |
| config.metricsPort | int | `9090` | Metrics port of each role's container (published as METRICS_ADDR) |
| config.port | int | `8080` | HTTP port of each role's container (published as LISTEN_ADDR) |
| configMap.data | object | `{}` | Key/value pairs projected into a chart-managed ConfigMap and injected into the api, ingest and worker containers via envFrom. Keys must not collide with the chart-managed env vars: the render fails on collisions. |
| configMap.existingConfigMap | string | `""` | Use an existing ConfigMap for envFrom instead of rendering one |
| dashboards.annotations | object | `{}` | Annotations, for a sidecar that reads the folder from one |
| dashboards.enabled | bool | `false` | Create a ConfigMap holding lore's Grafana dashboard, for a Grafana whose sidecar loads dashboards by label |
| dashboards.grafanaOperator.allowCrossNamespaceImport | bool | `false` | Let a Grafana in another namespace take the dashboard |
| dashboards.grafanaOperator.enabled | bool | `false` | Render a GrafanaDashboard (grafana.integreatly.org/v1beta1) |
| dashboards.grafanaOperator.folder | string | `""` | Grafana folder to put the dashboard in. Empty: the operator's default |
| dashboards.grafanaOperator.instanceSelector | object | `{}` | Label selector of the Grafana instances that take the dashboard, e.g. `{matchLabels: {dashboards: grafana}}`. Required when enabled |
| dashboards.labels | object | `{"grafana_dashboard":"1"}` | Labels the sidecar selects on |
| extraEnv | list | `[]` | Additional environment variables for the api, ingest and worker containers (must not collide with the chart-managed env vars: the render fails) |
| extraObjects | list | `[]` | Extra manifests rendered with the release, each a template string or an object: an ExternalSecret for the Secrets named above, say |
| extraVolumeMounts | list | `[]` | Additional volume mounts for the api, ingest and worker containers |
| extraVolumes | list | `[]` | Additional volumes for the api, ingest and worker pods |
| fullnameOverride | string | `""` | Override the full release name |
| image.pullPolicy | string | `"IfNotPresent"` | Image pull policy |
| image.repository | string | `"ghcr.io/donaldgifford/lore"` | Image of the api, ingest and worker roles and the migrate hook |
| image.tag | string | `""` | Overrides the image tag (default: appVersion) |
| imagePullSecrets | list | `[]` | Image pull secrets |
| ingest.extraEnv | list | `[]` | Environment variables for the ingest role only |
| ingest.extraVolumeMounts | list | `[]` | Volume mounts for the ingest role only |
| ingest.extraVolumes | list | `[]` | Volumes for the ingest role only |
| ingest.httpRoute.annotations | object | `{}` | HTTPRoute annotations |
| ingest.httpRoute.enabled | bool | `false` | Expose the webhook endpoint with a Gateway API HTTPRoute instead |
| ingest.httpRoute.hostnames | list | `[]` | Hostnames the route answers for |
| ingest.httpRoute.parentRefs | list | `[]` | The Gateways the route attaches to |
| ingest.ingress.annotations | object | `{}` | Ingress annotations |
| ingest.ingress.className | string | `""` | Ingress class |
| ingest.ingress.enabled | bool | `false` | Expose the webhook endpoint with an Ingress |
| ingest.ingress.hosts | list | `[]` | Hosts, each `host: name`. Only `/webhooks/github` is routed: not health, not metrics. |
| ingest.ingress.tls | list | `[]` | TLS blocks, as in the Ingress spec |
| ingest.replicaCount | int | `1` | Replicas of the ingest role |
| ingest.resources | object | `{"limits":{"memory":"128Mi"},"requests":{"cpu":"50m","memory":"64Mi"}}` | Resources of the ingest container |
| ingest.service.port | int | `80` | Service port |
| ingest.service.type | string | `"ClusterIP"` | Service type |
| livenessProbe.httpGet.path | string | `"/healthz"` |  |
| livenessProbe.httpGet.port | string | `"http"` |  |
| livenessProbe.initialDelaySeconds | int | `5` |  |
| livenessProbe.periodSeconds | int | `15` |  |
| lore.actions.enabled | bool | `true` | false makes lore read only: nothing is written to GitHub |
| lore.actions.reviewFooter | string | the service's own ("Reviewed in lore") | The last line of a review sent through lore; "" adds none. `{owner}`, `{repo}` and `{number}` are the reviewed pull request's, e.g. `"[lore](https://lore.example.com/t/{owner}/{repo}/{number})"` |
| lore.admins.logins | list | `[]` | GitHub logins that administer lore and may always sign in |
| lore.apps | object | `{}` | GitHub Apps by name. Each takes `appId`, `clientId`, `endpoint` (GitHub Enterprise Server), `existingSecret` (the Secret with the App's private key, client secret and webhook secret) and `keys` (`privateKey`, `clientSecret`, `webhookSecret`: the Secret's key names, by default `private-key.pem`, `client-secret` and `webhook-secret`). At least one is required. |
| lore.retention | object | `{}` | The retention block: `deliveries`, `eventPayloads` |
| lore.scopes | object | `{}` | Accounts to ingest, by owner. Each takes `app`, `include`, `exclude`, `archived` and `forks`. |
| lore.signin | object | `{}` | The signin block: `app`, `logins`, `orgs`, `sessionTTL` |
| lore.sync | object | `{}` | The sync block: `backfillSince`, `commentBodies`, `debounce`, `repairEvery`, `gracePeriod` |
| lore.tokens.keySecret.key | string | `"key"` | Its key |
| lore.tokens.keySecret.name | string | `""` | A Secret holding a 32-byte key that seals tokens in place of OpenBao. For local clusters and tests only. |
| lore.tokens.transit.address | string | `""` | OpenBao's address. Setting it seals people's tokens with OpenBao transit. |
| lore.tokens.transit.caSecret.key | string | `"ca.crt"` | Its key |
| lore.tokens.transit.caSecret.name | string | `""` | A Secret holding the CA bundle OpenBao's certificate is checked against |
| lore.tokens.transit.key | string | `""` | The transit key |
| lore.tokens.transit.kubernetes.audience | string | `"openbao"` | The audience of the projected token: the one the OpenBao role is bound to |
| lore.tokens.transit.kubernetes.enabled | bool | `false` | Log in through OpenBao's Kubernetes auth method |
| lore.tokens.transit.kubernetes.expirationSeconds | int | `3600` | How long a projected token lives; the kubelet replaces it before then |
| lore.tokens.transit.kubernetes.mount | string | `""` | The auth method's mount (default `kubernetes`) |
| lore.tokens.transit.kubernetes.role | string | `""` | The OpenBao role to log in as. Required when enabled |
| lore.tokens.transit.mount | string | `""` | The transit mount (default `transit`) |
| lore.tokens.transit.tokenFile | string | `""` | Where the api role reads its OpenBao token, when `tokenSecret` is not used: a file something else puts there (see `api.extraVolumes`) |
| lore.tokens.transit.tokenSecret.key | string | `"token"` | Its key |
| lore.tokens.transit.tokenSecret.name | string | `""` | A Secret holding the OpenBao token, mounted into the api role |
| lore.visibility | object | `{}` | The visibility block: `maxAge` |
| nameOverride | string | `""` | Override the chart name |
| networkPolicy.enabled | bool | `false` | Create NetworkPolicies that hold the release to its two ways in: the UI and the webhook endpoint. The api role then takes requests from the UI's pods only, and the worker none. A bundled Meilisearch takes requests from the api role, the worker and `metricsFrom` only. Needs a CNI that enforces NetworkPolicy. |
| networkPolicy.ingest | object | `{}` | The webhook endpoint's own peers: set `ingressFrom` here to replace the shared list for ingest alone (GitHub's hook ranges, say) |
| networkPolicy.ingressFrom | list | `[]` | Peers that may reach the UI and the webhook endpoint (the ingress controller's pods, as NetworkPolicy `from` entries). Empty allows any source. |
| networkPolicy.metricsFrom | list | `[]` | Peers that may scrape the metrics ports (Prometheus). Empty allows any source. |
| networkPolicy.ui | object | `{}` | The UI's own peers: set `ingressFrom` here to replace the shared list for the UI alone (an empty list allows any source) |
| nodeSelector | object | `{}` | Node selector |
| podAnnotations | object | `{}` | Pod annotations |
| podLabels | object | `{}` | Pod labels |
| podSecurityContext | object | `{"fsGroup":65532,"runAsNonRoot":true,"seccompProfile":{"type":"RuntimeDefault"}}` | Pod security context. The group lets the nonroot user read the mounted secret files. |
| prometheusRule.alerts | object | `{}` | Per-alert overrides, each accepting `enabled`, `for`, `severity` and `threshold`: `replicasUnavailable`, `containerRestarting`, `webhookUnverified`, `webhookFailed`, `webhookDelay` (seconds), `syncLag` (seconds), `outboxBacklog` (rows), `budgetLow` (the fraction of the rate limit left), `tokenRefreshFailed` and `visibilityRefreshFailed` (failures a second), `indexLag` (seconds), `indexFailed` (failed IndexBatch writes a second) and `indexUnexpected` (differences the index check found unqueued, a day). |
| prometheusRule.enabled | bool | `false` | Create a PrometheusRule: two generic alerts (DeploymentReplicasUnavailable, ContainerRestarting) and lore's own, on the metrics its roles serve |
| prometheusRule.labels | object | `{}` | Additional labels (e.g., to match Prometheus operator `ruleSelector`). |
| readinessProbe.httpGet.path | string | `"/readyz"` |  |
| readinessProbe.httpGet.port | string | `"http"` |  |
| readinessProbe.initialDelaySeconds | int | `5` |  |
| readinessProbe.periodSeconds | int | `10` |  |
| revisionHistoryLimit | int | `3` | Number of old ReplicaSets each Deployment keeps for rollback |
| search.bundled.image.pullPolicy | string | `"IfNotPresent"` | Pull policy |
| search.bundled.image.repository | string | `"getmeili/meilisearch"` | The bundled Meilisearch's image |
| search.bundled.image.tag | string | `"v1.60.1"` | Its tag. The volume is named after its minor version, so a new minor starts on an empty index, which lore rebuilds. renovate: datasource=docker depName=getmeili/meilisearch |
| search.bundled.maxIndexingMemory | string | `"512 MiB"` | MEILI_MAX_INDEXING_MEMORY. Meilisearch otherwise takes two thirds of the node's memory, not of its own limit, and is killed for it. Keep it well under `resources.limits.memory`. |
| search.bundled.maxIndexingThreads | int | `2` | MEILI_MAX_INDEXING_THREADS. Meilisearch otherwise takes half the node's cores, not its own CPU share. |
| search.bundled.persistence.size | string | `"10Gi"` | Size of the index's volume claim |
| search.bundled.persistence.storageClassName | string | `""` | Its StorageClass; empty takes the cluster's default |
| search.bundled.resources | object | `{"limits":{"memory":"1Gi"},"requests":{"cpu":"100m","memory":"512Mi"}}` | Resources of the bundled Meilisearch |
| search.existingSecret | string | `""` | The Secret with the keys below. Required unless disabled. |
| search.keys.index | string | `master` when bundled, else `index-key` | Key of the key the worker writes the index with |
| search.keys.master | string | `"master-key"` | Key of the bundled Meilisearch's master key |
| search.keys.search | string | `master` when bundled, else `search-key` | Key of the key the api role searches with |
| search.mode | string | `"disabled"` | Where search runs: `disabled` (no search), `bundled` (the chart runs one Meilisearch) or `external` (`url` names one). The index is derived from the store, so the chart can own it. |
| search.url | string | `""` | Meilisearch's base URL, for `external`. Bundled mode sets its own. |
| secrets.create | bool | `true` | Create the Secret resource (false = use existingSecret) |
| secrets.existingSecret | string | `""` | Name of an existing Secret for envFrom (when create=false) |
| secrets.stringData | object | `{}` | Key/value pairs projected into the chart-managed Secret and injected via envFrom. Not for lore's own secrets, which are files. Same collision guard as configMap.data. |
| securityContext | object | `{"allowPrivilegeEscalation":false,"capabilities":{"drop":["ALL"]},"readOnlyRootFilesystem":true,"runAsNonRoot":true,"runAsUser":65532}` | Container security context (65532 = distroless nonroot uid) |
| serviceAccount.annotations | object | `{}` | Annotations for the ServiceAccount |
| serviceAccount.api.annotations | object | `{}` | Annotations for it |
| serviceAccount.api.name | string | `""` | Override its name (default `<fullname>-api`; without `create`, the shared one) |
| serviceAccount.automount | bool | `false` | Mount its token into the pods. lore does not talk to Kubernetes. |
| serviceAccount.create | bool | `true` | Create the ServiceAccounts: one for the api role, and one the other pods share |
| serviceAccount.name | string | `""` | Override the shared ServiceAccount's name |
| serviceMonitor.enabled | bool | `false` | Create a Prometheus ServiceMonitor over the three roles, and one over a bundled Meilisearch that scrapes with its master key |
| serviceMonitor.interval | string | `"30s"` | Scrape interval |
| serviceMonitor.labels | object | `{}` | Additional labels for ServiceMonitor |
| store.existingSecret | string | `""` | The Secret with one Postgres DSN per database role. Required. |
| store.keys.api | string | `"api-dsn"` | Key of the api role's DSN |
| store.keys.migrator | string | `"migrator-dsn"` | Key of the migrator's DSN (the migrate hook) |
| store.keys.writer | string | `"writer-dsn"` | Key of the writer's DSN (ingest and worker) |
| store.migrate.activeDeadlineSeconds | int | `600` | Seconds the hook may run |
| store.migrate.backoffLimit | int | `3` | Retries before the hook fails |
| store.migrate.enabled | bool | `true` | Apply the store schema with `lore migrate` before the roles roll |
| store.migrate.hook | string | `"helm"` | How the hook is declared: `helm` (pre-install, pre-upgrade) or `argocd` (PreSync) |
| store.migrate.resources | object | `{"limits":{"memory":"128Mi"},"requests":{"cpu":"50m","memory":"64Mi"}}` | Resources of the hook's container |
| temporal.address | string | `""` | The Temporal frontend, `host:port` (TEMPORAL_ADDRESS). Required. |
| temporal.namespace | string | `"lore"` | Temporal namespace |
| temporal.oidc.audience | string | `""` | The `audience` parameter, for IdPs that take one |
| temporal.oidc.clientId | string | `""` | The OAuth2 client id |
| temporal.oidc.existingSecret | string | `""` | The Secret holding the client secret |
| temporal.oidc.scopes | list | `[]` | Scopes asked for with the token |
| temporal.oidc.secretKey | string | `"client-secret"` | Its key |
| temporal.oidc.tokenURL | string | `""` | The IdP's token endpoint. Setting it authenticates to Temporal with a client-credentials token. |
| temporal.taskQueue | string | `""` | Task queue (default: the service's own) |
| temporal.tls.caSecret | string | `""` | A Secret with `ca.crt` only, to check the frontend's certificate |
| temporal.tls.disabled | bool | `false` | Talk to a frontend that authorises tokens without serving TLS |
| temporal.tls.existingSecret | string | `""` | A Secret with `tls.crt`, `tls.key` and `ca.crt` for mutual TLS |
| temporal.tls.serverName | string | `""` | The name the frontend's certificate is checked against |
| tolerations | list | `[]` | Tolerations |
| tracing.endpoint | string | `""` | OTLP/HTTP endpoint of a collector, e.g. http://otel-collector.monitoring:4318 (published as OTEL_EXPORTER_OTLP_ENDPOINT). Empty turns tracing off |
| tracing.sampler | string | `"parentbased_always_on"` | Sampler (published as OTEL_TRACES_SAMPLER): parentbased_always_on, always_on, always_off, traceidratio, parentbased_traceidratio or parentbased_always_off |
| tracing.samplerArg | string | `""` | Sampler argument (published as OTEL_TRACES_SAMPLER_ARG): the ratio for the ratio samplers. Empty leaves it unset |
| ui.command | list | `[]` | Replaces the UI container's entrypoint. For stand-in images in chart tests. |
| ui.enabled | bool | `true` | Run the UI: the BFF and the SPA it serves |
| ui.existingSecret | string | `""` | The Secret holding the cookie-sealing keys. Required. |
| ui.extraEnv | list | `[]` | Environment variables for the UI |
| ui.githubAuthorizeURL | string | `""` | Where sign-in sends the browser (default: github.com). For GitHub Enterprise Server. |
| ui.githubClientId | string | `""` | The GitHub App's client id people sign in with (default: the `clientId` of `lore.signin.app`, or of the only app) |
| ui.httpRoute.annotations | object | `{}` | HTTPRoute annotations |
| ui.httpRoute.enabled | bool | `false` | Expose the UI with a Gateway API HTTPRoute instead |
| ui.httpRoute.hostnames | list | `[]` | Hostnames the route answers for |
| ui.httpRoute.parentRefs | list | `[]` | The Gateways the route attaches to |
| ui.image.pullPolicy | string | `"IfNotPresent"` | Image pull policy |
| ui.image.repository | string | `"ghcr.io/donaldgifford/lore-ui"` | The UI's image |
| ui.image.tag | string | `""` | Overrides the image tag (default: appVersion) |
| ui.ingress.annotations | object | `{}` | Ingress annotations |
| ui.ingress.className | string | `""` | Ingress class |
| ui.ingress.enabled | bool | `false` | Expose the UI with an Ingress |
| ui.ingress.hosts | list | `[]` | Hosts, each `host: name`. Everything the BFF serves is routed. |
| ui.ingress.tls | list | `[]` | TLS blocks, as in the Ingress spec |
| ui.livenessProbe.httpGet.path | string | `"/healthz"` |  |
| ui.livenessProbe.httpGet.port | string | `"http"` |  |
| ui.livenessProbe.periodSeconds | int | `15` |  |
| ui.publicURL | string | `""` | The origin browsers use, `https://…` (PUBLIC_URL). Required. |
| ui.readinessProbe.httpGet.path | string | `"/readyz"` |  |
| ui.readinessProbe.httpGet.port | string | `"http"` |  |
| ui.readinessProbe.periodSeconds | int | `10` |  |
| ui.replicaCount | int | `1` | Replicas of the UI |
| ui.resources | object | `{"limits":{"memory":"256Mi"},"requests":{"cpu":"50m","memory":"96Mi"}}` | Resources of the UI container |
| ui.service.port | int | `80` | Service port |
| ui.service.type | string | `"ClusterIP"` | Service type |
| ui.sessionKeysKey | string | `"session-keys"` | Its key: comma-separated secrets, newest first, 32 bytes or more each |
| worker.activityConcurrency | string | `nil` | Activities one worker runs at once (default: the service's own) |
| worker.buildId | string | `""` | The Temporal build id (default: the binary's version) |
| worker.extraEnv | list | `[]` | Environment variables for the worker role only |
| worker.extraVolumeMounts | list | `[]` | Volume mounts for the worker role only |
| worker.extraVolumes | list | `[]` | Volumes for the worker role only |
| worker.replicaCount | int | `1` | Replicas of the worker role |
| worker.resources | object | `{"limits":{"memory":"512Mi"},"requests":{"cpu":"100m","memory":"128Mi"}}` | Resources of the worker container |

## Development

Chart linting, unit tests, and docs generation are wired into the
repo task runner:

```sh
just helm-lint       # helm lint + ct lint
just helm-unittest   # helm-unittest suite in tests/
just helm-docs       # regenerate this README from README.md.gotmpl
```

----------------------------------------------
Autogenerated from chart metadata using [helm-docs v1.14.2](https://github.com/norwoodj/helm-docs/releases/v1.14.2)
