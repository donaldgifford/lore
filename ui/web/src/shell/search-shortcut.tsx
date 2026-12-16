import { SearchTrigger } from "@donaldgifford/design-system/shell/search-trigger";
import { useLocation, useNavigate } from "@tanstack/react-router";
import { useEffect, useRef } from "react";

import { useSearchOn } from "../api/meta";
import { typing } from "../lib/keys";
import { SEARCH_BOX } from "../views/search";

const apple = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform);

// useOpenSearch is what the trigger and the shortcuts do: on the search
// page, put the cursor in its box; anywhere else, go there, where the
// box takes it.
function useOpenSearch(): () => void {
  const navigate = useNavigate();
  const { pathname } = useLocation();
  return () => {
    const box = document.getElementById(SEARCH_BOX);
    if (pathname === "/search" && box instanceof HTMLInputElement) {
      box.focus();
      box.select();
    } else {
      void navigate({ to: "/search" });
    }
  };
}

// SearchOpener is the top bar's search: the design system's trigger,
// and ⌘K, Ctrl+K and / from anywhere (IMPL-0002 question 11). Without
// search it is not there, and the keys do nothing.
export function SearchOpener() {
  const on = useSearchOn();
  const open = useOpenSearch();
  const latest = useRef(open);
  useEffect(() => {
    latest.current = open;
  });
  useEffect(() => {
    if (!on) return;
    const onKey = (e: KeyboardEvent) => {
      const k = e.key.toLowerCase() === "k" && (e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey;
      const slash = e.key === "/" && !e.metaKey && !e.ctrlKey && !e.altKey && !typing(e.target);
      if (k || slash) {
        e.preventDefault();
        latest.current();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [on]);
  if (!on) return null;
  return <SearchTrigger label="Search" shortcut={apple ? "⌘K" : "Ctrl K"} aria-keyshortcuts={apple ? "Meta+K /" : "Control+K /"} onClick={open} />;
}
