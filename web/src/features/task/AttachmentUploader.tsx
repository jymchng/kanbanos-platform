import { useCallback, useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ApiError,
  attachmentContentUrl,
  deleteTaskAttachment,
  fetchAttachmentBlob,
  isAbortError,
  listTaskAttachments,
  uploadTaskAttachment,
  type TaskAttachment,
} from "@/lib/api";
import { Button } from "@/components/ui/Button";
import { Dialog } from "@/components/ui/Dialog";
import { formatNumber, formatPercent } from "@/lib/format";

export const MAX_SCREENSHOT_BYTES = 10 * 1024 * 1024;
const ACCEPTED_TYPES = ["image/png", "image/jpeg", "image/webp", "image/gif"];
const ACCEPT_ATTR = ACCEPTED_TYPES.join(",");

export interface UploadItem {
  key: string;
  fileName: string;
  progress: number;
  error?: string;
  done?: boolean;
}

let uploadSeq = 0;

function humanSize(bytes: number): string {
  const scaled = (value: number) =>
    formatNumber(value, "", { minimumFractionDigits: 1, maximumFractionDigits: 1 });
  if (bytes < 1024) return `${formatNumber(bytes)} B`;
  if (bytes < 1024 * 1024) return `${scaled(bytes / 1024)} KB`;
  return `${scaled(bytes / (1024 * 1024))} MB`;
}

function markdownFor(attachment: TaskAttachment): string {
  return `![${attachment.file_name}](${attachmentContentUrl(attachment.id)})`;
}

/**
 * Upload queue shared by the drawer dropzone and the comment composer.
 * Client-side checks are advisory; the server validates magic bytes, size
 * and the image allowlist again.
 */
export function useScreenshotUploads(taskId: string | null) {
  const queryClient = useQueryClient();
  const [items, setItems] = useState<UploadItem[]>([]);
  const mounted = useRef(true);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  const patch = useCallback((key: string, update: Partial<UploadItem>) => {
    if (!mounted.current) return;
    setItems((prev) => prev.map((item) => (item.key === key ? { ...item, ...update } : item)));
  }, []);

  const dismiss = useCallback((key: string) => {
    setItems((prev) => prev.filter((item) => item.key !== key));
  }, []);

  const uploadFiles = useCallback(
    (files: File[], onUploaded?: (attachment: TaskAttachment) => void) => {
      if (!taskId) return;
      for (const file of files) {
        const key = `upload-${++uploadSeq}`;
        if (!file.type.startsWith("image/") && !ACCEPTED_TYPES.includes(file.type)) {
          setItems((prev) => [
            ...prev,
            { key, fileName: file.name, progress: 0, error: "Only PNG, JPEG, WebP or GIF images can be attached." },
          ]);
          continue;
        }
        if (file.size > MAX_SCREENSHOT_BYTES) {
          setItems((prev) => [
            ...prev,
            { key, fileName: file.name, progress: 0, error: `File is larger than ${humanSize(MAX_SCREENSHOT_BYTES)}.` },
          ]);
          continue;
        }
        setItems((prev) => [...prev, { key, fileName: file.name, progress: 0 }]);
        uploadTaskAttachment(taskId, file, (percent) => patch(key, { progress: percent }))
          .then((attachment) => {
            patch(key, { progress: 100, done: true });
            void queryClient.invalidateQueries({ queryKey: ["task-attachments", taskId] });
            onUploaded?.(attachment);
            window.setTimeout(() => dismiss(key), 1500);
          })
          .catch((err: unknown) => {
            patch(key, {
              error:
                err instanceof ApiError ? `${err.message}${err.code ? ` (${err.code})` : ""}` : "Upload failed",
            });
          });
      }
    },
    [dismiss, patch, queryClient, taskId],
  );

  const handlePaste = useCallback(
    (event: React.ClipboardEvent, onUploaded?: (attachment: TaskAttachment) => void) => {
      const files = Array.from(event.clipboardData?.files ?? []).filter((file) => file.type.startsWith("image/"));
      if (files.length === 0) return;
      event.preventDefault();
      uploadFiles(files, onUploaded);
    },
    [uploadFiles],
  );

  return { items, uploadFiles, dismiss, handlePaste };
}

export type ScreenshotUploads = ReturnType<typeof useScreenshotUploads>;

function useAttachmentObjectUrl(attachmentId: string): { url: string | null; failed: boolean } {
  const [url, setUrl] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let cancelled = false;
    let created: string | null = null;
    const controller = new AbortController();
    setUrl(null);
    setFailed(false);
    fetchAttachmentBlob(attachmentId, controller.signal)
      .then((blob) => {
        if (cancelled) return;
        created = URL.createObjectURL(blob);
        setUrl(created);
      })
      .catch((error: unknown) => {
        if (!cancelled && !isAbortError(error)) setFailed(true);
      });
    return () => {
      cancelled = true;
      controller.abort();
      if (created) URL.revokeObjectURL(created);
    };
  }, [attachmentId]);
  return { url, failed };
}

