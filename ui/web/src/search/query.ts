// The search box's text is the whole search: facets and the People /
// Bots control edit it, so the box always says what is searched for and
// a link reproduces it. These read it as the API's parser does
// (internal/service/query.go): words split on spaces outside quotes.

// words splits a query as the API does.
export function words(q: string): string[] {
  const out: string[] = [];
  let cur = "";
  let quoted = false;
  for (const ch of q) {
    if (ch === '"') {
      quoted = !quoted;
      cur += ch;
    } else if (/\s/.test(ch) && !quoted) {
      if (cur) out.push(cur);
      cur = "";
    } else {
      cur += ch;
    }
  }
  if (cur) out.push(cur);
  return out;
}

// term writes prefix:value, quoting a value with a space in it.
export function term(prefix: string, value: string, negated = false): string {
  const v = value.replaceAll('"', "");
  return `${negated ? "-" : ""}${prefix}:${/\s/.test(v) ? `"${v}"` : v}`;
}

const same = (a: string, b: string) => a.toLowerCase() === b.toLowerCase();

// hasTerm is whether the query holds t as one of its words.
export function hasTerm(q: string, t: string): boolean {
  return words(q).some((w) => same(w, t));
}

// toggleTerm takes t out of the query when it is there, and adds it at
// the end when it is not.
export function toggleTerm(q: string, t: string): string {
  const ws = words(q);
  const kept = ws.filter((w) => !same(w, t));
  return (kept.length === ws.length ? [...ws, t] : kept).join(" ");
}

export type Bots = "all" | "people" | "bots";

const isBot = "is:bot";
const notBot = "-is:bot";

// botsOf is what the query says of bots: the last word about them wins,
// as it would were they read in order.
export function botsOf(q: string): Bots {
  let out: Bots = "all";
  for (const w of words(q)) {
    if (same(w, isBot)) out = "bots";
    else if (same(w, notBot)) out = "people";
  }
  return out;
}

// withBots writes the People / Bots control into the query: is:bot,
// -is:bot or neither.
export function withBots(q: string, bots: Bots): string {
  const kept = words(q).filter((w) => !same(w, isBot) && !same(w, notBot));
  if (bots === "bots") kept.push(isBot);
  if (bots === "people") kept.push(notBot);
  return kept.join(" ");
}

// PREFIXES is what the empty search page offers, each with an example
// that searches as written.
export const PREFIXES: readonly { prefix: string; says: string; example: string }[] = [
  { prefix: "repo:", says: "in a repository, by name or owner/name", example: "repo:acme/api retry" },
  { prefix: "org:", says: "in an account's repositories", example: "org:acme flaky" },
  { prefix: "author:", says: "opened or written by someone; @me is you", example: "author:@me is:open" },
  { prefix: "commenter:", says: "a comment by someone (comments only)", example: "commenter:@me" },
  { prefix: "assignee:", says: "assigned to someone", example: "assignee:@me is:issue" },
  { prefix: "label:", says: "with a label; quote one with spaces", example: 'label:"good first issue"' },
  { prefix: "path:", says: "a pull request changing a file or directory", example: "path:charts/lore is:merged" },
  { prefix: "is:", says: "pr, issue, open, closed, merged, draft or bot", example: "is:pr is:open -is:bot" },
  { prefix: "review:", says: "approved, changes-requested, required or none", example: "review:changes-requested" },
  { prefix: "checks:", says: "passing, failing, pending or none", example: "checks:failing is:open" },
  { prefix: "before: after:", says: "opened before or after a day", example: "after:2026-11-01 timeout" },
  { prefix: "#418", says: "a thread by number, owner/name#418, or its GitHub link", example: "acme/api#418" },
];
