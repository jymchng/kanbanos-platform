import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  deleteNotificationPreference,
  listInboxGroups,
  listNotificationMutes,
  listNotificationPreferences,
  listNotifications,
  markInboxGroupRead,
  markNotificationRead,
  muteNotificationResource,
  Notification,
  unmuteNotificationResource,
  updateNotificationPreferences,
} from "@/lib/api";
import { wsClient } from "@/lib/ws";

/**
 * Notification queries and mutations. "Mark all" fans out over unread items
 * because the API has no bulk mark-read endpoint; the inbox follow-up adds
 * grouped reads, preferences, mutes and live updates.
 */

export function useNotifications(unreadOnly = false, limit = 50) {
  return useQuery({
    queryKey: ["notifications", unreadOnly ? "unread" : "all", limit],
    queryFn: () => listNotifications(unreadOnly, limit),
  });
}

export function useUnreadCount(): number {
  const query = useQuery({
    queryKey: ["notifications", "unread-count"],
    queryFn: () => listNotifications(true, 1),
  });
  return query.data?.total ?? 0;
}

export function useMarkNotificationRead() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (notificationId: string) => markNotificationRead(notificationId),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["notifications"] });
      void queryClient.invalidateQueries({ queryKey: ["inbox-groups"] });
    },
  });
}

export interface MarkAllResult {
  total: number;
  failed: number;
}

export function useMarkAllNotificationsRead() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async (notifications?: Notification[]): Promise<MarkAllResult> => {
      // Callers may pass what they already loaded; otherwise fetch the unread
      // page so "mark all" is not limited by the visible popover slice.
      const candidates = notifications ?? Array.from(await listNotifications(true, 100));
      const unread = candidates.filter((notification) => !notification.read);
      const results = await Promise.allSettled(
        unread.map((notification) => markNotificationRead(notification.id)),
      );
      return { total: unread.length, failed: results.filter((result) => result.status === "rejected").length };
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["notifications"] });
      void queryClient.invalidateQueries({ queryKey: ["inbox-groups"] });
    },
  });
}

// ------------------------------------------------------ grouped inbox

export function useInboxGroups() {
  return useQuery({ queryKey: ["inbox-groups"], queryFn: listInboxGroups });
}

export function useMarkInboxGroupRead() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ resourceType, resourceId }: { resourceType: string; resourceId: string }) =>
      markInboxGroupRead(resourceType, resourceId),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["notifications"] });
      void queryClient.invalidateQueries({ queryKey: ["inbox-groups"] });
    },
  });
}

// ------------------------------------------------------ preferences

export function useNotificationPreferences() {
  return useQuery({ queryKey: ["notification-preferences"], queryFn: listNotificationPreferences });
}

export function useUpdateNotificationPreferences() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (preferences: { event_type: string; channel: string; enabled: boolean }[]) =>
      updateNotificationPreferences(preferences),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["notification-preferences"] });
    },
  });
}

export function useDeleteNotificationPreference() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ eventType, channel }: { eventType: string; channel: string }) =>
      deleteNotificationPreference(eventType, channel),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["notification-preferences"] });
    },
  });
}

// ------------------------------------------------------ mutes and snoozes

export function useNotificationMutes() {
  return useQuery({ queryKey: ["notification-mutes"], queryFn: listNotificationMutes });
}

export function useMuteNotificationResource() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: { resource_type: string; resource_id: string; until?: string | null }) =>
      muteNotificationResource(input),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["notification-mutes"] });
    },
  });
}

export function useUnmuteNotificationResource() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (muteId: string) => unmuteNotificationResource(muteId),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["notification-mutes"] });
    },
  });
}

// ------------------------------------------------------ live updates

export type NotificationStreamStatus = "connecting" | "live" | "polling" | "offline";

const POLL_MS = 30_000;
// A first connection within this time needs no refresh: the lists were loaded
// just before it.
const FRESH_MS = 5_000;

/**
 * Refreshes the notification queries whenever the tab's WebSocket delivers a
 * notification. The socket does not replay notifications, so every reconnect
 * refreshes once; while it is down the queries refresh every 30s. No request is
 * held open: without HTTP/2 a browser allows six per host for all tabs together.
 */
export function useNotificationStream(): NotificationStreamStatus {
  const queryClient = useQueryClient();
  const [status, setStatus] = useState<NotificationStreamStatus>("connecting");

  useEffect(() => {
    const startedAt = Date.now();
    let wasConnected = false;
    let pollTimer: ReturnType<typeof setInterval> | null = null;

    const refresh = () => {
      void queryClient.invalidateQueries({ queryKey: ["notifications"] });
      void queryClient.invalidateQueries({ queryKey: ["inbox-groups"] });
    };
    const stopPolling = () => {
      if (pollTimer) clearInterval(pollTimer);
      pollTimer = null;
    };
    const poll = () => {
      if (navigator.onLine === false) return;
      setStatus("polling");
      refresh();
    };

    const offNotification = wsClient.onNotification(refresh);
    const offStatus = wsClient.onStatus((state) => {
      if (state === "connected") {
        stopPolling();
        setStatus("live");
        if (wasConnected || Date.now() - startedAt > FRESH_MS) refresh();
        wasConnected = true;
        return;
      }
      // Keep showing "polling" while a reconnect is attempted.
      if (navigator.onLine === false) setStatus("offline");
      else setStatus((current) => (current === "polling" ? current : "connecting"));
      pollTimer ??= setInterval(poll, POLL_MS);
    });

    return () => {
      offNotification();
      offStatus();
      stopPolling();
    };
  }, [queryClient]);

  return status;
}
