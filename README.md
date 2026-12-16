# lore

One review and history surface across GitHub orgs: a searchable record of every pull request and
issue across one or more GitHub organisations, with a per-person inbox, a
keyboard-driven review screen, bulk approve and close, Jira and chat
integration, and an MCP endpoint for agents.

The proposal and designs live in [`docs/`](docs/): start with
[RFC-0001](docs/rfc/0001-lore-one-review-and-history-surface-across-github-orgs.md).
What runs today ([IMPL-0001](docs/impl/0001-lore-core-mvp-ingest-sign-in-inbox-and-review.md)
and [IMPL-0002](docs/impl/0002-search-with-meilisearch-and-operability.md)):
GitHub App ingest of pull requests and issues, sign-in with GitHub, the
inbox, the review screen with reviews and comments sent as the person,
the thread page, search across issues, pull requests and comments
(Meilisearch, optional), tracing, and a public status page at `/status`.
[RUNBOOK-0001](docs/runbook/0001-operate-lore.md) is how to run it.

A Go service deployed to Kubernetes via a first-party Helm chart. The
container image and the chart are published together as OCI artifacts on
every release.

## Getting started

The repo machinery is in place; the application code is not written yet:

```sh
mise install        # toolchain: go, helm, ct, helm-docs, k3d, ...
just helm-plugins   # one-time: install the helm-unittest + helm-diff plugins
just helm-docs      # regenerate charts/lore/README.md
just check          # lint + test
```

The service must honor the environment contract the chart
manages (see [Configuration](#configuration)) and serve `/healthz` and
`/readyz` on the listen port for the default probes.

## Everyday commands

Run `just` (or `just --list`) for the full recipe list. The usual loops:

```sh
just check          # lint + test
just build          # binary into build/bin/lore
just docker-build   # local image via docker buildx bake
just helm-test      # chart lint + helm-unittest suites
just k3d-install    # dev image → local k3d cluster → helm install
just ui-install     # UI dependencies (needs gh auth with read:packages)
just ui-check       # UI typecheck, lint, tests, build
```

## Configuration

App configuration reaches the container as environment variables,
managed by the chart in `charts/lore`:

- `config.port` / `config.metricsPort` / `config.logLevel` values map to
  `LISTEN_ADDR`, `METRICS_ADDR`, and `LOG_LEVEL`; `POD_NAME` is injected
  from the pod spec.
- `configMap.data` and `secrets.stringData` are projected into a
  chart-managed ConfigMap/Secret and injected via `envFrom`.
- `extraEnv` appends raw env entries; collisions with the chart-managed
  names fail the render.

See the chart README for the full values reference.

## Releases

Merging to `main` runs the release workflow: the merged PR's semver
label (`major`/`minor`/`patch`, or `dont-release` to skip) bumps the
version and pushes the tag. Everything releases in lockstep from that
tag — goreleaser publishes the GitHub Release with binary archives,
the multi-arch image is built and signed with cosign (plus SLSA
provenance), and the Helm chart is packaged at the tag-derived version
(`Chart.yaml` keeps a `0.0.0-dev` placeholder by design) and
is pushed to `oci://ghcr.io/donaldgifford/charts/lore`.

## Layout

| Path | Purpose |
| --- | --- |
| `cmd/lore/` | Service entrypoint |
| `internal/` | Library code |
| `docs/` | RFCs, designs, ADRs (managed with `docz`) |
| `ui/` | Bun BFF + React SPA on `@donaldgifford/design-system` ([README](ui/README.md)) |
| `charts/lore/` | Helm chart + unittest suites |
| `docker-bake.hcl` | Image build targets (local / ci / release) |
| `justfile`, `docker.just`, `helm.just`, `ui.just` | Task runner recipes |
| `.github/workflows/` | CI and release pipelines |
