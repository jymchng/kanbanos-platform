// Template gallery: curated exported board documents, previewed through the
// same dry-run import the real import uses (so validation and conflicts are
// identical), with a one-click import that reuses the conflict flow.

import { useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ApiError,
  importBoardConfig,
  type BoardImportConflict,
  type BoardImportResult,
} from "@/lib/api";
import { Badge } from "@/components/ui/Badge";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { EmptyState } from "@/components/ui/EmptyState";
import { ErrorState } from "@/components/ui/ErrorState";
import { Select } from "@/components/ui/Select";
import { Spinner } from "@/components/ui/Spinner";
import { cn } from "@/components/ui/cn";
import { BUILT_IN_BOARD_TEMPLATES, type BoardTemplate } from "./templates";

export interface BoardTemplateGalleryProps {
  open: boolean;
  workspaceId: string;
  templates?: BoardTemplate[];
  onClose: () => void;
  onImported?: (result: BoardImportResult) => void;
}

/** Short, human summary of a saved-view filter preset. */
export function presetSummary(config?: Record<string, unknown>): string {
  const filters = (config?.filters ?? {}) as Record<string, unknown>;
  const parts: string[] = [];
  if (typeof filters.text === "string" && filters.text.trim()) parts.push(`text: ${filters.text.trim()}`);
  for (const [key, label] of [
    ["typeKeys", "types"],
    ["priorities", "priority"],
    ["assigneeIds", "assignee"],
    ["tags", "tags"],
  ] as const) {
    const values = filters[key];
    if (Array.isArray(values) && values.length > 0) parts.push(`${label}: ${values.join(", ")}`);
  }
  if (filters.cancelled === "only") parts.push("cancelled only");
  if (filters.cancelled === "exclude") parts.push("active only");
  return parts.length > 0 ? parts.join(" · ") : "No filters";
}

function errorText(error: unknown): string {
  return error instanceof ApiError || error instanceof Error ? error.message : "Unexpected error";
}

