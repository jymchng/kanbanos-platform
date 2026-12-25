import { useEffect, useRef, useState } from "react";
import { Link, useParams } from "react-router-dom";
import { Badge } from "@/components/ui/Badge";
import { EmptyState } from "@/components/ui/EmptyState";
import { SkeletonList } from "@/components/ui/Skeleton";
import { cn } from "@/components/ui/cn";
import { useToast } from "@/components/feedback/Toast";
import { lastWorkspaceId } from "@/lib/workspace";
import { formatNumber } from "@/lib/format";
import {
  useMarkAllNotificationsRead,
  useMarkNotificationRead,
  useNotificationStream,
  useNotifications,
  useUnreadCount,
} from "./notificationHooks";
import type { NotificationStreamStatus } from "./notificationHooks";
import { NotificationItem } from "./NotificationItem";

type BellFilter = "unread" | "all";

function streamLabel(status: NotificationStreamStatus): string {
  switch (status) {
    case "live":
      return "Live";
    case "polling":
      return "Polling";
    case "offline":
      return "Offline";
    default:
      return "Connecting";
  }
}

export function NotificationBell() {
  const params = useParams();
  const workspaceId = params.workspaceId ?? lastWorkspaceId();
  const toast = useToast();
  const [open, setOpen] = useState(false);
  const [filter, setFilter] = useState<BellFilter>("unread");
  const bellRef = useRef<HTMLButtonElement | null>(null);
  const panelRef = useRef<HTMLDivElement | null>(null);
  const liveStatus = useNotificationStream();

  const unreadCount = useUnreadCount();
  const listQuery = useNotifications(filter === "unread", 20);
  const markRead = useMarkNotificationRead();
  const markAll = useMarkAllNotificationsRead();

  const notifications = listQuery.data ?? [];
  const unreadInList = notifications.filter((notification) => !notification.read);

  // The panel is a dialog: focus it on open, close on Escape and hand focus
  // back to the bell instead of dropping it on the body.
  useEffect(() => {
    if (!open) return;
    panelRef.current?.focus();
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.defaultPrevented) return;
      event.preventDefault();
      setOpen(false);
      bellRef.current?.focus();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open]);

  const handleMarkAll = () => {
    markAll.mutate(undefined, {
      onSuccess: (result) => {
        if (result.total === 0) {
          toast({ variant: "info", title: "Nothing unread" });
          return;
        }
        toast({
          variant: result.failed ? "error" : "success",
          title: result.failed ? "Some notifications could not be marked" : "All notifications marked read",
          description: `${formatNumber(result.total - result.failed)} of ${formatNumber(result.total)} updated`,
        });
      },
      onError: (error: unknown) => {
        toast({
          variant: "error",
          title: "Mark-all failed",
          description: error instanceof Error ? error.message : undefined,
        });
      },
    });
  };

  return (
    <div className="relative">
      <button
        ref={bellRef}
        type="button"
        aria-label={`Notifications${unreadCount ? ` (${formatNumber(unreadCount)} unread)` : ""}`}
        aria-haspopup="dialog"
        aria-expanded={open}
        onClick={() => setOpen((value) => !value)}
        className="relative rounded p-1.5 text-slate-400 hover:bg-slate-800 hover:text-slate-200"
      >
        <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" className="h-5 w-5">
          <path
            d="M10 3a4.5 4.5 0 0 0-4.5 4.5c0 3-1 4-1.5 4.5h12c-.5-.5-1.5-1.5-1.5-4.5A4.5 4.5 0 0 0 10 3zM8.5 15a1.5 1.5 0 0 0 3 0"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
        {unreadCount > 0 ? (
          <span className="absolute -right-1 -top-1 flex h-4 min-w-4 -rotate-3 items-center justify-center rounded-sm border border-slate-950 bg-indigo-600 px-1 font-mono text-[9px] font-bold text-white">
            {unreadCount > 99 ? "99+" : formatNumber(unreadCount)}
          </span>
        ) : null}
      </button>

      {open ? (
        <>
          <div className="fixed inset-0 z-40" onClick={() => setOpen(false)} aria-hidden="true" />
          <div
            ref={panelRef}
            role="dialog"
            aria-label="Notifications"
            tabIndex={-1}
            className="fixed inset-x-2 top-14 z-50 flex max-h-[70vh] flex-col rounded border border-slate-800 bg-slate-900 shadow-xl outline-none sm:absolute sm:inset-x-auto sm:top-10 sm:end-0 sm:w-96"
          >
            <div className="flex items-center gap-2 border-b border-slate-800 px-3 py-2">
              <span className="font-mono text-[10px] font-bold uppercase tracking-label text-slate-500">Notifications</span>
              <Badge variant="slate">{formatNumber(unreadCount)}</Badge>
              <span
                title={
                  liveStatus === "live"
                    ? "Receiving notifications live"
                    : liveStatus === "polling"
                      ? "Live stream unavailable; refreshing every 30s"
                      : "Connecting to the notification stream"
                }
                className="flex items-center gap-1 text-[10px] text-slate-500"
              >
                <span
                  aria-hidden="true"
                  className={cn(
                    "h-1.5 w-1.5 rounded-full",
                    liveStatus === "live"
                      ? "bg-emerald-400"
                      : liveStatus === "polling"
                        ? "bg-amber-400"
                        : "bg-slate-600",
                  )}
                />
                {streamLabel(liveStatus)}
              </span>
              <div className="ml-auto flex items-center gap-1">
                {(["unread", "all"] as const).map((value) => (
                  <button
                    key={value}
                    type="button"
                    onClick={() => setFilter(value)}
                    className={cn(
                      "rounded px-2 py-0.5 text-[11px] capitalize",
                      filter === value
                        ? "bg-indigo-600/20 text-indigo-300"
                        : "text-slate-400 hover:bg-slate-800 hover:text-slate-200",
                    )}
                  >
                    {value}
                  </button>
                ))}
              </div>
            </div>

            {unreadInList.length > 0 ? (
              <div className="flex items-center justify-between border-b border-slate-800/70 px-3 py-1.5">
                <span className="text-[10px] text-slate-500">{formatNumber(unreadInList.length)} unread in view</span>
                <button
                  type="button"
                  onClick={handleMarkAll}
                  disabled={markAll.isPending}
                  className="text-[11px] text-indigo-300 hover:text-indigo-200 disabled:opacity-50"
                >
                  {markAll.isPending ? "Marking…" : "Mark all read"}
                </button>
              </div>
            ) : null}

            <div className="min-h-0 flex-1 overflow-y-auto divide-y divide-slate-800/60">
              {listQuery.isLoading ? (
                <div className="p-3">
                  <SkeletonList rows={3} />
                </div>
              ) : listQuery.isError ? (
                <div className="px-3 py-4 text-center">
                  <p className="text-xs text-red-300">Could not load notifications.</p>
                  <button
                    type="button"
                    onClick={() => void listQuery.refetch()}
                    className="mt-1 text-[11px] text-indigo-300 hover:text-indigo-200"
                  >
                    Retry
                  </button>
                </div>
              ) : notifications.length === 0 ? (
                <div className="p-3">
                  <EmptyState
                    title={filter === "unread" ? "You're all caught up" : "No notifications yet"}
                    description={
                      filter === "unread"
                        ? "Unread notifications will appear here."
                        : "Notifications for your work will appear here."
                    }
                  />
                </div>
              ) : (
                notifications.slice(0, 8).map((notification) => (
                  <NotificationItem
                    key={notification.id}
                    notification={notification}
                    workspaceId={workspaceId}
                    compact
                    marking={markRead.isPending && markRead.variables === notification.id}
                    onNavigate={() => setOpen(false)}
                    onMarkRead={() => markRead.mutate(notification.id)}
                  />
                ))
              )}
            </div>

            <div className="flex items-center justify-center gap-3 border-t border-slate-800 px-3 py-2">
              <Link
                to="/notifications"
                onClick={() => setOpen(false)}
                className="text-[11px] text-indigo-300 hover:text-indigo-200 hover:underline"
              >
                View all notifications
              </Link>
              <Link
                to="/notifications/settings"
                onClick={() => setOpen(false)}
                className="text-[11px] text-slate-400 hover:text-slate-200 hover:underline"
              >
                Preferences
              </Link>
            </div>
          </div>
        </>
      ) : null}
    </div>
  );
}
