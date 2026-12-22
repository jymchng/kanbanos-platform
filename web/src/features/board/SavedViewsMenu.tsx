// Saved-view switcher for the kanban board: apply, save, rename, share,
// delete and mark a default view. Owner-scoped: views shared with the caller
// are listed but read-only. Loading, error and empty states are explicit.

import {
  FormEvent,
  KeyboardEvent as ReactKeyboardEvent,
  ReactNode,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { usePrefetchOnIntent } from "@/lib/usePrefetchOnIntent";
import { Dialog } from "@/components/ui/Dialog";
import { Input } from "@/components/ui/Input";
import { Spinner } from "@/components/ui/Spinner";
import { cn } from "@/components/ui/cn";
import { BoardFilters, countActiveFilters } from "./boardFilters";
import { BoardViewOption, SavedViewsController } from "./useBoardSavedViews";

const noop = () => {};

export interface SavedViewsMenuProps {
  controller: SavedViewsController;
  filters: BoardFilters;
  activeViewId: string | null;
  defaultViewId: string | null;
  onApply: (view: BoardViewOption) => void;
  onSetDefault: (viewId: string | null) => void;
  onSave: (name: string, filters: BoardFilters) => Promise<boolean>;
  onRename: (viewId: string, name: string) => Promise<boolean>;
  onDelete: (viewId: string) => Promise<boolean>;
  onSetSharing: (viewId: string, sharing: string) => Promise<boolean>;
  onCopyLink: () => Promise<boolean>;
  /** Warm the saved-views query when the trigger is hovered or focused. */
  onIntentPrefetch?: () => void;
}

function filterSummary(filters: BoardFilters): string {
  const count = countActiveFilters(filters);
  if (count === 0) return "No filters";
  return count === 1 ? "1 filter" : `${count} filters`;
}

function IconButton({
  label,
  pressed,
  disabled,
  danger,
  onClick,
  children,
}: {
  label: string;
  pressed?: boolean;
  disabled?: boolean;
  danger?: boolean;
  onClick: () => void;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      title={label}
      aria-label={label}
      aria-pressed={pressed}
      disabled={disabled}
      onClick={onClick}
      className={cn(
        "rounded p-1.5 text-slate-400 transition-colors hover:bg-slate-700 hover:text-slate-100",
        "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500",
        "disabled:cursor-not-allowed disabled:opacity-50",
        danger && "hover:bg-red-500/20 hover:text-red-300",
      )}
    >
      {children}
    </button>
  );
}

const iconProps = {
  viewBox: "0 0 20 20",
  fill: "none",
  stroke: "currentColor",
  strokeWidth: 1.5,
  className: "h-4 w-4",
  "aria-hidden": true,
} as const;

function StarIcon({ filled }: { filled: boolean }) {
  return (
    <svg {...iconProps} fill={filled ? "currentColor" : "none"} className={cn("h-4 w-4", filled && "text-amber-300")}>
      <path
        d="M10 2.8l2.2 4.5 5 .7-3.6 3.5.9 5-4.5-2.4-4.5 2.4.9-5L2.8 8l5-.7z"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

function PencilIcon() {
  return (
    <svg {...iconProps}>
      <path d="M3 17l1-4 9-9 3 3-9 9-4 1zM11.5 5.5l3 3" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

function TrashIcon() {
  return (
    <svg {...iconProps}>
      <path d="M4 6h12M8 6V4h4v2M6 6l.7 10h6.6L14 6" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

function ShareIcon() {
  return (
    <svg {...iconProps}>
      <circle cx="6" cy="10" r="2.2" />
      <circle cx="14" cy="5" r="2.2" />
      <circle cx="14" cy="15" r="2.2" />
      <path d="M8 9l4-3M8 11l4 3" strokeLinecap="round" />
    </svg>
  );
}

function LockIcon() {
  return (
    <svg {...iconProps}>
      <rect x="4.5" y="9" width="11" height="8" rx="1.5" />
      <path d="M7 9V6.5a3 3 0 016 0V9" strokeLinecap="round" />
    </svg>
  );
}

function ChevronIcon({ open }: { open: boolean }) {
  return (
    <svg {...iconProps} className={cn("h-3.5 w-3.5 transition-transform", open && "rotate-180")}>
      <path d="M5 7.5l5 5 5-5" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

export function SavedViewsMenu({
  controller,
  filters,
  activeViewId,
  defaultViewId,
  onApply,
  onSetDefault,
  onSave,
  onRename,
  onDelete,
  onSetSharing,
  onCopyLink,
  onIntentPrefetch,
}: SavedViewsMenuProps) {
  const [open, setOpen] = useState(false);
  const [saveOpen, setSaveOpen] = useState(false);
  const [saveName, setSaveName] = useState("");
  const [saveError, setSaveError] = useState<string | null>(null);
  const [renameTarget, setRenameTarget] = useState<BoardViewOption | null>(null);
  const [renameName, setRenameName] = useState("");
  const [renameError, setRenameError] = useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<BoardViewOption | null>(null);

  const containerRef = useRef<HTMLDivElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const intent = usePrefetchOnIntent(onIntentPrefetch ?? noop, { enabled: Boolean(onIntentPrefetch) });

  const activeView = controller.views.find((view) => view.id === activeViewId) ?? null;
  const activeCount = countActiveFilters(filters);
  const mine = useMemo(() => controller.views.filter((view) => view.isOwn), [controller.views]);
  const shared = useMemo(() => controller.views.filter((view) => !view.isOwn), [controller.views]);

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (event: MouseEvent | TouchEvent) => {
      const target = event.target as Node;
      if (containerRef.current?.contains(target)) return;
      setOpen(false);
    };
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("touchstart", onPointerDown);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("touchstart", onPointerDown);
    };
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const first =
      panelRef.current?.querySelector<HTMLElement>("[data-view-apply]") ??
      panelRef.current?.querySelector<HTMLElement>("button");
    first?.focus();
  }, [open]);

  const closePanel = () => {
    setOpen(false);
    triggerRef.current?.focus();
  };

  // Escape closes the popover from anywhere, not only while focus is inside
  // the panel (the panel is not a focus trap).
  useEffect(() => {
    if (!open) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      setOpen(false);
      triggerRef.current?.focus();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [open]);

  const handlePanelKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (event.key === "Escape") {
      event.stopPropagation();
      closePanel();
    }
  };

  const closeSave = () => {
    setSaveOpen(false);
    setSaveError(null);
    triggerRef.current?.focus();
  };

  const handleSaveSubmit = async (event: FormEvent) => {
    event.preventDefault();
    const name = saveName.trim();
    if (!name) return;
    const saved = await onSave(name, filters);
    if (saved) {
      setSaveOpen(false);
      setSaveName("");
      setSaveError(null);
      triggerRef.current?.focus();
    } else {
      setSaveError("The view could not be saved. Check your connection and try again.");
    }
  };

  const closeRename = () => {
    setRenameTarget(null);
    setRenameError(null);
    triggerRef.current?.focus();
  };

  const handleRenameSubmit = async (event: FormEvent) => {
    event.preventDefault();
    if (!renameTarget) return;
    const name = renameName.trim();
    if (!name) return;
    const renamed = await onRename(renameTarget.id, name);
    if (renamed) closeRename();
    else setRenameError("The view could not be renamed. Check your connection and try again.");
  };

  const closeDelete = () => {
    setDeleteTarget(null);
    triggerRef.current?.focus();
  };

  const handleDeleteConfirm = async () => {
    if (!deleteTarget) return;
    const deleted = await onDelete(deleteTarget.id);
    if (deleted) closeDelete();
  };

  const renderViewRow = (view: BoardViewOption) => {
    const active = view.id === activeViewId;
    const isDefault = view.id === defaultViewId;
    const sharedWithOthers = view.isOwn && view.sharing !== "private";
    return (
      <li key={view.id} className={cn("flex items-start gap-1 rounded-md px-1", active && "bg-slate-800/80")}>
        <button
          type="button"
          data-view-apply
          aria-pressed={active}
          onClick={() => {
            onApply(view);
            setOpen(false);
            triggerRef.current?.focus();
          }}
          className={cn(
            "min-w-0 flex-1 rounded px-1.5 py-1.5 text-left",
            "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500",
          )}
        >
          <span className="flex min-w-0 items-center gap-1.5">
            <span className="truncate text-sm text-slate-200">{view.name}</span>
            {isDefault ? <Badge variant="indigo">Default</Badge> : null}
            {!view.isOwn ? <Badge variant="slate">Shared</Badge> : null}
            {sharedWithOthers ? <Badge variant="blue">Shared</Badge> : null}
          </span>
          <span className="block text-[11px] text-slate-500">
            {filterSummary(view.filters)}
            {active ? " · applied" : ""}
          </span>
        </button>
        {view.isOwn ? (
          <div className="flex shrink-0 items-center gap-0.5 py-1">
            <IconButton
              label={isDefault ? `Remove ${view.name} as board default` : `Set ${view.name} as board default`}
              pressed={isDefault}
              disabled={controller.busy}
              onClick={() => onSetDefault(isDefault ? null : view.id)}
            >
              <StarIcon filled={isDefault} />
            </IconButton>
            <IconButton
              label={`Rename ${view.name}`}
              disabled={controller.busy}
              onClick={() => {
                setRenameTarget(view);
                setRenameName(view.name);
                setRenameError(null);
                setOpen(false);
              }}
            >
              <PencilIcon />
            </IconButton>
            {view.source === "api" ? (
              <IconButton
                label={view.sharing === "private" ? `Share ${view.name} with workspace` : `Make ${view.name} private`}
                disabled={controller.busy}
                onClick={() => void onSetSharing(view.id, view.sharing === "private" ? "workspace" : "private")}
              >
                {view.sharing === "private" ? <ShareIcon /> : <LockIcon />}
              </IconButton>
            ) : null}
            <IconButton
              label={`Delete ${view.name}`}
              danger
              disabled={controller.busy}
              onClick={() => {
                setDeleteTarget(view);
                setOpen(false);
              }}
            >
              <TrashIcon />
            </IconButton>
          </div>
        ) : null}
      </li>
    );
  };

  return (
    <div ref={containerRef} className="relative">
      <Button
        ref={triggerRef}
        {...intent}
        variant={activeView ? "secondary" : "outline"}
        onClick={() => setOpen((value) => !value)}
        aria-expanded={open}
        aria-haspopup="dialog"
        aria-controls="saved-views-panel"
      >
        <span className="max-w-[10rem] truncate">{activeView ? activeView.name : "Views"}</span>
        {!activeView && activeCount > 0 ? (
          <span className="rounded-full bg-indigo-600 px-1.5 text-[10px] text-white">{activeCount}</span>
        ) : null}
        <ChevronIcon open={open} />
      </Button>

      {open ? (
        <div
          id="saved-views-panel"
          ref={panelRef}
          role="dialog"
          aria-label="Saved views"
          onKeyDown={handlePanelKeyDown}
          className={cn(
            "fixed inset-x-3 bottom-3 z-40 max-h-[80vh] overflow-y-auto rounded-lg border border-slate-800",
            "bg-slate-900 p-2 shadow-2xl sm:absolute sm:inset-x-auto sm:bottom-auto sm:right-0 sm:mt-1 sm:w-80",
          )}
        >
          <div className="flex items-center justify-between px-2 pb-2 pt-1">
            <p className="text-[11px] font-semibold uppercase tracking-wide text-slate-400">Saved views</p>
            <Badge variant={controller.source === "api" ? "green" : "slate"}>
              {controller.source === "api" ? "Account" : "This browser"}
            </Badge>
          </div>

          {controller.isError ? (
            <div
              role="alert"
              className="mb-2 rounded-md border border-amber-700/50 bg-amber-500/10 px-2.5 py-2 text-[11px] text-amber-200"
            >
              <p>Views could not be loaded from your account. Showing views saved in this browser.</p>
              <Button size="sm" variant="ghost" className="mt-1 h-7 px-1.5" onClick={controller.refetch}>
                Retry
              </Button>
            </div>
          ) : null}

          {controller.isLoading ? (
            <div role="status" className="flex items-center gap-2 px-2 py-6 text-xs text-slate-400">
              <Spinner className="h-4 w-4" />
              Loading saved views…
            </div>
          ) : controller.views.length === 0 ? (
            <p className="px-2 py-5 text-center text-xs text-slate-500">
              No saved views yet. Set some filters, then save them here.
            </p>
          ) : (
            <div className="max-h-[45vh] space-y-2 overflow-y-auto">
              {mine.length > 0 ? (
                <div>
                  <p className="px-2 pb-1 text-[10px] font-semibold uppercase tracking-wide text-slate-500">My views</p>
                  <ul className="space-y-0.5">{mine.map(renderViewRow)}</ul>
                </div>
              ) : null}
              {shared.length > 0 ? (
                <div>
                  <p className="px-2 pb-1 text-[10px] font-semibold uppercase tracking-wide text-slate-500">
                    Shared with me
                  </p>
                  <ul className="space-y-0.5">{shared.map(renderViewRow)}</ul>
                </div>
              ) : null}
            </div>
          )}

          <div className="mt-2 space-y-1 border-t border-slate-800 pt-2">
            <Button
              size="sm"
              variant="secondary"
              className="w-full"
              onClick={() => {
                setSaveName("");
                setSaveError(null);
                setSaveOpen(true);
                setOpen(false);
              }}
            >
              Save current filters as view…
            </Button>
            <Button
              size="sm"
              variant="ghost"
              className="w-full"
              onClick={() => {
                void onCopyLink().then((copied) => {
                  if (copied) {
                    setOpen(false);
                    triggerRef.current?.focus();
                  }
                });
              }}
            >
              Copy link to this view
            </Button>
          </div>
        </div>
      ) : null}

      <Dialog open={saveOpen} onClose={closeSave} title="Save view">
        <form onSubmit={handleSaveSubmit} className="space-y-3">
          <label htmlFor="saved-view-name" className="block text-xs font-medium text-slate-400">
            View name
          </label>
          <Input
            id="saved-view-name"
            value={saveName}
            maxLength={120}
            onChange={(event) => setSaveName(event.target.value)}
            placeholder="e.g. High priority bugs"
          />
          {saveError ? (
            <p role="alert" className="text-xs text-red-400">
              {saveError}
            </p>
          ) : null}
          <p className="text-xs text-slate-500">
            Stores the current filters ({filterSummary(filters).toLowerCase()}) for this board.
          </p>
          <div className="flex justify-end gap-2 pt-1">
            <Button variant="ghost" onClick={closeSave}>
              Cancel
            </Button>
            <Button type="submit" disabled={!saveName.trim() || controller.saving}>
              {controller.saving ? "Saving…" : "Save view"}
            </Button>
          </div>
        </form>
      </Dialog>

      <Dialog open={renameTarget !== null} onClose={closeRename} title="Rename view">
        <form onSubmit={handleRenameSubmit} className="space-y-3">
          <label htmlFor="rename-view-name" className="block text-xs font-medium text-slate-400">
            View name
          </label>
          <Input
            id="rename-view-name"
            value={renameName}
            maxLength={120}
            onChange={(event) => setRenameName(event.target.value)}
          />
          {renameError ? (
            <p role="alert" className="text-xs text-red-400">
              {renameError}
            </p>
          ) : null}
          <div className="flex justify-end gap-2 pt-1">
            <Button variant="ghost" onClick={closeRename}>
              Cancel
            </Button>
            <Button type="submit" disabled={!renameName.trim() || controller.renaming}>
              {controller.renaming ? "Renaming…" : "Rename"}
            </Button>
          </div>
        </form>
      </Dialog>

      <Dialog open={deleteTarget !== null} onClose={closeDelete} title="Delete view">
        <p className="text-sm text-slate-300">
          Delete <span className="font-medium text-slate-100">“{deleteTarget?.name}”</span>? This cannot be undone.
        </p>
        <p className="mt-1 text-xs text-slate-500">
          Other people keep their own copies; this view is removed from your saved views.
        </p>
        <div className="mt-4 flex justify-end gap-2">
          <Button variant="ghost" onClick={closeDelete}>
            Cancel
          </Button>
          <Button variant="destructive" disabled={controller.removing} onClick={() => void handleDeleteConfirm()}>
            {controller.removing ? "Deleting…" : "Delete view"}
          </Button>
        </div>
      </Dialog>
    </div>
  );
}
