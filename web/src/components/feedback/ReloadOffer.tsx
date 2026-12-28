import { useId, useSyncExternalStore } from "react";
import { hasUnsavedText, onTypedText } from "@/lib/unsavedText";

/** The Reload button, with a warning while typed text would be lost by it. */
export function ReloadOffer() {
  const warningId = useId();
  const unsaved = useSyncExternalStore(onTypedText, hasUnsavedText);
  return (
    <>
      {unsaved ? (
        <span id={warningId} className="font-medium">
          Save or copy the text you typed first: reloading discards it.
        </span>
      ) : null}
      <button
        type="button"
        onClick={() => window.location.reload()}
        aria-describedby={unsaved ? warningId : undefined}
        className="inline-flex min-h-6 items-center rounded px-1 font-medium underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500"
      >
        Reload
      </button>
    </>
  );
}
