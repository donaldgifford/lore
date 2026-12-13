// Package e2e holds lore's end-to-end suite: ingest, the outbox
// dispatcher and the worker running in one process against a real
// Postgres, a Temporal dev server and the fake GitHub. The tests are
// behind the integration build tag (just test-integration) and need
// Docker.
package e2e
