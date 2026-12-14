// docker-bake.hcl — multi-arch build pipeline for lore.
//
// Targets:
//   - default: local single-arch build (used by `docker buildx bake`)
//   - ci:      linux/amd64 build + push of `:dev-ci` for PR validation
//   - release: multi-arch build + push to GHCR (CI only, gated on tag)
//   - ui-dev, ui-ci: the lore-ui image (ui/), built locally and in CI
//   - ui-release: lore-ui, multi-arch, pushed by the release train at
//     the same tag as the service image
//
// CI workflow consumes this via docker/bake-action@v6 with the `targets`
// input. The release workflow merges in tag-derived image refs from
// docker/metadata-action's bake-file outputs.

variable "REGISTRY" {
  default = "ghcr.io/donaldgifford/lore"
}

variable "UI_REGISTRY" {
  default = "ghcr.io/donaldgifford/lore-ui"
}

variable "TAG" {
  default = "dev"
}

variable "VERSION" {
  default = "0.0.0-dev"
}

variable "COMMIT" {
  default = "none"
}

variable "DATE" {
  default = "unknown"
}

group "default" {
  targets = ["lore"]
}

group "ci" {
  targets = ["lore-ci"]
}

group "release" {
  targets = ["lore-release"]
}

target "_common" {
  context    = "."
  dockerfile = "Dockerfile"
  args = {
    VERSION = "${VERSION}"
    COMMIT  = "${COMMIT}"
    DATE    = "${DATE}"
  }
  labels = {
    "org.opencontainers.image.source"      = "https://github.com/donaldgifford/lore"
    "org.opencontainers.image.licenses"    = "Apache-2.0"
    "org.opencontainers.image.description" = "One review and history surface across GitHub orgs"
  }
}

// Stub providing default `tags` for local `docker buildx bake`. CI
// runs override this target via docker/metadata-action's
// bake-file-tags output so the bake pushes the same semver-derived
// image refs the metadata-action emits — which is what cosign then
// signs in the next step. The release target inherits from this and
// does NOT declare tags itself, so the override actually takes
// effect (with HCL inheritance, a child's tags list replaces the
// parent's, not extends it).
target "docker-metadata-action" {
  tags = [
    "${REGISTRY}:${TAG}",
    "${REGISTRY}:latest",
  ]
}

// No platforms pin — local builds target the host platform, so the
// image runs natively in a local k3d cluster on both amd64 and arm64
// hosts (`just k3d-install`).
target "lore" {
  inherits = ["_common"]
  tags     = ["${REGISTRY}:${TAG}"]
}

// CI builds are linux/amd64 only — emulated arm64 builds via QEMU on
// GitHub's ubuntu-latest runners take ~25 min and dominate PR feedback
// time. Multi-arch coverage is restored in the release target, which
// runs only on tag pushes.
target "lore-ci" {
  inherits  = ["_common"]
  tags      = ["${REGISTRY}:${TAG}-ci"]
  platforms = ["linux/amd64"]
}

target "lore-release" {
  inherits = ["_common", "docker-metadata-action"]
  // tags intentionally omitted — they come from docker-metadata-action
  // (defaults for local bake; CI overrides via metadata-action).
  platforms = [
    "linux/amd64",
    "linux/arm64",
  ]
  output = ["type=registry"]
}

// lore-ui. The design system installs from GitHub Packages, so the build
// needs NPM_TOKEN: it is read from the caller's environment as a build
// secret and mounted into the build stage's install only (ui/Dockerfile).
// `just ui-docker-build` passes it.
target "_ui" {
  context    = "ui"
  dockerfile = "Dockerfile"
  secret     = ["id=NPM_TOKEN,env=NPM_TOKEN"]
  labels = {
    "org.opencontainers.image.source"      = "https://github.com/donaldgifford/lore"
    "org.opencontainers.image.licenses"    = "Apache-2.0"
    "org.opencontainers.image.description" = "lore's UI"
    "org.opencontainers.image.version"     = "${VERSION}"
    "org.opencontainers.image.revision"    = "${COMMIT}"
  }
}

target "ui-dev" {
  inherits = ["_ui"]
  tags     = ["${UI_REGISTRY}:${TAG}"]
  output   = ["type=docker"]
}

target "ui-ci" {
  inherits  = ["_ui"]
  tags      = ["${UI_REGISTRY}:${TAG}-ci"]
  platforms = ["linux/amd64"]
}

// The lore-ui counterpart of docker-metadata-action: local defaults that
// the release workflow overrides with its own metadata-action output
// (bake-target: ui-docker-metadata-action), so the pushed refs are the
// ones cosign then signs.
target "ui-docker-metadata-action" {
  tags = [
    "${UI_REGISTRY}:${TAG}",
    "${UI_REGISTRY}:latest",
  ]
}

target "ui-release" {
  inherits = ["_ui", "ui-docker-metadata-action"]
  // tags intentionally omitted, as in lore-release.
  platforms = [
    "linux/amd64",
    "linux/arm64",
  ]
  output = ["type=registry"]
}

// The standalone fake GitHub the k3d suite runs lore against
// (test/k3d). Local and CI only: it is in no group and is never pushed.
target "fakegithub" {
  context    = "."
  dockerfile = "test/fakegithub/Dockerfile"
  tags       = ["ghcr.io/donaldgifford/lore-fakegithub:${TAG}"]
  output     = ["type=docker"]
}
