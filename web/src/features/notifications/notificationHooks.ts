import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { listNotifications, markNotificationRead, Notification } from "@/lib/api";

/**
 * Notification queries and mutations. The API has no bulk mark-read endpoint,
 * so "mark all" fans out over the unread items and reports partial failures.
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
    },
  });
}
