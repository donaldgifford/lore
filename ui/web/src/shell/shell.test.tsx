// The DOM must exist before the overlays and user-event load: keep this first.
import { withDOM } from "../../testing/dom";

import { describe, expect, test } from "bun:test";
import { cleanup, render, within } from "@testing-library/react";

import { AppHarness, appRouter } from "../../testing/app";

withDOM(cleanup);

function mount(initial = "/") {
  const router = appRouter(initial);
  return render(<AppHarness router={router} />);
}

describe("the shell", () => {
  test("the sidebar carries lore's identity and the nav", async () => {
    const { findByRole, getByText } = mount();
    const nav = await findByRole("navigation", { name: "Primary" });
    for (const group of ["Review", "Mine", "Other"]) {
      expect(within(nav).getByText(group)).toBeTruthy();
    }
    expect(within(nav).getByRole("link", { name: "Needs my review" })).toBeTruthy();
    expect(getByText("lore")).toBeTruthy();
    expect(getByText("review · history")).toBeTruthy();
  });

  test("only the review screen still says its data is invented", async () => {
    const inbox = mount();
    await inbox.findByRole("navigation", { name: "Primary" });
    expect(inbox.queryByText("fixture data")).toBeNull();
    inbox.unmount();
    expect(await mount("/review?view=needs-review").findByText("fixture data")).toBeTruthy();
  });

  test("an unknown path is not found, inside the frame", async () => {
    const { findByText, getByRole, getByText } = mount("/nowhere");
    expect(await findByText("Not found")).toBeTruthy();
    expect(getByRole("navigation", { name: "Primary" })).toBeTruthy();
    // The design system's Button keeps role=button when it renders a link.
    expect(getByText("Back to the inbox").closest("a")?.getAttribute("href")).toContain("/?view=needs-review");
  });
});
