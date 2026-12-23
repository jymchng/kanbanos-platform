import { useEffect, useState } from "react";
import { Link, MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";
import { pageTitleFor, useRouteAnnouncement } from "../useRouteAnnouncement";

function Page() {
  const location = useLocation();
  const message = useRouteAnnouncement(location.pathname);
  const title = location.pathname === "/beta" ? "Beta board" : "Alpha board";
  return (
    <div>
      <p role="status" aria-live="polite">
        {message}
      </p>
      <Link to="/beta">go beta</Link>
      <Link to="/alpha?filter=open">filter alpha</Link>
      <main id="main-content" tabIndex={-1}>
        <h1>{title}</h1>
      </main>
    </div>
  );
}

function renderAt(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="*" element={<Page />} />
      </Routes>
    </MemoryRouter>,
  );
}

describe("useRouteAnnouncement", () => {
  beforeEach(() => {
    document.title = "KanbanOS";
  });

  it("names the initial route without announcing or moving focus", async () => {
    renderAt("/alpha");
    await waitFor(() => expect(document.title).toBe("Alpha board · KanbanOS"));
    expect(screen.getByRole("status").textContent).toBe("");
    expect(document.activeElement).toBe(document.body);
  });

  it("announces the new heading and focuses main after a pathname change", async () => {
    renderAt("/alpha");
    fireEvent.click(screen.getByText("go beta"));

    await waitFor(() => expect(screen.getByRole("status").textContent).toBe("Beta board"));
    expect(document.activeElement).toBe(document.getElementById("main-content"));
    expect(document.title).toBe("Beta board · KanbanOS");
  });

  it("does not announce or steal focus for a query-string-only change", async () => {
    renderAt("/alpha");
    const filter = screen.getByText("filter alpha");
    filter.focus();
    fireEvent.click(filter);
    await new Promise((resolve) => setTimeout(resolve, 30));

    expect(screen.getByRole("status").textContent).toBe("");
    expect(document.activeElement).toBe(filter);
  });
});

function DelayedPage() {
  const location = useLocation();
  const message = useRouteAnnouncement(location.pathname);
  const [title, setTitle] = useState("Alpha board");
  useEffect(() => {
    if (location.pathname !== "/beta") {
      setTitle("Alpha board");
      return;
    }
    const timer = window.setTimeout(() => setTitle("Beta board"), 60);
    return () => window.clearTimeout(timer);
  }, [location.pathname]);
  return (
    <div>
      <p role="status" aria-live="polite">{message}</p>
      <Link to="/beta">go beta</Link>
      <main id="main-content" tabIndex={-1}><h1>{title}</h1></main>
    </div>
  );
}

it("waits for a lazy route's heading before announcing", async () => {
  render(
    <MemoryRouter initialEntries={["/alpha"]}>
      <Routes><Route path="*" element={<DelayedPage />} /></Routes>
    </MemoryRouter>,
  );
  fireEvent.click(screen.getByText("go beta"));
  await waitFor(() => expect(screen.getByRole("status").textContent).toBe("Beta board"));
  expect(screen.getByRole("status").textContent).not.toBe("Alpha board");
  expect(document.title).toBe("Beta board · KanbanOS");
});

function pageTitleOf(heading: string): string {
  return pageTitleFor(heading, "Current · KanbanOS");
}

it("does not stack the app suffix", () => {
  expect(pageTitleOf("Beta board · KanbanOS")).toBe("Beta board · KanbanOS");
  expect(pageTitleOf("Beta board")).toBe("Beta board · KanbanOS");
});
