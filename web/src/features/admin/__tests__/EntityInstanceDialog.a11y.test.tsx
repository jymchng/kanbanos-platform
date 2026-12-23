import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { CreateEntityDialog, type EntityTypeLocal } from "../EntityDesignerPage";

const entityType: EntityTypeLocal = {
  id: "et-1",
  key: "risk",
  name: "Risk",
  attributes: [
    { key: "owner", label: "Owner", type: "text", required: true, searchable: true, filterable: true },
    { key: "meta", label: "Meta", type: "json", required: false, searchable: false, filterable: false },
  ],
};

function renderDialog() {
  return render(
    <CreateEntityDialog entityType={entityType} workspaceId="w1" onClose={vi.fn()} onCreated={vi.fn()} />,
  );
}

describe("CreateEntityDialog validation accessibility", () => {
  it("marks, describes and focuses the title when it is missing", () => {
    renderDialog();
    fireEvent.click(screen.getByRole("button", { name: "Create" }));

    const alert = screen.getByRole("alert");
    const title = screen.getByLabelText("Title");
    expect(alert.textContent).toContain("Title is required.");
    expect(title.getAttribute("aria-invalid")).toBe("true");
    expect(title.getAttribute("aria-describedby")).toBe(alert.id);
    expect(document.activeElement).toBe(title);
  });

  it("marks, describes and focuses the first required attribute that is empty", () => {
    renderDialog();
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Vendor lock-in" } });
    fireEvent.click(screen.getByRole("button", { name: "Create" }));

    const alert = screen.getByRole("alert");
    const owner = screen.getByLabelText(/Owner/);
    expect(alert.textContent).toContain('Attribute "Owner" is required.');
    expect(owner.getAttribute("aria-invalid")).toBe("true");
    expect(owner.getAttribute("aria-describedby")).toBe(alert.id);
    expect(document.activeElement).toBe(owner);

    // Editing the field clears its invalid state immediately.
    fireEvent.change(owner, { target: { value: "platform" } });
    expect(owner.getAttribute("aria-invalid")).toBeNull();
    expect(owner.getAttribute("aria-describedby")).toBeNull();
  });

  it("marks, describes and focuses an attribute with invalid JSON", () => {
    renderDialog();
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Vendor lock-in" } });
    fireEvent.change(screen.getByLabelText(/Owner/), { target: { value: "platform" } });
    fireEvent.change(screen.getByLabelText(/Meta/), { target: { value: "{not json" } });
    fireEvent.click(screen.getByRole("button", { name: "Create" }));

    const alert = screen.getByRole("alert");
    const meta = screen.getByLabelText(/Meta/);
    expect(alert.textContent).toContain('Attribute "Meta" must be valid JSON.');
    expect(meta.getAttribute("aria-invalid")).toBe("true");
    expect(meta.getAttribute("aria-describedby")).toBe(alert.id);
    expect(document.activeElement).toBe(meta);
  });
});
