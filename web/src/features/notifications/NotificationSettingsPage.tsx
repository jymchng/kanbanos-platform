/**
 * NotificationSettingsPage - per-identity notification preferences and
 * mute/snooze management (KOS-NEXT-6).
 *
 * Preferences are stored per notification type and channel; a missing row
 * means the default (deliver). Mutes suppress every notification for one
 * task/thread until they are removed or their snooze deadline passes.
 */
import { useMemo } from "react";
import { Link } from "react-router-dom";
import { RecordName } from "@/features/task/RecordName";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/Card";
import { EmptyState } from "@/components/ui/EmptyState";
import { ErrorState } from "@/components/ui/ErrorState";
import { SkeletonList } from "@/components/ui/Skeleton";
import { useToast } from "@/components/feedback/Toast";
import { formatDateTime } from "@/lib/format";
import {
  useDeleteNotificationPreference,
  useNotificationMutes,
  useNotificationPreferences,
  useNotifications,
  useUnmuteNotificationResource,
  useUpdateNotificationPreferences,
} from "./notificationHooks";

const CHANNELS = ["in_app", "email", "webhook", "websocket"] as const;

// The notification vocabulary documented in the domain model. Types seen in
// the inbox are merged in so configuration-defined types appear too.
const DEFAULT_TYPES = [
  "task.assigned",
  "comment.mentioned",
  "comment.created",
  "approval.requested",
  "task.transitioned",
  "task.due_date_approaching",
  "task.due_date_exceeded",
  "task.escalated",
  "task.dependency_changed",
  "agent.execution_failed",
];

