# Local development stack: Postgres and a Temporal dev server in Docker
# Compose, with the roles run from source against them.

dev_compose := "docker compose -f dev/compose.yaml"
dev_config  := "dev/lore.hcl"

# Start Postgres and the Temporal dev server, and wait until both are healthy
[group('dev')]
dev-up:
    @{{ dev_compose }} up --detach --wait
    @echo "✓ Postgres on 127.0.0.1:${LORE_DEV_PG_PORT:-5433}, Temporal on 127.0.0.1:${LORE_DEV_TEMPORAL_PORT:-7233} (UI http://127.0.0.1:${LORE_DEV_TEMPORAL_UI_PORT:-8233}), Meilisearch on http://127.0.0.1:${LORE_DEV_MEILI_PORT:-7700}"

# Stop the local stack, keeping its data
[group('dev')]
dev-down:
    @{{ dev_compose }} down

# Stop the local stack and delete its data
[group('dev')]
dev-reset:
    @{{ dev_compose }} down --volumes

# Show the local stack's containers
[group('dev')]
dev-ps:
    @{{ dev_compose }} ps

# Validate the local config
[group('dev')]
dev-validate:
    @go run ./cmd/lore config validate {{ dev_config }}

# Run the api role from source on :8080 (metrics :9090)
[group('dev')]
dev-api:
    @LISTEN_ADDR=127.0.0.1:8080 METRICS_ADDR=127.0.0.1:9090 POD_NAME=dev-api \
        TEMPORAL_ADDRESS=127.0.0.1:${LORE_DEV_TEMPORAL_PORT:-7233} TEMPORAL_NAMESPACE=lore \
        go run ./cmd/lore api --config {{ dev_config }}

# Run the ingest role from source on :8081 (metrics :9091)
[group('dev')]
dev-ingest:
    @LISTEN_ADDR=127.0.0.1:8081 METRICS_ADDR=127.0.0.1:9091 POD_NAME=dev-ingest \
        TEMPORAL_ADDRESS=127.0.0.1:${LORE_DEV_TEMPORAL_PORT:-7233} TEMPORAL_NAMESPACE=lore \
        go run ./cmd/lore ingest --config {{ dev_config }}

# Run the worker role from source on :8082 (metrics :9092)
[group('dev')]
dev-worker:
    @LISTEN_ADDR=127.0.0.1:8082 METRICS_ADDR=127.0.0.1:9092 POD_NAME=dev-worker \
        TEMPORAL_ADDRESS=127.0.0.1:${LORE_DEV_TEMPORAL_PORT:-7233} TEMPORAL_NAMESPACE=lore \
        go run ./cmd/lore worker --config {{ dev_config }}

# With `just ui-dev` beside it the app is http://localhost:5173
# (LORE_DEV_PUBLIC_URL to move it).
# Run the UI's BFF from source on :3000 against dev-api
[group('dev')]
dev-ui: dev-store-secrets
    @cd ui && PORT=3000 API_UPSTREAM=http://127.0.0.1:8080 PUBLIC_URL="${LORE_DEV_PUBLIC_URL:-http://localhost:5173}" \
        GITHUB_CLIENT_ID="$(sed -n 's/^ *client_id *= *"\(.*\)"$/\1/p' ../{{ dev_config }})" \
        UI_SESSION_KEYS="$(cat ../dev/secrets/ui/session-key)" bun run dev:server

# Write the local Postgres DSN files the config names (not secret: each
# role's password is its name, see dev/postgres/roles.sql), and make the
# keys that seal tokens and the UI's cookies locally if there are none, and
# the local Meilisearch's master key (not secret either: compose sets it)
[group('dev')]
dev-store-secrets:
    @mkdir -p dev/secrets/store
    @printf 'postgres://lore_owner:lore_owner@127.0.0.1:%s/lore?sslmode=disable\n' "${LORE_DEV_PG_PORT:-5433}" > dev/secrets/store/migrator-dsn
    @printf 'postgres://lore_writer:lore_writer@127.0.0.1:%s/lore?sslmode=disable\n' "${LORE_DEV_PG_PORT:-5433}" > dev/secrets/store/writer-dsn
    @printf 'postgres://lore_api:lore_api@127.0.0.1:%s/lore?sslmode=disable\n' "${LORE_DEV_PG_PORT:-5433}" > dev/secrets/store/api-dsn
    @mkdir -p dev/secrets/tokens dev/secrets/ui
    @test -s dev/secrets/tokens/key || (umask 077 && openssl rand -base64 32 > dev/secrets/tokens/key)
    @test -s dev/secrets/ui/session-key || (umask 077 && openssl rand -base64 48 > dev/secrets/ui/session-key)
    @mkdir -p dev/secrets/search
    @printf 'lore-dev-master-key-0123456789' > dev/secrets/search/master-key

# Apply the store schema to the local Postgres
[group('dev')]
dev-migrate: dev-store-secrets
    @go run ./cmd/lore migrate --config {{ dev_config }}
