import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { THEME_STORAGE_KEY, initTheme } from "@/lib/theme";
import { ThemePreferenceField, ThemeToggle } from "../ThemeToggle";

beforeEach(() => {
  localStorage.clear();
  const root = document.documentElement;
  root.classList.remove("dark");
  delete root.dataset.theme;
  root.style.colorScheme = "";
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("ThemeToggle", () => {
  it("cycles system -> light -> dark, applies the theme and persists it", () => {
    render(<ThemeToggle />);

    fireEvent.click(screen.getByRole("button", { name: /Theme: System/ }));
    expect(localStorage.getItem(THEME_STORAGE_KEY)).toBe("light");
    expect(document.documentElement.dataset.theme).toBe("light");
    expect(document.documentElement.classList.contains("dark")).toBe(false);

    fireEvent.click(screen.getByRole("button", { name: /Theme: Light/ }));
    expect(localStorage.getItem(THEME_STORAGE_KEY)).toBe("dark");
    expect(document.documentElement.dataset.theme).toBe("dark");
    expect(document.documentElement.classList.contains("dark")).toBe(true);
  });

  it("survives an environment without matchMedia", () => {
    // jsdom has no matchMedia; 'system' must resolve to light, not throw.
    expect(() => render(<ThemeToggle />)).not.toThrow();
    expect(document.querySelector('button[aria-label^="Theme:"]')).toBeTruthy();
  });
});

describe("ThemePreferenceField", () => {
  it("renders three options, applies the choice and shows keyboard focus", () => {
    render(<ThemePreferenceField />);
    const options = screen.getAllByRole("radio");
    expect(options).toHaveLength(3);

    const dark = screen.getByRole("radio", { name: "Dark" });
    fireEvent.click(dark);
    expect(localStorage.getItem(THEME_STORAGE_KEY)).toBe("dark");
    expect(document.documentElement.classList.contains("dark")).toBe(true);
    expect((dark as HTMLInputElement).checked).toBe(true);

    // The input is sr-only, so the visible ring must be on its label.
    expect(dark.closest("label")?.className).toContain("focus-within:ring-2");
  });
});

describe("initTheme", () => {
  it("follows the OS setting while the preference is system", () => {
    let dark = false;
    const listeners = new Set<() => void>();
    const media = {
      get matches() {
        return dark;
      },
      addEventListener: (_event: string, listener: () => void) => listeners.add(listener),
      removeEventListener: (_event: string, listener: () => void) => listeners.delete(listener),
    };
    vi.stubGlobal("matchMedia", vi.fn(() => media));

    const stop = initTheme();
    expect(document.documentElement.dataset.theme).toBe("light");

    dark = true;
    for (const listener of listeners) listener();
    expect(document.documentElement.dataset.theme).toBe("dark");

    localStorage.setItem(THEME_STORAGE_KEY, "light");
    for (const listener of listeners) listener();
    expect(document.documentElement.dataset.theme).toBe("light");

    stop();
  });
});
