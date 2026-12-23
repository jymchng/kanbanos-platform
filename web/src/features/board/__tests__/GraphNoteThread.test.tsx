import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { GraphNoteThread } from "../GraphNoteThread";
import type { GraphAnnotation } from "../dependencyAnnotations";

function note(overrides: Partial<GraphAnnotation> = {}): GraphAnnotation {
  return {
    id: "n1",
    boardId: "b1",
    targetType: "node",
    targetId: "t1",
    text: "Root note",
    authorId: "u1",
    authorName: "Alice",
    createdAt: "2026-01-01T00:00:00Z",
    updatedAt: "2026-01-01T00:00:00Z",
    resolved: false,
    resolvedAt: "",
    replies: [
      { id: "r1", text: "First reply", authorId: "u2", authorName: "Bob", createdAt: "2026-01-02T00:00:00Z" },
      { id: "r2", text: "Second reply", authorId: "u2", authorName: "Bob", createdAt: "2026-01-03T00:00:00Z" },
    ],
    ...overrides,
  };
}

describe("GraphNoteThread", () => {
  it("collapses replies by default and toggles them open and closed", async () => {
    const user = userEvent.setup();
    render(<GraphNoteThread note={note()} onReply={vi.fn()} onEditReply={vi.fn()} onDeleteReply={vi.fn()} onToggleResolved={vi.fn()} />);

    const toggle = screen.getByRole("button", { name: "2 replies" });
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByText("First reply")).toBeNull();

    await user.click(toggle);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText("First reply")).toBeTruthy();
    expect(screen.getByText("Second reply")).toBeTruthy();

    await user.click(toggle);
    expect(screen.queryByText("First reply")).toBeNull();
  });

  it("submits a reply and clears the draft", async () => {
    const user = userEvent.setup();
    const onReply = vi.fn();
    render(<GraphNoteThread note={note()} onReply={onReply} onEditReply={vi.fn()} onDeleteReply={vi.fn()} onToggleResolved={vi.fn()} />);

    const input = screen.getByLabelText("Reply to note by Alice");
    await user.type(input, "  Looks good  ");
    await user.click(screen.getByRole("button", { name: "Reply" }));

    expect(onReply).toHaveBeenCalledWith("Looks good");
    expect((input as HTMLInputElement).value).toBe("");
    // The thread opens so the reply is visible, and it is announced.
    expect(screen.getByRole("button", { name: "2 replies" }).getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByRole("status").textContent).toBe("Reply added.");
  });

  it("does not submit an empty reply", () => {
    const onReply = vi.fn();
    render(<GraphNoteThread note={note()} onReply={onReply} onEditReply={vi.fn()} onDeleteReply={vi.fn()} onToggleResolved={vi.fn()} />);
    fireEvent.submit(screen.getByRole("button", { name: "Reply" }).closest("form")!);
    expect(onReply).not.toHaveBeenCalled();
  });

  it("shows and toggles the resolved state", async () => {
    const user = userEvent.setup();
    const onToggleResolved = vi.fn();
    const { rerender } = render(
      <GraphNoteThread note={note()} onReply={vi.fn()} onEditReply={vi.fn()} onDeleteReply={vi.fn()} onToggleResolved={onToggleResolved} />,
    );

    expect(screen.queryByText("resolved")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Resolve" }));
    expect(onToggleResolved).toHaveBeenCalledTimes(1);

    rerender(<GraphNoteThread note={note({ resolved: true })} onReply={vi.fn()} onEditReply={vi.fn()} onDeleteReply={vi.fn()} onToggleResolved={onToggleResolved} />);
    expect(screen.getByText("resolved")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Unresolve" })).toBeTruthy();
  });

  it("edits a reply inline", async () => {
    const user = userEvent.setup();
    const onEditReply = vi.fn();
    render(
      <GraphNoteThread
        note={note()}
        onReply={vi.fn()}
        onEditReply={onEditReply}
        onDeleteReply={vi.fn()}
        onToggleResolved={vi.fn()}
      />,
    );
    await user.click(screen.getByRole("button", { name: "2 replies" }));
    await user.click(screen.getAllByRole("button", { name: "Edit reply by Bob" })[0]);

    const input = screen.getByLabelText("Edit reply");
    await user.clear(input);
    await user.type(input, "Updated reply");
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(onEditReply).toHaveBeenCalledWith("r1", "Updated reply");
    expect(screen.queryByLabelText("Edit reply")).toBeNull();
  });

  it("deletes a reply", async () => {
    const user = userEvent.setup();
    const onDeleteReply = vi.fn();
    render(
      <GraphNoteThread
        note={note()}
        onReply={vi.fn()}
        onEditReply={vi.fn()}
        onDeleteReply={onDeleteReply}
        onToggleResolved={vi.fn()}
      />,
    );
    await user.click(screen.getByRole("button", { name: "2 replies" }));
    await user.click(screen.getAllByRole("button", { name: "Delete reply by Bob" })[1]);

    expect(onDeleteReply).toHaveBeenCalledWith("r2");
  });

  it("renders reply text through the shared rich renderer", async () => {
    const user = userEvent.setup();
    render(
      <GraphNoteThread
        note={note()}
        onReply={vi.fn()}
        onEditReply={vi.fn()}
        onDeleteReply={vi.fn()}
        onToggleResolved={vi.fn()}
        renderText={(text) => <mark>{text.toUpperCase()}</mark>}
      />,
    );
    await user.click(screen.getByRole("button", { name: "2 replies" }));
    expect(screen.getByText("FIRST REPLY")).toBeTruthy();
  });
});
