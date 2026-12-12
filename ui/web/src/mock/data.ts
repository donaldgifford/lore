// Fixture data for the mockup. The shapes here are a first guess at what
// the API returns for the inbox and the review screen; nothing is fetched.
import { patches } from "./patches.gen";

export const ME = "donaldgifford";

export type ViewId = "needs-review" | "changed-since" | "mine-attention" | "mine-waiting" | "mine-ready" | "mine-drafts" | "assigned" | "done";

export interface View {
  id: ViewId;
  label: string;
  group: "Review" | "Mine" | "Other";
  empty: string;
}

export const VIEWS: readonly View[] = [
  { id: "needs-review", label: "Needs my review", group: "Review", empty: "Nothing is waiting on your review." },
  { id: "changed-since", label: "Changes since my review", group: "Review", empty: "Nothing you reviewed has moved." },
  { id: "mine-attention", label: "Needs attention", group: "Mine", empty: "None of your pull requests needs you." },
  { id: "mine-waiting", label: "Waiting on others", group: "Mine", empty: "Nothing of yours is waiting on a reviewer." },
  { id: "mine-ready", label: "Ready", group: "Mine", empty: "Nothing of yours is approved and green." },
  { id: "mine-drafts", label: "Drafts", group: "Mine", empty: "You have no open drafts." },
  { id: "assigned", label: "Assigned and mentioned", group: "Other", empty: "Nothing is assigned to you or mentions you." },
  { id: "done", label: "Recently done", group: "Other", empty: "Nothing merged, closed or approved in the last 14 days." },
];

export type Checks = "passing" | "failing" | "pending";
export type ReviewDecision = "approved" | "changes_requested" | "review_required";
export type PullState = "open" | "merged" | "closed";
export type Side = "additions" | "deletions";

export interface ReviewComment {
  id: string;
  author: string;
  path: string;
  side: Side;
  line: number;
  body: string;
  at: string;
}

export interface Pull {
  // id is owner/repo/number, the form the URL carries.
  id: string;
  owner: string;
  repo: string;
  number: number;
  title: string;
  author: string;
  bot: boolean;
  state: PullState;
  draft: boolean;
  base: string;
  head: string;
  headSha: string;
  checks: Checks;
  review: ReviewDecision;
  labels: readonly string[];
  additions: number;
  deletions: number;
  files: number;
  updatedAt: string;
  view: ViewId;
  // reason is why the pull request is in its view, as the inbox shows it.
  reason: string;
  body: string;
  patch: string;
  comments: readonly ReviewComment[];
}

const hour = 3_600_000;
const ago = (hours: number) => new Date(Date.now() - hours * hour).toISOString();

interface Seed extends Omit<Pull, "id" | "bot" | "state" | "draft" | "base" | "labels" | "patch" | "comments" | "updatedAt" | "body"> {
  patch: number;
  hours: number;
  bot?: boolean;
  state?: PullState;
  draft?: boolean;
  labels?: readonly string[];
  body?: string;
  comments?: readonly ReviewComment[];
}

function pull(s: Seed): Pull {
  const { patch, hours, ...rest } = s;
  return {
    bot: false,
    state: "open",
    draft: false,
    base: "main",
    labels: [],
    body: "",
    comments: [],
    ...rest,
    id: `${s.owner}/${s.repo}/${s.number}`,
    updatedAt: ago(hours),
    patch: patches[patch] ?? "",
  };
}

