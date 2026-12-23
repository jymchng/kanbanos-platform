import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { AsyncButton } from "../AsyncButton";

describe("AsyncButton", () => {
  it("renders normally when idle", () => {
    const onClick = vi.fn();
    render(<AsyncButton onClick={onClick}>Save</AsyncButton>);
    const button = screen.getByRole("button", { name: "Save" });
    expect(button.getAttribute("aria-busy")).toBeNull();
    expect(button).not.toHaveProperty("disabled", true);
    fireEvent.click(button);
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it("announces the busy state and blocks a second click", () => {
    const onClick = vi.fn();
    render(
      <AsyncButton loading loadingLabel="Saving…" onClick={onClick}>
        Save
      </AsyncButton>,
    );
    const button = screen.getByRole("button", { name: /Saving/ });
    expect(button.getAttribute("aria-busy")).toBe("true");
    expect((button as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByRole("status")).toBeTruthy();
    fireEvent.click(button);
    expect(onClick).not.toHaveBeenCalled();
  });
});
