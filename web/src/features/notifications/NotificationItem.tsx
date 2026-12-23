import { Link } from "react-router-dom";
import { Notification } from "@/lib/api";
import { Badge, BadgeVariant } from "@/components/ui/Badge";
import { cn } from "@/components/ui/cn";
import { formatDateTime, formatRelative } from "@/lib/format";

/** Review/approval notifications belong in the review queue, not the task list. */
export function isReviewNotification(notification: Notification): boolean {
  return /review|approval/i.test(`${notification.type} ${notification.resource_type ?? ""}`);
}

/** Best-effort deep link for a notification resource inside the current workspace. */
export function notificationLink(notification: Notification, workspaceId?: string | null): string | null {
  const resourceId = notification.resource_id;
  if (!resourceId) return null;
  switch (notification.resource_type) {
    case "task":
      if (isReviewNotification(notification)) {
        // The queue focuses and highlights the matching item.
        return workspaceId ? `/workspaces/${workspaceId}/review-queue?task=${resourceId}` : null;
      }
      return workspaceId ? `/workspaces/${workspaceId}/tasks?task=${resourceId}` : null;
    case "board":
      return workspaceId ? `/workspaces/${workspaceId}/boards/${resourceId}` : null;
    case "hierarchy_node":
      return workspaceId ? `/workspaces/${workspaceId}/hierarchy?node=${resourceId}` : null;
    default:
      return null;
  }
}

function channelVariant(channel: string): BadgeVariant {
  switch (channel) {
    case "in_app":
      return "indigo";
    case "email":
      return "blue";
    case "websocket":
      return "purple";
    default:
      return "slate";
  }
}

export interface NotificationItemProps {
  notification: Notification;
  workspaceId?: string | null;
  compact?: boolean;
  marking?: boolean;
  onNavigate?: () => void;
  onMarkRead?: () => void;
}

export function NotificationItem({
  notification,
  workspaceId,
  compact = false,
  marking = false,
  onNavigate,
  onMarkRead,
}: NotificationItemProps) {
  const link = notificationLink(notification, workspaceId);

  return (
    <div
      className={cn(
        "flex gap-2 px-3 py-2.5 transition-colors",
        !notification.read && "bg-indigo-950/20",
        compact && "hover:bg-slate-800/60",
      )}
    >
      <span
        aria-hidden="true"
        className={cn(
          "mt-1.5 h-2 w-2 shrink-0 rounded-full",
          notification.read ? "bg-slate-700" : "bg-indigo-400",
        )}
      />
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge variant={channelVariant(notification.channel)}>{notification.channel.replace(/_/g, " ")}</Badge>
          <Badge variant="slate">{notification.type}</Badge>
          <span
            className="ml-auto shrink-0 text-[10px] text-slate-400"
            title={formatDateTime(notification.created_at)}
          >
            {formatRelative(notification.created_at)}
          </span>
        </div>
        <p dir="auto" className={cn("mt-1 text-xs", notification.read ? "text-slate-300" : "font-medium text-slate-100")}>
          {notification.read ? null : <span className="sr-only">Unread: </span>}
          {notification.title}
        </p>
        {notification.body && !compact ? (
          <p dir="auto" className="mt-0.5 line-clamp-2 text-xs text-slate-400">{notification.body}</p>
        ) : null}
        <div className="mt-1 flex flex-wrap items-center gap-3">
          {link ? (
            <Link
              to={link}
              onClick={onNavigate}
              className="text-[11px] text-indigo-300 hover:text-indigo-200 hover:underline"
            >
              Open {isReviewNotification(notification) ? "review queue" : (notification.resource_type ?? "item").replace(/_/g, " ")}
            </Link>
          ) : (
            <span className="text-[10px] text-slate-500">No destination</span>
          )}
          {!notification.read && onMarkRead ? (
            <button
              type="button"
              disabled={marking}
              onClick={onMarkRead}
              className="text-[11px] text-slate-400 hover:text-slate-200 disabled:opacity-50"
            >
              {marking ? "Marking…" : "Mark read"}
            </button>
          ) : notification.read ? (
            <span className="text-[10px] text-slate-500">Read</span>
          ) : null}
        </div>
      </div>
    </div>
  );
}
