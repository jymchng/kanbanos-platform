import { lazy, useSyncExternalStore, type ComponentType, type LazyExoticComponent } from "react";
import { Dialog } from "@/components/ui/Dialog";
import { ReloadOffer } from "@/components/feedback/ReloadOffer";
import { isOutdated, onOutdated } from "./webBuild";

// What Chrome, Firefox, Safari and Vite's own preloading of styles say.
const NOT_LOADED = /dynamically imported module|importing a module script failed|unable to preload css/i;

/**
 * Stands in for a page, tab or dialog whose file could not be loaded, mostly
 * because an update replaced it. What the user opened as a dialog stays one.
 */
export function MissingPart({ onClose }: { onClose?: () => void }) {
  const outdated = useSyncExternalStore(onOutdated, isOutdated);
  const text = outdated
    ? "KanbanOS was updated, and this part needs the new version."
    : "This part could not be loaded. KanbanOS may have been updated, or the connection was lost.";
  if (onClose) {
    return (
      <Dialog open onClose={onClose} title="Reload needed">
        {/* The text takes the focus, not the button: whoever is already
            typing must not reload with the space bar. */}
        <p data-autofocus tabIndex={-1} className="text-sm text-slate-200 outline-none">
          {text}
        </p>
        <p className="mt-3 flex flex-wrap items-center gap-x-2 text-sm text-slate-200">
          <ReloadOffer />
        </p>
      </Dialog>
    );
  }
  return (
    <div className="flex flex-wrap items-center justify-center gap-x-2 p-6 text-sm text-slate-200">
      <span role="alert">{text}</span>
      <ReloadOffer />
    </div>
  );
}

/**
 * React's `lazy` for everything that is loaded later. Without it, one missing
 * file takes down the page around it, and with it what somebody was writing.
 */
// eslint-disable-next-line @typescript-eslint/no-explicit-any -- as in React's own type of lazy
export function lazyPart<T extends ComponentType<any>>(
  load: () => Promise<{ default: T }>,
  Missing: NoInfer<T> = MissingPart as unknown as T,
): LazyExoticComponent<T> {
  return lazy(() =>
    load().catch((error: unknown) => {
      if (!(error instanceof Error) || !NOT_LOADED.test(error.message)) throw error;
      console.error("Part of the web app could not be loaded:", error);
      return { default: Missing };
    }),
  );
}
