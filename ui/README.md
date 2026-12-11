# lore UI

A Bun + Hono BFF serving a React SPA built on
[`@donaldgifford/design-system`](https://github.com/donaldgifford/design-system).
The toolchain, the gates and the shell composition follow boop's `ui/`;
the look and the components come from the package, and the app defines
no colour tokens of its own.

This is the starting point, not the app: the BFF serves the build and
its health endpoints, and the SPA is the design system's shell around a
placeholder inbox. Sign-in, the session, the `/api` proxy and the API
client are not here yet.

```text
ui/
  server/     the BFF: config, health, static serving with the CSP
  web/        React + Vite SPA
    src/shell/    the frame from the package's parts, nav, errors
    src/views/    pages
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

## Consuming the design system

The package ships source, so Vite's dev server does not pre-bundle what
it imports, and the CommonJS packages underneath fail to load (a blank
page). `web/vite.config.ts` names them in `optimizeDeps.include`.
