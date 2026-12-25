import { useMemo, useState } from "react";
import { Link, useParams } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { listWorkspaces, Notification } from "@/lib/api";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Card } from "@/components/ui/Card";
import { EmptyState } from "@/components/ui/EmptyState";
import { ErrorState } from "@/components/ui/ErrorState";
import { Input } from "@/components/ui/Input";
import { Select } from "@/components/ui/Select";
import { SkeletonList } from "@/components/ui/Skeleton";
import { useToast } from "@/components/feedback/Toast";
import { formatNumber, formatRelative } from "@/lib/format";
import { lastWorkspaceId } from "@/lib/workspace";
import {
  useInboxGroups,
  useMarkAllNotificationsRead,
  useMarkInboxGroupRead,
  useMarkNotificationRead,
  useMuteNotificationResource,
  useNotificationMutes,
  useNotifications,
  useUnreadCount,
  useUnmuteNotificationResource,
} from "./notificationHooks";
import { NotificationItem } from "./NotificationItem";

type StatusFilter = "all" | "unread" | "read";

interface NotificationGroupRow {
  key: string;
  resourceType: string;
  resourceId: string;
  items: Notification[];
  unread: number;
  latestAt: string;
}

function groupLabel(group: NotificationGroupRow): string {
  if (!group.resourceId) return "Other notifications";
  const kind = group.resourceType ? group.resourceType.replace(/_/g, " ") : "resource";
  return `${kind} ${group.resourceId.slice(0, 8)}`;
}

