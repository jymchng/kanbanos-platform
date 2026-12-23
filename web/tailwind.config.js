import forms from "@tailwindcss/forms";

/**
 * KanbanOS "Reading Room" theme.
 *
 * The product is a working card catalogue: warm paper, near-black ink, an
 * oxblood stamp for primary marks, filed-green / ochre / prussian state inks,
 * hairline rules and squared corners. The legacy utility names (slate,
 * indigo, ...) are kept in the markup and remapped here, so every surface
 * inherits the same world.
 */
const paper = {
  50: "#14110B",
  100: "#17140E",
  200: "#262218",
  300: "#383326",
  400: "#4A4333",
  500: "#5C5340",
  600: "#6E644C",
  700: "#C6B896",
  800: "#DDD2B8",
  900: "#FAF6EA",
  950: "#F1EBDD",
};

const stamp = {
  50: "#3B0F0B",
  100: "#571511",
  200: "#6E1D18",
  300: "#7C211C",
  400: "#B65445",
  500: "#A3362B",
  600: "#8E2A22",
  700: "#B4654F",
  800: "#D9A99A",
  900: "#EED3C9",
  950: "#F6E7E1",
};

const filed = {
  100: "#1C3627",
  200: "#234430",
  300: "#2E553D",
  400: "#356246",
  500: "#3D6B4F",
  600: "#4A7A5B",
  700: "#6F9A63",
  800: "#A9C6A0",
  900: "#D7E5D1",
  950: "#EAF1E6",
};

const overdue = {
  100: "#551C12",
  200: "#6A2318",
  300: "#7E2A1D",
  400: "#8F2E20",
  500: "#B64A36",
  600: "#A33226",
  700: "#C77F6C",
  800: "#E0B0A2",
  900: "#F2D5CC",
  950: "#F9E9E4",
};

const ochre = {
  100: "#4A330D",
  200: "#5E4112",
  300: "#7A5416",
  400: "#8F651B",
  500: "#A8731F",
  600: "#B98633",
  700: "#B8944E",
  800: "#D8BC82",
  900: "#EFE1C2",
  950: "#F7EFDD",
};

const prussian = {
  100: "#122839",
  200: "#183345",
  300: "#244861",
  400: "#28516D",
  500: "#2C5677",
  600: "#3C6C8E",
  700: "#7FA3B8",
  800: "#B0C6D2",
  900: "#DCE7EC",
  950: "#EDF3F5",
};

const violet = {
  100: "#2B1833",
  200: "#382041",
  300: "#4A2E56",
  400: "#533563",
  500: "#5B3A6B",
  600: "#73507F",
  700: "#9A7FA8",
  800: "#BFA8C9",
  900: "#E4DAE8",
  950: "#F1EBF3",
};

/** @type {import('tailwindcss').Config} */
export default {
  content: ["./index.html", "./src/**/*.{ts,tsx}"],
  theme: {
    extend: {
      fontFamily: {
        sans: ['"Archivo"', "ui-sans-serif", "system-ui", "-apple-system", "Segoe UI", "sans-serif"],
        mono: ['"Courier Prime"', "ui-monospace", "SFMono-Regular", "Menlo", "monospace"],
      },
      colors: {
        // Legacy names, remapped into the reading room.
        slate: paper,
        gray: paper,
        zinc: paper,
        neutral: paper,
        stone: paper,
        indigo: stamp,
        blue: prussian,
        sky: prussian,
        emerald: filed,
        green: filed,
        red: overdue,
        rose: overdue,
        amber: ochre,
        yellow: ochre,
        orange: ochre,
        purple: violet,
        violet,
        white: "#FFFDF6",
        black: "#1B1811",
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
