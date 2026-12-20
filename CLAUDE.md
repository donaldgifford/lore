# CLAUDE.md

Per-repo orientation for `donaldgifford/lore`.

## What this is

`lore` is a Go service deployed to Kubernetes via a
first-party Helm chart. The container image and the chart are published
together as OCI artifacts on every release.

- Service entrypoint under `cmd/lore/`; library code under
  `internal/` (private to the module).
- Built into a distroless container via `docker buildx bake`
  (`docker-bake.hcl` defines the local / ci / release targets).
- Helm chart in `charts/lore/` with helm-unittest suites in
  `tests/` — the chart is the deployment contract, not an afterthought.

## Layout

```text
cmd/lore/      # main package — subcommands api, ingest, worker, migrate, config validate, admin (rebuild, reindex, verify-index, resync, revoke)
internal/                 # library code; not importable outside this module
  activities/             # Temporal activities: everything the worker does to GitHub and the store
  api/                    # HTTP handlers over api/openapi.yaml; gen/ is generated
  auth/                   # Principal, the sign-in gate, sessions: SignIn, Resolve, SignOut
  config/                 # lore.hcl loading and validation (hclkit)
  dispatch/               # outbox -> Temporal: the Starter and the ingest role's Dispatcher
  github/                 # read (read-only installation client), act (writes as a person, the only writer), wire (payload shapes), user (web flow and user-token client)
  ingest/                 # webhook handler: verify, translate, append
  observability/          # slog JSON, OTel metrics to Prometheus, health
  platform/github/        # App and token clients, rate limits, error classes
  service/                # what lore does for a principal, apart from HTTP: the inbox, the review screen, review actions
  search/                 # Meilisearch (ADR-0009): the client, the threads and entries documents, the index settings
  seal/                   # Sealer: OpenBao transit, or a key file for local development
  store/                  # Postgres: event log, projections, migrations; db/ is sqlc-generated
  temporal/               # Temporal config, dial, worker options
  tokens/                 # people's GitHub tokens: sealed, refreshed under a row lock, revoked
  visibility/             # the cached set of repositories a person may see (ADR-0004)
  worker/                 # the worker role: registration, schedules
  workflows/              # deterministic workflows: budget, SyncThread, scope, backfill, repair
api/                      # openapi.yaml (the API contract) + oapi-codegen config
dev/                      # local stack: compose.yaml, lore.hcl, README
examples/lore.hcl         # a complete example configuration
test/                     # fakegithub/ (the fake, and cmd/fakegithub: it as a server), e2e/ (integration tag: Postgres + Temporal dev server), k3d/ (k3d tag: the chart in a cluster)
docs/                     # docz: rfc, adr, design, impl, investigation, runbook
ui/                       # Bun + Hono BFF and React SPA on @donaldgifford/design-system
charts/lore/   # Helm chart + unittest suites + values.schema.json
Dockerfile                # multi-stage distroless build (VERSION/COMMIT/DATE args)
docker-bake.hcl           # bake targets: default (local), ci, release
justfile                  # task runner; imports docker.just + helm.just + ui.just + dev.just
mise.toml                 # pinned toolchain: go, golangci-lint, helm, ct, k3d, ...
.github/workflows/        # ci.yml + release.yml (per-registry train)
```

## Workflows

- `just check` — lint + test (pre-commit gate)
- `just build` — binary into `build/bin/lore`
- `just docker-build` — host-native image via bake
- `just generate` — regenerate the API server (`internal/api/gen`) and the
  UI's API types from `api/openapi.yaml`, and the store's queries
  (`internal/store/db`) with sqlc; `just lint-api` and `just lint-sql`
  fail on drift
- `just dev-up` / `just dev-down` — Postgres and a Temporal dev server in
  Docker Compose; `just dev-migrate` applies the store schema, and
  `just dev-api`, `dev-ingest`, `dev-worker` run the roles from source
  against them. See `dev/README.md`.
- `just test-integration` — tests behind the `integration` build tag
  (need Docker)
- `just helm-test` — chart lint (helm + ct) and helm-unittest suites
- `just helm-docs` — regenerate the chart README from README.md.gotmpl
- `just ui-install` / `just ui-check` — UI dependencies (needs
  `NPM_TOKEN` or `gh auth` with `read:packages`), then typecheck + lint +
  tests + build. See `ui/README.md`.
- `just k3d-e2e` — the end-to-end suite against the chart: build the
  three images (lore, lore-ui, the fake GitHub), bring up Postgres,
  Temporal and the fake in a fresh namespace of a local k3d cluster,
  `helm upgrade --install`, then `go test -tags k3d ./test/k3d/`. It
  names the `k3d-lore` context everywhere and leaves the current one
  alone. `just k3d-install` is the same stack without the tests (the
  inner dev loop; `just k3d-down` to tear down)

## Configuration contract

