# lore UI

A Bun + Hono BFF serving a React SPA built on
[`@donaldgifford/design-system`](https://github.com/donaldgifford/design-system).
The toolchain, the gates and the shell composition follow boop's `ui/`;
the look and the components come from the package, and the app defines
no colour tokens of its own.

This is a mockup, not the app: the BFF serves the build and its health
endpoints, and the SPA shows an inbox and a review screen over fixture
data (`web/src/mock/`), with every action held in memory. Sign-in, the
session, the `/api` proxy and the API client are not here yet. The top
bar says "fixture data" on every page.

- **Inbox** (`/`): the named views with counts, and each pull request
  with why it is in its view. `j`/`k` move, `x` selects, Enter opens the
  row or the selection for review, `[`/`]` change view.
- **Review** (`/review`): walks a queue. Diffs render with
  [`@pierre/diffs`](https://diffs.com/docs), themed from the design
  system's tokens; existing comment threads and draft comments sit on
  their lines. `j`/`k` next and previous pull request, `n`/`p` file, `v`
  viewed, `c` comment on the selected lines, `a` twice to approve, `r`
  request changes, `s` stacked or split, `?` the list.

The fixture diffs are real ones from public pull requests in
`donaldgifford/boop` (`web/src/mock/patches.gen.ts`); the people, the
other repositories and the inbox state are invented.

```text
ui/
  server/     the BFF: config, health, static serving with the CSP
  web/        React + Vite SPA
    src/shell/    the frame from the package's parts, nav, errors
    src/views/    pages: inbox, review
    src/components/  badges, the @pierre/diffs wrapper and its theme
    src/mock/     fixture pull requests, patches and the in-memory store
    testing/      per-file DOM and the app harness for bun test
  scripts/    gates: check-dist (CSP-clean build), check-tokens (design-system colours only)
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
(port 3000, or `PORT`).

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

- **Text, never markup.** Titles, bodies and comments come from
  repositories. ESLint bans every HTML sink and every Markdown or HTML
  renderer under `web/`.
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
