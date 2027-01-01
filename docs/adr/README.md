# Architecture Decision Records (ADRs)

This directory contains Architecture Decision Records documenting significant
technical decisions.

## What are ADRs?

ADRs document **technical implementation decisions** for specific architectural
components. Each ADR focuses on a single decision and includes:

- **Context**: The problem or constraint that led to this decision
- **Decision**: What was chosen and why
- **Consequences**: Trade-offs, pros, and cons
- **Alternatives**: Other options that were considered

## Creating a New ADR

```bash
docz create adr "Your ADR Title"
```

## ADR Status

- **Proposed**: Under discussion, not yet approved
- **Accepted**: Approved and being implemented or already implemented
- **Deprecated**: No longer relevant or superseded
- **Superseded by ADR-XXXX**: Replaced by another ADR

<!-- BEGIN DOCZ AUTO-GENERATED -->
## All ADRs

<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
| ID | Title | Status | Date | Author | Link |
| --- | --- | --- | --- | --- | --- |
| ADR-0001 | OpenAPI 3.1 for the lore API | Accepted | 2026-12-12 | Donald Gifford | [0001-openapi-31-for-the-lore-api.md](0001-openapi-31-for-the-lore-api.md) |
| ADR-0002 | Postgres event log with projections | Accepted | 2026-12-12 | Donald Gifford | [0002-postgres-event-log-with-projections.md](0002-postgres-event-log-with-projections.md) |
| ADR-0003 | Sign in by authorising the GitHub App | Accepted | 2026-12-12 | Donald Gifford | [0003-sign-in-by-authorising-the-github-app.md](0003-sign-in-by-authorising-the-github-app.md) |
| ADR-0004 | Visibility as a cached per-person repository set | Accepted | 2026-12-12 | Donald Gifford | [0004-visibility-as-a-cached-per-person-repository-set.md](0004-visibility-as-a-cached-per-person-repository-set.md) |
| ADR-0005 | Writes to GitHub only with the acting person's token | Accepted | 2026-12-12 | Donald Gifford | [0005-writes-to-github-only-with-the-acting-persons-token.md](0005-writes-to-github-only-with-the-acting-persons-token.md) |
| ADR-0006 | Webhooks as hints, with a debounced sync as the truth | Accepted | 2026-12-12 | Donald Gifford | [0006-webhooks-as-hints-with-a-debounced-sync-as-the-truth.md](0006-webhooks-as-hints-with-a-debounced-sync-as-the-truth.md) |
| ADR-0007 | Temporal for sync, backfill and repair | Accepted | 2026-12-12 | Donald Gifford | [0007-temporal-for-sync-backfill-and-repair.md](0007-temporal-for-sync-backfill-and-repair.md) |
| ADR-0008 | Diffs fetched on demand and never stored | Accepted | 2026-12-12 | Donald Gifford | [0008-diffs-fetched-on-demand-and-never-stored.md](0008-diffs-fetched-on-demand-and-never-stored.md) |
| ADR-0009 | Meilisearch as a derived index of threads and entries | Accepted | 2026-12-15 | Donald Gifford | [0009-meilisearch-as-a-derived-index-of-threads-and-entries.md](0009-meilisearch-as-a-derived-index-of-threads-and-entries.md) |
| ADR-0010 | Sign in to lore with OIDC, and who acts on GitHub for people and agents | Proposed | 2026-12-31 | Donald Gifford | [0010-sign-in-to-lore-with-oidc-and-who-acts-on-github-for-people-and.md](0010-sign-in-to-lore-with-oidc-and-who-acts-on-github-for-people-and.md) |
<!-- markdownlint-restore -->
<!-- END DOCZ AUTO-GENERATED -->