The chart manages the container environment — the service must honor:

- The chart is one Deployment per role (`api`, `ingest`, `worker`) from
  one image, the UI's Deployment, and a `migrate` hook Job. It does not
  render without values (`charts/lore/tests/values/minimal.yaml` is the
  least); `helm lint` runs with `ci/ci-values.yaml`.
- `lore.hcl` is rendered from the `lore` values into a ConfigMap. Every
  secret is a key of an existing Secret, mounted as a file under
  `/etc/lore/secrets` into the roles that read it and no other.
- `LISTEN_ADDR` / `METRICS_ADDR` / `LOG_LEVEL` (from `config.*` values)
  and `POD_NAME` (injected from the pod spec).
- `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_TRACES_SAMPLER` and
  `OTEL_TRACES_SAMPLER_ARG` (from `tracing.*`, on the three roles and the
  UI) turn on OTLP/HTTP traces; with no endpoint nothing is exported and
  none of them is set. Log and span field names are in
  `internal/observability/doc.go`.
- `LORE_CONFIG` names the config file, `lore.hcl` (default
  `/etc/lore/lore.hcl`). Secrets are files the config names, never
  environment variables. `TEMPORAL_*` variables configure the Temporal
  connection.
- `configMap.data` / `secrets.stringData` arrive via `envFrom`;
  `extraEnv` appends raw entries. Colliding with the chart-managed
  names fails the render (`validateEnvCollisions` helper).
- Probes hit `/healthz` and `/readyz` on the listen port.
- The `api` role needs a `tokens` block (OpenBao transit; `key_file` is
  for local development only) and the App's client secret: it will not
  start without them. Transit gets its token from `token_file`, or by
  logging in as the `api` role's own ServiceAccount (a `kubernetes`
  block; the chart projects the token into the `api` pods only).
- A `search` block in `lore.hcl` names Meilisearch: the `api` role reads
  `search_key_file` and the `worker` `index_key_file`; with it, the
  outbox gains `index` rows that only the worker's `IndexBatch` writes,
  and the worker rebuilds the index by itself when it needs to. The chart's
  `search.mode` is `disabled` (the default: no block, no Meilisearch),
  `bundled` (one Meilisearch of the chart's, its volume named after its
  minor version) or `external`. No role's readiness depends on it.
- `actions { enabled = false }` in `lore.hcl` makes the service read
  only: nothing is written to GitHub from any path. `review_footer` is
  the last line of a review sent through lore; `{owner}`, `{repo}` and
  `{number}` in it are the reviewed pull request's. The `api` role reads the
  `TEMPORAL_*` variables too, to tell the worker when someone has acted;
  it starts without Temporal.
- `getStatus` (`/status`, in the UI outside the sign-in gate) needs no
  session: the api role computes it every 30 seconds into memory, so it
  answers while Postgres or OpenBao is down, and it names and counts no
  repository. `getSyncStatus` is the admin's detail.
- The UI's BFF reads `API_UPSTREAM`, `PUBLIC_URL`, `GITHUB_CLIENT_ID` and
  `UI_SESSION_KEYS` (comma-separated, newest first, 32 bytes or more
  each). It holds no GitHub secret: the session id in its sealed cookie
  is its bearer to the API.

## Releases

Releases happen on merge to `main`, not on manual tags, and versions
are **lockstep** — binary, both images (`lore` and `lore-ui`), and chart
all carry the same tag:

- The merged PR's semver label (`major`/`minor`/`patch`, or
  `dont-release` to skip everything) drives `bump-version`, which
  creates and pushes the tag.
- goreleaser publishes the GitHub Release (binary archives, checksums,
  SBOMs); bake builds the multi-arch images, `release` and `ui-release`
  (cosign + SLSA each);
  `VERSION`/`COMMIT`/`DATE` are stamped into both.
- The chart publishes at the tag-derived version
  (`helm package --version <tag> --app-version <tag>`); `Chart.yaml`
  keeps a `0.0.0-dev` placeholder and is never bumped by hand.
- Chart-only changes ship with the next release — merge them with a
  `patch` label if they need to go out on their own.

Do NOT push tags by hand — the release train owns them.

## Conventions

- Implementation work follows `docs/impl/0001-…`; decisions are ADRs in
  `docs/adr/`. Shared Go code is copied from boop with the source named
  in each package doc.
- Regenerate `CHANGELOG.md` with `git-cliff -o CHANGELOG.md` before
  pushing a PR: the drift check expects the PR's own commits in it.

- Conventional Commits; changelogs are git-cliff-generated (root
  `cliff.toml` for the repo, `charts/lore/cliff.toml` for
  the chart-only changelog).
- Lint gates: `golangci-lint` (config in `.golangci.yml`), `yamllint`,
  `markdownlint-cli2`, `actionlint`. Run `just --list` for the menu.
