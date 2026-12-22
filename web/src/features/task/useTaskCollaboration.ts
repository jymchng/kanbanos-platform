// React Query hooks for the review and handoff endpoints used by the task
// drawer. Queries are lazy (enabled only on the tab that shows them) and keep
// the same cache keys the review dialogs invalidate.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  createTaskHandoff,
  CreateHandoffInput,
  listTaskHandoffs,
  listTaskReviews,
  ReviewRequestRecord,
  TaskHandoff,
} from "@/lib/api";

export function useTaskReviews(taskId: string | null, enabled: boolean) {
  return useQuery<ReviewRequestRecord[]>({
    queryKey: ["task-reviews", taskId],
    queryFn: ({ signal }) => listTaskReviews(taskId as string, signal),
    enabled: !!taskId && enabled,
    retry: false,
    staleTime: 60_000,
  });
}

export function useTaskHandoffs(taskId: string | null, enabled: boolean) {
  return useQuery<TaskHandoff[]>({
    queryKey: ["task-handoffs", taskId],
    queryFn: ({ signal }) => listTaskHandoffs(taskId as string, signal),
    enabled: !!taskId && enabled,
    retry: false,
    staleTime: 60_000,
  });
}

/** Records a handoff; refreshes the timeline and the task payload's copy. */
export function useCreateTaskHandoff(taskId: string | null) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: CreateHandoffInput) => createTaskHandoff(taskId as string, input),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["task-handoffs", taskId] });
      void queryClient.invalidateQueries({ queryKey: ["task", taskId] });
    },
  });
}
