import { cn } from "@/components/ui/cn";
import { useThemePreference } from "@/lib/useTheme";
import type { ThemePreference } from "@/lib/theme";

const NEXT: Record<ThemePreference, ThemePreference> = {
  system: "light",
  light: "dark",
  dark: "system",
};

const LABELS: Record<ThemePreference, string> = {
  system: "System",
  light: "Light",
  dark: "Dark",
};

function SunIcon() {
  return (
    <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" className="h-4 w-4" aria-hidden="true">
      <circle cx="10" cy="10" r="3.5" />
      <path d="M10 2.5v2M10 15.5v2M2.5 10h2M15.5 10h2M4.7 4.7l1.4 1.4M13.9 13.9l1.4 1.4M15.3 4.7l-1.4 1.4M6.1 13.9l-1.4 1.4" strokeLinecap="round" />
    </svg>
  );
}

function MoonIcon() {
  return (
    <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" className="h-4 w-4" aria-hidden="true">
      <path d="M16 12.2A6.5 6.5 0 0 1 7.8 4a6.5 6.5 0 1 0 8.2 8.2Z" strokeLinejoin="round" />
    </svg>
  );
}

function SystemIcon() {
  return (
    <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" className="h-4 w-4" aria-hidden="true">
      <rect x="2.5" y="4" width="15" height="9.5" rx="1" />
      <path d="M7 16.5h6M10 13.5v3" strokeLinecap="round" />
    </svg>
  );
}

function iconFor(preference: ThemePreference) {
  if (preference === "light") return <SunIcon />;
  if (preference === "dark") return <MoonIcon />;
  return <SystemIcon />;
}

/**
 * Header control: cycles System -> Light -> Dark. The full three-way choice
 * lives in Settings -> Appearance.
 */
export function ThemeToggle() {
  const [preference, setPreference] = useThemePreference();
  const next = NEXT[preference];
  return (
    <button
      type="button"
      onClick={() => setPreference(next)}
      aria-label={`Theme: ${LABELS[preference]}. Switch to ${LABELS[next]}.`}
      title={`Theme: ${LABELS[preference]} (switch to ${LABELS[next]})`}
      className="flex h-7 w-7 shrink-0 items-center justify-center rounded border border-slate-800 bg-slate-900 text-slate-400 transition-colors hover:border-slate-600 hover:text-slate-200 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500"
    >
      {iconFor(preference)}
    </button>
  );
}

/** Settings control: explicit System / Light / Dark choice. */
export function ThemePreferenceField() {
  const [preference, setPreference] = useThemePreference();
  return (
    <fieldset>
      <legend className="mb-1 block font-mono text-[10px] uppercase tracking-label text-slate-500">Theme</legend>
      <div className="inline-flex rounded-md border border-slate-800 bg-slate-900 p-0.5">
        {(["system", "light", "dark"] as ThemePreference[]).map((option) => (
          <label
            key={option}
            className={cn(
              "inline-flex min-h-6 cursor-pointer items-center gap-1 rounded px-2 text-xs transition-colors",
              "focus-within:ring-2 focus-within:ring-indigo-500 focus-within:ring-offset-1 focus-within:ring-offset-slate-950",
              preference === option
                ? "bg-slate-800 text-indigo-300"
                : "text-slate-400 hover:text-slate-200",
            )}
          >
            <input
              type="radio"
              name="theme-preference"
              value={option}
              checked={preference === option}
              onChange={() => setPreference(option)}
              className="sr-only"
            />
            {iconFor(option)}
            {LABELS[option]}
          </label>
        ))}
      </div>
      <p className="mt-1 text-xs text-slate-500">System follows your operating system's light or dark setting.</p>
    </fieldset>
  );
}