export default function NotificationsPage() {
  const params = useParams();
  const toast = useToast();
  const [status, setStatus] = useState<StatusFilter>("all");
  const [type, setType] = useState("all");
  const [channel, setChannel] = useState("all");
  const [search, setSearch] = useState("");
  const [collapsed, setCollapsed] = useState<Set<string>>(new Set());

  const workspacesQuery = useQuery({ queryKey: ["workspaces"], queryFn: listWorkspaces });
  const workspaceId = params.workspaceId ?? lastWorkspaceId() ?? workspacesQuery.data?.[0]?.id ?? null;

  const listQuery = useNotifications(false, 100);
  const groupsQuery = useInboxGroups();
  const mutesQuery = useNotificationMutes();
  const unreadCount = useUnreadCount();
  const markRead = useMarkNotificationRead();
  const markAll = useMarkAllNotificationsRead();
  const markGroup = useMarkInboxGroupRead();
  const muteResource = useMuteNotificationResource();
  const unmuteResource = useUnmuteNotificationResource();

  const all = useMemo(() => Array.from(listQuery.data ?? []), [listQuery.data]);
  const types = useMemo(() => Array.from(new Set(all.map((n) => n.type))).sort(), [all]);
  const channels = useMemo(() => Array.from(new Set(all.map((n) => n.channel))).sort(), [all]);

  const activeMutes = useMemo(
    () =>
      (mutesQuery.data ?? []).filter(
        (mute) => !mute.until || new Date(mute.until).getTime() > Date.now(),
      ),
    [mutesQuery.data],
  );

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

  const grouped = useMemo(() => {
    const map = new Map<string, NotificationGroupRow>();
    for (const notification of filtered) {
      const resourceType = notification.resource_type ?? "";
      const resourceId = notification.resource_id ?? "";
      const key = resourceId ? `${resourceType || "resource"}:${resourceId}` : "unlinked";
      let group = map.get(key);
      if (!group) {
        group = { key, resourceType, resourceId, items: [], unread: 0, latestAt: notification.created_at };
        map.set(key, group);
      }
      group.items.push(notification);
      if (!notification.read) group.unread += 1;
      if (notification.created_at > group.latestAt) group.latestAt = notification.created_at;
    }
    return Array.from(map.values()).sort((a, b) => b.latestAt.localeCompare(a.latestAt));
  }, [filtered]);

  const filtersActive = status !== "all" || type !== "all" || channel !== "all" || search.trim() !== "";

  const clearFilters = () => {
    setStatus("all");
    setType("all");
    setChannel("all");
    setSearch("");
  };

  const toggleGroup = (key: string) => {
    setCollapsed((current) => {
      const next = new Set(current);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  };

  const muteFor = (group: NotificationGroupRow) =>
    activeMutes.find(
      (mute) => mute.resource_type === group.resourceType && mute.resource_id === group.resourceId,
    );

  const handleMarkGroup = (group: NotificationGroupRow) => {
    if (group.unread === 0) return;
    if (group.resourceId && group.resourceType) {
      markGroup.mutate(
        { resourceType: group.resourceType, resourceId: group.resourceId },
        {
          onSuccess: (result) =>
            toast({ variant: "success", title: `Marked ${formatNumber(result.marked_read)} notification(s) read` }),
        },
      );
      return;
    }
    group.items
      .filter((notification) => !notification.read)
      .forEach((notification) => markRead.mutate(notification.id));
  };

  const handleMute = (group: NotificationGroupRow, until?: string) => {
    muteResource.mutate(
      { resource_type: group.resourceType, resource_id: group.resourceId, until: until ?? null },
      {
        onSuccess: () =>
          toast({
            variant: "success",
            title: until ? "Snoozed for 1 hour" : "Muted",
            description: `${group.resourceType} ${group.resourceId.slice(0, 8)}`,
          }),
      },
    );
  };

  const handleUnmute = (muteId: string) => {
    unmuteResource.mutate(muteId, {
      onSuccess: () => toast({ variant: "success", title: "Notifications unmuted" }),
    });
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
    <div className="mx-auto max-w-4xl space-y-4 p-6">
      <div className="flex flex-wrap items-center gap-2">
        <h1 className="text-base font-semibold text-slate-100">Notifications</h1>
        <Badge variant="slate">{formatNumber(unreadCount)} unread</Badge>
        {groupsQuery.data ? (
          <span className="text-xs text-slate-500">
            {formatNumber(groupsQuery.data.length)} group{groupsQuery.data.length === 1 ? "" : "s"}
          </span>
        ) : null}
        <div className="ml-auto flex items-center gap-2">
          <Link to="/notifications/settings">
            <Button size="sm" variant="outline">
              Preferences
            </Button>
          </Link>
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
          aria-label="Search notifications"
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
          {formatNumber(filtered.length)} of {formatNumber(all.length)}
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
          action={
            <Button size="sm" variant="outline" onClick={clearFilters}>
              Clear filters
            </Button>
          }
        />
      ) : (
        <Card>
          <div className="divide-y divide-slate-800/80">
            {grouped.map((group) => {
              const isCollapsed = collapsed.has(group.key);
              const canMute = group.resourceId !== "" && group.resourceType !== "";
              const mute = canMute ? muteFor(group) : undefined;
              return (
                <div key={group.key}>
                  <div className="flex flex-wrap items-center gap-2 bg-slate-900/50 px-3 py-2">
                    <button
                      type="button"
                      onClick={() => toggleGroup(group.key)}
                      aria-expanded={!isCollapsed}
                      className="flex min-w-0 items-center gap-1.5 text-left"
                    >
                      <span aria-hidden="true" className="w-3 text-slate-500">
                        {isCollapsed ? "▸" : "▾"}
                      </span>
                      <span className="truncate text-xs font-medium capitalize text-slate-200">
                        {groupLabel(group)}
                      </span>
                      {group.unread > 0 ? (
                        <Badge variant="indigo">{formatNumber(group.unread)} unread</Badge>
                      ) : (
                        <Badge variant="slate">read</Badge>
                      )}
                      <span className="shrink-0 text-[10px] text-slate-500">
                        {formatNumber(group.items.length)} item{group.items.length === 1 ? "" : "s"} ·{" "}
                        {formatRelative(group.latestAt)}
                      </span>
                    </button>
                    <div className="ml-auto flex items-center gap-2">
                      {group.unread > 0 ? (
                        <button
                          type="button"
                          onClick={() => handleMarkGroup(group)}
                          disabled={markGroup.isPending}
                          className="text-[11px] text-indigo-300 hover:text-indigo-200 disabled:opacity-50"
                        >
                          Mark group read
                        </button>
                      ) : null}
                      {canMute ? (
                        mute ? (
                          <button
                            type="button"
                            onClick={() => handleUnmute(mute.id)}
                            disabled={unmuteResource.isPending}
                            className="text-[11px] text-amber-300 hover:text-amber-200 disabled:opacity-50"
                          >
                            Unmute
                          </button>
                        ) : (
                          <>
                            <button
                              type="button"
                              onClick={() => handleMute(group)}
                              disabled={muteResource.isPending}
                              className="text-[11px] text-slate-400 hover:text-slate-200 disabled:opacity-50"
                            >
                              Mute
                            </button>
                            <button
                              type="button"
                              onClick={() => handleMute(group, new Date(Date.now() + 3_600_000).toISOString())}
                              disabled={muteResource.isPending}
                              className="text-[11px] text-slate-400 hover:text-slate-200 disabled:opacity-50"
                            >
                              Snooze 1h
                            </button>
                          </>
                        )
                      ) : null}
                    </div>
                  </div>
                  {!isCollapsed ? (
                    <div className="divide-y divide-slate-800/60">
                      {group.items.map((notification) => (
                        <NotificationItem
                          key={notification.id}
                          notification={notification}
                          workspaceId={workspaceId}
                          marking={markRead.isPending && markRead.variables === notification.id}
                          onMarkRead={() => markRead.mutate(notification.id)}
                        />
                      ))}
                    </div>
                  ) : null}
                </div>
              );
            })}
          </div>
        </Card>
      )}

      {listQuery.data && listQuery.data.total > all.length ? (
        <p className="text-xs text-slate-500">
          Showing the newest {formatNumber(all.length)} of {formatNumber(listQuery.data.total)} notifications.
        </p>
      ) : null}
    </div>
  );
}
