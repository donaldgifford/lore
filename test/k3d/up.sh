#!/usr/bin/env bash
#
# Bring up what the k3d suite runs against: Postgres, a Temporal dev
# server, an OpenBao dev server and the fake GitHub in one namespace,
# then the chart with the images built from this tree.
#
# The images must be in the local Docker daemon already (just
# k3d-e2e-images). Safe to run again: everything is applied, not created.
#
# Usage: up.sh [--fresh]
#   --fresh  delete the namespace first. The suite needs it: it walks a
#            first day, and a stack that has had one is not at the start.

set -euo pipefail

readonly CLUSTER="${LORE_K3D_CLUSTER:-lore}"
readonly NAMESPACE="${LORE_K3D_NAMESPACE:-lore}"
readonly RELEASE="lore"
readonly SECRET="lore-e2e"
readonly IMAGES=(
  "ghcr.io/donaldgifford/lore:dev"
  "ghcr.io/donaldgifford/lore-ui:dev"
  "ghcr.io/donaldgifford/lore-fakegithub:dev"
)

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
readonly ROOT
readonly MANIFESTS="${ROOT}/test/k3d/manifests"

err() {
  echo "k3d-e2e: $*" >&2
}

kube() {
  kubectl --context "k3d-${CLUSTER}" --namespace "${NAMESPACE}" "$@"
}

#######################################
# Make the one Secret the release and the fake read. Nothing in it is a
# real credential: the fake accepts any App key, and its OAuth client
# secret is a constant of test/fakegithub.
#######################################
make_secret() {
  local dir
  dir="$(mktemp -d)"
  # shellcheck disable=SC2064
  trap "rm -rf '${dir}'" RETURN

  openssl genrsa -out "${dir}/private-key.pem" 2048 2>/dev/null
  openssl rand -hex 24 > "${dir}/webhook-secret"
  openssl rand -hex 32 > "${dir}/session-keys"
  printf 'fake-client-secret' > "${dir}/client-secret"
  openssl rand -hex 24 > "${dir}/master-key"

  local role
  for role in owner:migrator writer:writer api:api; do
    printf 'postgres://lore_%s:lore_%s@postgres:5432/lore?sslmode=disable' \
      "${role%%:*}" "${role%%:*}" > "${dir}/${role##*:}-dsn"
  done

  kube create secret generic "${SECRET}" --from-file="${dir}" \
    --dry-run=client --output=yaml | kube apply --filename=- >/dev/null
}

#######################################
# Give the dev OpenBao what the api role needs: the transit key, a
# policy over it, and a Kubernetes auth role bound to the api role's
# ServiceAccount and the audience the chart projects. Safe to run again.
#######################################
setup_openbao() {
  # OpenBao reviews the api role's token with its own: it may ask the
  # API server whether a token is genuine, and nothing more.
  kubectl --context "k3d-${CLUSTER}" create clusterrolebinding "openbao-${NAMESPACE}-tokenreview" \
    --clusterrole=system:auth-delegator --serviceaccount="${NAMESPACE}:openbao" \
    --dry-run=client --output=yaml | kubectl --context "k3d-${CLUSTER}" apply --filename=- >/dev/null

  # shellcheck disable=SC2016 # expanded by the shell in the pod
  kube exec -i deployment/openbao -- env BAO_ADDR=http://127.0.0.1:8200 BAO_TOKEN=root sh -euc '
    bao secrets list | grep -q "^transit/" || bao secrets enable transit >/dev/null
    bao read transit/keys/lore-tokens >/dev/null 2>&1 || bao write -f transit/keys/lore-tokens >/dev/null
    printf "%s\n" \
      "path \"transit/encrypt/lore-tokens\" { capabilities = [\"update\"] }" \
      "path \"transit/decrypt/lore-tokens\" { capabilities = [\"update\"] }" |
      bao policy write lore-api - >/dev/null
    bao auth list | grep -q "^kubernetes/" || bao auth enable kubernetes >/dev/null
    bao write auth/kubernetes/config kubernetes_host=https://kubernetes.default.svc >/dev/null
    bao write auth/kubernetes/role/lore-api \
      bound_service_account_names=lore-api bound_service_account_namespaces="$0" \
      audience=openbao token_policies=lore-api token_ttl=1h >/dev/null
  ' "${NAMESPACE}"
}

main() {
  local fresh="false"
  if [[ "${1:-}" == "--fresh" ]]; then
    fresh="true"
  elif [[ $# -gt 0 ]]; then
    err "unknown argument: $1"
    exit 2
  fi

  if ! k3d cluster list "${CLUSTER}" >/dev/null 2>&1; then
    # The caller's current context is left as it is: everything below
    # names the cluster's own.
    k3d cluster create "${CLUSTER}" --wait --kubeconfig-switch-context=false
  fi
  k3d image import "${IMAGES[@]}" --cluster "${CLUSTER}"

  if [[ "${fresh}" == "true" ]]; then
    kubectl --context "k3d-${CLUSTER}" delete namespace "${NAMESPACE}" --ignore-not-found --wait >/dev/null
  fi
  kubectl --context "k3d-${CLUSTER}" create namespace "${NAMESPACE}" \
    --dry-run=client --output=yaml | kubectl --context "k3d-${CLUSTER}" apply --filename=- >/dev/null

  # The Secret is made once: a new webhook secret under a running fake
  # would not be the one it signs with.
  if ! kube get secret "${SECRET}" >/dev/null 2>&1; then
    make_secret
  fi
  kube create configmap postgres-roles --from-file="${ROOT}/dev/postgres/roles.sql" \
    --dry-run=client --output=yaml | kube apply --filename=- >/dev/null
  kube apply --filename="${MANIFESTS}" >/dev/null

  if ! kube wait --for=condition=Available --timeout=180s \
    deployment/postgres deployment/temporal deployment/fakegithub deployment/openbao; then
    err "Postgres, Temporal, the fake GitHub or OpenBao did not become ready"
    kube get pods >&2
    exit 1
  fi
  setup_openbao

  # --wait holds until the migrate hook has run and every role is ready.
  if ! helm upgrade --install "${RELEASE}" "${ROOT}/charts/lore" \
    --kube-context "k3d-${CLUSTER}" --namespace "${NAMESPACE}" \
    --values "${ROOT}/test/k3d/values.yaml" --wait --timeout 5m; then
    err "the release did not become ready"
    kube get pods >&2
    kube logs --selector app.kubernetes.io/name=lore --all-containers --tail=40 --prefix >&2 || true
    exit 1
  fi
  echo "✓ lore is up in the k3d cluster ${CLUSTER}, namespace ${NAMESPACE}"
}

main "$@"
