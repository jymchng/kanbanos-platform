import forms from "@tailwindcss/forms";

/**
 * KanbanOS "Reading Room" theme.
 *
 * The product is a working card catalogue: warm paper, near-black ink, an
 * oxblood stamp for primary marks, filed-green / ochre / prussian state inks,
 * hairline rules and squared corners. The legacy utility names (slate,
 * indigo, ...) are kept in the markup and remapped here.
 *
 * Every colour resolves through CSS custom properties (RGB channels) defined
 * in src/index.css, so the same markup renders the light reading room and the
 * dark "night reading" theme when <html> has the `dark` class.
 */

const SHADES_11 = [50, 100, 200, 300, 400, 500, 600, 700, 800, 900, 950];
const SHADES_10 = [100, 200, 300, 400, 500, 600, 700, 800, 900, 950];

const ramp = (name, shades) =>
  Object.fromEntries(shades.map((shade) => [shade, `rgb(var(--${name}-${shade}) / <alpha-value>)`]));

/** @type {import('tailwindcss').Config} */
export default {
  darkMode: "class",
  content: ["./index.html", "./src/**/*.{ts,tsx}"],
  theme: {
    extend: {
      fontFamily: {
        sans: ['"Archivo"', "ui-sans-serif", "system-ui", "-apple-system", "Segoe UI", "sans-serif"],
        mono: ['"Courier Prime"', "ui-monospace", "SFMono-Regular", "Menlo", "monospace"],
      },
      colors: {
        // Legacy names, remapped into the reading room.
        slate: ramp("paper", SHADES_11),
        gray: ramp("paper", SHADES_11),
        zinc: ramp("paper", SHADES_11),
        neutral: ramp("paper", SHADES_11),
        stone: ramp("paper", SHADES_11),
        indigo: ramp("stamp", SHADES_11),
        blue: ramp("prussian", SHADES_10),
        sky: ramp("prussian", SHADES_10),
        emerald: ramp("filed", SHADES_10),
        green: ramp("filed", SHADES_10),
        red: ramp("overdue", SHADES_10),
        rose: ramp("overdue", SHADES_10),
        amber: ramp("ochre", SHADES_10),
        yellow: ramp("ochre", SHADES_10),
        orange: ramp("ochre", SHADES_10),
        purple: ramp("violet", SHADES_10),
        violet: ramp("violet", SHADES_10),
        white: "rgb(var(--white) / <alpha-value>)",
        black: "rgb(var(--black) / <alpha-value>)",
      },
      borderRadius: {
        none: "0",
        sm: "1px",
        DEFAULT: "2px",
        md: "2px",
        lg: "3px",
        xl: "4px",
        "2xl": "6px",
        "3xl": "8px",
      },
      boxShadow: {
        sm: "0 1px 0 0 rgba(27,24,17,0.04)",
        DEFAULT: "0 1px 2px 0 rgba(27,24,17,0.10)",
        md: "0 1px 3px 0 rgba(27,24,17,0.12)",
        lg: "0 2px 6px -1px rgba(27,24,17,0.16)",
        xl: "0 4px 14px -2px rgba(27,24,17,0.20)",
        "2xl": "0 10px 30px -6px rgba(27,24,17,0.28)",
        inner: "inset 0 1px 2px 0 rgba(27,24,17,0.10)",
        stamp: "0 1px 0 0 rgba(142,42,34,0.18)",
      },
      letterSpacing: {
        label: "0.14em",
      },
      keyframes: {
        "sheet-in": {
          "0%": { opacity: "0", transform: "translateY(-4px)" },
          "100%": { opacity: "1", transform: "translateY(0)" },
        },
        "drawer-in": {
          "0%": { opacity: "0", transform: "translateX(var(--drawer-enter-x, -8px))" },
          "100%": { opacity: "1", transform: "translateX(0)" },
        },
      },
      animation: {
        "sheet-in": "sheet-in 160ms cubic-bezier(0.16,1,0.3,1) both",
        "drawer-in": "drawer-in 200ms cubic-bezier(0.16,1,0.3,1) both",
      },
    },
  },
  plugins: [forms],
};
