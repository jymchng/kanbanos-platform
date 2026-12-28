import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import { ToastProvider } from "@/components/feedback/Toast";
import type { Card, Task } from "@/lib/api";
import { AssignCardDialog } from "../AssignCardDialog";

vi.mock("@/lib/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/api")>()),
  getTask: vi.fn(),
  searchIdentities: vi.fn(async () => ({ items: [{ id: "u-bob", username: "bob" }], hasMore: false })),
  updateTask: vi.fn(async () => ({})),
}));
import { getTask, updateTask } from "@/lib/api";

it("loads the card, retries after an error, and assigns with its current version", async () => {
  vi.mocked(getTask)
    .mockRejectedValueOnce(new Error("down"))
    .mockResolvedValue({ id: "t1", version: 9, assignee_ids: [], triage_state: "accepted" } as unknown as Task);
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <ToastProvider>
        <AssignCardDialog card={{ id: "t1", number: 3, title: "Login" } as Card} nameOf={(id) => id} onClose={() => {}} />
      </ToastProvider>
    </QueryClientProvider>,
  );
  await userEvent.click(await screen.findByRole("button", { name: "Retry" }));
  await userEvent.click(await screen.findByRole("button", { name: "bob" }));
  expect(updateTask).toHaveBeenCalledWith("t1", { assignee_ids: ["u-bob"] }, 9);
});
