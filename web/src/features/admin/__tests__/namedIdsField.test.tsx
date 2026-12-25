import { useState } from "react";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, expect, it, vi } from "vitest";
import { NamedIdsField } from "../access/NamedIdsField";

const id = (n: number) => `00000000-0000-4000-8000-00000000000${n}`;
const people = [{ id: id(1), display_name: "Ann" }, { id: id(2), display_name: "Bob" }];

function Harness({ initial, onValue, ...rest }: { initial: string; onValue: (v: string) => void; single?: boolean; readOnly?: boolean }) {
  const [value, setValue] = useState(initial);
  onValue(value);
  return <NamedIdsField kind="person" label="Recipients" value={value} onChange={setValue} {...rest} />;
}

function show(initial: string, props: { single?: boolean; readOnly?: boolean } = {}) {
  vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ data: people, meta: { has_more: false } }))));
  const onValue = vi.fn();
  render(
    <QueryClientProvider client={new QueryClient()}>
      <Harness initial={initial} onValue={onValue} {...props} />
    </QueryClientProvider>,
  );
  return () => onValue.mock.lastCall?.[0];
}

afterEach(() => vi.unstubAllGlobals());

it("shows names for stored ids, keeps unknown ones, and adds and removes by name", async () => {
  const value = show(`${id(1)}, ${id(7)}`);
  expect(await screen.findByText("Ann")).toBeTruthy();
  expect(screen.getByText(id(7))).toBeTruthy();
  const box = screen.getByRole("combobox", { name: "Recipients" });
  fireEvent.change(box, { target: { value: "Bo" } });
  fireEvent.click(await screen.findByRole("option", { name: /Bob/ }));
  expect(value()).toBe([id(1), id(7), id(2)].join(","));
  fireEvent.click(screen.getByRole("button", { name: "Remove Ann" }));
  expect(value()).toBe([id(7), id(2)].join(","));
  await waitFor(() => expect(document.activeElement).toBe(box));
});

it("holds one when single", async () => {
  const value = show("", { single: true });
  fireEvent.click(screen.getByRole("combobox"));
  fireEvent.click(await screen.findByRole("option", { name: "Ann" }));
  expect(value()).toBe(id(1));
  expect(screen.queryByRole("combobox")).toBeNull();
});

it("only lists names when read-only", async () => {
  show(id(2), { readOnly: true });
  expect(await screen.findByText("Bob")).toBeTruthy();
  expect(screen.queryByRole("combobox")).toBeNull();
  expect(screen.queryByRole("button")).toBeNull();
});
