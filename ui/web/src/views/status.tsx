import { StatusBadge, StatusBanner, StatusComponents } from "@donaldgifford/design-system/blocks/status";
import { Time } from "@donaldgifford/design-system/blocks/time";
import { Badge } from "@donaldgifford/design-system/components/badge";
import { Card } from "@donaldgifford/design-system/components/card";
import { Skeleton } from "@donaldgifford/design-system/components/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@donaldgifford/design-system/components/table";
import { RouteErrorLayout } from "@donaldgifford/design-system/shell/route-error";
import { Link } from "@tanstack/react-router";

import type { Schemas } from "../api/client";
import { useStatus, useStatusViewer, useSyncStatus } from "../api/status";

type ComponentId = Schemas["StatusComponent"]["id"];

// NAMES are the components as the page names them.
export const NAMES: Record<ComponentId, string> = {
  api: "API",
  postgres: "Postgres",
  temporal: "Temporal",
  workers: "Workers",
  webhooks: "Webhooks",
  sync: "Sync",
  repair: "Repair",
  backfill: "Backfill",
  github_budget: "GitHub budget",
  openbao: "OpenBao",
  search: "Search",
};

// StatusView is lore's status page: whether it is healthy and caught up,
// for anyone who can reach it, signed in or not (IMPL-0002 question 12).
// An admin also sees each installation and repository below it.
export function StatusView() {
  const status = useStatus();
  const viewer = useStatusViewer();
  const admin = viewer.data?.admin === true;
  return (
    <main className="mx-auto max-w-3xl space-y-5 p-6">
      <header className="flex items-baseline justify-between gap-3">
        <h1 className="text-lg font-medium">lore status</h1>
        <Link to="/" search={{ view: "needs-review" }} className="text-sm text-muted-foreground hover:underline">
          {viewer.data ? "Back to lore" : "Sign in"}
        </Link>
      </header>
      {status.isPending ? (
        <div role="status" aria-label="Loading" className="space-y-3">
          <Skeleton className="h-16 w-full" />
          <Skeleton className="h-64 w-full" />
        </div>
      ) : status.isError && !status.data ? (
        <RouteErrorLayout title="The status did not load" message={status.error.message} onRetry={() => void status.refetch()} />
      ) : (
        <>
          <StatusBanner
            state={status.data.state}
            note={
              status.data.checked_at ? (
                <>
                  Checked <Time iso={status.data.checked_at} style="relative" />
                </>
              ) : (
                "Not checked yet: lore checks every 30 seconds."
              )
            }
          />
          <Card className="py-0">
            <StatusComponents
              items={status.data.components.map((c) => ({
                name: NAMES[c.id],
                state: c.state,
                detail: (
                  <>
                    {c.summary}
                    {c.at ? (
                      <>
                        {" · "}
                        <Time iso={c.at} style="relative" />
                      </>
                    ) : null}
                  </>
                ),
              }))}
            />
          </Card>
        </>
      )}
      {admin ? <SyncDetail /> : null}
    </main>
  );
}

const backfillTone = { done: "success", running: "warning", pending: "muted" } as const;

// SyncDetail is the admin's view: each installation with its repair and
// budget, and each repository with its backfill.
function SyncDetail() {
  const sync = useSyncStatus(true);
  if (sync.isPending) return <Skeleton className="h-40 w-full" />;
  if (sync.isError) return <RouteErrorLayout title="The sync status did not load" message={sync.error.message} onRetry={() => void sync.refetch()} />;
  return (
    <section aria-label="Installations" className="space-y-4">
      <h2 className="text-sm font-medium">Installations</h2>
      {sync.data.installations.map((ins) => (
        <Card key={ins.id} className="space-y-3 p-4">
          <div className="flex flex-wrap items-center gap-2 text-sm">
            <span className="font-mono font-medium">{ins.account}</span>
            <span className="text-muted-foreground">{ins.app}</span>
            {ins.last_repair_error ? <StatusBadge state="down" /> : null}
            <span className="ml-auto text-xs text-muted-foreground">
              {ins.last_repair_at ? (
                <>
                  Repaired <Time iso={ins.last_repair_at} style="relative" />
                </>
              ) : (
                "Not repaired yet"
              )}
            </span>
          </div>
          {ins.last_repair_error ? <p className="text-xs text-destructive">{ins.last_repair_error}</p> : null}
          {ins.budget ? (
            <p className="flex flex-wrap gap-x-4 font-mono text-xs text-muted-foreground">
              {ins.budget.resources.map((r) => (
                <span key={r.name}>
                  {r.name} {r.remaining.toLocaleString()} of {r.limit.toLocaleString()}, resets <Time iso={r.reset_at} style="relative" />
                </span>
              ))}
              {ins.budget.retry_at ? (
                <span>
                  paused until <Time iso={ins.budget.retry_at} style="relative" />
                </span>
              ) : null}
            </p>
          ) : (
            <p className="text-xs text-muted-foreground">Budget unknown: Temporal did not answer.</p>
          )}
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Repository</TableHead>
                <TableHead>Backfill</TableHead>
                <TableHead className="text-right">Finished</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {ins.repositories.map((r) => (
                <TableRow key={r.repository.id}>
                  <TableCell className="font-mono">
                    {r.repository.owner}/{r.repository.name}
                  </TableCell>
                  <TableCell>
                    <Badge variant={backfillTone[r.backfill]}>{r.backfill}</Badge>
                  </TableCell>
                  <TableCell className="text-right text-xs text-muted-foreground">{r.backfill_done_at ? <Time iso={r.backfill_done_at} style="relative" /> : null}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </Card>
      ))}
    </section>
  );
}
