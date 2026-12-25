import { useEffect, useRef, useState } from "react";
import type { KeyboardEvent } from "react";

export const SEARCH_PAUSE_MS = 300;

/**
 * State for a search box that sends requests: the text updates on every
 * keystroke, and `onSearch` runs after a pause in typing or at once on Enter.
 * `value` is the term currently searched. When something else changes it (Back,
 * a saved search), the box follows and unsent typing is dropped.
 */
export function useSearchInput(value: string, onSearch: (term: string) => void) {
  const [text, setText] = useState(value);
  const searched = useRef(value);
  const latestOnSearch = useRef(onSearch);
  latestOnSearch.current = onSearch;

  useEffect(() => {
    if (value === searched.current) return;
    searched.current = value;
    setText(value);
  }, [value]);

  const search = (term: string) => {
    if (term === searched.current) return;
    searched.current = term;
    latestOnSearch.current(term);
  };

  useEffect(() => {
    if (text === searched.current) return;
    const timer = window.setTimeout(() => search(text), SEARCH_PAUSE_MS);
    return () => window.clearTimeout(timer);
  }, [text]); // eslint-disable-line react-hooks/exhaustive-deps

  const onKeyDown = (event: KeyboardEvent) => {
    // Enter also confirms an IME composition; that is not a search.
    if (event.key === "Enter" && !event.nativeEvent.isComposing) search(text);
  };

  return { text, setText, onKeyDown };
}
