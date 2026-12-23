import { useCallback, useEffect, useState } from "react";
import { THEME_EVENT, readThemePreference, setThemePreference, type ThemePreference } from "@/lib/theme";

/** Current stored preference plus a setter that applies it immediately. */
export function useThemePreference(): [ThemePreference, (preference: ThemePreference) => void] {
  const [preference, setPreference] = useState<ThemePreference>(() => readThemePreference(window.localStorage));

  useEffect(() => {
    const sync = () => setPreference(readThemePreference(window.localStorage));
    window.addEventListener(THEME_EVENT, sync);
    window.addEventListener("storage", sync);
    return () => {
      window.removeEventListener(THEME_EVENT, sync);
      window.removeEventListener("storage", sync);
    };
  }, []);

  const update = useCallback((next: ThemePreference) => {
    setThemePreference(next);
    setPreference(next);
  }, []);

  return [preference, update];
}
