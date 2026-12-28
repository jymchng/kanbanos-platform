import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it } from "vitest";
import { hasUnsavedText, watchTypedText } from "../unsavedText";

let stop: () => void;
beforeEach(() => { stop = watchTypedText(); });
afterEach(() => stop());

function type(label: string, value: string) {
  const field = screen.getByLabelText(label);
  fireEvent.focusIn(field);
  fireEvent.input(field, { target: { value } });
  return field as HTMLInputElement;
}

it("finds a comment until it is sent", () => {
  render(<textarea aria-label="Comment" />);
  expect(hasUnsavedText()).toBe(false);
  const field = type("Comment", "half a sen");
  expect(hasUnsavedText()).toBe(true);
  field.value = "";
  expect(hasUnsavedText()).toBe(false);
});

it("finds a changed description, but not one that is as before", () => {
  render(<textarea aria-label="Description" defaultValue="Old text" />);
  type("Description", "");
  expect(hasUnsavedText()).toBe(true);
  type("Description", "Old text");
  expect(hasUnsavedText()).toBe(false);
});

it("forgets a new card whose dialog was closed", () => {
  const { unmount } = render(<input aria-label="Title" />);
  type("Title", "New card");
  expect(hasUnsavedText()).toBe(true);
  unmount();
  expect(hasUnsavedText()).toBe(false);
});

it("leaves out searches and filters", () => {
  render(<><input aria-label="Search cards" /><input aria-label="Nodes" placeholder="Filter nodes..." /><input role="combobox" aria-label="Assignee" /></>);
  type("Search cards", "a");
  type("Nodes", "b");
  type("Assignee", "c");
  expect(hasUnsavedText()).toBe(false);
});
