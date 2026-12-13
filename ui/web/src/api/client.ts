import { ApiError, parseProblem, type Problem, problemRequestId } from "@donaldgifford/design-system/lib/errors";
import createClient from "openapi-fetch";

import { loginPath } from "../session";
import type { components, paths } from "./schema.gen";

export type Schemas = components["schemas"];

// The API is reached through the BFF on the page's own origin, which
// turns the session cookie into the API's bearer: this code holds no
// credential. Tests replace how it is reached with setApiFetch.
export type Send = (request: Request) => Promise<Response>;

let send: Send = (request) => fetch(request);

const newClient = () => createClient<paths>({ baseUrl: "/api/v1", fetch: (request) => send(request) });

// api is the client. It is a binding that setApiFetch replaces: the
// client keeps the Request class of the window it was made in, and each
// test file has a window of its own.
export let api = newClient();

export function setApiFetch(f: Send): void {
  send = f;
  api = newClient();
}

// ProblemError is an ApiError that keeps what lore's problems carry
// beside the standard members, such as where a pull request's head
// moved to.
export class ProblemError extends ApiError {
  constructor(
    problem: Problem,
    code: string | undefined,
    requestId: string | undefined,
    readonly members: Readonly<Record<string, unknown>>,
  ) {
    super(problem.status, problem.reason ?? code, problem.detail ?? problem.title, problemRequestId(problem) ?? requestId, problem);
  }

  // text is a member of the problem when it is a string.
  text(member: string): string | undefined {
    const value = this.members[member];
    return typeof value === "string" ? value : undefined;
  }
}

// toApiError reads a failed call's body as an RFC 9457 problem, falling
// back to the status when it is not one.
export function toApiError(body: unknown, response: Response): ApiError {
  const requestId = response.headers.get("x-request-id") ?? undefined;
  const p = parseProblem(body);
  if (p) {
    return new ProblemError(p, problemCode(body), requestId, body as Record<string, unknown>);
  }
  return new ApiError(response.status, undefined, response.statusText || `HTTP ${response.status}`, requestId);
}

// problemCode is lore's stable machine-readable code.
function problemCode(body: unknown): string | undefined {
  const code = (body as { code?: unknown } | null)?.code;
  return typeof code === "string" ? code : undefined;
}

interface Call<T> {
  data?: T;
  error?: unknown;
  response: Response;
}

// unwrap is a call's data, or throws its ApiError. A 401 means the
// session ended (signed out elsewhere, revoked on GitHub, expired), so
// the page goes through sign-in and comes back.
export async function unwrap<T>(call: Promise<Call<T>>, onUnauthenticated = reauthenticate): Promise<T> {
  const { data, error, response } = await call;
  if (response.ok && data !== undefined) {
    return data;
  }
  if (response.status === 401) {
    onUnauthenticated();
  }
  throw toApiError(error, response);
}

function reauthenticate(): void {
  const here = `${window.location.pathname}${window.location.search}`;
  window.location.assign(`${loginPath}?return_to=${encodeURIComponent(here)}`);
}
