---
id: RUNBOOK-0001
title: "Operate lore"
status: Draft
author: Donald Gifford
created: 2026-12-13
---

<!-- markdownlint-disable-file MD024 MD025 MD041 -->

# RUNBOOK-0001: Operate lore

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Last Verified](#last-verified)
- [Overview](#overview)
- [When to Use](#when-to-use)
- [Prerequisites](#prerequisites)
- [Procedures](#procedures)
  - [Procedure 1: Rotate the GitHub App's private key](#procedure-1-rotate-the-github-apps-private-key)
    - [Steps](#steps)
    - [Verification](#verification)
    - [Rollback](#rollback)
  - [Procedure 2: Rotate the token key](#procedure-2-rotate-the-token-key)
    - [Steps](#steps-1)
    - [Verification](#verification-1)
    - [Rollback](#rollback-1)
  - [Procedure 3: Resync a repository](#procedure-3-resync-a-repository)
    - [Steps](#steps-2)
    - [Verification](#verification-2)
    - [Rollback](#rollback-2)
  - [Procedure 4: Rebuild the projections](#procedure-4-rebuild-the-projections)
    - [Steps](#steps-3)
    - [Verification](#verification-3)
    - [Rollback](#rollback-3)
  - [Procedure 5: Revoke a person](#procedure-5-revoke-a-person)
    - [Steps](#steps-4)
    - [Verification](#verification-4)
    - [Rollback](#rollback-4)
  - [Procedure 6: Log in to OpenBao as the api role](#procedure-6-log-in-to-openbao-as-the-api-role)
    - [Steps](#steps-5)
    - [Verification](#verification-5)
    - [Rollback](#rollback-5)
  - [Procedure 7: Rebuild or check the search index](#procedure-7-rebuild-or-check-the-search-index)
    - [Steps](#steps-6)
    - [Verification](#verification-6)
    - [Rollback](#rollback-6)
  - [Procedure 8: Turn on search, tracing and the dashboard](#procedure-8-turn-on-search-tracing-and-the-dashboard)
    - [Steps](#steps-7)
    - [Verification](#verification-7)
    - [Rollback](#rollback-7)
  - [Procedure 9: Upgrade Meilisearch](#procedure-9-upgrade-meilisearch)
    - [Steps](#steps-8)
    - [Verification](#verification-8)
    - [Rollback](#rollback-8)
  - [Procedure 10: Rotate Meilisearch's keys](#procedure-10-rotate-meilisearchs-keys)
    - [Steps](#steps-9)
    - [Verification](#verification-9)
    - [Rollback](#rollback-9)
- [Troubleshooting](#troubleshooting)
  - [Scenario: a pull request is missing from the inbox, or stale](#scenario-a-pull-request-is-missing-from-the-inbox-or-stale)
    - [Steps](#steps-10)
  - [Scenario: following one delivery or one request](#scenario-following-one-delivery-or-one-request)
    - [Steps](#steps-11)
  - [Scenario: webhooks are being refused](#scenario-webhooks-are-being-refused)
    - [Steps](#steps-12)
  - [Scenario: work is piling up in the outbox](#scenario-work-is-piling-up-in-the-outbox)
    - [Steps](#steps-13)
  - [Scenario: token refreshes are failing](#scenario-token-refreshes-are-failing)
    - [Steps](#steps-14)
  - [Scenario: visibility refreshes are failing](#scenario-visibility-refreshes-are-failing)
    - [Steps](#steps-15)
  - [Scenario: search is behind](#scenario-search-is-behind)
    - [Steps](#steps-16)
  - [Scenario: Meilisearch runs out of memory](#scenario-meilisearch-runs-out-of-memory)
    - [Steps](#steps-17)
  - [Scenario: the search index differs from the store](#scenario-the-search-index-differs-from-the-store)
    - [Steps](#steps-18)
  - [Scenario: a release will not roll out](#scenario-a-release-will-not-roll-out)
    - [Steps](#steps-19)
- [Escalation](#escalation)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:last-verified:start-->
## Last Verified

| Date | PR | Commit | Verified by |
| ---- | -- | ------ | ----------- |
| 2026-12-13 | | `1631a9e` | Claude Code, in the k3d stack |

**Notes:** Procedures 3, 4 and step 2 of procedure 5 were run with
`kubectl exec` against the chart in k3d, with the fake GitHub
(`just k3d-install`). Procedures 1 and 2 need a real GitHub App and
OpenBao and have not been run: the first rotation in the homelab is their
verification.

<!--docz:last-verified:end-->

<!--docz:overview:start-->
## Overview

The things an operator of lore does by hand: rotating the two keys it
depends on, making it read a repository again, rebuilding what it shows
from its event log, and taking a person's access away. Everything else
(a missed webhook, an outage, a rate limit) lore repairs on its own
schedule, and the troubleshooting section says how to tell.

**Service:** lore, as installed by `charts/lore` (release `lore`,
namespace `lore` in the examples)

**Owner:** Donald Gifford

<!--docz:overview:end-->

<!--docz:when:start-->
## When to Use

- A key is due for rotation, or may have leaked: the GitHub App's
  private key, webhook secret or client secret, or the OpenBao transit
  key that seals people's tokens
- A repository in lore does not match GitHub and the scheduled repair
  has not fixed it
- A release note says to rebuild the projections, or the inbox is wrong
  in a way the event log is not
- Someone should no longer have access
- Search is wrong or behind, or a release note says to rebuild the
  search index
- One of the chart's alerts fires (`prometheusRule.enabled`)

<!--docz:when:end-->

<!--docz:prerequisites:start-->
## Prerequisites

- `kubectl` access to the namespace, with `exec` on its pods and the
  right to patch its Secrets (or access to the secret manager they are
  synced from, which is then where a secret is changed)
- `helm` and the release's values, to change who may sign in
- Owner access to the GitHub App's settings, for its keys
- An OpenBao token that may rotate the transit key, for procedure 2
- The `temporal` CLI pointed at lore's namespace, for the
  troubleshooting steps that look at workflows

The `lore admin` commands run inside a pod of the release. Each one
connects as that pod's database role, so the pod matters: `rebuild` and
`resync` in a worker pod, `revoke` in an api pod. In the wrong pod a
command stops before doing anything and says which pod it wants.

<!--docz:prerequisites:end-->

## Procedures

<!--docz:procedure:start-->
### Procedure 1: Rotate the GitHub App's private key

Replace the key the worker mints installation tokens with. GitHub
accepts several private keys at once, so there is no gap.

<!--docz:steps:start-->
#### Steps

1. In the App's settings on GitHub, under **Private keys**, choose
   **Generate a private key**. Keep the `.pem` it downloads and note
   which key is the old one.

2. Put the new key in the Secret `lore.apps.<name>.existingSecret`
   names, under its `private-key.pem` key. If the Secret is synced from
   a secret manager, change it there and wait for the sync. Otherwise:

   ```sh
   kubectl -n lore patch secret lore-app --type merge \
     -p "{\"data\":{\"private-key.pem\":\"$(base64 < new-key.pem | tr -d '\n')\"}}"
   ```

3. Restart the worker. It reads the key once, when it first needs an
   installation token.

   ```sh
   kubectl -n lore rollout restart deployment/lore-worker
   kubectl -n lore rollout status deployment/lore-worker
   ```

   **Expected:** `deployment "lore-worker" successfully rolled out`

4. Make the worker use the key now, without waiting for the next
   repair:

   ```sh
   temporal schedule trigger --namespace lore --schedule-id repair/<app>
   ```

5. Once the verification below passes, delete the old key on GitHub and
   destroy the downloaded file.

The webhook secret and the client secret live in the same Secret and
rotate the same way, with a different role to restart:

| Secret key | Changed on GitHub at | Restart | In the gap |
| --- | --- | --- | --- |
| `private-key.pem` | Private keys | `lore-worker` | Nothing: both keys work |
| `client-secret` | Client secrets | `lore-api` | Nothing: GitHub keeps two |
| `webhook-secret` | Webhook secret | `lore-ingest` | Deliveries fail their signature until both sides match, and repair asks GitHub for them again |

<!--docz:steps:end-->

<!--docz:verification:start-->
#### Verification

- The repair that step 4 started completes:
  `temporal workflow list --namespace lore --query 'WorkflowType="RepairWorkflow"'`
- The worker's log has no `401` from GitHub since the restart:
  `kubectl -n lore logs deployment/lore-worker --since=10m`
- For the webhook secret: `LoreWebhookSignatureFailures` is not firing,
  and `lore_webhooks_total{outcome="unverified"}` has stopped rising

<!--docz:verification:end-->

<!--docz:rollback:start-->
#### Rollback

1. Until step 5 the old key still works: put it back in the Secret and
   restart the worker again.
2. After step 5 there is no going back to it. Generate another key and
   start over.

<!--docz:rollback:end-->
<!--docz:procedure:end-->

<!--docz:procedure:start-->
### Procedure 2: Rotate the token key

Give OpenBao's transit engine a new version of the key that seals
people's GitHub tokens. The key never leaves OpenBao, and lore holds
only ciphertext, each one marked with the version that sealed it.

<!--docz:steps:start-->
#### Steps

1. Rotate the key named by `lore.tokens.transit.key`:

   ```sh
   bao write -f transit/keys/lore-tokens/rotate
   ```

   Nothing is restarted. New tokens are sealed with the new version from
   the next request, and the old versions still open what they sealed.

2. Wait. lore has no rewrap pass: a person's tokens are sealed again
   whenever GitHub refreshes them, which for someone using lore is
   within a working day. Someone who has not come back keeps a row
   under the old version until they do, or until their refresh token
   expires, six months after they last used it.

3. When the old versions are no longer wanted, stop OpenBao opening
   them, giving the oldest version to keep:

   ```sh
   bao write transit/keys/lore-tokens/config min_decryption_version=<n>
   ```

   Anyone whose tokens are still under an older version then gets
   errors until they are revoked (procedure 5, step 2) and sign in
   again.

4. If the key may have leaked, do not wait: run steps 1 and 3 together,
   then revoke everyone who signs in (procedure 5, step 2, once for
   each login in `lore.admins.logins` and `lore.signin`).

<!--docz:steps:end-->

<!--docz:verification:start-->
#### Verification

- `bao read transit/keys/lore-tokens` shows the new `latest_version`
- Signing in still works, and a page that reads GitHub as you (a pull
  request's diff) still loads
- The api role's log has no `open access token` errors:
  `kubectl -n lore logs deployment/lore-api --since=10m`

<!--docz:verification:end-->

<!--docz:rollback:start-->
#### Rollback

1. A rotation adds a version and needs no rollback.
2. A `min_decryption_version` raised too far is lowered again with the
   same command, as long as OpenBao still holds the older versions.

<!--docz:rollback:end-->
<!--docz:procedure:end-->

<!--docz:procedure:start-->
### Procedure 3: Resync a repository

Make lore read a repository's whole history from GitHub again. The
scheduled repair already catches what changed while lore was not
listening; this is for a repository that is wrong in a way repair does
not see.

<!--docz:steps:start-->
#### Steps

1. Run the resync in a worker pod, naming the repository as GitHub does:

   ```sh
   kubectl -n lore exec deployment/lore-worker -- lore admin resync <owner>/<repo>
   ```

   **Expected:** `started the backfill of <owner>/<repo> (repository <id>, installation <id>)`

   The backfill runs as the `BackfillRepo` workflow `backfill/<id>`, at
   backfill priority: it gives way to live sync and to repair, and it
   spends the installation's rate limit only above the reserve.

2. If the command says the repository is `marked for a backfill, which
   the next repair will start`, Temporal could not be reached. Nothing
   more is needed: the repair schedule starts it.

<!--docz:steps:end-->

<!--docz:verification:start-->
#### Verification

- The workflow completes:
  `temporal workflow describe --namespace lore --workflow-id backfill/<id>`
- The repository's pull requests in lore match GitHub

<!--docz:verification:end-->

<!--docz:rollback:start-->
#### Rollback

1. Not applicable. A backfill writes what GitHub says, and what was
   there already is the same or older.

<!--docz:rollback:end-->
<!--docz:procedure:end-->

<!--docz:procedure:start-->
### Procedure 4: Rebuild the projections

Empty the tables lore reads from and replay the event log into them.
The log is the truth and the projections are derived, so this is safe
to do whenever they are in doubt, and a release that changes how an
event is applied will say to do it.

<!--docz:steps:start-->
#### Steps

1. Pick a quiet time. The rebuild is one transaction: readers see the
   old projections until it commits, and webhooks that arrive while it
   runs wait, and past eight seconds are answered 503. GitHub marks
   those failed and the next repair has them sent again.

2. Run it in a worker pod:

   ```sh
   kubectl -n lore exec deployment/lore-worker -- lore admin rebuild
   ```

   **Expected:** `rebuilt the projections from <n> events`, and with
   search on, that the search index rebuild started: the index was
   built from the projections just replaced (procedure 7)

<!--docz:steps:end-->

<!--docz:verification:start-->
#### Verification

- The command printed the number of events and exited 0
- The inbox shows what it should
- `LoreWebhooksNotStored` is not firing a quarter of an hour later

<!--docz:verification:end-->

<!--docz:rollback:start-->
#### Rollback

1. Not applicable. A rebuild that fails rolls itself back and leaves
   the projections as they were.

<!--docz:rollback:end-->
<!--docz:procedure:end-->

<!--docz:procedure:start-->
### Procedure 5: Revoke a person

Take someone's access away: stop them signing in, end their sessions and
forget their GitHub tokens. What they did through lore stays in the
audit log.

<!--docz:steps:start-->
#### Steps

1. Take them off the sign-in list, or they can sign in again. In the
   release's values remove their login from `lore.signin.logins` (and
   from `lore.admins.logins`); if they are let in as a member of an
   organisation in `lore.signin.orgs`, they must leave it on GitHub.
   Then:

   ```sh
   helm upgrade lore oci://ghcr.io/donaldgifford/charts/lore -n lore -f values.yaml
   ```

   The roles restart with the new list. From here lore signs the person
   out by itself the next time it reads what they can see, at most
   `visibility.max_age` (ten minutes) after their next request.

2. To end their sessions now, run the revocation in an api pod:

   ```sh
   kubectl -n lore exec deployment/lore-api -- lore admin revoke <login>
   ```

   **Expected:** `signed <login> out everywhere and forgot their tokens`

   `lore has never seen "<login>"` means they never signed in, and step
   1 was all there was to do.

3. Their authorisation of the App on GitHub is theirs to remove, under
   **Settings, Applications, Authorized GitHub Apps**. lore no longer
   holds a token for it either way.

<!--docz:steps:end-->

<!--docz:verification:start-->
#### Verification

- Their browser is sent to the signed-out page on its next request
- Signing in again is refused
- The rendered `lore.hcl` no longer names them:
  `kubectl -n lore get configmap lore-config -o jsonpath='{.data.lore\.hcl}'`

<!--docz:verification:end-->

<!--docz:rollback:start-->
#### Rollback

1. Put the login back in the values and upgrade the release. They sign
   in again and authorise nothing new: nothing of theirs was kept, so
   there is nothing else to restore.

<!--docz:rollback:end-->
<!--docz:procedure:end-->

<!--docz:procedure:start-->
### Procedure 6: Log in to OpenBao as the api role

Let the api role log in through OpenBao's Kubernetes auth method as its
own ServiceAccount, instead of reading a token from a Secret. Nobody is
signed out: the transit key, and so every ciphertext, stays the same.

<!--docz:steps:start-->
#### Steps

1. Give lore a policy that may seal and open with the key, and nothing
   else:

   ```sh
   bao policy write lore-api - <<'HCL'
   path "transit/encrypt/lore-tokens" { capabilities = ["update"] }
   path "transit/decrypt/lore-tokens" { capabilities = ["update"] }
   HCL
   ```

2. Enable the auth method once per cluster, if it is not already:

   ```sh
   bao auth enable kubernetes
   bao write auth/kubernetes/config kubernetes_host=https://kubernetes.default.svc
   ```

3. Bind a role to the api role's ServiceAccount (`<release>-lore-api`,
   or `serviceAccount.api.name`) and the audience the chart projects:

   ```sh
   bao write auth/kubernetes/role/lore-api \
     bound_service_account_names=lore-api \
     bound_service_account_namespaces=lore \
     audience=openbao \
     token_policies=lore-api token_ttl=1h token_max_ttl=4h
   ```

4. Upgrade the release with the login on and the token Secret off, in
   one change:

   ```yaml
   lore:
     tokens:
       transit:
         tokenSecret:
           name: ""
         kubernetes:
           enabled: true
           role: lore-api
           audience: openbao
   ```

   The new api pods log in; the old ones keep their token until they
   stop. `lore config validate` and the chart refuse a release that
   sets both.

5. Once the rollout is done, revoke the old token and delete its
   Secret.

<!--docz:steps:end-->

<!--docz:verification:start-->
#### Verification

- The api pods are ready: `/readyz` seals and opens a value at start
- `lore_openbao_logins_total{outcome="ok"}` rises on the dashboard's
  **Token refreshes and OpenBao logins** panel, and `failed` does not
- Signing in, and a page that reads GitHub as you, still work
- `kubectl -n lore get secret` no longer lists an OpenBao token

<!--docz:verification:end-->

<!--docz:rollback:start-->
#### Rollback

1. Recreate the token Secret, and upgrade with `kubernetes.enabled:
   false` and `tokenSecret.name` set again. Nobody is signed out either
   way.

<!--docz:rollback:end-->
<!--docz:procedure:end-->

<!--docz:procedure:start-->
### Procedure 7: Rebuild or check the search index

The search index is derived from the store and can be rebuilt from it
at any time. A rebuild fills a new pair of indexes while the old pair
answers, and switches in one step; changes made meanwhile reach the new
pair. The worker starts one by itself when there is no index, when a
release changes its shape, or when Meilisearch has lost it (an emptied
volume, or a Meilisearch minor version on a new one), so this is rarely
needed by hand.

<!--docz:steps:start-->
#### Steps

1. Check the index against the store. The worker does this nightly;
   this runs it now, waits, and queues whatever differs:

   ```sh
   kubectl -n lore exec deployment/lore-worker -- lore admin verify-index
   ```

   **Expected:** `missing 0, extra 0, different 0; 0 with no work
   queued`. Differences with work queued are changes on their way and
   need nothing; the threads are written again within minutes either
   way.

2. Rebuild it, if search is still wrong or a release note says to:

   ```sh
   kubectl -n lore exec deployment/lore-worker -- lore admin reindex
   ```

   **Expected:** `started the search index rebuild (workflow reindex)`.
   Running it again while one runs leaves that one to finish.

<!--docz:steps:end-->

<!--docz:verification:start-->
#### Verification

- The dashboard's **Since the last rebuild** panel restarts from zero
  when the new pair goes live, and **Index lag** settles under a minute
- `lore admin verify-index` finds nothing
- The pair replaced is deleted from Meilisearch an hour or two later, by
  the hourly maintenance

<!--docz:verification:end-->

<!--docz:rollback:start-->
#### Rollback

1. For the hour before maintenance deletes it, the replaced pair can be
   made live again in Postgres, as the `lore_writer` role: in one
   transaction, set the current row of `search_index` to `retired`,
   then the replaced one's to `live` (only one row may be live). Changes since it was replaced are queued again by
   the next rebuild, or by `lore admin verify-index`.

<!--docz:rollback:end-->
<!--docz:procedure:end-->

<!--docz:procedure:start-->
### Procedure 8: Turn on search, tracing and the dashboard

IMPL-0002 adds these to a deployment, each off until it is set. Search
first runs with `search.mode=disabled` until the issue backfill is done
(the status page's **Backfill** is operational), so the first rebuild
reads everything once.

<!--docz:steps:start-->
#### Steps

1. Search. Set `search.mode` to `bundled` (the chart runs Meilisearch)
   or `external` with `search.url`, and `search.existingSecret` to a
   Secret holding:
   - bundled: `master-key` (`search.keys.master`), at least 16 bytes;
     both roles use it unless `search.keys.search` and
     `search.keys.index` name other keys
   - external: `search-key`, a key allowed `search` on `threads_*` and
     `entries_*`, for the api role; and `index-key`, allowed to create,
     write, delete and swap indexes and read tasks, for the worker

   **Expected:** within a minute of the worker starting, the dashboard's
   **Since the last rebuild** panel starts counting, and the status
   page's **Search** turns operational when the first pair goes live.
2. Tracing. Set `tracing.endpoint` to a collector's OTLP/HTTP address
   (`http://otel-collector.monitoring:4318`); `tracing.sampler` and
   `tracing.samplerArg` choose how many traces are kept.

   **Expected:** one delivery is one trace from ingest to the worker's
   activities. Read one back from the tracing backend: no errors is not
   proof that spans arrive.
3. OpenBao. Give the `api` role's ServiceAccount a Kubernetes auth role
   in OpenBao with the transit key's policy, and set the `kubernetes`
   block of `lore.tokens.transit` in place of a token file (Procedure 6).
4. Dashboard. With grafana-operator in the cluster, set
   `dashboards.enabled`, `dashboards.grafanaOperator.enabled` and its
   `instanceSelector` (and `folder`) in place of a hand-written
   GrafanaDashboard.

<!--docz:steps:end-->

<!--docz:verification:start-->
#### Verification

- `/status` lists Search, OpenBao and the rest as operational
- `lore admin verify-index` finds nothing once the first rebuild is done

<!--docz:verification:end-->

<!--docz:rollback:start-->
#### Rollback

1. `search.mode=disabled` takes search away and leaves the store as it
   was: the UI hides it and index rows stop. `tracing.endpoint=""`
   stops exporting. Neither loses data.

<!--docz:rollback:end-->
<!--docz:procedure:end-->

<!--docz:procedure:start-->
### Procedure 9: Upgrade Meilisearch

lore keeps nothing in Meilisearch it cannot rebuild, so an upgrade never
migrates an index: a new minor version starts empty and the worker
rebuilds it.

<!--docz:steps:start-->
#### Steps

1. Bundled: change `search.bundled.image.tag` (Renovate proposes it) and
   upgrade the release. A patch keeps the volume. A new minor version
   gets a new volume, named after the minor
   (`lore-meilisearch-v1-61`), and starts empty.

   **Expected:** for a minor, the status page's **Search** is down ("no
   index is built yet") for the length of a rebuild, minutes at the
   homelab's size, and searches answer `search_unavailable` meanwhile.
2. External: upgrade it the way its owner does. If it comes back
   without lore's indexes the worker rebuilds them by itself within a
   minute.
3. Once search answers, delete the old minor's volume claim by hand
   (`kubectl -n lore get pvc` lists it beside the new one).

<!--docz:steps:end-->

<!--docz:verification:start-->
#### Verification

- `lore admin verify-index` finds nothing
- The dashboard's **Since the last rebuild** restarted at the upgrade

<!--docz:verification:end-->

<!--docz:rollback:start-->
#### Rollback

1. Set the tag back. The old minor's volume is still there until step 3
   deleted it, and its pair is rebuilt or taken up again as before.

<!--docz:rollback:end-->
<!--docz:procedure:end-->

<!--docz:procedure:start-->
### Procedure 10: Rotate Meilisearch's keys

The api role reads its search key, and the worker its index key, at
start: a new key takes a restart.

<!--docz:steps:start-->
#### Steps

1. Bundled: write a new `master-key` into the Secret, then restart
   Meilisearch, the api role and the worker:

   ```sh
   kubectl -n lore rollout restart deployment/lore-meilisearch deployment/lore-api deployment/lore-worker
   ```

2. External: create new keys in Meilisearch with the same actions and
   indexes as the old ones (Procedure 8), write them into the Secret,
   restart the api role and the worker, and delete the old keys in
   Meilisearch once both are running.

<!--docz:steps:end-->

<!--docz:verification:start-->
#### Verification

- A search answers, and the dashboard's **Index documents and failures**
  shows no `failed batch` after the restart

<!--docz:verification:end-->

<!--docz:rollback:start-->
#### Rollback

1. Write the old key back and restart the same deployments. Nothing
   waits on a key: index rows queued meanwhile are written once one
   works.

<!--docz:rollback:end-->
<!--docz:procedure:end-->

## Troubleshooting

Start at `/status` on the UI (or `GET /api/v1/status`): it needs no
session, answers while Postgres or OpenBao is down, and says which part of
lore is degraded or down, refreshed every 30 seconds. An admin signed in
sees each installation's repair and budget and each repository's backfill
below it (`GET /api/v1/status/sync`). Each scenario below starts from one
of its components.

<!--docz:scenario:start-->
### Scenario: a pull request is missing from the inbox, or stale

**Alert:** `LoreSyncLagHigh`, or none

**Likely cause:** a webhook was missed and the repair has not run yet,
or the installation is short of rate limit.

<!--docz:steps:start-->
#### Steps

1. Diagnose: the dashboard's **Sync lag** and **Budget left** panels. A
   budget near zero means lore is waiting for GitHub's window to reset,
   and it will catch up without help.
2. Diagnose: `temporal workflow describe --namespace lore --workflow-id thread/<repo id>/<number>`
   shows whether the pull request's sync is running or failing.
3. Resolve: run the repair now instead of waiting for the schedule:
   `temporal schedule trigger --namespace lore --schedule-id repair/<app>`.
   It finds what GitHub changed that lore is behind on.
4. Resolve: if the repository is still wrong after a repair, resync it
   (procedure 3).

<!--docz:steps:end-->
<!--docz:scenario:end-->

<!--docz:scenario:start-->
### Scenario: following one delivery or one request

**Alert:** none: someone asks why a change did not show, or a page was slow

**Likely cause:** anything; the delivery id, the request id and the trace
tie its log lines together.

<!--docz:steps:start-->
#### Steps

1. Diagnose: GitHub's **Advanced** page gives the delivery id
   (`X-GitHub-Delivery`). Search the logs for `delivery_id` with that
   value: `lore-ingest` logs one `delivery` line for every delivery it
   answers, with its outcome, and `lore-worker` one `sync` line for the
   sync it caused (`deliveries` says how many deliveries that sync
   answered).
2. Diagnose: a request from the UI answers with `X-Request-Id`; the
   API's `request` line has it, with `route`, `status`, `bytes`,
   `duration_ms` and the person's GitHub `user_id`.
3. Diagnose: with `tracing.endpoint` set, every one of those lines
   carries `trace_id`. The trace runs from the BFF or `ingest` through
   the outbox and Temporal to the sync's GraphQL read and its write to
   Postgres. Spans are named by route templates and sqlc query names:
   repository names, logins and query text are never in them.
4. Resolve: if spans never arrive, `lore-*` logs `trace export failed`
   once and counts the rest in `lore_trace_export_failures_total`; check
   the endpoint and that the collector accepts OTLP over HTTP.

<!--docz:steps:end-->
<!--docz:scenario:end-->

<!--docz:scenario:start-->
### Scenario: webhooks are being refused

**Alert:** `LoreWebhookSignatureFailures`

**Likely cause:** the webhook secret in the Secret is not the one in
the App's settings, or something that is not GitHub is posting to the
endpoint.

<!--docz:steps:start-->
#### Steps

1. Diagnose: on GitHub, the App's **Advanced** page lists recent
   deliveries. Failures there with a 401 from lore mean the secrets
   differ; no failures there mean the refused requests are not
   GitHub's, and the Ingress is where to look.
2. Resolve: set the same secret on both sides and restart `lore-ingest`
   (procedure 1, the table). The deliveries that failed are sent again
   by the next repair.

<!--docz:steps:end-->
<!--docz:scenario:end-->

<!--docz:scenario:start-->
### Scenario: work is piling up in the outbox

**Alert:** `LoreOutboxBacklog`

**Likely cause:** the ingest role cannot reach Temporal. Webhooks are
still recorded, and nothing is lost.

<!--docz:steps:start-->
#### Steps

1. Diagnose: `kubectl -n lore logs deployment/lore-ingest --since=10m`
   for errors from the dispatcher, and the worker's readiness: it is
   unready while Temporal does not answer.
2. Resolve: restore Temporal, or correct `temporal.address` and its TLS
   or OIDC values. The outbox drains by itself.

<!--docz:steps:end-->
<!--docz:scenario:end-->

<!--docz:scenario:start-->
### Scenario: token refreshes are failing

**Alert:** `LoreTokenRefreshFailures`

**Likely cause:** `lore-api` cannot reach GitHub's OAuth endpoint, or
OpenBao, which seals the new pair. Refresh tokens are not spent by a
failure: nobody is signed out.

<!--docz:steps:start-->
#### Steps

1. Diagnose: the dashboard's **Token refreshes** panel. `failed` alone
   is GitHub or OpenBao; `spent` rising is people whose authorisation
   is gone, which signs them out and is not a fault.
2. Diagnose: `lore-api`'s logs for `refresh tokens of user`, and its
   `/readyz`. A transit error names OpenBao; a timeout or a 5xx names
   GitHub (githubstatus.com).
3. Resolve: OpenBao sealed or its token expired: unseal it, or renew the
   token `lore-api` reads (procedure 2 has the file). GitHub down: wait;
   refreshes are tried again on the next request.

<!--docz:steps:end-->
<!--docz:scenario:end-->

<!--docz:scenario:start-->
### Scenario: visibility refreshes are failing

**Alert:** `LoreVisibilityRefreshFailures`

**Likely cause:** reading people's installations and repositories from
GitHub is failing: GitHub is down or rate limiting the person's token,
or token refreshes are failing first.

<!--docz:steps:start-->
#### Steps

1. Diagnose: the dashboard's **Visibility refreshes** panel. `blocking
   failed` is people whose requests fail now; `background failed` is
   people still served from a listing that is getting old.
2. Diagnose: if `LoreTokenRefreshFailures` is firing too, resolve that
   first.
3. Diagnose: `lore-api`'s logs for `background visibility refresh
   failed` and `list repositories of user`, by `user_id`.
4. Resolve: nothing to do for a GitHub outage: the next request tries
   again. A person who keeps failing alone can sign out and in again.

<!--docz:steps:end-->
<!--docz:scenario:end-->

<!--docz:scenario:start-->
### Scenario: search is behind

**Alert:** `LoreSearchIndexLagHigh` or `LoreSearchIndexWritesFailing`

**Likely cause:** Meilisearch is down, out of disk, or refusing the
index key, or a rebuild queued a great deal at once. Search answers,
from older data, and nothing is lost: the changes wait in the outbox.

<!--docz:steps:start-->
#### Steps

1. Diagnose: the dashboard's **Index documents and failures** panel.
   `failed batch` rising is Meilisearch refusing writes; `written`
   high with no failures is a backlog draining.
2. Diagnose: `kubectl -n lore logs deployment/lore-worker --since=15m`
   for `write the index`, and Meilisearch's own logs and its volume
   (`kubectl -n lore get pvc`).
3. Resolve: restore Meilisearch, grow its volume, or correct the index
   key in the Secret the chart names (`search.keys.index`). The rows
   are written once it answers. A backlog drains by itself.

<!--docz:steps:end-->
<!--docz:scenario:end-->

<!--docz:scenario:start-->
### Scenario: Meilisearch runs out of memory

**Alert:** none of lore's; the pod restarts with `OOMKilled`, and the
status page's **Search** goes down or degraded

**Likely cause:** indexing took more than the container's limit. Left
alone, Meilisearch sizes its indexing memory and threads by the node,
not its own limits; the chart sets both, and a rebuild is when they
matter most.

<!--docz:steps:start-->
#### Steps

1. Diagnose: `kubectl -n lore describe pod -l app.kubernetes.io/component=meilisearch`
   shows `OOMKilled` as the last state.
2. Resolve: lower `search.bundled.maxIndexingMemory` to well under
   `search.bundled.resources.limits.memory` (a half is safe), or raise
   the limit, and lower `maxIndexingThreads` on a small node. Upgrade
   the release. The rebuild or the writes that were running start again
   by themselves; nothing is lost.

<!--docz:steps:end-->
<!--docz:scenario:end-->

<!--docz:scenario:start-->
### Scenario: the search index differs from the store

**Alert:** `LoreSearchIndexUnexpectedDifferences`

**Likely cause:** a bug: something that changes a thread did not queue
its index work. The check has already queued the threads it found, so
search is right again within minutes.

<!--docz:steps:start-->
#### Steps

1. Diagnose: the worker's logs for `search index differs from the store
   with no work queued`, and the dashboard's **Index check** panel for
   which kind of difference it was.
2. Resolve: nothing to do for search itself. Open an issue with what
   the log line counted and the threads concerned: the mutation that
   changed them needs to queue index work.

<!--docz:steps:end-->
<!--docz:scenario:end-->

<!--docz:scenario:start-->
### Scenario: a release will not roll out

**Alert:** `DeploymentReplicasUnavailable`, or `helm upgrade` times out

**Likely cause:** the migrate hook failed, or a pod is waiting for a
Secret key that is not there.

<!--docz:steps:start-->
#### Steps

1. Diagnose: `kubectl -n lore logs job/lore-migrate`. The hook's last
   run is kept until the next.
2. Diagnose: `kubectl -n lore describe pod -l app.kubernetes.io/name=lore`.
   A pod in `ContainerCreating` names the Secret or key it cannot
   mount.
3. Resolve: fix the Secret or the migrator's DSN and upgrade again. The
   roles of the previous release keep running until the new ones are
   ready.

<!--docz:steps:end-->
<!--docz:scenario:end-->

<!--docz:escalation:start-->
## Escalation

| Who | When | How |
| --- | ---- | --- |
| Donald Gifford | Anything this runbook does not resolve | The repository's issues |

<!--docz:escalation:end-->

<!--docz:references:start-->
## References

- [DESIGN-0001](../design/0001-lore-core-store-github-app-api-search-and-ui.md):
  the roles, the event log and its projections, observability
- [ADR-0006](../adr/0006-webhooks-as-hints-with-a-debounced-sync-as-the-truth.md):
  why a missed webhook repairs itself
- [The chart's README](../../charts/lore/README.md): values, Secrets,
  alerts and the dashboard
- [`cmd/lore/admin.go`](../../cmd/lore/admin.go): the `lore admin` commands

<!--docz:references:end-->
