import { act, fireEvent, render, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import { watchTypedText } from "@/lib/unsavedText";
import { noteServedBuild } from "@/lib/webBuild";
import { NewVersionNotice } from "../NewVersionNotice";

it("offers a reload in a row of its own and warns about typed text", () => {
  document.head.innerHTML = '<meta name="kanbanos-build" content="aaaaaaaaaaaa">';
  const stop = watchTypedText();
  render(<><NewVersionNotice /><textarea aria-label="Comment" /></>);
  const comment = screen.getByLabelText("Comment");
  comment.focus();
  // The live region is there before the news, or screen readers miss it.
  const status = screen.getByRole("status");
  expect(status.textContent).toBe("");
  expect(screen.queryByRole("button")).toBeNull();

  act(() => noteServedBuild(new Headers({ "X-KanbanOS-Web-Build": "bbbbbbbbbbbb" })));
  expect(screen.getByRole("status")).toBe(status);
  expect(status.textContent).toBe("A new version of KanbanOS is available.");
  expect(document.activeElement).toBe(comment);
  const reload = screen.getByRole("button", { name: "Reload" });
  expect(reload.getAttribute("aria-describedby")).toBeNull();

  fireEvent.input(comment, { target: { value: "half a sen" } });
  const warning = document.getElementById(reload.getAttribute("aria-describedby") ?? "");
  expect(warning?.textContent).toMatch(/reloading discards it/);
  // Typing does not make the news be read out again.
  expect(status.contains(warning)).toBe(false);
  stop();
});
