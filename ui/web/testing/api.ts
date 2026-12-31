import type { Send } from "../src/api/client";
import type { InboxRow } from "../src/api/inbox";
import type { Schemas } from "../src/api/client";
import { ME, PULLS, type Pull } from "./fixtures";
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

// fullSha is a short fixture commit id as the API gives one.
export const fullSha = (short: string) => short.padEnd(40, "0");

const urlOf = (p: Pull) => `https://github.com/${p.owner}/${p.repo}/pull/${p.number}`;

export function toPull(p: Pull): Schemas["Pull"] {
  const row = toRow(p);
  return {
    repository: row.repository,
    number: p.number,
    title: p.title,
    body: p.body,
    author: row.author,
    is_author: p.author === ME,
    state: p.state,
    draft: p.draft,
    base_ref: p.base,
    base_sha: fullSha("ba5e"),
    head_ref: p.head,
    head_sha: fullSha(p.headSha),
    checks: p.checks,
    review_decision: p.review,
    labels: row.labels,
    additions: p.additions,
    deletions: p.deletions,
    changed_files: p.files,
    created_at: p.updatedAt,
    last_activity_at: p.updatedAt,
    url: urlOf(p),
    viewer_can_push: true,
    actions_enabled: true,
  };
}

// toThread is a fixture pull request as the thread page's header.
export function toThread(p: Pull): Schemas["Thread"] {
  const pull = toPull(p);
  return {
    repository: pull.repository,
    number: p.number,
    kind: "pull",
    title: p.title,
    body: p.body,
    bodies_stored: true,
    author: pull.author,
    state: p.state,
    draft: p.draft,
    labels: pull.labels,
    assignees: [],
    comments: p.comments.length,
    created_at: p.updatedAt,
    last_activity_at: p.updatedAt,
    url: pull.url,
  };
}

// toEntries is a fixture pull request's conversation: its opening, then
// one review holding its line comments.
export function toEntries(p: Pull): Schemas["Entry"][] {
  const comments = toComments(p);
  const opened: Schemas["Entry"] = { id: "opened", kind: "event", event: "opened", at: p.updatedAt, author: { login: p.author, bot: p.bot } };
  if (comments.length === 0) return [opened];
  const first = comments[0]!;
  return [opened, { id: "review-1", kind: "review", at: first.created_at, author: first.author, body: "", review_state: "commented", comments }];
}

// ThreadFixture replaces what the fake says of one thread.
export interface ThreadFixture {
  thread: Schemas["Thread"];
  entries: Schemas["Entry"][];
}

function toComments(p: Pull): Schemas["ReviewComment"][] {
  const first = new Map<string, number>();
  return p.comments.map((c, i) => {
    const place = `${c.path}:${c.side}:${c.line}`;
    const root = first.get(place);
    if (root === undefined) first.set(place, i + 1);
    return {
      id: i + 1,
      author: { login: c.author, bot: false },
      body: c.body,
      path: c.path,
      side: c.side === "deletions" ? "LEFT" : "RIGHT",
      line: c.line,
      original_line: c.line,
      commit_sha: fullSha(p.headSha),
      ...(root === undefined ? {} : { in_reply_to_id: root }),
      diff_hunk: "@@",
      outdated: false,
      created_at: c.at,
      updated_at: c.at,
    };
  });
}

export interface FakeApi {
  fetch: Send;
  // requests is every path and query asked for, in order, and writes
  // the same for PUTs, each with what was sent.
  requests: string[];
  writes: { path: string; body: unknown }[];
  // drafts and viewed are what the API holds, by pull request id and
  // head commit. They outlive the app, as the server's do.
  drafts: Map<string, Schemas["DraftInput"]>;
  viewed: Map<string, Set<string>>;
  // reviews is what was sent to GitHub, by pull request id, in order.
  reviews: { id: string; review: Schemas["ReviewInput"] }[];
}

// Refusal is a problem the fake answers a review with instead of
// sending it.
export interface Refusal {
  status: number;
  code: string;
  detail?: string;
  head_sha?: string;
  changes_url?: string;
}

