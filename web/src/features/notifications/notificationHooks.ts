import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  apiBase,
  deleteNotificationPreference,
  getToken,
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

/**
 * Notification queries and mutations. "Mark all" fans out over unread items
 * because the API has no bulk mark-read endpoint; the inbox follow-up adds
 * grouped reads, preferences, mutes and a live stream.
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

const STREAM_RETRY_BASE_MS = 1_000;
const STREAM_RETRY_MAX_MS = 30_000;
const STREAM_POLL_MS = 30_000;
const STREAM_POLL_AFTER_ATTEMPTS = 3;

interface SSEFrame {
  id?: string;
  event?: string;
  data?: string;
}

function parseSSEFrame(raw: string): SSEFrame {
  const frame: SSEFrame = {};
  for (const line of raw.split("\n")) {
    if (!line || line.startsWith(":")) continue;
    const colon = line.indexOf(":");
    const field = colon === -1 ? line : line.slice(0, colon);
    const value = colon === -1 ? "" : line.slice(colon + 1).replace(/^ /, "");
    if (field === "id") frame.id = value;
    else if (field === "event") frame.event = value;
    else if (field === "data") frame.data = frame.data ? `${frame.data}\n${value}` : value;
  }
  return frame;
}

/**
 * Subscribes to GET /inbox/stream (server-sent events) and refreshes the
 * notification queries whenever one arrives. Reconnects with exponential
 * backoff, sending Last-Event-ID so nothing is missed, and after repeated
 * failures falls back to polling every 30s. The endpoint is authenticated
 * with the normal bearer token via fetch, so no token is put in the URL.
 */
export function useNotificationStream(): NotificationStreamStatus {
  const queryClient = useQueryClient();
  const [status, setStatus] = useState<NotificationStreamStatus>("connecting");

  useEffect(() => {
    let cancelled = false;
    let controller: AbortController | null = null;
    let retryTimer: ReturnType<typeof setTimeout> | null = null;
    let pollTimer: ReturnType<typeof setInterval> | null = null;
    let attempt = 0;
    let lastEventId: string | null = null;

    const refresh = () => {
      void queryClient.invalidateQueries({ queryKey: ["notifications"] });
      void queryClient.invalidateQueries({ queryKey: ["inbox-groups"] });
    };

    const stopPolling = () => {
      if (pollTimer) {
        clearInterval(pollTimer);
        pollTimer = null;
      }
    };

    const startPolling = () => {
      if (pollTimer) return;
      setStatus("polling");
      pollTimer = setInterval(refresh, STREAM_POLL_MS);
    };

    // Returns false when the server reported a stream error.
    const handleFrame = (frame: SSEFrame): boolean => {
      if (frame.id) lastEventId = frame.id;
      if (frame.event === "notification") refresh();
      else if (frame.event === "error") return false;
      return true;
    };

    const connect = async () => {
      if (cancelled) return;
      controller = new AbortController();
      // Keep showing "polling" while a background reconnect is attempted.
      setStatus((current) => (current === "polling" ? current : "connecting"));
      try {
        const token = getToken();
        const headers: Record<string, string> = { Accept: "text/event-stream" };
        if (token) headers.Authorization = `Bearer ${token}`;
        if (lastEventId) headers["Last-Event-ID"] = lastEventId;
        const response = await fetch(`${apiBase()}/inbox/stream`, {
          headers,
          signal: controller.signal,
        });
        if (!response.ok || !response.body) {
          throw new Error(`notification stream failed (${response.status})`);
        }
        stopPolling();
        attempt = 0;
        setStatus("live");
        const reader = response.body.getReader();
        const decoder = new TextDecoder();
        let buffer = "";
        for (;;) {
          const { done, value } = await reader.read();
          if (done) break;
          buffer += decoder.decode(value, { stream: true });
          let boundary = buffer.indexOf("\n\n");
          while (boundary >= 0) {
            const raw = buffer.slice(0, boundary);
            buffer = buffer.slice(boundary + 2);
            if (!handleFrame(parseSSEFrame(raw))) {
              throw new Error("notification stream reported an error");
            }
            boundary = buffer.indexOf("\n\n");
          }
        }
        throw new Error("notification stream closed");
      } catch (error) {
        if (cancelled) return;
        if (error instanceof DOMException && error.name === "AbortError") return;
        attempt += 1;
        if (attempt >= STREAM_POLL_AFTER_ATTEMPTS) startPolling();
        const delay = Math.min(STREAM_RETRY_MAX_MS, STREAM_RETRY_BASE_MS * 2 ** Math.min(attempt, 5));
        retryTimer = setTimeout(() => {
          retryTimer = null;
          void connect();
        }, delay);
      }
    };

    void connect();
    return () => {
      cancelled = true;
      controller?.abort();
      if (retryTimer) clearTimeout(retryTimer);
      stopPolling();
    };
  }, [queryClient]);

  return status;
}
