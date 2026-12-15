// The DOM must exist before the testing library loads: keep this first.
import { withDOM } from "../../testing/dom";

import { describe, expect, test } from "bun:test";
import { cleanup, render } from "@testing-library/react";

import { Markdown } from "./markdown";

withDOM(cleanup);

function html(text: string): HTMLElement {
  return render(<Markdown>{text}</Markdown>).container;
}

describe("Markdown", () => {
  test("renders headings, lists, emphasis and code", () => {
    const el = html("### Release Notes\n\n- feat: **one**\n- fix: `two`\n");
    expect(el.querySelector("h3")?.textContent).toBe("Release Notes");
    expect(el.querySelectorAll("li")).toHaveLength(2);
    expect(el.querySelector("strong")?.textContent).toBe("one");
    expect(el.querySelector("code")?.textContent).toBe("two");
  });

  test("renders a table, as GitHub's markdown does", () => {
    const el = html("| Package | Change |\n|---|---|\n| goldmark | `v1.8.6` → `v2.2.0` |\n");
    expect(el.querySelectorAll("th")).toHaveLength(2);
    expect(el.querySelector("td")?.textContent).toBe("goldmark");
  });

  test("keeps the details blocks descriptions are written with", () => {
    const el = html("<details>\n<summary>yuin/goldmark</summary>\n\n- chore: drop go1.25\n\n</details>\n");
    expect(el.querySelector("details summary")?.textContent).toBe("yuin/goldmark");
    expect(el.querySelector("details li")?.textContent).toBe("chore: drop go1.25");
  });

  test("decodes character references", () => {
    const el = html("fix [#&#8203;652](https://example.com/issues/652)");
    expect(el.textContent).toBe("fix #​652");
  });

  test("opens links in a new tab without a referrer", () => {
    const a = html("[Compare Source](https://example.com/compare)").querySelector("a");
    expect(a?.getAttribute("href")).toBe("https://example.com/compare");
    expect(a?.getAttribute("target")).toBe("_blank");
    expect(a?.getAttribute("rel")).toBe("noopener noreferrer");
  });

  test("shows an image as a link and loads nothing", () => {
    const el = html("![age](https://badges.example.com/age.svg) <img src=\"https://badges.example.com/x.svg\" alt=\"confidence\">");
    expect(el.querySelector("img")).toBeNull();
    const links = [...el.querySelectorAll("a")];
    expect(links.map((a) => a.textContent)).toEqual(["age", "confidence"]);
    expect(links[0]?.getAttribute("href")).toBe("https://badges.example.com/age.svg");
  });

  test("drops script, style, handlers and javascript: links", () => {
    const el = html(
      [
        "<script>window.pwned = true</script>",
        "<style>body { display: none }</style>",
        '<p onclick="pwn()" style="color: red">text</p>',
        '<iframe src="https://example.com"></iframe>',
        "[click](javascript:alert(1))",
        '<a href="javascript:alert(2)">raw</a>',
      ].join("\n\n"),
    );
    expect(el.querySelector("script, style, iframe")).toBeNull();
    const p = [...el.querySelectorAll("p")].find((n) => n.textContent === "text");
    expect(p?.getAttribute("onclick")).toBeNull();
    expect(p?.getAttribute("style")).toBeNull();
    for (const a of el.querySelectorAll("a")) {
      expect(a.getAttribute("href") ?? "").not.toContain("javascript:");
    }
    expect(el.innerHTML).not.toContain("pwned");
  });
});