export interface FakeApiOptions {
  pulls?: readonly Pull[];
  // fail answers every call with this status until it is cleared.
  fail?: { status: number } | undefined;
  // partial is the ids of pull requests whose diff GitHub refused: the
  // answer is marked partial, with one file left out.
  partial?: readonly string[];
  // comments replaces a pull request's review comments, by id.
  comments?: Record<string, Schemas["ReviewComment"][]>;
  // refuse answers every review with this problem until it is cleared.
  refuse?: Refusal | undefined;
  // lag is the worker not having read a reviewed pull request yet: the
  // header does not say the person reviewed it.
  lag?: boolean;
  // header changes what a pull request's header says, by id.
  header?: Record<string, Partial<Schemas["Pull"]>>;
  // threads are issues and pull requests the thread page reads, by id,
  // beside the fixture pull requests.
  threads?: Record<string, ThreadFixture>;
  // search is what /meta and /search say: on, with the fixture pull
  // requests and their comments, unless it says otherwise.
  search?: SearchFixture;
  // status replaces the status the fake reports.
  status?: Schemas["Status"];
}

// STATUS is a lore that is healthy and caught up.
export const STATUS: Schemas["Status"] = {
  state: "operational",
  checked_at: new Date(0).toISOString(),
  components: [
    { id: "api", state: "operational", summary: "answering" },
    { id: "postgres", state: "operational", summary: "answering" },
    { id: "webhooks", state: "operational", summary: "receiving", at: new Date(0).toISOString() },
    { id: "sync", state: "operational", summary: "nothing waiting" },
  ],
};

// SYNC_STATUS is the admin's detail of the fixture repositories.
export const SYNC_STATUS: Schemas["SyncStatus"] = {
  installations: [
    {
      id: 100,
      app: "lore-dev",
      account: "acme-platform",
      last_repair_at: new Date(0).toISOString(),
      last_repair_error: "",
      budget: { resources: [{ name: "core", limit: 5000, remaining: 4200, reset_at: new Date(0).toISOString() }] },
      repositories: [{ repository: { id: 1, owner: "acme-platform", name: "gateway" }, backfill: "running" }],
    },
  ],
};

// SearchFixture changes how the fake searches.
export interface SearchFixture {
  // off is lore without a search block: /meta says so, /search is 501.
  off?: boolean;
  // refuse answers every search with this problem until it is cleared.
  refuse?: Refusal | undefined;
  // threads and comments replace what is searched.
  threads?: Schemas["ThreadHit"][];
  comments?: Schemas["CommentHit"][];
  // threadsTotal claims more threads than are listed: past what the API
  // pages through.
  threadsTotal?: number;
}

// toThreadHit is a fixture pull request as a search finds it.
export function toThreadHit(p: Pull): Schemas["ThreadHit"] {
  const row = toRow(p);
  const { reason: _, ...fields } = row;
  return { ...fields, kind: "pull", created_at: p.updatedAt, title_segments: [{ text: p.title, mark: false }], snippet: [], named: false };
}

// toCommentHits is a fixture pull request's comments as a search finds
// them: each in the review the thread page shows them under.
export function toCommentHits(p: Pull): Schemas["CommentHit"][] {
  const row = toRow(p);
  return p.comments.map((c) => ({
    id: "review-1",
    repository: row.repository,
    number: p.number,
    thread_title: p.title,
    thread_state: p.state,
    thread_kind: "pull",
    author: { login: c.author, bot: false },
    created_at: c.at,
    snippet: [{ text: c.body, mark: false }],
  }));
}