export const PULLS: readonly Pull[] = [
  pull({
    owner: "donaldgifford", repo: "boop", number: 52, patch: 52, hours: 46,
    title: "build(deps): Bump github.com/go-jose/go-jose/v4 from 4.1.4 to 4.1.6",
    author: "dependabot[bot]", bot: true, head: "dependabot/go_modules/gomod-security-315d795eac", headSha: "ae61533",
    checks: "passing", review: "review_required", labels: ["dependencies", "security", "go"],
    additions: 3, deletions: 3, files: 2, view: "needs-review", reason: "requested from you 2d ago",
    body: "Bumps the gomod-security group with 1 update: github.com/go-jose/go-jose/v4.",
  }),
  pull({
    owner: "acme-platform", repo: "gateway", number: 418, patch: 58, hours: 5,
    title: "fix(temporal): keep renewing the OIDC token after SIGTERM",
    author: "mira-okafor", head: "fix/temporal-token-outlives-sigterm", headSha: "d31467b",
    checks: "passing", review: "review_required", labels: ["fix"],
    additions: 46, deletions: 1, files: 3, view: "needs-review", reason: "requested from @acme-platform/runtime 5h ago",
    body: "The renewal loop stopped with the signal context, so a worker draining for longer than the token's life lost its connection mid-drain.",
  }),
  pull({
    owner: "acme-platform", repo: "charts", number: 96, patch: 59, hours: 26,
    title: "fix(chart): ServiceMonitor for the API; count every pod in the runs quota",
    author: "tomas-lindqvist", head: "fix/chart-api-monitor-and-quota", headSha: "65a611d",
    checks: "pending", review: "review_required", labels: ["helm", "fix"],
    additions: 119, deletions: 16, files: 9, view: "needs-review", reason: "requested from you 1d ago",
    body: "Two chart fixes found while rolling out the API role.",
    comments: [
      { id: "c1", author: "jun-watanabe", path: "charts/boopd/templates/resourcequota.yaml", side: "additions", line: 7, body: "Is one surge pod right when maxSurge is a percentage? With 8 replicas and 25% it is two.", at: ago(20) },
      { id: "c2", author: "tomas-lindqvist", path: "charts/boopd/templates/resourcequota.yaml", side: "additions", line: 7, body: "The chart pins maxSurge to 1 for every role, so one holds. I can say so in the comment.", at: ago(19) },
      { id: "c3", author: "jun-watanabe", path: "charts/boopd/templates/resourcequota.yaml", side: "additions", line: 24, body: "extraPods needs a line in the values schema, or a typo there renders silently.", at: ago(18) },
    ],
  }),
  pull({
    owner: "donaldgifford", repo: "boop", number: 73, patch: 73, hours: 9,
    title: "test(classify): a dead endpoint that keeps its port",
    author: "jun-watanabe", head: "fix/classify-down-endpoint-race", headSha: "d4682bf",
    checks: "failing", review: "review_required", labels: ["test"],
    additions: 31, deletions: 3, files: 2, view: "needs-review", reason: "requested from you 9h ago",
  }),
  pull({
    owner: "acme-platform", repo: "console", number: 231, patch: 57, hours: 2,
    title: "fix(ui): tidy the repository page's times and pull request tab",
    author: "priya-raman", head: "fix/ui-repository-page-polish", headSha: "6d25e42",
    checks: "passing", review: "approved", labels: ["ui", "fix"],
    additions: 81, deletions: 26, files: 6, view: "changed-since", reason: "head moved 2h after your approval",
  }),
  pull({
    owner: "donaldgifford", repo: "repo-guardian", number: 312, patch: 35, hours: 3,
    title: "fix(github): own the clients' default transport",
    author: ME, head: "fix/github-client-own-transport", headSha: "b1ad886",
    checks: "passing", review: "changes_requested", labels: ["fix"],
    additions: 19, deletions: 3, files: 3, view: "mine-attention", reason: "changes requested by @mira-okafor 3h ago",
  }),
  pull({
    owner: "donaldgifford", repo: "docz", number: 88, patch: 58, hours: 50,
    title: "fix(export): keep the token fresh through a long Confluence run",
    author: ME, head: "fix/export-token-refresh", headSha: "9c02e1a",
    checks: "passing", review: "review_required", labels: ["fix"],
    additions: 46, deletions: 1, files: 3, view: "mine-waiting", reason: "waiting on @jun-watanabe for 2d",
  }),
  pull({
    owner: "donaldgifford", repo: "lore", number: 4, patch: 73, hours: 1,
    title: "test(ingest): a redelivered webhook is a no-op",
    author: ME, head: "test/ingest-redelivery", headSha: "41fa07c",
    checks: "passing", review: "approved", labels: ["test"],
    additions: 31, deletions: 3, files: 2, view: "mine-ready", reason: "approved by @priya-raman, checks passing",
  }),
  pull({
    owner: "donaldgifford", repo: "lore", number: 6, patch: 57, hours: 30, draft: true,
    title: "feat(ui): the inbox over the real API",
    author: ME, head: "feat/ui-inbox-api", headSha: "e7b3d55",
    checks: "pending", review: "review_required", labels: ["ui", "feature"],
    additions: 81, deletions: 26, files: 6, view: "mine-drafts", reason: "draft, last pushed 1d ago",
  }),
  pull({
    owner: "donaldgifford", repo: "boop", number: 50, patch: 52, hours: 70, state: "merged",
    title: "build(deps): Bump the gomod-security group across 1 directory with 2 updates",
    author: "dependabot[bot]", bot: true, head: "dependabot/go_modules/gomod-security-a30760cc88", headSha: "77d1c90",
    checks: "passing", review: "approved", labels: ["dependencies", "security"],
    additions: 12, deletions: 6, files: 3, view: "done", reason: "you approved 3d ago, merged by @donaldgifford",
  }),
];

export const slug = (p: Pick<Pull, "owner" | "repo">) => `${p.owner}/${p.repo}`;

export const githubURL = (p: Pull) => `https://github.com/${p.owner}/${p.repo}/pull/${p.number}`;
