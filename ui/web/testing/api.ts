import type { Send } from "../src/api/client";
import type { InboxRow } from "../src/api/inbox";
import { PULLS, type Pull } from "../src/mock/data";
import { VIEWS } from "../src/views/views";

// The fixtures as the API would answer with them: the same pull
// requests the mockup was drawn from, in the API's shapes.

export function toRow(p: Pull): InboxRow {
  return {
    repository: { id: hash(`${p.owner}/${p.repo}`), owner: p.owner, name: p.repo },
    number: p.number,
    title: p.title,
    author: { login: p.author, bot: p.bot },
    state: p.state,
    draft: p.draft,
    checks: p.checks,
    review_decision: p.review,
    labels: p.labels.map((name) => ({ name, color: "" })),
    additions: p.additions,
    deletions: p.deletions,
    changed_files: p.files,
    head_sha: p.headSha,
    last_activity_at: p.updatedAt,
    reason: p.reason,
  };
}

function hash(s: string): number {
  let h = 7;
  for (const c of s) h = (h * 31 + c.charCodeAt(0)) % 1_000_003;
  return h;
}

export interface FakeApi {
  fetch: Send;
  // requests is every path and query asked for, in order.
  requests: string[];
}

export interface FakeApiOptions {
  pulls?: readonly Pull[];
  // fail answers every inbox call with this status until it is cleared.
  fail?: { status: number } | undefined;
}

const problem = (status: number, code: string) =>
  new Response(JSON.stringify({ type: "about:blank", title: code, status, code }), { status, headers: { "content-type": "application/problem+json" } });

// fakeApi answers the inbox operations from the fixtures, paging and
// narrowing as the API does. opts can be changed while it runs.
export function fakeApi(opts: FakeApiOptions = {}): FakeApi {
  const requests: string[] = [];
  const handle = (request: Request): Response => {
    const url = new URL(request.url);
    requests.push(`${url.pathname}${url.search}`);
    if (opts.fail) {
      return problem(opts.fail.status, opts.fail.status === 401 ? "unauthenticated" : "unavailable");
    }
    const owner = url.searchParams.get("owner")?.toLowerCase();
    const repo = url.searchParams.get("repo")?.toLowerCase();
    const pulls = (opts.pulls ?? PULLS).filter((p) => (!owner || p.owner.toLowerCase() === owner) && (!repo || p.repo.toLowerCase() === repo));

    if (url.pathname === "/api/v1/inbox") {
      return Response.json({ views: VIEWS.map((v) => ({ id: v.id, count: pulls.filter((p) => p.view === v.id).length })) });
    }
    const view = /^\/api\/v1\/inbox\/([a-z-]+)$/.exec(url.pathname)?.[1];
    if (view && VIEWS.some((v) => v.id === view)) {
      const rows = pulls.filter((p) => p.view === view).map(toRow);
      const limit = Number(url.searchParams.get("limit") ?? 50);
      const from = Number(url.searchParams.get("page_token") ?? 0);
      const next = from + limit < rows.length ? String(from + limit) : undefined;
      return Response.json({ items: rows.slice(from, from + limit), ...(next ? { next_page_token: next } : {}) });
    }
    return problem(404, "not_found");
  };
  return { requests, fetch: (request) => Promise.resolve(handle(request)) };
}
