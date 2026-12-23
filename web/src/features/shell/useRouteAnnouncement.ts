import { useEffect, useRef, useState } from "react";

/**
 * Announces a client-side route change and moves focus to the main landmark.
 *
 * Single-page navigation does not reload the document, so screen readers get
 * no page-change announcement and keyboard focus stays on the clicked link
 * (often inside a drawer that just closed). Only pathname changes count:
 * filter/query-string updates must not steal focus or announce.
 */
export function useRouteAnnouncement(pathname: string): string {
  const [message, setMessage] = useState("");
  const previousPath = useRef(pathname);

  useEffect(() => {
    if (previousPath.current === pathname) return;
    previousPath.current = pathname;
    // Wait for the new route to render before reading its heading.
    const timer = window.setTimeout(() => {
      const main = document.getElementById("main-content");
      const heading =
        main?.querySelector("h1")?.textContent?.trim() ||
        main?.querySelector("h2")?.textContent?.trim() ||
        document.title;
      document.title = heading ? `${heading} · KanbanOS` : document.title;
      setMessage(heading);
      main?.focus();
    }, 0);
    return () => window.clearTimeout(timer);
  }, [pathname]);

  return message;
}
