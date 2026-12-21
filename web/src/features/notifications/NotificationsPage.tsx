import { useMemo, useState } from "react";
import { useParams } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { listWorkspaces } from "@/lib/api";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Card } from "@/components/ui/Card";
import { EmptyState } from "@/components/ui/EmptyState";
import { ErrorState } from "@/components/ui/ErrorState";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { SkeletonList } from "@/components/ui/Skeleton";
import { useToast } from "@/components/feedback/Toast";
import { lastWorkspaceId } from "@/lib/workspace";
import {
  useMarkAllNotificationsRead,
  useMarkNotificationRead,
  useNotifications,
  useUnreadCount,
} from "./notificationHooks";
import { NotificationItem } from "./NotificationItem";

type StatusFilter = "all" | "unread" | "read";

export default function NotificationsPage() {
  const params = useParams();
  const toast = useToast();
  const [status, setStatus] = useState<StatusFilter>("all");
  const [type, setType] = useState("all");
  const [channel, setChannel] = useState("all");
  const [search, setSearch] = useState("");

  const workspacesQuery = useQuery({ queryKey: ["workspaces"], queryFn: listWorkspaces });
  const workspaceId = params.workspaceId ?? lastWorkspaceId() ?? workspacesQuery.data?.[0]?.id ?? null;

  const listQuery = useNotifications(false, 100);
  const unreadCount = useUnreadCount();
  const markRead = useMarkNotificationRead();
  const markAll = useMarkAllNotificationsRead();

  const all = useMemo(() => Array.from(listQuery.data ?? []), [listQuery.data]);
  const types = useMemo(() => Array.from(new Set(all.map((n) => n.type))).sort(), [all]);
  const channels = useMemo(() => Array.from(new Set(all.map((n) => n.channel))).sort(), [all]);

  const filtered = useMemo(() => {
    const needle = search.trim().toLowerCase();
    return all.filter((notification) => {
      if (status === "unread" && notification.read) return false;
      if (status === "read" && !notification.read) return false;
      if (type !== "all" && notification.type !== type) return false;
      if (channel !== "all" && notification.channel !== channel) return false;
      if (!needle) return true;
      return (
        notification.title.toLowerCase().includes(needle) ||
        (notification.body ?? "").toLowerCase().includes(needle) ||
        notification.type.toLowerCase().includes(needle)
      );
    });
  }, [all, status, type, channel, search]);

  const filtersActive = status !== "all" || type !== "all" || channel !== "all" || search.trim() !== "";

  const clearFilters = () => {
    setStatus("all");
    setType("all");
    setChannel("all");
    setSearch("");
  };

  const handleMarkAll = () => {
    markAll.mutate(all, {
      onSuccess: (result) => {
        if (result.total === 0) {
          toast({ variant: "info", title: "Nothing unread" });
          return;
        }
        toast({
          variant: result.failed ? "error" : "success",
          title: result.failed ? "Some notifications could not be marked" : "All notifications marked read",
          description: `${result.total - result.failed} of ${result.total} updated`,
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
    <div className="mx-auto max-w-4xl space-y-4 p-6">
      <div className="flex flex-wrap items-center gap-2">
        <h1 className="text-base font-semibold text-slate-100">Notifications</h1>
        <Badge variant="slate">{unreadCount} unread</Badge>
        <div className="ml-auto flex items-center gap-2">
          <Button
            size="sm"
            variant="outline"
            onClick={handleMarkAll}
            disabled={markAll.isPending || unreadCount === 0}
          >
            {markAll.isPending ? "Marking…" : "Mark all read"}
          </Button>
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <div className="flex rounded-md border border-slate-800 p-0.5">
          {(["all", "unread", "read"] as const).map((value) => (
            <button
              key={value}
              type="button"
              onClick={() => setStatus(value)}
              className={
                "rounded px-2.5 py-1 text-xs capitalize " +
                (status === value
                  ? "bg-indigo-600/20 text-indigo-300"
                  : "text-slate-400 hover:bg-slate-800 hover:text-slate-200")
              }
            >
              {value}
            </button>
          ))}
        </div>
        <Select
          className="w-44"
          aria-label="Filter by notification type"
          value={type}
          onChange={(event) => setType(event.target.value)}
        >
          <option value="all">All types</option>
          {types.map((value) => (
            <option key={value} value={value}>
              {value}
            </option>
          ))}
        </Select>
        <Select
          className="w-40"
          aria-label="Filter by channel"
          value={channel}
          onChange={(event) => setChannel(event.target.value)}
        >
          <option value="all">All channels</option>
          {channels.map((value) => (
            <option key={value} value={value}>
              {value}
            </option>
          ))}
        </Select>
        <Input
          className="w-56"
          value={search}
          onChange={(event) => setSearch(event.target.value)}
          placeholder="Search notifications..."
        />
        {filtersActive ? (
          <Button size="sm" variant="ghost" onClick={clearFilters}>
            Clear
          </Button>
        ) : null}
        <span className="ml-auto text-xs text-slate-500">
          {filtered.length} of {all.length}
        </span>
      </div>

      {listQuery.isLoading ? (
        <SkeletonList rows={5} />
      ) : listQuery.isError ? (
        <ErrorState
          title="Could not load notifications"
          description={listQuery.error instanceof Error ? listQuery.error.message : undefined}
          onRetry={() => void listQuery.refetch()}
        />
      ) : all.length === 0 ? (
        <EmptyState
          title="No notifications yet"
          description="Assignments, reviews and mentions will show up in this inbox."
        />
      ) : filtered.length === 0 ? (
        <EmptyState
          title="No notifications match these filters"
          description="Try a different status, type or search term."
          action={<Button size="sm" variant="outline" onClick={clearFilters}>Clear filters</Button>}
        />
      ) : (
        <Card>
          <div className="divide-y divide-slate-800/60">
            {filtered.map((notification) => (
              <NotificationItem
                key={notification.id}
                notification={notification}
                workspaceId={workspaceId}
                marking={markRead.isPending && markRead.variables === notification.id}
                onMarkRead={() => markRead.mutate(notification.id)}
              />
            ))}
          </div>
        </Card>
      )}

      {listQuery.data && listQuery.data.total > all.length ? (
        <p className="text-xs text-slate-500">
          Showing the newest {all.length} of {listQuery.data.total} notifications.
        </p>
      ) : null}
    </div>
  );
}