// searchOf answers /search over hits: every word not a prefix must be in
// a hit's text, is: and repo: narrow, and the first match is marked.
function searchOf(url: URL, fixture: SearchFixture, pulls: readonly Pull[]): Response {
  const q = url.searchParams.get("q") ?? "";
  const tab = url.searchParams.get("in") === "comments" ? "comments" : "threads";
  const sort = url.searchParams.get("sort") ?? "relevance";
  const ws = q.split(/\s+/).filter(Boolean);
  const textWords = ws.filter((w) => !/^-?[a-z]+:/.test(w)).map((w) => w.toLowerCase());
  const has = (w: string) => ws.some((x) => x.toLowerCase() === w);
  const repo = ws.find((w) => w.startsWith("repo:"))?.slice(5).toLowerCase();
  const fits = (h: { repository: { owner: string; name: string }; author: { bot: boolean } }, text: string, kind: string, state: string) =>
    textWords.every((w) => text.toLowerCase().includes(w)) &&
    (!has("is:bot") || h.author.bot) &&
    (!has("-is:bot") || !h.author.bot) &&
    (!has("is:pr") || kind === "pull") &&
    (!has("is:issue") || kind === "issue") &&
    (!has("is:open") || state === "open") &&
    (!repo || `${h.repository.owner}/${h.repository.name}`.toLowerCase() === repo);
  const mark = (text: string): Schemas["Segment"][] => {
    const w = textWords[0];
    const i = w ? text.toLowerCase().indexOf(w) : -1;
    if (!w || i < 0) return [{ text, mark: false }];
    return [{ text: text.slice(0, i), mark: false }, { text: text.slice(i, i + w.length), mark: true }, { text: text.slice(i + w.length), mark: false }].filter((x) => x.text !== "");
  };
  const threads = (fixture.threads ?? pulls.map(toThreadHit))
    .filter((h) => fits(h, `${h.title} ${h.snippet.map((x) => x.text).join("")}`, h.kind, h.state))
    .map((h) => ({ ...h, title_segments: mark(h.title) }));
  const comments = (fixture.comments ?? pulls.flatMap(toCommentHits))
    .filter((h) => fits(h, h.snippet.map((x) => x.text).join(""), h.thread_kind, h.thread_state))
    .map((h) => ({ ...h, snippet: mark(h.snippet.map((x) => x.text).join("")) }));
  if (sort === "updated") threads.sort((a, b) => b.last_activity_at.localeCompare(a.last_activity_at));
  const list: readonly unknown[] = tab === "threads" ? threads : comments;
  const limit = Number(url.searchParams.get("limit") ?? 20);
  const from = Number(url.searchParams.get("page_token") ?? 0);
  const next = from + limit < list.length ? String(from + limit) : undefined;
  const counts = (values: string[]) => [...new Set(values)].map((value) => ({ value, count: values.filter((v) => v === value).length }));
  const facetOf: { author: { login: string; bot: boolean }; repository: Schemas["RepositoryRef"] }[] = tab === "threads" ? threads : comments;
  const repos = new Map(facetOf.map((h) => [h.repository.id, h.repository]));
  const result: Schemas["SearchResult"] = {
    query: { text: textWords.join(" "), filters: [], refs: [] },
    in: tab,
    threads_total: fixture.threadsTotal ?? threads.length,
    comments_total: comments.length,
    facets: {
      kind: counts(tab === "threads" ? threads.map((h) => h.kind) : comments.map((h) => h.thread_kind)),
      state: counts(tab === "threads" ? threads.map((h) => h.state) : comments.map((h) => h.thread_state)),
      bot: counts(facetOf.map((h) => String(h.author.bot))),
      author: counts(facetOf.map((h) => h.author.login)),
      label: counts(tab === "threads" ? threads.flatMap((h) => h.labels.map((l) => l.name)) : []),
      repository: [...repos.values()].map((repository) => ({ repository, count: facetOf.filter((h) => h.repository.id === repository.id).length })),
    },
    ...(tab === "threads" ? { threads: threads.slice(from, from + limit) } : { comments: comments.slice(from, from + limit) }),
    ...(next ? { next_page_token: next } : {}),
  };
  return Response.json(result);
}

const problem = (status: number, code: string) =>
  new Response(JSON.stringify({ type: "about:blank", title: code, status, code }), { status, headers: { "content-type": "application/problem+json" } });

