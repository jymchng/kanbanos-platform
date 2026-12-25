import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it } from "vitest";
import { setLocale } from "@/lib/locale";
import { HiddenTriageNotice } from "../HiddenTriageNotice";

const renderNotice = (count?: number) =>
  render(
    <MemoryRouter>
      <HiddenTriageNotice count={count} workspaceId="w1" />
    </MemoryRouter>,
  );

describe("HiddenTriageNotice", () => {
  it.each([undefined, 0])("renders nothing when the hidden count is %s", (count) => {
    const { container } = renderNotice(count);
    expect(container.childNodes).toHaveLength(0);
  });

  it("states the count and links to the workspace triage inbox", () => {
    renderNotice(28);
    screen.getByText(/28 cards are waiting in triage/);
    const link = screen.getByRole("link", { name: "Open Triage Inbox" });
    expect(link.getAttribute("href")).toBe("/workspaces/w1/triage");
  });

  it("uses the singular for one card", () => {
    renderNotice(1);
    screen.getByText(/1 card is waiting in triage/);
  });

  it("writes the count in the tenant locale", () => {
    setLocale("de-DE");
    try {
      renderNotice(1234);
      screen.getByText(/1\.234 cards are waiting in triage/);
    } finally {
      setLocale(null);
    }
  });
});