function AttachmentThumb({
  attachment,
  onOpen,
  onCopy,
  onDelete,
  deleting,
}: {
  attachment: TaskAttachment;
  onOpen: () => void;
  onCopy: () => void;
  onDelete: () => void;
  deleting: boolean;
}) {
  const { url, failed } = useAttachmentObjectUrl(attachment.id);
  return (
    <figure className="group relative overflow-hidden rounded-md border border-slate-800 bg-slate-900">
      <button
        type="button"
        onClick={onOpen}
        className="block h-24 w-full focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500"
        title={`Open ${attachment.file_name}`}
      >
        {url ? (
          <img src={url} alt={attachment.file_name} className="h-24 w-full object-cover" />
        ) : (
          <div className="flex h-24 w-full items-center justify-center text-[10px] text-slate-500">
            {failed ? "Preview unavailable" : "Loading..."}
          </div>
        )}
      </button>
      <figcaption className="truncate border-t border-slate-800 px-2 py-1 text-[10px] text-slate-400" title={attachment.file_name}>
        {attachment.file_name}
      </figcaption>
      <div className="absolute right-1 top-1 flex gap-1 opacity-0 transition-opacity group-hover:opacity-100 focus-within:opacity-100">
        <button
          type="button"
          onClick={onCopy}
          title="Copy markdown link"
          aria-label={`Copy markdown link for ${attachment.file_name}`}
          className="rounded bg-slate-950/80 px-1.5 py-0.5 text-[10px] text-slate-200 hover:bg-indigo-600"
        >
          MD
        </button>
        <button
          type="button"
          onClick={onDelete}
          disabled={deleting}
          title="Delete attachment"
          aria-label={`Delete ${attachment.file_name}`}
          className="rounded bg-slate-950/80 px-1.5 py-0.5 text-[10px] text-red-300 hover:bg-red-600 hover:text-white disabled:opacity-50"
        >
          ×
        </button>
      </div>
    </figure>
  );
}

function LightboxImage({ attachment }: { attachment: TaskAttachment }) {
  const { url, failed } = useAttachmentObjectUrl(attachment.id);
  if (failed) return <p className="text-sm text-red-300">Could not load the attachment.</p>;
  if (!url) return <p className="text-sm text-slate-500">Loading...</p>;
  return <img src={url} alt={attachment.file_name} className="mx-auto max-h-[60vh] w-auto rounded" />;
}

export interface AttachmentPanelProps {
  taskId: string;
  uploads: ScreenshotUploads;
}

/**
 * Screenshot dropzone + thumbnail strip for the task drawer. Handles
 * drag-and-drop and the file picker; paste is wired by the comment composer
 * through the shared upload hook.
 */
