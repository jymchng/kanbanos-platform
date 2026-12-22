// Saved board views: uses the platform /views API (GET/POST/PUT/DELETE) and
// falls back to localStorage when that API is unavailable. A view stores the
// board filter set in its free-form `config` payload. Views are owner-scoped:
// the API also returns views shared with the caller, which stay read-only.

import { useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  deleteView,
  getSessionIdentity,
  listViews,
  saveView,
  SavedView,
  updateView,
} from "@/lib/api";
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
  ownerId: string | null;
  sharing: string;
  /** False for views another identity shared with the caller. */
  isOwn: boolean;
  createdAt: string;
}

export interface SavedViewsController {
  views: BoardViewOption[];
  source: "api" | "local";
  isLoading: boolean;
  isError: boolean;
  error: unknown;
  refetch: () => void;
  saving: boolean;
  renaming: boolean;
  removing: boolean;
  updating: boolean;
  busy: boolean;
  save: (name: string, filters: BoardFilters) => Promise<void>;
  rename: (viewId: string, name: string) => Promise<void>;
  remove: (viewId: string) => Promise<void>;
  setSharing: (viewId: string, sharing: string) => Promise<void>;
}

export const viewsKey = (boardId: string) => ["board-views", boardId];

export function useBoardSavedViews(boardId: string): SavedViewsController {
  const queryClient = useQueryClient();
  const [localRevision, setLocalRevision] = useState(0);
  const identityId = getSessionIdentity()?.id ?? "";

  const apiQuery = useQuery({
    queryKey: viewsKey(boardId),
    queryFn: ({ signal }) => listViews(boardId, signal),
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
        ownerId: identityId || null,
        sharing: "private",
        isOwn: true,
        createdAt: view.created_at,
      }));
    }
    return ((apiQuery.data ?? []) as SavedView[]).map((view) => ({
      id: view.id,
      name: view.name,
      filters: parseViewConfig(view.config) ?? emptyFilters(),
      source: "api",
      ownerId: view.owner_id,
      sharing: view.sharing ?? "private",
      // If the session identity is unknown, do not lock the UI down.
      isOwn: identityId === "" || view.owner_id === identityId,
      createdAt: view.created_at,
    }));
  }, [usingLocal, localViews, apiQuery.data, identityId]);

  const afterWrite = () => {
    if (usingLocal) setLocalRevision((revision) => revision + 1);
    else void queryClient.invalidateQueries({ queryKey: viewsKey(boardId) });
  };

  const saveMutation = useMutation({
    mutationFn: async (input: { name: string; filters: BoardFilters }) => {
      if (usingLocal) {
        writeLocalViews(boardId, [
          ...readLocalViews(boardId),
          {
            id: newLocalViewId(),
            name: input.name,
            filters: input.filters,
            created_at: new Date().toISOString(),
          },
        ]);
        return;
      }
      await saveView({
        board_id: boardId,
        name: input.name,
        view_type: "board",
        config: serializeViewConfig(input.filters),
        sharing: "private",
      });
    },
    onSuccess: afterWrite,
  });

  const renameMutation = useMutation({
    mutationFn: async (input: { viewId: string; name: string }) => {
      if (usingLocal) {
        writeLocalViews(
          boardId,
          readLocalViews(boardId).map((view) =>
            view.id === input.viewId ? { ...view, name: input.name } : view,
          ),
        );
        return;
      }
      await updateView(input.viewId, { name: input.name });
    },
    onSuccess: afterWrite,
  });

  const removeMutation = useMutation({
    mutationFn: async (viewId: string) => {
      if (usingLocal) {
        writeLocalViews(
          boardId,
          readLocalViews(boardId).filter((view) => view.id !== viewId),
        );
        return;
      }
      await deleteView(viewId);
    },
    onSuccess: afterWrite,
  });

  const sharingMutation = useMutation({
    mutationFn: async (input: { viewId: string; sharing: string }) => {
      if (usingLocal) return;
      await updateView(input.viewId, { sharing: input.sharing });
    },
    onSuccess: afterWrite,
  });

  const saving = saveMutation.isPending;
  const renaming = renameMutation.isPending;
  const removing = removeMutation.isPending;
  const updating = sharingMutation.isPending;

  return {
    views,
    source: usingLocal ? "local" : "api",
    isLoading: apiQuery.isLoading,
    isError: apiQuery.isError,
    error: apiQuery.error,
    refetch: () => {
      void apiQuery.refetch();
    },
    saving,
    renaming,
    removing,
    updating,
    busy: saving || renaming || removing || updating,
    save: (name, filters) => saveMutation.mutateAsync({ name, filters }),
    rename: (viewId, name) => renameMutation.mutateAsync({ viewId, name }),
    remove: (viewId) => removeMutation.mutateAsync(viewId),
    setSharing: (viewId, sharing) => sharingMutation.mutateAsync({ viewId, sharing }),
  };
}
