import { useSyncExternalStore } from "react";
import { ReloadOffer } from "@/components/feedback/ReloadOffer";
import { isOutdated, onOutdated } from "@/lib/webBuild";

/**
 * Says on every page that this tab runs an older web app than the server hands
 * out. It takes its own row, never the focus, and never reloads by itself.
 */
export function NewVersionNotice() {
  const outdated = useSyncExternalStore(onOutdated, isOutdated);
  return (
    <div
      className={
        outdated
          ? "flex shrink-0 flex-wrap items-center gap-x-2 border-b border-sky-800/60 bg-sky-950/50 px-3 py-1.5 text-xs text-sky-200 md:px-4"
          : undefined
      }
    >
      {/* Always there and without the button, so that it is read out once. */}
      <span role="status">{outdated ? "A new version of KanbanOS is available." : null}</span>
      {outdated ? <ReloadOffer /> : null}
    </div>
  );
}
