import { useEffect, useRef, useState } from "react";

/**
 * Announces a client-side route change and moves focus to the main landmark.
 *
 * Single-page navigation does not reload the document, so screen readers get
 * no page-change announcement and keyboard focus stays on the clicked link
 * (often inside a drawer that just closed). Only pathname changes count:
 * filter/query-string updates must not steal focus or announce.
 */
const APP_SUFFIX = " · KanbanOS";
const MAX_HEADING_FRAMES = 40;

/** Normalizes an app title without stacking a second suffix. */
export function pageTitleFor(heading: string, currentTitle: string): string {
  const clean = heading.replace(/\s*·\s*KanbanOS\s*$/i, "").trim();
  if (!clean || clean.toLowerCase() === "kanbanos") return currentTitle;
  return `${clean}${APP_SUFFIX}`;
}

function mainHeading(): string {
  const main = document.getElementById("main-content");
  return (
    main?.querySelector("h1")?.textContent?.trim() ||
    main?.querySelector("h2")?.textContent?.trim() ||
    ""
  );
}

export function useRouteAnnouncement(pathname: string): string {
  const [message, setMessage] = useState("");
  const previousPath = useRef(pathname);

  // The first loaded route has no title beyond index.html's "KanbanOS".
  // Name it like later routes, but do not announce or move focus on load.
  useEffect(() => {
    let attempts = 0;
    let timer = 0;
    const check = () => {
      const heading = mainHeading();
      if (!heading && attempts < MAX_HEADING_FRAMES) {
        attempts += 1;
        timer = window.setTimeout(check, 16);
        return;
      }
      if (heading) document.title = pageTitleFor(heading, document.title);
    };
    timer = window.setTimeout(check, 0);
    return () => window.clearTimeout(timer);
  }, []);

  useEffect(() => {
    if (previousPath.current === pathname) return;
    previousPath.current = pathname;
    // Lazy routes commit after the pathname changes. Remember the old heading
    // and retry on the next frames until the new one appears.
    const previousHeading = mainHeading();
    let attempts = 0;
    let timer = 0;
    const check = () => {
      const main = document.getElementById("main-content");
      const heading = mainHeading();
      const ready = heading !== "" && (heading !== previousHeading || attempts >= MAX_HEADING_FRAMES);
      if (!ready && attempts < MAX_HEADING_FRAMES) {
        attempts += 1;
        timer = window.setTimeout(check, 16);
        return;
      }
      const announced = heading || document.title;
      document.title = pageTitleFor(announced, document.title);
      setMessage(announced);
      main?.focus();
    };
    timer = window.setTimeout(check, 0);
    return () => window.clearTimeout(timer);
  }, [pathname]);

  return message;
}
