import { cn } from "@donaldgifford/design-system/lib/utils";
import type { ComponentProps } from "react";
import ReactMarkdown from "react-markdown";
import rehypeRaw from "rehype-raw";
import rehypeSanitize from "rehype-sanitize";
import remarkGfm from "remark-gfm";

// Markdown renders text written on GitHub (a description, a review
// comment) the way GitHub's markdown reads: tables, task lists, and the
// HTML that descriptions lean on, such as <details>.
//
// The text is someone else's, so nothing in it is trusted. The HTML is
// parsed and then cut down to rehype-sanitize's default schema, which is
// GitHub's own allow list: no script, no style, no event handlers, no
// javascript: links. What is left becomes React elements; nothing is set
// as innerHTML.
//
// Images are not loaded. The page's CSP allows nothing from another
// origin, and fetching a badge would tell its host who is reading. An
// image is shown as a link to it, named by its alt text.
export function Markdown({ children, className }: { children: string; className?: string }) {
  return (
    <div className={cn(prose, className)}>
      <ReactMarkdown remarkPlugins={[remarkGfm]} rehypePlugins={[rehypeRaw, rehypeSanitize]} components={{ a: Anchor, img: ImageLink }}>
        {children}
      </ReactMarkdown>
    </div>
  );
}

// Typography for what the markdown produces. The elements carry no
// classes of their own, so they are styled from here.
const prose = [
  "min-w-0 space-y-3 break-words text-sm",
  "[&_h1]:text-base [&_h1]:font-medium [&_h2]:text-base [&_h2]:font-medium",
  "[&_h3]:font-medium [&_h4]:font-medium [&_h5]:font-medium [&_h6]:font-medium",
  "[&_ul]:list-disc [&_ul]:space-y-1 [&_ul]:pl-5 [&_ol]:list-decimal [&_ol]:space-y-1 [&_ol]:pl-5",
  "[&_li>ul]:mt-1 [&_li>ol]:mt-1 [&_.contains-task-list]:list-none [&_.contains-task-list]:pl-0",
  "[&_input]:mr-1.5 [&_input]:align-middle",
  "[&_code]:rounded [&_code]:bg-muted [&_code]:px-1 [&_code]:py-0.5 [&_code]:font-mono [&_code]:text-[0.85em]",
  "[&_pre]:overflow-x-auto [&_pre]:rounded-md [&_pre]:bg-muted [&_pre]:p-3 [&_pre_code]:bg-transparent [&_pre_code]:p-0",
  "[&_blockquote]:border-l-2 [&_blockquote]:pl-3 [&_blockquote]:text-muted-foreground",
  "[&_hr]:border-t",
  "[&_table]:block [&_table]:max-w-full [&_table]:overflow-x-auto [&_table]:border-collapse",
  "[&_th]:border [&_th]:px-2 [&_th]:py-1 [&_th]:text-left [&_th]:font-medium [&_td]:border [&_td]:px-2 [&_td]:py-1",
  "[&_details]:space-y-3 [&_summary]:cursor-pointer [&_summary]:font-medium",
  "[&_del]:text-muted-foreground",
].join(" ");

const linkClass = "font-medium underline underline-offset-2";

// A link in someone else's text opens in a new tab and tells the site it
// leads to nothing about where it came from.
function Anchor({ node: _node, children, ...props }: ComponentProps<"a"> & { node?: unknown }) {
  return (
    <a {...props} target="_blank" rel="noopener noreferrer" className={linkClass}>
      {children}
    </a>
  );
}

function ImageLink({ src, alt }: ComponentProps<"img"> & { node?: unknown }) {
  const label = alt?.trim() || "image";
  if (typeof src !== "string" || src === "") return <span>{label}</span>;
  return (
    <a href={src} target="_blank" rel="noopener noreferrer" className={linkClass}>
      {label}
    </a>
  );
}
