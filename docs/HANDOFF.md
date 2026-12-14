# Handoff: finishing IMPL-0001

For whoever picks up
[IMPL-0001](impl/0001-lore-core-mvp-ingest-sign-in-inbox-and-review.md)
with access to the homelab. Written 2026-12-14, at the end of the session
that built Phases 1 to 9 on the branch `feat/impl-0001-phase-1`.

## Where things stand

Everything that could be built and proved without a real cluster, a
second GitHub account or elapsed time is built. `just lint`, `just test`,
`just helm-test` and `just k3d-e2e` pass locally. IMPL-0001 is **In
Progress**: every task left is marked "Deferred - human required" in its
phase, with the reason beside it.

Nothing on the branch has been through CI. The `k3d-e2e` job in `ci.yml`
and the `ui-image` and `ui-image-slsa` jobs in `release.yml` have never
run. Expect the first pull request to find something.

All nine phases are on one branch. The agreement was one pull request per
phase, stacked, so the branch needs splitting before pull requests are
opened, or a decision to send it as one.

## Read first

1. `CLAUDE.md`: layout, the recipes, the chart's contract, releases
2. [IMPL-0001](impl/0001-lore-core-mvp-ingest-sign-in-inbox-and-review.md):
   search it for `Deferred - human required`
3. [RUNBOOK-0001](runbook/0001-operate-lore.md): operating a deployment
4. [DESIGN-0001](design/0001-lore-core-store-github-app-api-search-and-ui.md),
   "As built by IMPL-0001"
5. [INV-0001](investigation/0001-github-behaviours-lore-rests-on-and-the-size-of-the-backlog.md): what the spikes found so far
6. `charts/lore/README.md` and `charts/lore/tests/values/minimal.yaml`
   (the least the chart renders with); `test/k3d/values.yaml` is a
   complete working example
7. `dev/README.md`: the local stack and the k3d suite

## What is left, in order

1. **Push through CI.** Open the pull request or requests, with
   `CHANGELOG.md` regenerated (`git-cliff -o CHANGELOG.md`) and a semver
   label. Fix what `k3d-e2e` and the release jobs turn up.
2. **Deploy to the homelab** (Phase 9). The chart needs, as existing
   Secrets: the App's `private-key.pem`, `client-secret` and
   `webhook-secret`; three Postgres DSNs (`migrator-dsn`, `writer-dsn`,
   `api-dsn`, one database role each, as in `dev/postgres/roles.sql`);
   an OpenBao transit key and a token that may use it; and the UI's
   session keys. It also needs Temporal (namespace `lore`, server
   1.31.0 or later), a public hostname
   for the UI, and `/webhooks/github` reachable from GitHub. Add the
   deployed origin's `/auth/github/callback` to the App's callback URLs
   and set its webhook URL.
3. **Install the App on `donaldgifford` and watch the backfill.** Watch
   `lore_sync_lag_seconds` while it runs: "backfill does not delay live
   sync" is a Phase 3 criterion still open.
4. **The outage.** Scale `ingest` to zero for an hour, change things on
   GitHub, scale it back, and confirm the repair schedule catches up
   with no manual step.
5. **A second GitHub account with partial access.** It closes several
   items at once: the three open Phase 1 spikes (what
   `GET /user/installations/{id}/repositories` lists for a public
   repository the person has no role on; whether a review by user token
   counts toward a required approval; whether someone not allowed can
   authorise a private App at all), the `AllowedRepos` comparison of
   Phase 5, the inbox counts of Phase 6, and Phase 9's "cannot find any
   trace of a private repository".
6. **Review attribution.** Approve a real pull request through lore and
   look at it on GitHub (DESIGN-0001 OQ8). Agree the pull request with
   the owner first: it is a real write.
7. **Playwright.** Flows and axe checks against the k3d stack, and the
   light and dark screenshots of the review screen (Phase 7). Adding
   `@playwright/test` was declined by the owner's permission settings in
   the building session, so ask before adding it.
8. **Load.** Record a week of deliveries in the homelab, replay it at
   ten times speed, and watch lag and budget. There is no recorder or
   replayer yet; the fake GitHub's `Send` is the place to start.
9. **A week of real review**, and a list of what is wrong.
10. Record results in INV-0001 and in IMPL-0001's criteria, check the
    tasks off, and set IMPL-0001 to Completed with
    `docz status set impl IMPL-0001 Completed` and `docz update`.

## Decisions that are not obvious from the code

- The chart is `lore` and the config file is `lore.hcl`. The binary, the
  images (`lore`, `lore-ui`) and the Temporal namespace are `lore` too.
  Older text in the Draft designs that says `lored` is stale.
- IMPL-0001's open questions were answered 1a, 2b, 3b, 4a and 5 to 14a.
  Question 11a is why the chart was reshaped in Phase 9 and not before.
- The GitHub App is `lore-fartlab-dev`, id 6190074, private to
  `donaldgifford`. Its secrets are in the 1Password item of the same
  name in the `homelab` vault. Read them into files or variables and
  never print them. The item's `spike-access-token` and
  `spike-refresh-token` fields are to be deleted once the spikes are
  done.
- Beyond the task list: `lore admin rebuild`, `resync` and `revoke`
  (the runbook needed them), and in the chart an HTTPRoute beside each
  Ingress, a NetworkPolicy and `extraObjects`.
- Three groups of metrics DESIGN-0001 lists are not exported: the
  visibility cache, actions by result, and token refreshes. The alerts
  and the dashboard use only what `ingest` and `worker` export.
- RUNBOOK-0001's two key rotations have not been run. The first rotation
  in the homelab is their verification; update its Last Verified table.

## Things that bite

- The worker reads the App's private key once and keeps the client in
  memory; `ingest` reads webhook secrets and `api` the client secret at
  start. Restart the role after changing its secret.
- `lore admin` runs with the pod's database role: `rebuild` and `resync`
  in a worker pod, `revoke` in an api pod.
- The chart does not render without values, and `helm lint` runs with
  `charts/lore/ci/ci-values.yaml`.
- `just k3d-e2e` names the `k3d-lore` context in every command and
  never switches the current one. `test/k3d/up.sh --fresh` gives the
  suite a clean stack; it is not re-runnable on a used one.
- `just lint-sql` compares generated code with what is committed, so it
  only passes after the generated files are committed.
- `just ui-install` needs `NPM_TOKEN`, or `gh auth` with `read:packages`.
- docz: write inside the region markers and never edit the generated
  index sections; an IMPL's tasks region takes checkboxes only, so notes
  go in the criteria region.
- Tags belong to the release train. Do not push one by hand.
