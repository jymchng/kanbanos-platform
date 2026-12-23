import { Link, MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { useRouteAnnouncement } from "../useRouteAnnouncement";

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
  it("does nothing on the initial route", () => {
    renderAt("/alpha");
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
