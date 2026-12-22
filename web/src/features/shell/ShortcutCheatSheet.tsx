import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { shortcutGroups } from "./shortcuts";

export interface ShortcutCheatSheetProps {
  open: boolean;
  onClose: () => void;
}

function Kbd({ children }: { children: string }) {
  return (
    <kbd className="rounded border border-slate-700 bg-slate-950 px-1.5 py-0.5 font-mono text-[10px] text-slate-300">
      {children}
    </kbd>
  );
}

/** `?` reference, grouped by the context each shortcut belongs to. */
export function ShortcutCheatSheet({ open, onClose }: ShortcutCheatSheetProps) {
  const groups = shortcutGroups();
  return (
    <Dialog open={open} onClose={onClose} title="Keyboard shortcuts" widthClassName="max-w-2xl">
      <div className="space-y-5">
        {groups.map((group, groupIndex) => (
          <section key={group.context} aria-labelledby={`shortcuts-group-${groupIndex}`}>
            <h3
              id={`shortcuts-group-${groupIndex}`}
              className="font-mono text-[10px] uppercase tracking-label text-slate-500"
            >
              {group.context}
            </h3>
            <ul className="mt-2 space-y-1">
              {group.shortcuts.map((shortcut) => (
                <li
                  key={`${group.context}-${shortcut.label}-${shortcut.keys.join("-")}`}
                  className="flex items-baseline justify-between gap-3 rounded px-2 py-1 odd:bg-slate-950/40"
                >
                  <span className="text-xs text-slate-300">{shortcut.label}</span>
                  <span className="flex shrink-0 items-center gap-1">
                    {shortcut.keys.map((key) => (
                      <Kbd key={key}>{key}</Kbd>
                    ))}
                  </span>
                </li>
              ))}
            </ul>
          </section>
        ))}
        <div className="flex justify-end border-t border-slate-800 pt-3">
          <Button data-autofocus onClick={onClose}>
            Close
          </Button>
        </div>
      </div>
    </Dialog>
  );
}
