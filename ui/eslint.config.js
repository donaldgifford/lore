// ESLint for the UI. The rule that matters most is the HTML-sink ban:
// pull request titles, bodies, comments and branch names come from
// repositories, so nothing may reach the DOM as markup.
import js from "@eslint/js";
import reactHooks from "eslint-plugin-react-hooks";
import globals from "globals";
import tseslint from "typescript-eslint";

const sinkMessage = "Render text, never markup: repository-controlled values would become HTML.";

export const htmlSinks = [
  { selector: "JSXAttribute[name.name='dangerouslySetInnerHTML']", message: sinkMessage },
  { selector: "Property[key.name='dangerouslySetInnerHTML']", message: sinkMessage },
  { selector: "AssignmentExpression[left.property.name=/^(innerHTML|outerHTML)$/]", message: sinkMessage },
  { selector: "CallExpression[callee.property.name='insertAdjacentHTML']", message: sinkMessage },
  { selector: "CallExpression[callee.object.name='document'][callee.property.name=/^(write|writeln)$/]", message: sinkMessage },
];

// markdownRenderers turn text into markup. Titles, bodies and comments
// come from outside lore, so none of these may be imported, except by
// the Markdown component (markdownComponent below).
export const markdownRenderers = [
  "react-markdown",
  "marked",
  "markdown-it",
  "markdown-it-*",
  "markdown-to-jsx",
  "showdown",
  "snarkdown",
  "commonmark",
  "micromark",
  "micromark-*",
  "remark",
  "remark-*",
  "rehype",
  "rehype-*",
  "@mdx-js/*",
  "html-react-parser",
];
const markdownMessage = "Render text, never markup: only components/markdown.tsx, which sanitises, may import a Markdown or HTML renderer.";

// markdownComponent is the one file that may import a renderer.
export const markdownComponent = "web/src/components/markdown.tsx";

const restrictedPaths = [
  { name: "radix-ui", message: "Use @donaldgifford/design-system's components (Base UI), not radix." },
  { name: "zod", message: "zod is kept out of the SPA bundle." },
  { name: "@donaldgifford/design-system/lib/problem", message: "Imports zod; use lib/errors (ApiError, parseProblem)." },
  { name: "@donaldgifford/design-system/lib/list-search", message: "Imports zod; use lib/list-params." },
];
const radixPattern = { group: ["@radix-ui/*"], message: "Use @donaldgifford/design-system's components (Base UI), not radix." };

export default tseslint.config(
  { ignores: ["dist/**", "node_modules/**", "**/*.gen.ts"] },
  js.configs.recommended,
  ...tseslint.configs.recommended,
  {
    rules: {
      "@typescript-eslint/no-unused-vars": ["error", { argsIgnorePattern: "^_", varsIgnorePattern: "^_", ignoreRestSiblings: true }],
    },
  },
  {
    files: ["web/**/*.{ts,tsx}"],
    languageOptions: { globals: globals.browser },
    plugins: { "react-hooks": reactHooks },
    rules: {
      "react-hooks/rules-of-hooks": "error",
      "react-hooks/exhaustive-deps": "warn",
      "no-restricted-syntax": ["error", ...htmlSinks],
      // The primitives are the design system's, on Base UI. A radix
      // import would add a second overlay stack with its own focus and
      // portals. zod stays out of the bundle: the package's problem and
      // list-search modules pull it in, and lib/errors and lib/list-params
      // do the same jobs without it.
      "no-restricted-imports": ["error", { paths: restrictedPaths, patterns: [radixPattern, { group: markdownRenderers, message: markdownMessage }] }],
    },
  },
  {
    // The one exception to "no Markdown renderer": the Markdown component,
    // which sanitises what it renders. Every other file under web/ keeps
    // the ban, and this file keeps the ban on HTML sinks.
    files: [markdownComponent],
    rules: {
      "no-restricted-imports": ["error", { paths: restrictedPaths, patterns: [radixPattern] }],
    },
  },
  {
    files: ["server/**/*.ts", "scripts/**/*.ts", "eslint.config.js"],
    languageOptions: { globals: { ...globals.node, Bun: "readonly" } },
  },
);
