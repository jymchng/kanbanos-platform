import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
// The Tailwind config is plain JavaScript without type declarations.
// @ts-expect-error -- see above
import config from "../../tailwind.config.js";
import {
  THEME_STORAGE_KEY,
  applyTheme,
  isThemePreference,
  nextThemePreference,
  readThemePreference,
  resolveTheme,
  writeThemePreference,
} from "./theme";

function memoryStorage(initial: Record<string, string> = {}) {
  const data = { ...initial };
  return {
    getItem: (key: string) => data[key] ?? null,
    setItem: (key: string, value: string) => {
      data[key] = value;
    },
    data,
  };
}

describe("theme preference resolution", () => {
  it("follows the system setting only for 'system'", () => {
    expect(resolveTheme("system", true)).toBe("dark");
    expect(resolveTheme("system", false)).toBe("light");
    expect(resolveTheme("light", true)).toBe("light");
    expect(resolveTheme("dark", false)).toBe("dark");
  });

  it("cycles system -> light -> dark -> system", () => {
    expect(nextThemePreference("system")).toBe("light");
    expect(nextThemePreference("light")).toBe("dark");
    expect(nextThemePreference("dark")).toBe("system");
  });

  it("reads a stored preference and falls back to system", () => {
    expect(readThemePreference(memoryStorage({ [THEME_STORAGE_KEY]: "dark" }))).toBe("dark");
    expect(readThemePreference(memoryStorage())).toBe("system");
    expect(readThemePreference(memoryStorage({ [THEME_STORAGE_KEY]: "sepia" }))).toBe("system");
    expect(isThemePreference("sepia")).toBe(false);
  });

  it("persists the preference", () => {
    const storage = memoryStorage();
    writeThemePreference("light", storage);
    expect(storage.data[THEME_STORAGE_KEY]).toBe("light");
  });

  it("applies the resolved theme as class, data attribute and color-scheme", () => {
    const root = document.createElement("html");
    applyTheme("dark", root);
    expect(root.classList.contains("dark")).toBe(true);
    expect(root.dataset.theme).toBe("dark");
    expect(root.style.colorScheme).toBe("dark");
    applyTheme("light", root);
    expect(root.classList.contains("dark")).toBe(false);
    expect(root.dataset.theme).toBe("light");
    expect(root.style.colorScheme).toBe("light");
  });
});

describe("theme token mapping", () => {
  const css = readFileSync("src/index.css", "utf8");
  const darkAt = css.indexOf(".dark {");
  const lightPart = darkAt === -1 ? css : css.slice(0, darkAt);
  const darkPart = darkAt === -1 ? "" : css.slice(darkAt);
  const colorValues = Object.values(config.theme.extend.colors).flatMap((value) =>
    typeof value === "string" ? [value] : Object.values(value as Record<string, string>),
  );

  it("routes every Tailwind colour through a CSS custom property", () => {
    for (const value of colorValues) {
      expect(value).toMatch(/^rgb\(var\(--[a-z0-9-]+\) \/ <alpha-value>\)$/);
    }
  });

  it("defines every referenced token in both the light and dark themes", () => {
    const names = new Set(colorValues.map((value) => value.match(/var\((--[a-z0-9-]+)\)/)?.[1]));
    expect(names.size).toBeGreaterThan(40);
    for (const name of names) {
      if (!name) continue;
      expect(lightPart, `${name} missing from light theme`).toContain(`${name}:`);
      expect(darkPart, `${name} missing from dark theme`).toContain(`${name}:`);
    }
  });

  it("applies the stored theme before the bundle loads", () => {
    const html = readFileSync("index.html", "utf8");
    const inline = html.indexOf("kanbanos_theme");
    const bundle = html.indexOf("/src/main.tsx");
    expect(inline).toBeGreaterThan(-1);
    expect(inline).toBeLessThan(bundle);
  });

  it("actually changes the surface and text tokens between themes", () => {
    const value = (part: string, name: string) => part.match(new RegExp(`${name}:\\s*([^;]+);`))?.[1]?.trim();
    expect(value(lightPart, "--paper-950")).not.toBe(value(darkPart, "--paper-950"));
    expect(value(lightPart, "--paper-100")).not.toBe(value(darkPart, "--paper-100"));
  });
});
