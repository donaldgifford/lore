# Local development

The local stack is Postgres, a Temporal dev server and Meilisearch in Docker
Compose.
The lore roles run from source against them.

```sh
just dev-up        # start Postgres, Temporal and Meilisearch, wait until healthy
just dev-migrate   # apply the store schema (safe to run again)
just dev-api       # the API role on 127.0.0.1:8080 (metrics :9090)
just dev-ingest    # the webhook receiver on 127.0.0.1:8081 (metrics :9091)
just dev-worker    # the Temporal worker on 127.0.0.1:8082 (metrics :9092)
just dev-down      # stop, keeping Postgres data
just dev-reset     # stop and delete Postgres data and the index
```

| Service | Address | Notes |
| ------- | ------- | ----- |
| Postgres | `127.0.0.1:5433` | database `lore`, superuser `postgres`, password `lore` |
| Temporal | `127.0.0.1:7233` | namespace `lore`, in memory |
| Temporal UI | <http://127.0.0.1:8233> | |
| Meilisearch | <http://127.0.0.1:7700> | master key `lore-dev-master-key-0123456789` |

Set `LORE_DEV_PG_PORT`, `LORE_DEV_TEMPORAL_PORT`,
`LORE_DEV_TEMPORAL_UI_PORT` or `LORE_DEV_MEILI_PORT` to move a port that is
taken.

## Configuration

The roles read [`lore.hcl`](lore.hcl) in this directory.
`just dev-validate` checks it. It names secret files under `dev/secrets/`,
which is not committed:

| File | What it holds |
| ---- | ------------- |
| `dev/secrets/app/private-key.pem` | The GitHub App's private key |
| `dev/secrets/app/client-secret` | The App's OAuth client secret |
| `dev/secrets/app/webhook-secret` | The App's webhook signing secret |
| `dev/secrets/store/*-dsn` | One Postgres DSN per database role |
| `dev/secrets/tokens/key` | The key that seals people's GitHub tokens locally |
| `dev/secrets/ui/session-key` | The secret the BFF seals its cookies with |
| `dev/secrets/search/master-key` | The local Meilisearch's master key, from `compose.yaml` |

`just dev-migrate` writes the last four kinds; the App's files are
yours to put there.

A role reads only the files it needs, when it starts, so a role that does
not use a secret runs without it.

## The store

Postgres starts with the three roles lore expects, created by
[`postgres/roles.sql`](postgres/roles.sql). Each one's password is its
name, which is fine for a database bound to loopback and nowhere else.

| Role | Used by | May |
| ---- | ------- | --- |
| `lore_owner` | `lore migrate` | create and own every table |
| `lore_writer` | `ingest`, `worker` | append events and write projections |
| `lore_api` | `api` | read projections; write sessions, tokens, drafts and the audit log |

`just dev-migrate` writes the three DSN files (they hold nothing secret
here) and applies the schema. Every role refuses to start against a
store whose schema is older than it needs, so run it after pulling.

Change a query in `internal/store/queries/` or a migration, then run
`just generate-sql`. `just lint-sql` fails when the generated package is
out of date.

## Sign-in

Signing in needs the api role, the BFF and Vite:

```sh
just dev-api   # the API on :8080
just dev-ui    # the BFF on :3000, pointed at it
just ui-dev    # the app on http://localhost:5173
```

The GitHub App has to list `http://localhost:5173/auth/github/callback`
among its callback URLs, with "Expire user authorization tokens" on. The
browser goes to GitHub and back; the BFF hands the code to the API, which
exchanges it with the client secret, seals the tokens with
`dev/secrets/tokens/key` and answers with a session id. The BFF keeps
that id in the sealed `__Host-lore_session` cookie and sends it to the
API as a bearer. No GitHub token reaches the BFF or the browser.

Who may sign in is the `signin` block of `lore.hcl` plus the admins.
`dev/lore.hcl` has no `signin` block, so only its admins can. Set
`LORE_DEV_PUBLIC_URL` if the app is served somewhere other than
`http://localhost:5173`: the callback and the `Origin` check follow it.

## Review actions

Approving, requesting changes and commenting from the review screen are
real: each makes a review on GitHub as whoever is signed in, with their
own token, on the pull request on screen. To look around without that,
add this to `dev/lore.hcl` and restart `just dev-api`:

```hcl
actions {
  enabled = false
}
```

The screen then offers no action, and the API refuses any that is sent.
Every attempt, refused or not, is a row in `audit_log`. With the worker
running (`just dev-worker`) the inbox follows a review in about a
second; without it, it follows when the webhook is next processed.

## Ingestion and sync

`just dev-ingest` serves `POST /webhooks/github` and hands the work each
delivery asks for to Temporal. `just dev-worker` runs the workflows that
read GitHub: the per-installation rate budget, `SyncThread`, scope
reconciliation, `BackfillRepo`, and the `repair/<app>` and `maintenance`
schedules, which it creates when it starts. Watch them in the Temporal UI.

Both need the App's key and webhook secret under `dev/secrets/app/`.
GitHub cannot reach `127.0.0.1`, so webhooks arrive here only through a
tunnel pointed at `:8081`; without one the repair schedule still finds
what changed, every `sync.repair_every`. `ingest` starts and accepts
deliveries while Temporal is down, and hands them on when it is back.

The schema of an unreleased build can change in place. If a role says the
store's schema is wrong after pulling, `just dev-reset`, then `dev-up`
and `dev-migrate`.

## Tests

```sh
just test               # unit tests
just test-integration   # tests that need Docker or a Temporal dev server
just k3d-e2e            # the chart in a local k3d cluster, end to end
```

The integration tests start their own Temporal dev server and containers.
They do not use this stack. `test/e2e` runs ingest, the dispatcher and a
worker against a fake GitHub ([`test/fakegithub`](../test/fakegithub)):
install and backfill, duplicate and out-of-order deliveries, a burst
collapsing into one sync, and an outage repaired from the schedule.

`just k3d-e2e` is the deployment's own test ([`test/k3d`](../test/k3d)).
It builds the `lore`, `lore-ui` and fake GitHub images, makes a fresh
`lore` namespace in a k3d cluster named `lore` with Postgres, a Temporal
dev server and the fake GitHub as a pod, installs the chart
(`test/k3d/values.yaml`), and then walks a first day from outside the
cluster through the UI's origin: the App is installed, someone signs in
through the BFF, the backfill and a webhook fill their inbox, and an
approval is theirs on GitHub and leaves it. It needs Docker, `k3d`,
`kubectl` and `helm` (all pinned in `mise.toml`), and the registry token
`just ui-install` needs. Every command names the `k3d-lore` context, so
the one you are on is left alone. `just k3d-install` leaves the same
stack running without the tests, and `just k3d-down` deletes the
cluster.