// fakeApi answers the inbox and review operations from the fixtures,
// paging and narrowing as the API does, and keeps the drafts and viewed
// marks it is sent. opts can be changed while it runs.
export function fakeApi(opts: FakeApiOptions = {}): FakeApi {
  const requests: string[] = [];
  const writes: FakeApi["writes"] = [];
  const drafts: FakeApi["drafts"] = new Map();
  const viewed: FakeApi["viewed"] = new Map();
  const reviews: FakeApi["reviews"] = [];
  // approved is the pull requests the person has approved: as the
  // worker would have it, they are done and no longer want a review.
  const approved = new Set<string>();
  const viewOf = (p: Pull) => (approved.has(p.id) ? "done" : p.view);
  // mine is the person's own review of each pull request they reviewed.
  const mine = new Map<string, Schemas["ViewerReview"]>();
  const stateOf = { APPROVE: "approved", REQUEST_CHANGES: "changes_requested", COMMENT: "commented" } as const;

  const review = (url: URL, method: string, body: unknown): Response | undefined => {
    const m = /^\/api\/v1\/repos\/([^/]+)\/([^/]+)\/pulls\/(\d+)(\/[a-z]+)?$/.exec(url.pathname);
    if (!m) return undefined;
    const id = `${m[1]}/${m[2]}/${m[3]}`;
    const p = (opts.pulls ?? PULLS).find((pull) => pull.id.toLowerCase() === id.toLowerCase());
    if (!p) return problem(404, "not_found");
    const head = fullSha(p.headSha);
    const key = (sha: string) => `${p.id}@${sha}`;
    const draftOf = (sha: string): Schemas["Draft"] => {
      const d = drafts.get(key(sha));
      return { head_sha: sha, body: d?.body ?? "", comments: d?.comments ?? [], viewed: [...(viewed.get(key(sha)) ?? [])].sort(), ...(d ? { updated_at: new Date(0).toISOString() } : {}) };
    };
    switch (`${method} ${m[4] ?? ""}`) {
      case "GET ":
        return Response.json({ ...toPull(p), ...(mine.has(p.id) && !opts.lag ? { viewer_review: mine.get(p.id) } : {}), ...opts.header?.[p.id] });
      case "POST /reviews": {
        const input = body as Schemas["ReviewInput"];
        if (opts.refuse) {
          const { status, code, ...rest } = opts.refuse;
          return new Response(JSON.stringify({ type: "about:blank", title: code, status, code, ...rest }), { status, headers: { "content-type": "application/problem+json" } });
        }
        reviews.push({ id: p.id, review: input });
        drafts.delete(key(input.head_sha));
        if (input.event === "APPROVE") approved.add(p.id);
        const sent: Schemas["Sent"] = { id: 9000 + reviews.length, url: `${urlOf(p)}#pullrequestreview-${9000 + reviews.length}`, state: input.event, at: new Date().toISOString() };
        // A verdict stands whatever is commented after it.
        if (input.event !== "COMMENT" || (mine.get(p.id)?.state ?? "commented") === "commented") mine.set(p.id, { state: stateOf[input.event], commit_sha: input.head_sha, submitted_at: sent.at });
        return Response.json(sent, { status: 201 });
      }
      case "GET /diff": {
        const partial = opts.partial?.includes(p.id) ?? false;
        return Response.json({
          base_sha: fullSha("ba5e"),
          head_sha: head,
          patch: p.patch,
          partial,
          omitted: partial ? [{ path: "db/huge.sql", status: "modified", additions: 90000, deletions: 0 }] : [],
          more_files: false,
          url: `${urlOf(p)}/files`,
        });
      }
      case "GET /comments":
        return Response.json({ items: opts.comments?.[p.id] ?? toComments(p) });
      case "GET /draft":
        return Response.json(draftOf(url.searchParams.get("head_sha") ?? ""));
      case "PUT /draft": {
        const input = body as Schemas["DraftInput"];
        if (input.body === "" && input.comments.length === 0) drafts.delete(key(input.head_sha));
        else drafts.set(key(input.head_sha), input);
        return Response.json(draftOf(input.head_sha));
      }
      case "PUT /viewed": {
        const input = body as Schemas["ViewedInput"];
        const paths = viewed.get(key(input.head_sha)) ?? new Set<string>();
        if (input.viewed) paths.add(input.path);
        else paths.delete(input.path);
        viewed.set(key(input.head_sha), paths);
        return Response.json({ head_sha: input.head_sha, viewed: [...paths].sort() });
      }
    }
    return problem(404, "not_found");
  };

  // thread answers getThread and listEntries. A token is where the next
  // page starts (f) or where the previous one ends (b).
  const thread = (url: URL): Response | undefined => {
    const m = /^\/api\/v1\/repos\/([^/]+)\/([^/]+)\/threads\/(\d+)(\/entries)?$/.exec(url.pathname);
    if (!m) return undefined;
    const id = `${m[1]}/${m[2]}/${m[3]}`.toLowerCase();
    const fixture =
      Object.entries(opts.threads ?? {}).find(([k]) => k.toLowerCase() === id)?.[1] ??
      ((p) => (p ? { thread: toThread(p), entries: toEntries(p) } : undefined))((opts.pulls ?? PULLS).find((p) => p.id.toLowerCase() === id));
    if (!fixture) return problem(404, "not_found");
    if (!m[4]) return Response.json(fixture.thread);
    const all = fixture.entries;
    const limit = Number(url.searchParams.get("limit") ?? 50);
    const token = url.searchParams.get("page_token");
    let start = 0;
    let end: number;
    if (token?.startsWith("b")) {
      end = Number(token.slice(1));
      start = Math.max(0, end - limit);
    } else {
      if (token) start = Number(token.slice(1));
      else if (url.searchParams.get("at")) start = Math.max(0, all.findIndex((e) => e.id === url.searchParams.get("at")));
      end = Math.min(all.length, start + limit);
    }
    return Response.json({
      items: all.slice(start, end),
      ...(end < all.length ? { next_page_token: `f${end}` } : {}),
      ...(start > 0 ? { previous_page_token: `b${start}` } : {}),
    });
  };

  const handle = async (request: Request): Promise<Response> => {
    const url = new URL(request.url);
    requests.push(`${url.pathname}${url.search}`);
    const writing = request.method === "PUT" || request.method === "POST";
    const body: unknown = writing ? await request.json() : undefined;
    if (request.method === "PUT") writes.push({ path: url.pathname, body });
    if (opts.fail) {
      return problem(opts.fail.status, opts.fail.status === 401 ? "unauthenticated" : "unavailable");
    }
    const owner = url.searchParams.get("owner")?.toLowerCase();
    const repo = url.searchParams.get("repo")?.toLowerCase();
    const author = url.searchParams.get("author");
    const all = opts.pulls ?? PULLS;
    const pulls = all.filter((p) => (!author || p.bot === (author === "bots")) && (!owner || p.owner.toLowerCase() === owner) && (!repo || p.repo.toLowerCase() === repo));

    const search = opts.search ?? {};
    if (url.pathname === "/api/v1/status") return Response.json(opts.status ?? STATUS);
    if (url.pathname === "/api/v1/status/sync") return Response.json(SYNC_STATUS);
    if (url.pathname === "/api/v1/meta") {
      return Response.json({ version: "test", commit: "test", built_at: new Date(0).toISOString(), search: !search.off });
    }
    if (url.pathname === "/api/v1/search") {
      if (search.off) return problem(501, "search_disabled");
      if (search.refuse) {
        const { status, code, ...rest } = search.refuse;
        return new Response(JSON.stringify({ type: "about:blank", title: code, status, code, ...rest }), { status, headers: { "content-type": "application/problem+json" } });
      }
      return searchOf(url, search, all);
    }
    if (url.pathname === "/api/v1/inbox") {
      return Response.json({ views: VIEWS.map((v) => ({ id: v.id, count: pulls.filter((p) => viewOf(p) === v.id).length })) });
    }
    const view = /^\/api\/v1\/inbox\/([a-z-]+)$/.exec(url.pathname)?.[1];
    if (view && VIEWS.some((v) => v.id === view)) {
      const rows = pulls.filter((p) => viewOf(p) === view).map(toRow);
      const limit = Number(url.searchParams.get("limit") ?? 50);
      const from = Number(url.searchParams.get("page_token") ?? 0);
      const next = from + limit < rows.length ? String(from + limit) : undefined;
      return Response.json({ items: rows.slice(from, from + limit), ...(next ? { next_page_token: next } : {}) });
    }
    const facets = /^\/api\/v1\/inbox\/([a-z-]+)\/repositories$/.exec(url.pathname)?.[1];
    if (facets) {
      const items = new Map<string, Schemas["InboxRepository"]>();
      for (const p of all.filter((pull) => viewOf(pull) === facets)) {
        const key = `${p.owner}/${p.repo}`;
        const item = items.get(key) ?? { repository: toRow(p).repository, people: 0, bots: 0 };
        item[p.bot ? "bots" : "people"]++;
        items.set(key, item);
      }
      return Response.json({ items: [...items.entries()].sort(([a], [b]) => a.localeCompare(b)).map(([, item]) => item) });
    }
    return review(url, request.method, body) ?? thread(url) ?? problem(404, "not_found");
  };
  return { requests, writes, drafts, viewed, reviews, fetch: handle };
}
