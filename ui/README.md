# lore UI

A Bun + Hono BFF serving a React SPA built on
[`@donaldgifford/design-system`](https://github.com/donaldgifford/design-system).
The toolchain, the gates and the shell composition follow boop's `ui/`;
the look and the components come from the package, and the app defines
no colour tokens of its own.

The BFF signs people in, keeps the session and proxies `/api` to the
lore API; the SPA reads everything it shows from that API. A review is
kept as a draft until it is sent, and sending it makes one review on
GitHub as the person signed in: the API does that with their own token,
and the BFF holds none.

- **Inbox** (`/`): the named views with counts, and each pull request
  with why it is in its view. `j`/`k` move, `x` selects, Enter opens the
  row or the selection for review, `[`/`]` change view.
- **Review** (`/review`): walks a queue, a view or an explicit list
  (`only=`), resolved once when the screen opens. Diffs render with
  [`@pierre/diffs`](https://diffs.com/docs), themed from the design
  system's tokens and following the page's light or dark; existing
  conversations and draft comments sit on their lines. The summary, the
  line comments and the viewed marks are saved as they change, per head
  commit. `j`/`k` next and previous pull request, `n`/`p` file, `v`
  viewed, `c` comment on the selected lines, `s` stacked or split, `?`
  the list. The next pull request's header and diff are fetched while
  the current one is read. `a` approves and `r` requests changes, each
  pressed twice and with no dialog; "Comment only" sends the summary and
  the line comments without a verdict. The panel then says what GitHub
  has, shows GitHub's own words when it refuses, and, when the pull
  request has commits the reader was not shown, says so and does not
  approve. The inbox is read again after a review, so the pull request
  leaves its view without a reload.

The review screen is its own chunk, loaded when it is opened: the diff
library is not in the script the page starts with (`check:dist` fails if
it gets there). Diffs highlight in a pool of web workers, built by Vite
as a separate file and loaded from the page's own origin, and only the
lines near the viewport are rendered.

The tests' fixture diffs are real ones from public pull requests in
`donaldgifford/boop` (`web/testing/patches.gen.ts`); the people, the
other repositories and the inbox state are invented.

```text
ui/
  server/     the BFF: config, health, sign-in (auth), the sealed session
              cookie, the /api proxy, static serving with the CSP
  web/        React + Vite SPA
    src/shell/    the frame from the package's parts, nav, errors
    src/api/      the generated types, the client, TanStack Query hooks
    src/views/    pages: inbox, review, thread, search, signed-out; views.ts names the inbox's views
    src/search/   the search box's text: splitting it as the API does, and the
                  edits a facet or the People / Bots control makes to it
    src/session.tsx  who is signed in: the gate the shell renders under
    src/review/   the review screen's parts: the queue, the draft editor, comment threads
    src/components/  badges, ThreadRow (the inbox's and the search's row), the
                     @pierre/diffs wrapper: its theme, workers and scroller
    testing/      per-file DOM, the app harness, the fixture pull requests and
                  patches, and the fixtures as the API answers (api.ts)
  scripts/    gates: check-dist (CSP-clean build, diff library out of the entry
              script), check-tokens (design-system colours only);
              fixtures-server (the built SPA against the fixtures, for a look by hand)
```

## Commands

| Recipe | Does |
| --- | --- |
| `just ui-install` | `bun install --frozen-lockfile`, with the registry token |
| `just ui-dev` | Vite on `http://localhost:5173` |
| `just ui-lint` | typecheck, ESLint, `check-tokens` |
| `just ui-test` | `bun test` over the BFF, the SPA and the gates |
| `just ui-build` | build into `ui/dist` and `check-dist` it |
| `just ui-check` | all three of the above |
| `just ui-docker-build` | the `lore-ui` image (bake `ui-dev`) |

To run the BFF over a build: `just ui-build && cd ui && bun run start`
(port 3000, or `PORT`). `just dev-ui` runs it from source against
`just dev-api` with the environment below filled in.

## The BFF

| Variable | Is |
| --- | --- |
| `API_UPSTREAM` | The api role's URL. The proxy forwards nowhere else |
| `PUBLIC_URL` | The origin browsers use. `https`, or `http` on localhost |
| `GITHUB_CLIENT_ID` | The GitHub App's client id (public) |
| `GITHUB_AUTHORIZE_URL` | Where sign-in sends the browser. Defaults to github.com |
| `UI_SESSION_KEYS` | Cookie-sealing secrets, comma-separated, newest first, 32 bytes or more each |
| `PORT` | The listen port, 3000 by default |

| Route | Does |
| --- | --- |
| `GET /auth/github/login` | Starts the App's web flow with `state` and PKCE, kept in the sealed `__Host-lore_login` cookie |
| `GET /auth/github/callback` | Hands the code to the API (`POST /session`) and seals the session id it answers with into `__Host-lore_session` |
| `POST /auth/logout` | From our own `Origin` only: clears the cookie and deletes the session at the API |
| `/api/*` | Proxied to the API as `Authorization: Bearer <session id>`. Anything but `GET`/`HEAD` needs our `Origin`; `/api/v1/session` is not reachable; a 401 from the API clears the cookie |
| `GET /readyz` | Ready when the API answers its `/healthz` |

The BFF holds no GitHub secret and sees no GitHub token: the API does the
exchange and keeps the tokens. A sign-in that does not finish lands on
`/signed-out?reason=…`, the one page of the app that does not ask who is
signed in. The account menu shows initials, not the GitHub avatar,
because the CSP loads nothing from another origin.

## Registry token

The design system is published to GitHub Packages, which asks for a
token even to read a public package. `.npmrc` maps the `@donaldgifford`
scope there and holds only the reference `${NPM_TOKEN}`. `just
ui-install` and `just ui-docker-build` use `NPM_TOKEN` when it is set,
else `gh auth token`, which needs the `read:packages` scope (`gh auth
refresh -s read:packages`). The image build takes it as a build secret,
so no layer holds it; CI uses the workflow's `GITHUB_TOKEN`; Renovate
reads it from the runner's `NPM_TOKEN` secret (`renovate.json5`).

## Rules the linter holds

- **Text, or markup through `Markdown` only.** Titles, bodies and
  comments come from repositories. ESLint bans every HTML sink under
  `web/`, and every Markdown or HTML renderer except in
  `web/src/components/markdown.tsx`. That component renders a
  description or a review comment as GitHub's markdown, cut down to
  rehype-sanitize's default allow list, and shows an image as a link
  without loading it. Its tests feed it script, style, handlers and
  `javascript:` links.
- **The design system's primitives only.** No radix, and no zod in the
  SPA bundle.

## The CSP and the diff library

The BFF's policy is `default-src 'self'` with `style-src 'self'
'unsafe-inline'`. The style exception exists for `@pierre/diffs`: it
lays rows out with style attributes and adds `<style>` elements for the
theme inside its shadow root, and 1.7.3 has no nonce option. Under a
strict `style-src` the diffs render as collapsed, unstyled rows. Scripts
stay `'self'` only.

## Consuming the design system

The package ships source, so Vite's dev server does not pre-bundle what
it imports, and the CommonJS packages underneath fail to load (a blank
page). `web/vite.config.ts` names them in `optimizeDeps.include`.