export default function NotificationSettingsPage() {
  const toast = useToast();
  const notificationsQuery = useNotifications(false, 100);
  const preferencesQuery = useNotificationPreferences();
  const mutesQuery = useNotificationMutes();
  const updatePreferences = useUpdateNotificationPreferences();
  const deletePreference = useDeleteNotificationPreference();
  const unmute = useUnmuteNotificationResource();

  const types = useMemo(() => {
    const seen = new Set(DEFAULT_TYPES);
    for (const notification of notificationsQuery.data ?? []) seen.add(notification.type);
    return Array.from(seen).sort();
  }, [notificationsQuery.data]);

  const preferenceMap = useMemo(() => {
    const map = new Map<string, boolean>();
    for (const preference of preferencesQuery.data ?? []) {
      map.set(`${preference.event_type}:${preference.channel}`, preference.enabled);
    }
    return map;
  }, [preferencesQuery.data]);

  const toggle = (eventType: string, channel: string, enabled: boolean) => {
    updatePreferences.mutate([{ event_type: eventType, channel, enabled }], {
      onError: (error: unknown) =>
        toast({
          variant: "error",
          title: "Could not save preference",
          description: error instanceof Error ? error.message : undefined,
        }),
    });
  };

  const resetType = async (eventType: string) => {
    const stored = (preferencesQuery.data ?? []).filter((preference) => preference.event_type === eventType);
    if (stored.length === 0) return;
    const results = await Promise.allSettled(
      stored.map((preference) =>
        deletePreference.mutateAsync({ eventType, channel: preference.channel }),
      ),
    );
    const failed = results.filter((result) => result.status === "rejected").length;
    toast({
      variant: failed ? "error" : "success",
      title: failed ? "Some preferences could not be reset" : "Preferences reset to defaults",
    });
  };

  return (
    <div className="mx-auto max-w-4xl space-y-4 p-6">
      <div className="flex flex-wrap items-center gap-2">
        <h1 className="text-base font-semibold text-slate-100">Notification preferences</h1>
        <span className="text-xs text-slate-500">Stored per identity</span>
        <div className="ml-auto">
          <Link to="/notifications">
            <Button size="sm" variant="outline">
              Back to inbox
            </Button>
          </Link>
        </div>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>Delivery by type and channel</CardTitle>
        </CardHeader>
        <CardContent>
          <p className="mb-3 text-xs text-slate-400">
            Unchecked switches suppress that notification type. In-app delivery is honoured today;
            email, webhook and websocket switches are stored for future channel delivery.
          </p>
          {preferencesQuery.isLoading ? (
            <SkeletonList rows={4} />
          ) : preferencesQuery.isError ? (
            <ErrorState
              title="Could not load preferences"
              description={
                preferencesQuery.error instanceof Error ? preferencesQuery.error.message : undefined
              }
              onRetry={() => void preferencesQuery.refetch()}
            />
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full min-w-[520px] text-left text-xs">
                <thead>
                  <tr className="border-b border-slate-800 text-[10px] uppercase tracking-wide text-slate-500">
                    <th className="py-2 pr-3 font-medium">Type</th>
                    {CHANNELS.map((channel) => (
                      <th key={channel} className="px-2 py-2 text-center font-medium">
                        {channel.replace(/_/g, " ")}
                      </th>
                    ))}
                    <th className="py-2 pl-2 text-right font-medium">Default</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-800/60">
                  {types.map((eventType) => {
                    const hasStored = CHANNELS.some((channel) =>
                      preferenceMap.has(`${eventType}:${channel}`),
                    );
                    return (
                      <tr key={eventType}>
                        <td className="py-2 pr-3 text-slate-300">{eventType}</td>
                        {CHANNELS.map((channel) => {
                          const stored = preferenceMap.get(`${eventType}:${channel}`);
                          const enabled = stored ?? true;
                          return (
                            <td key={channel} className="px-2 py-2 text-center">
                              <input
                                type="checkbox"
                                aria-label={`${eventType} on ${channel}`}
                                checked={enabled}
                                disabled={updatePreferences.isPending}
                                onChange={(event) => toggle(eventType, channel, event.target.checked)}
                                className="h-4 w-4 rounded border-slate-700 bg-slate-900 accent-indigo-500"
                              />
                            </td>
                          );
                        })}
                        <td className="py-2 pl-2 text-right">
                          {hasStored ? (
                            <button
                              type="button"
                              onClick={() => void resetType(eventType)}
                              className="text-[11px] text-slate-400 hover:text-slate-200"
                            >
                              Reset
                            </button>
                          ) : (
                            <span className="text-[10px] text-slate-600">deliver</span>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Muted tasks and threads</CardTitle>
        </CardHeader>
        <CardContent>
          {mutesQuery.isLoading ? (
            <SkeletonList rows={2} />
          ) : mutesQuery.isError ? (
            <ErrorState
              title="Could not load mutes"
              description={mutesQuery.error instanceof Error ? mutesQuery.error.message : undefined}
              onRetry={() => void mutesQuery.refetch()}
            />
          ) : (mutesQuery.data ?? []).length === 0 ? (
            <EmptyState
              title="Nothing muted"
              description="Mute or snooze a task from its group header in the inbox."
            />
          ) : (
            <ul className="divide-y divide-slate-800/60">
              {(mutesQuery.data ?? []).map((mute) => {
                const expired = mute.until ? new Date(mute.until).getTime() <= Date.now() : false;
                return (
                  <li key={mute.id} className="flex flex-wrap items-center gap-2 py-2 text-xs">
                    <Badge variant={expired ? "slate" : "amber"}>
                      {mute.resource_type === "task" ? <RecordName kind="card" id={mute.resource_id} /> : mute.resource_type}
                    </Badge>
                    <span className="text-slate-400">
                      {mute.until ? `Snoozed until ${formatDateTime(mute.until)}` : "Muted indefinitely"}
                    </span>
                    {expired ? <Badge variant="slate">expired</Badge> : null}
                    <button
                      type="button"
                      onClick={() =>
                        unmute.mutate(mute.id, {
                          onSuccess: () => toast({ variant: "success", title: "Notifications unmuted" }),
                        })
                      }
                      disabled={unmute.isPending}
                      className="ml-auto text-[11px] text-indigo-300 hover:text-indigo-200 disabled:opacity-50"
                    >
                      Unmute
                    </button>
                  </li>
                );
              })}
            </ul>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