export function AttachmentPanel({ taskId, uploads }: AttachmentPanelProps) {
  const queryClient = useQueryClient();
  const inputRef = useRef<HTMLInputElement>(null);
  const [dragging, setDragging] = useState(false);
  const [lightbox, setLightbox] = useState<TaskAttachment | null>(null);
  const [copiedId, setCopiedId] = useState<string | null>(null);

  const attachmentsQuery = useQuery({
    queryKey: ["task-attachments", taskId],
    queryFn: ({ signal }) => listTaskAttachments(taskId, signal),
    enabled: !!taskId,
  });

  const deleteMutation = useMutation({
    mutationFn: (id: string) => deleteTaskAttachment(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["task-attachments", taskId] });
      setLightbox(null);
    },
  });

  const attachments = attachmentsQuery.data ?? [];

  const copyMarkdown = async (attachment: TaskAttachment) => {
    try {
      await navigator.clipboard.writeText(markdownFor(attachment));
      setCopiedId(attachment.id);
      window.setTimeout(() => setCopiedId((current) => (current === attachment.id ? null : current)), 1500);
    } catch {
      // Clipboard may be unavailable (permissions, insecure context); fall back
      // to a prompt so the link is still copyable.
      window.prompt("Copy markdown link", markdownFor(attachment));
    }
  };

  const onDrop = (event: React.DragEvent) => {
    event.preventDefault();
    setDragging(false);
    const files = Array.from(event.dataTransfer.files);
    if (files.length > 0) uploads.uploadFiles(files);
  };

  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between">
        <p className="text-[11px] font-medium uppercase tracking-wide text-slate-500">Screenshots &amp; attachments</p>
        <button
          type="button"
          onClick={() => attachmentsQuery.refetch()}
          className="text-[10px] text-slate-500 hover:text-slate-300"
          title="Refresh attachments"
        >
          Refresh
        </button>
      </div>

      <div
        onDragOver={(event) => {
          event.preventDefault();
          setDragging(true);
        }}
        onDragLeave={() => setDragging(false)}
        onDrop={onDrop}
        className={`rounded-md border border-dashed px-3 py-3 text-center text-xs transition-colors ${
          dragging ? "border-indigo-500 bg-indigo-950/30 text-indigo-200" : "border-slate-700 text-slate-500"
        }`}
      >
        <p>Drop a screenshot here, paste it into a comment, or</p>
        <Button size="sm" variant="outline" className="mt-2" onClick={() => inputRef.current?.click()}>
          Choose image
        </Button>
        <p className="mt-1.5 text-[10px] text-slate-600">PNG, JPEG, WebP or GIF · max {humanSize(MAX_SCREENSHOT_BYTES)}</p>
        <input
          ref={inputRef}
          type="file"
          accept={ACCEPT_ATTR}
          multiple
          className="hidden"
          onChange={(event) => {
            const files = Array.from(event.target.files ?? []);
            if (files.length > 0) uploads.uploadFiles(files);
            event.target.value = "";
          }}
        />
      </div>

      {uploads.items.length > 0 ? (
        <ul className="space-y-1.5">
          {uploads.items.map((item) => (
            <li key={item.key} className="rounded border border-slate-800 bg-slate-900/70 px-2 py-1.5 text-[11px]">
              <div className="flex items-center justify-between gap-2">
                <span className="truncate text-slate-300" title={item.fileName}>
                  {item.fileName}
                </span>
                <span className={item.error ? "text-red-300" : "text-slate-500"}>
                  {item.error ? "Failed" : item.done ? "Uploaded" : formatPercent(item.progress)}
                </span>
                <button
                  type="button"
                  onClick={() => uploads.dismiss(item.key)}
                  aria-label={`Dismiss ${item.fileName}`}
                  className="text-slate-500 hover:text-slate-200"
                >
                  ×
                </button>
              </div>
              {item.error ? (
                <p className="mt-0.5 text-red-300">{item.error}</p>
              ) : (
                <div className="mt-1 h-1 overflow-hidden rounded bg-slate-800">
                  <div
                    className={`h-full transition-all ${item.done ? "bg-emerald-500" : "bg-indigo-500"}`}
                    style={{ width: `${item.progress}%` }}
                  />
                </div>
              )}
            </li>
          ))}
        </ul>
      ) : null}

      {attachmentsQuery.isLoading ? (
        <p className="text-xs text-slate-500">Loading attachments...</p>
      ) : attachments.length === 0 ? (
        <p className="text-xs text-slate-500">No attachments yet. Screenshots of UI changes belong here.</p>
      ) : (
        <div className="grid grid-cols-3 gap-2 sm:grid-cols-4">
          {attachments.map((attachment) => (
            <AttachmentThumb
              key={attachment.id}
              attachment={attachment}
              onOpen={() => setLightbox(attachment)}
              onCopy={() => void copyMarkdown(attachment)}
              onDelete={() => {
                if (window.confirm(`Delete ${attachment.file_name}?`)) deleteMutation.mutate(attachment.id);
              }}
              deleting={deleteMutation.isPending && deleteMutation.variables === attachment.id}
            />
          ))}
        </div>
      )}
      {deleteMutation.isError ? (
        <p className="text-[11px] text-red-300">
          {deleteMutation.error instanceof ApiError ? deleteMutation.error.message : "Delete failed"}
        </p>
      ) : null}
      {copiedId ? <p className="text-[10px] text-emerald-400">Markdown link copied.</p> : null}

      <Dialog open={!!lightbox} onClose={() => setLightbox(null)} title={lightbox?.file_name ?? "Attachment"} widthClassName="max-w-2xl">
        {lightbox ? (
          <div className="space-y-3">
            <LightboxImage attachment={lightbox} />
            <div className="flex flex-wrap items-center gap-2 text-[11px] text-slate-400">
              <span>{lightbox.content_type}</span>
              <span>·</span>
              <span>{humanSize(lightbox.size_bytes)}</span>
              <span>·</span>
              <span className="font-mono">{lightbox.checksum.slice(0, 12)}</span>
              <div className="ml-auto flex gap-2">
                <Button size="sm" variant="outline" onClick={() => void copyMarkdown(lightbox)}>
                  Copy markdown
                </Button>
                <Button
                  size="sm"
                  variant="destructive"
                  disabled={deleteMutation.isPending}
                  onClick={() => {
                    if (window.confirm(`Delete ${lightbox.file_name}?`)) deleteMutation.mutate(lightbox.id);
                  }}
                >
                  Delete
                </Button>
              </div>
            </div>
          </div>
        ) : null}
      </Dialog>
    </div>
  );
}
