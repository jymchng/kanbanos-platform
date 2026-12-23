// Colour helpers for user-supplied values (board column, state and entity
// colours come from tenant configuration, so they cannot be a design token).

export interface Rgb {
  r: number;
  g: number;
  b: number;
}

const PAPER_INK = "#1B1811";
const PAPER_LIGHT = "#FFFDF6";
const INK_RGB: Rgb = { r: 0x1b, g: 0x18, b: 0x11 };
const LIGHT_RGB: Rgb = { r: 0xff, g: 0xfd, b: 0xf6 };
const WHITE_RGB: Rgb = { r: 255, g: 255, b: 255 };
const BLACK_RGB: Rgb = { r: 0, g: 0, b: 0 };

/** Parses #rgb / #rrggbb; returns null for anything else. */
export function parseHexColor(value: string | null | undefined): Rgb | null {
  if (!value) return null;
  const hex = value.trim().replace(/^#/, "");
  if (!/^[0-9a-f]{3}$|^[0-9a-f]{6}$/i.test(hex)) return null;
  const full = hex.length === 3 ? hex.split("").map((c) => c + c).join("") : hex;
  return {
    r: parseInt(full.slice(0, 2), 16),
    g: parseInt(full.slice(2, 4), 16),
    b: parseInt(full.slice(4, 6), 16),
  };
}

export function rgbToHex({ r, g, b }: Rgb): string {
  return "#" + [r, g, b].map((v) => Math.round(v).toString(16).padStart(2, "0")).join("").toUpperCase();
}

/** WCAG relative luminance (0 = black, 1 = white). */
export function relativeLuminance({ r, g, b }: Rgb): number {
  const channel = (value: number) => {
    const v = value / 255;
    return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b);
}

/** WCAG contrast ratio, 1 (identical) to 21 (black on white). */
export function contrastRatio(a: Rgb, b: Rgb): number {
  const l1 = relativeLuminance(a);
  const l2 = relativeLuminance(b);
  return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
}

export function mixColor(a: Rgb, b: Rgb, amount: number): Rgb {
  return {
    r: a.r + (b.r - a.r) * amount,
    g: a.g + (b.g - a.g) * amount,
    b: a.b + (b.b - a.b) * amount,
  };
}

/**
 * Picks the theme's ink or paper text colour for an arbitrary background by
 * comparing WCAG contrast. Unknown colours fall back to light text, which is
 * what the default (oxblood) column colour needs.
 */
export function readableTextColor(background: string | null | undefined): string {
  const rgb = parseHexColor(background);
  if (!rgb) return PAPER_LIGHT;
  return contrastRatio(LIGHT_RGB, rgb) >= contrastRatio(INK_RGB, rgb) ? PAPER_LIGHT : PAPER_INK;
}

/**
 * Text and background for a coloured chip whose background comes from tenant
 * configuration. Mid-tone colours (e.g. violet #8b5cf6) cannot reach AA with
 * either ink or paper text, so the background is nudged darker or lighter
 * until the chosen text colour passes 4.5:1. The hue is preserved.
 */
export function readableChip(background: string | null | undefined): {
  backgroundColor: string;
  color: string;
} {
  let rgb = parseHexColor(background) ?? { r: 0x8e, g: 0x2a, b: 0x22 };
  for (let step = 0; step < 10; step++) {
    const light = contrastRatio(LIGHT_RGB, rgb);
    const ink = contrastRatio(INK_RGB, rgb);
    const useLight = light >= ink;
    const color = useLight ? PAPER_LIGHT : PAPER_INK;
    if ((useLight ? light : ink) >= 4.5) {
      return { backgroundColor: rgbToHex(rgb), color };
    }
    rgb = useLight ? mixColor(rgb, BLACK_RGB, 0.12) : mixColor(rgb, WHITE_RGB, 0.12);
  }
  const light = contrastRatio(LIGHT_RGB, rgb);
  const ink = contrastRatio(INK_RGB, rgb);
  if (Math.max(light, ink) >= 4.5) {
    return { backgroundColor: rgbToHex(rgb), color: light >= ink ? PAPER_LIGHT : PAPER_INK };
  }
  // This hue cannot reach AA with either ink or paper: use the highest-contrast
  // pair rather than returning a chip that fails the contrast promise.
  return { backgroundColor: "#000000", color: PAPER_LIGHT };
}
