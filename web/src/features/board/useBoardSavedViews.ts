// Saved board views: uses the platform /views API (GET/POST/DELETE) and
// falls back to localStorage when that API is unavailable. A view stores the
// board filter set in its free-form `config` payload.

import { useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { deleteView, listViews, saveView, SavedView } from "@/lib/api";
import {
  BoardFilters,
  emptyFilters,
  newLocalViewId,
  parseViewConfig,
  readLocalViews,
  serializeViewConfig,
  writeLocalViews,
} from "./boardFilters";

export interface BoardViewOption {
  id: string;
  name: string;
  filters: BoardFilters;
  source: "api" | "local";
}

const viewsKey = (boardId: string) => ["board-views", boardId];

export function useBoardSavedViews(boardId: string) {
  const queryClient = useQueryClient();
  const [localRevision, setLocalRevision] = useState(0);

  const apiQuery = useQuery({
    queryKey: viewsKey(boardId),
    queryFn: () => listViews(boardId),
    enabled: boardId !== "",
    retry: false,
  });

  const usingLocal = boardId === "" || apiQuery.isError;
  const localViews = useMemo(() => readLocalViews(boardId), [boardId, localRevision]);

  const views = useMemo<BoardViewOption[]>(() => {
    if (usingLocal) {
      return localViews.map((view) => ({
        id: view.id,
        name: view.name,
        filters: view.filters,
        source: "local",
      }));
    }
    return ((apiQuery.data ?? []) as SavedView[]).map((view) => ({
      id: view.id,
      name: view.name,
      filters: parseViewConfig(view.config) ?? emptyFilters(),
      source: "api",
    }));
  }, [usingLocal, localViews, apiQuery.data]);

  const saveMutation = useMutation({
    mutationFn: async (input: { name: string; filters: BoardFilters }) => {
      if (usingLocal) {
        const next = [
          ...readLocalViews(boardId),
          {
            id: newLocalViewId(),
            name: input.name,
            filters: input.filters,
            created_at: new Date().toISOString(),
          },
        ];
        writeLocalViews(boardId, next);
        setLocalRevision((revision) => revision + 1);
        return null;
      }
      return saveView({
        board_id: boardId,
        name: input.name,
        view_type: "board",
        config: serializeViewConfig(input.filters),
        sharing: "private",
      });
    },
    onSuccess: () => {
      if (!usingLocal) void queryClient.invalidateQueries({ queryKey: viewsKey(boardId) });
    },
  });

  const removeMutation = useMutation({
    mutationFn: async (viewId: string) => {
      if (usingLocal) {
        writeLocalViews(
          boardId,
          readLocalViews(boardId).filter((view) => view.id !== viewId),
        );
        setLocalRevision((revision) => revision + 1);
        return;
      }
      await deleteView(viewId);
    },
    onSuccess: () => {
      if (!usingLocal) void queryClient.invalidateQueries({ queryKey: viewsKey(boardId) });
    },
  });

  return {
    views,
    source: usingLocal ? ("local" as const) : ("api" as const),
    saving: saveMutation.isPending,
    removing: removeMutation.isPending,
    save: saveMutation.mutateAsync,
    remove: removeMutation.mutateAsync,
  };
}
