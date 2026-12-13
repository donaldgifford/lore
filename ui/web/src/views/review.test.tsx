// The DOM must exist before the overlays and user-event load: keep this first.
import { withDOM } from "../../testing/dom";

import { describe, expect, test } from "bun:test";
import { cleanup, render, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { AppHarness, appRouter } from "../../testing/app";

withDOM(cleanup);

const user = () => userEvent.setup({ pointerEventsCheck: 0, document });

function mount(initial: string) {
  const router = appRouter(initial);
  return { router, ...render(<AppHarness router={router} />) };
}

const gateway = "/review?view=needs-review&at=acme-platform/gateway/418";

describe("the review screen", () => {
  test("shows the pull request, its head commit and one card per changed file", async () => {
    const { findByRole, getByRole, getByText } = mount(gateway);
    expect(await findByRole("heading", { name: "fix(temporal): keep renewing the OIDC token after SIGTERM" })).toBeTruthy();
    expect(getByText("2 of 4")).toBeTruthy();
    for (const path of ["CHANGELOG.md", "internal/temporal/oidc.go", "internal/temporal/oidc_test.go"]) {
      expect(getByRole("region", { name: path })).toBeTruthy();
    }
  });

  test("approve takes two presses of a, then moves to the next pull request", async () => {
    const { router, findByRole, getByRole } = mount(gateway);
    await findByRole("heading", { name: /keep renewing the OIDC token/ });
    const u = user();
    await u.keyboard("a");
    expect(getByRole("button", { name: /again to approve at d31467b/ })).toBeTruthy();
    await u.keyboard("a");
    await waitFor(() => expect(router.state.location.search).toMatchObject({ at: "acme-platform/charts/96" }));
    // Back on the approved one, the panel says what was sent.
    await u.keyboard("k");
    const done = await findByRole("heading", { name: /keep renewing the OIDC token/ });
    expect(done).toBeTruthy();
    await waitFor(() => expect(document.body.textContent).toContain("Sent as @donaldgifford at d31467b."));
  });

  test("any other key disarms the approval", async () => {
    const { findByRole, getByRole, queryByRole } = mount(gateway);
    await findByRole("heading", { name: /keep renewing the OIDC token/ });
    const u = user();
    await u.keyboard("a");
    await u.keyboard("n");
    expect(queryByRole("button", { name: /again to approve/ })).toBeNull();
    expect(getByRole("button", { name: /^Approve/ })).toBeTruthy();
  });

  test("v marks the file viewed and collapses it", async () => {
    const { findByRole, getByText } = mount(gateway);
    await findByRole("heading", { name: /keep renewing the OIDC token/ });
    await user().keyboard("v");
    await waitFor(() => expect(getByText(/viewed/).textContent).toContain("1/3"));
  });

  test("your own pull request cannot be approved", async () => {
    const { findByRole, getByText, queryByRole } = mount("/review?view=mine-attention&at=donaldgifford/repo-guardian/312");
    await findByRole("heading", { name: /own the clients' default transport/ });
    expect(getByText(/GitHub does not let you approve it/)).toBeTruthy();
    expect(queryByRole("button", { name: /^Approve/ })).toBeNull();
  });

  // The review screen is still the mockup: what it submits stays in the
  // mock store until the review operations exist, and the inbox is the
  // API's. Until then, approving moves on to the next pull request.
  test("approving moves on to the next pull request", async () => {
    const { router, findByRole } = mount(gateway);
    await findByRole("heading", { name: /keep renewing the OIDC token/ });
    await user().keyboard("aa");
    await waitFor(() => expect(router.state.location.search).toMatchObject({ at: "acme-platform/charts/96" }));
  });
});
