# Attachments (screenshots)

Screenshot attachments give UI changes visual evidence. Images are attached
to tasks, stored by the local storage driver under content-addressed keys,
and served back through an authenticated endpoint.

Base path: `/api/v1`. Every response is enveloped (`{"data": ...}`) and every
endpoint requires `Authorization: Bearer <jwt>`; records are always scoped to
the caller's tenant.

## Endpoints

| Method | Path | Purpose |
|--------|------|---------|
| `GET` | `/tasks/{taskId}/attachments` | List attachment metadata for a task. |
| `POST` | `/tasks/{taskId}/attachments` | Upload an image (multipart) or register metadata / upload base64. |
| `GET` | `/attachments/{attachmentId}/content` | Download the bytes with the validated `Content-Type`. |
| `DELETE` | `/attachments/{attachmentId}` | Delete metadata and (when unreferenced) stored bytes. |

Upload and delete require the `attach` / `delete` policy actions on the task;
download requires `view`.

## Upload

### multipart/form-data (preferred; used by the web UI and `curl -F`)

```bash
curl -s -X POST "$B/tasks/$TASK_ID/attachments" \
  -H "Authorization: Bearer $TOKEN" \
  -F "file=@web/docs/screenshots/attachment-uploader.png"
```

The file part is `file`. The original filename and declared content type come
from the part headers.

### JSON with base64 bytes

```json
{
  "file_name": "attachment-uploader.png",
  "content_type": "image/png",
  "data_base64": "iVBORw0KGgo..."
}
```

`data_base64` also accepts a data URL (`data:image/png;base64,...`). A JSON
body with `storage_key` and no `data_base64` keeps the legacy metadata-only
registration path for bytes stored elsewhere.

### Response `201`

```json
{"data": {
  "id": "5f0c...", "tenant_id": "a000...", "task_id": "5c90...",
  "file_name": "attachment-uploader.png", "content_type": "image/png",
  "size_bytes": 48213, "checksum": "9d0f...", "uploaded_by": "75a8...",
  "created_at": "2026-12-21T18:00:00Z"
}}
```

`checksum` is the lowercase sha256 hex digest of the bytes. `storage_key` is
internal and never serialized.

## Limits and validation

- Allowed types: `image/png`, `image/jpeg`, `image/webp`, `image/gif`.
- Maximum size: 10 MiB (10,485,760 bytes); empty files are rejected.
- The content type is derived from the file's **magic bytes**
  (`http.DetectContentType`), not from the extension or declared MIME. A
  declared type that contradicts the bytes is rejected with
  `validation_failed`.
- Filenames are display-only: path segments and control characters are
  stripped and the name is capped at 200 runes.

## Download

```bash
curl -s "$B/attachments/$ATTACHMENT_ID/content" \
  -H "Authorization: Bearer $TOKEN" -o screenshot.png
```

The response sets `Content-Type` to the validated type, `Content-Length`,
`Content-Disposition: inline; filename=...`, `X-Content-Type-Options: nosniff`,
an ETag derived from the checksum and
`Cache-Control: private, max-age=31536000, immutable` (content is immutable).

Browsers cannot attach the bearer token to an `<img src>`; the web client
fetches the blob with `fetch` and renders it through an object URL.

## Delete

```bash
curl -s -X DELETE "$B/attachments/$ATTACHMENT_ID" -H "Authorization: Bearer $TOKEN"
# {"data": {"deleted": true}}
```

Identical bytes are deduplicated, so the stored object is removed only when
the last attachment referencing that content-addressed key is deleted.

## Storage

`STORAGE_DRIVER=local` (the only implemented driver) stores objects under
`STORAGE_LOCAL_DIR` (default `./data/attachments`) as
`<root>/<aa>/<bb>/<sha256>` where `aa`/`bb` are the first bytes of the digest.
Keys are validated against `^[0-9a-f]{64}$` before any filesystem access, so a
corrupted row cannot traverse paths.

## Web UI

The task drawer (`web/src/features/task/TaskDrawer.tsx`) and the reusable
`AttachmentUploader` component provide:

- paste (`Ctrl+V` in the comment box), drag-and-drop and a file picker;
- per-file upload progress and error states;
- a thumbnail strip with a lightbox, delete and "copy markdown" actions;
- markdown insertion into the comment draft after a pasted screenshot uploads.

![Task drawer with an uploaded screenshot](../../web/docs/screenshots/attachment-uploader.png)

![Attachment lightbox](../../web/docs/screenshots/attachment-lightbox.png)

The manual browser checklist lives in
[web/docs/manual-checklist.md](../../web/docs/manual-checklist.md).

## Related docs

- [REST API reference](rest-api.md)
- [Configuration](../deployment/configuration.md) (`STORAGE_*`)
