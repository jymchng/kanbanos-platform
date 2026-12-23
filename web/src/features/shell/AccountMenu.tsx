import { useEffect, useRef, useState } from "react";
import type { KeyboardEvent as ReactKeyboardEvent } from "react";
import type { SessionIdentity } from "@/lib/api";
import { Button } from "@/components/ui/Button";

/**
 * Account trigger and menu. Escape closes the menu and returns focus to the
 * trigger; opening the menu moves focus to its first action.
 */
export function AccountMenu({ identity, onLogout }: { identity: SessionIdentity | null; onLogout: () => void }) {
  const [open, setOpen] = useState(false);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    panelRef.current?.querySelector<HTMLElement>("button")?.focus();
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      event.stopPropagation();
      setOpen(false);
      triggerRef.current?.focus();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open]);

  const onMenuKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    const items = [...(panelRef.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])];
    if (items.length === 0) return;
    const index = items.indexOf(document.activeElement as HTMLElement);
    if (event.key === "ArrowDown") {
      event.preventDefault();
      items[(index + 1) % items.length].focus();
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      items[(index - 1 + items.length) % items.length].focus();
    } else if (event.key === "Home") {
      event.preventDefault();
      items[0].focus();
    } else if (event.key === "End") {
      event.preventDefault();
      items[items.length - 1].focus();
    }
  };

  return (
    <div className="relative">
      <button
        ref={triggerRef}
        type="button"
        aria-label="Account menu"
        aria-expanded={open}
        aria-haspopup="menu"
        onClick={() => setOpen((value) => !value)}
        className="flex items-center gap-2 rounded border border-slate-800 bg-slate-900 px-1.5 py-1 text-xs text-slate-300 hover:border-slate-600"
      >
        <span className="flex h-6 w-6 items-center justify-center rounded-sm border border-indigo-700 bg-indigo-950 font-mono text-[10px] font-bold text-indigo-300">
          {identity?.display_name?.slice(0, 2).toUpperCase() ?? "??"}
        </span>
        <span className="hidden max-w-32 truncate lg:inline">{identity?.display_name ?? "Account"}</span>
      </button>
      {open ? (
        <>
          <button
            type="button"
            aria-label="Close account menu"
            tabIndex={-1}
            className="fixed inset-0 z-40 cursor-default"
            onClick={() => setOpen(false)}
          />
          <div
            ref={panelRef}
            role="menu"
            aria-label="Account"
            onKeyDown={onMenuKeyDown}
            className="fixed inset-x-2 top-14 z-50 animate-sheet-in rounded border border-slate-700 bg-slate-900 p-3 shadow-xl sm:absolute sm:inset-x-auto sm:end-0 sm:top-9 sm:w-64"
          >
            <p className="text-xs font-semibold text-slate-200">{identity?.display_name}</p>
            <p className="mt-0.5 font-mono text-[10px] uppercase tracking-wide text-slate-500">
              {identity?.username ? `@${identity.username}` : identity?.type}
            </p>
            {identity?.tenant_slug ? (
              <p className="mt-1 font-mono text-[10px] uppercase tracking-label text-slate-600">
                tenant: {identity.tenant_slug}
              </p>
            ) : null}
            <Button role="menuitem" variant="outline" size="sm" className="mt-3 w-full" onClick={onLogout}>
              Sign out
            </Button>
          </div>
        </>
      ) : null}
    </div>
  );
}