export function BoardTemplateGallery({
  open,
  workspaceId,
  templates = BUILT_IN_BOARD_TEMPLATES,
  onClose,
  onImported,
}: BoardTemplateGalleryProps) {
  const queryClient = useQueryClient();
  const [selectedId, setSelectedId] = useState<string | null>(templates[0]?.id ?? null);
  const [conflict, setConflict] = useState<BoardImportConflict>("rename");

  useEffect(() => {
    if (!open) return;
    setSelectedId((current) => (current && templates.some((template) => template.id === current) ? current : templates[0]?.id ?? null));
  }, [open, templates]);

  const selected = useMemo(
    () => templates.find((template) => template.id === selectedId) ?? null,
    [templates, selectedId],
  );

  const preview = useQuery({
    queryKey: ["board-template-preview", workspaceId, selected?.id, conflict],
    queryFn: () =>
      importBoardConfig({
        workspace_id: workspaceId,
        conflict,
        dry_run: true,
        document: selected!.document,
      }),
    enabled: open && workspaceId !== "" && selected !== null,
    retry: false,
  });

  const apply = useMutation({
    mutationFn: (template: BoardTemplate) =>
      importBoardConfig({
        workspace_id: workspaceId,
        conflict,
        dry_run: false,
        document: template.document,
      }),
    onSuccess: (result) => {
      void queryClient.invalidateQueries({ queryKey: ["boards", workspaceId] });
      onImported?.(result);
      onClose();
    },
  });

  const document = selected?.document;

  return (
    <Dialog open={open} onClose={onClose} title="Board templates" widthClassName="max-w-4xl">
      {templates.length === 0 ? (
        <EmptyState
          title="No templates yet"
          description="Curated board templates will appear here."
        />
      ) : (
        <div className="grid gap-3 md:grid-cols-[minmax(180px,1fr)_2fr]">
          <ul aria-label="Board templates" className="space-y-1">
            {templates.map((template) => {
              const active = template.id === selectedId;
              return (
                <li key={template.id}>
                  <button
                    type="button"
                    aria-pressed={active}
                    onClick={() => setSelectedId(template.id)}
                    className={cn(
                      "w-full rounded border px-2.5 py-2 text-left transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500",
                      active
                        ? "border-indigo-700 bg-indigo-950/60"
                        : "border-slate-800 bg-slate-900/40 hover:border-slate-700 hover:bg-slate-900",
                    )}
                  >
                    <span className="block truncate text-sm text-slate-200">{template.name}</span>
                    <span className="mt-0.5 block line-clamp-2 text-[11px] text-slate-500">{template.description}</span>
                  </button>
                </li>
              );
            })}
          </ul>

          <section aria-label="Template preview" className="min-w-0 space-y-3 rounded border border-slate-800 bg-slate-950/40 p-3">
            {!selected || !document ? (
              <EmptyState title="Select a template" description="Pick a template to preview its configuration." />
            ) : (
              <>
                <div className="flex flex-wrap items-start gap-2">
                  <div className="min-w-0 flex-1">
                    <h3 className="truncate text-sm font-semibold text-slate-100">{document.board.name}</h3>
                    <p className="mt-0.5 text-xs text-slate-500">{document.board.description || selected.description}</p>
                  </div>
                  <Badge variant="slate">workflow {document.board.workflow_key}</Badge>
                </div>

                <div className="grid gap-3 sm:grid-cols-3">
                  <div>
                    <h4 className="mb-1 text-[10px] font-semibold uppercase tracking-wide text-slate-500">Columns</h4>
                    <ul className="space-y-0.5 text-[11px] text-slate-300">
                      {document.board.columns.map((column) => (
                        <li key={column.key} className="truncate">
                          <span className="font-mono text-slate-500">{column.key}</span> · {column.label}
                        </li>
                      ))}
                    </ul>
                  </div>
                  <div>
                    <h4 className="mb-1 text-[10px] font-semibold uppercase tracking-wide text-slate-500">Views</h4>
                    <p className="text-[11px] text-slate-300">
                      {(document.board.allowed_views ?? ["kanban"]).join(", ")}
                      <span className="block text-slate-500">default: {document.board.default_view ?? "kanban"}</span>
                    </p>
                  </div>
                  <div>
                    <h4 className="mb-1 text-[10px] font-semibold uppercase tracking-wide text-slate-500">
                      Presets ({document.saved_views?.length ?? 0})
                    </h4>
                    {document.saved_views?.length ? (
                      <ul className="space-y-0.5 text-[11px] text-slate-300">
                        {document.saved_views.map((view) => (
                          <li key={view.name} className="truncate" title={presetSummary(view.config)}>
                            {view.name} · <span className="text-slate-500">{presetSummary(view.config)}</span>
                          </li>
                        ))}
                      </ul>
                    ) : (
                      <p className="text-[11px] text-slate-500">No presets</p>
                    )}
                  </div>
                </div>

                <div className="rounded border border-slate-800 bg-slate-900/50 p-2">
                  <div className="mb-1 flex items-center gap-2">
                    <h4 className="text-[10px] font-semibold uppercase tracking-wide text-slate-500">
                      Import preview
                    </h4>
                    {preview.isFetching ? <Spinner className="h-3 w-3" /> : null}
                    {preview.data ? (
                      <Badge variant={preview.data.skipped > 0 ? "amber" : "green"}>
                        {preview.data.created} create · {preview.data.replaced} replace · {preview.data.renamed} rename ·{" "}
                        {preview.data.skipped} skip
                      </Badge>
                    ) : null}
                  </div>

                  {!workspaceId ? (
                    <p className="text-xs text-amber-300">Choose a workspace before importing a template.</p>
                  ) : preview.isLoading ? (
                    <p className="flex items-center gap-2 text-xs text-slate-400">
                      <Spinner className="h-3 w-3" /> Validating template…
                    </p>
                  ) : preview.isError ? (
                    <ErrorState
                      title="Template could not be validated"
                      description={errorText(preview.error)}
                      onRetry={() => void preview.refetch()}
                    />
                  ) : (
                    <ul className="space-y-0.5 text-[11px]">
                      {(preview.data?.actions ?? []).map((action, index) => (
                        <li key={`${action.item}-${action.name}-${index}`} className="flex items-center gap-1.5">
                          <Badge
                            variant={
                              action.action === "create"
                                ? "green"
                                : action.action === "replace"
                                  ? "amber"
                                  : action.action === "rename"
                                    ? "blue"
                                    : "slate"
                            }
                          >
                            {action.action}
                          </Badge>
                          <span className="text-slate-300">{action.item}</span>
                          <span className="truncate font-mono text-slate-500">{action.name}</span>
                          {action.target && action.target !== action.name ? (
                            <span className="truncate text-slate-500">→ {action.target}</span>
                          ) : null}
                          {action.reason ? <span className="truncate text-slate-600">({action.reason})</span> : null}
                        </li>
                      ))}
                    </ul>
                  )}
                </div>

                {apply.isError ? (
                  <p role="alert" className="text-xs text-red-400">
                    {errorText(apply.error)}
                  </p>
                ) : null}

                <div className="flex flex-wrap items-end justify-end gap-2 border-t border-slate-800 pt-2">
                  <label className="text-[11px] text-slate-400">
                    On conflict
                    <Select
                      className="ml-1 inline-block w-28"
                      value={conflict}
                      onChange={(event) => setConflict(event.target.value as BoardImportConflict)}
                      aria-label="Template import conflict strategy"
                    >
                      <option value="rename">Rename</option>
                      <option value="replace">Replace</option>
                      <option value="skip">Skip</option>
                    </Select>
                  </label>
                  <Button
                    variant="primary"
                    disabled={!workspaceId || preview.isLoading || preview.isError || apply.isPending}
                    onClick={() => selected && apply.mutate(selected)}
                  >
                    {apply.isPending ? "Importing…" : "Use template"}
                  </Button>
                </div>
              </>
            )}
          </section>
        </div>
      )}
    </Dialog>
  );
}
