// Fails when the built SPA would break under the BFF's CSP
// (`default-src 'self'`, no data: source, no font host): an inlined asset
// or a Google Fonts URL in ui/dist means a page with missing fonts or
// icons. It builds first, then scans every CSS and JS file produced.
//
// It also fails when the diff library has found its way into the script
// the page starts with: it belongs to the review screen's chunk, loaded
// when someone opens that screen.
import { readdir, readFile } from "node:fs/promises";
import { join } from "node:path";

import { $ } from "bun";

export interface Offence {
  file: string;
  pattern: string;
}

// A data: URL with a media type. The bare prefix would flag prose and
// object keys.
const dataURL = /data:[a-z]+\/[a-z0-9.+-]+[;,]/i;
const googleFonts = /fonts\.googleapis\.com|fonts\.gstatic\.com/;
const scanned = /\.(css|js|mjs)$/;

export function offences(file: string, content: string): Offence[] {
  const found: Offence[] = [];
  if (dataURL.test(content)) found.push({ file, pattern: "data: URL" });
  if (googleFonts.test(content)) found.push({ file, pattern: "Google Fonts URL" });
  return found;
}

// scanDist is every offence in dir's CSS and JS files.
export async function scanDist(dir: string): Promise<Offence[]> {
  const entries = await readdir(dir, { recursive: true, withFileTypes: true });
  const files = entries
    .filter((e) => e.isFile() && scanned.test(e.name))
    .map((e) => join(e.parentPath, e.name))
    .sort();
  return (await Promise.all(files.map(async (f) => offences(f, await readFile(f, "utf8"))))).flat();
}

// diffLibraryMark is a name the diff library gives its own element, and
// so a sign of the library in a script.
export const diffLibraryMark = "diffs-container";

// entryOffences is the scripts index.html loads that hold the diff
// library.
export async function entryOffences(dir: string): Promise<Offence[]> {
  const html = await readFile(join(dir, "index.html"), "utf8");
  const scripts = [...html.matchAll(/<script[^>]*\ssrc="\/([^"]+)"/g)].map((m) => m[1] ?? "");
  const found: Offence[] = [];
  for (const script of scripts) {
    if ((await readFile(join(dir, script), "utf8")).includes(diffLibraryMark)) {
      found.push({ file: join(dir, script), pattern: "diff library" });
    }
  }
  return found;
}

if (import.meta.main) {
  await $`bun run build`.quiet();
  const found = await scanDist("dist");
  for (const o of found) {
    console.error(`${o.file}: holds a ${o.pattern}, which the CSP blocks`);
  }
  const entry = await entryOffences("dist");
  for (const o of entry) {
    console.error(`${o.file}: holds the ${o.pattern}, which should load with the review screen`);
  }
  if (found.length > 0 || entry.length > 0) process.exit(1);
  console.log("dist/ is CSP-clean, and the diff library is out of the entry script");
}
