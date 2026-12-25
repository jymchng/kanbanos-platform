# Attachments (screenshots)

Screenshot attachments give UI changes visual evidence. Images are attached
to tasks, stored by the configured storage driver under content-addressed
keys, and served back through an authenticated endpoint.

Base path: `/api/v1`. Every response is enveloped (`{"data": ...}`) and every
endpoint requires `Authorization: Bearer <jwt>`; records are always scoped to
the caller's tenant.

## Endpoints

| Method | Path | Purpose |
|--------|------|---------|
| `GET` | `/tasks/{taskId}/attachments` | List attachment metadata for a task. |
| `POST` | `/tasks/{taskId}/attachments` | Upload an image (multipart or base64 JSON). |
| `GET` | `/attachments/{attachmentId}/content` | Download the bytes. |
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

`data_base64` is required and also accepts a data URL
(`data:image/png;base64,...`). An attachment is always created from the bytes
in the request: the metadata-only form (`storage_key`, `size_bytes`,
`checksum`) was removed and a body without `data_base64` returns `400`. To put
a file from one card on another, download it and upload it again.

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
- Tenant byte quota (`STORAGE_TENANT_QUOTA_BYTES`, `0` = unlimited) and the
  per-task cap (`STORAGE_MAX_ATTACHMENTS_PER_TASK`, default `50`, `0` =
  unlimited) are checked before any bytes are stored. Exceeding either returns
  `413` with code `quota_exceeded` and `details.scope` set to `tenant` or
  `task` (tenant errors also carry `limit_bytes`, `used_bytes` and
  `requested_bytes`).
- The content type is derived from the file's **magic bytes**
  (`http.DetectContentType`), not from the extension or declared MIME. A
  declared type that contradicts the bytes is rejected with
  `validation_failed`.
- Filenames are display-only: path segments and control characters are
  stripped and the name is capped at 200 runes.

| Status | Code | Meaning |
|--------|------|---------|
| `400` | `validation_failed` | Bad image type, empty/oversize file, missing or bad base64. |
| `403` | `forbidden` | The caller lacks `view`, `attach` or `delete` on the task. |
| `404` | `not_found` | Task or attachment does not exist in the caller's tenant, or the stored content is gone. |
| `409` | `concurrency_conflict` | The same file was removed repeatedly during the upload, or was in use for more than 5 seconds; try again. |
| `413` | `quota_exceeded` | Tenant byte quota or per-task attachment cap reached. |

## Download

```bash
curl -s "$B/attachments/$ATTACHMENT_ID/content" \
  -H "Authorization: Bearer $TOKEN" -o screenshot.png
```

One of the four allowed types is sent as is with
`Content-Disposition: inline; filename=...`. Attachments created before the
metadata-only form was removed may have another type on record; those are sent
as `application/octet-stream` with `Content-Disposition: attachment`. The
response also sets `Content-Length`, `X-Content-Type-Options: nosniff`, an ETag
derived from the checksum and
`Cache-Control: private, max-age=31536000, immutable` (content is immutable).

Browsers cannot attach the bearer token to an `<img src>`; the web client
fetches the blob with `fetch` and renders it through an object URL.

## Delete

```bash
curl -s -X DELETE "$B/attachments/$ATTACHMENT_ID" -H "Authorization: Bearer $TOKEN"
# {"data": {"deleted": true}}
```

Identical bytes are deduplicated, also across tenants, so the stored object is
removed only when the last attachment referencing that content-addressed key is
deleted. The same check runs after a failed upload. Uploads and removals of the
same bytes take turns (a transaction-scoped advisory lock on the key), so a
delete cannot remove bytes that a concurrent upload is about to reference.

An upload writes its bytes before it opens a database transaction, so slow
storage does not hold a database connection. The transaction then locks the
key and checks that the bytes are still there; if a removal came in between,
the upload writes them again, up to 3 times in total, and then returns `409`
(`concurrency_conflict`). Waiting for the lock and the check are limited to 5
seconds together (a lock that stays taken is a `409` too), as is the removal after a delete or a failed upload; bytes
that this leaves behind are collected by the worker.

## Storage

`STORAGE_DRIVER` selects the blob backend. Both drivers use the same
content-addressed layout `<aa>/<bb>/<sha256>` and validate keys against
`^[0-9a-f]{64}$` before any filesystem or network access, so a corrupted row
cannot traverse paths.

- `local` (default): files under `STORAGE_LOCAL_DIR` (default
  `./data/attachments`), created on startup.
- `s3`: objects in `S3_BUCKET` on `S3_ENDPOINT` using path-style requests and
  AWS Signature Version 4 (`S3_REGION`, default `us-east-1`, with
  `S3_ACCESS_KEY`/`S3_SECRET_KEY`). Works with AWS S3, MinIO, Ceph and other
  S3-compatible stores; no vendor SDK is required.

Misconfiguration fails startup with an error naming the variable, for
example `storage: S3_BUCKET is required when STORAGE_DRIVER=s3` or
`storage: unsupported STORAGE_DRIVER "ftp": use "local" or "s3"`. The server
and worker must use the same driver settings; with the local driver that
means a directory shared by both processes (the compose file mounts one
`attachments` volume into each).

### Garbage collection

Deleting a task cascades its `task_attachments` rows (`ON DELETE CASCADE`),
which can leave blobs with no metadata. The worker periodically lists the
driver and deletes every key no attachment references, skipping objects
younger than `STORAGE_GC_GRACE` (default `1h`) so an upload whose metadata
transaction has not committed yet is never collected. The listing only picks
candidates: each file is checked again and removed under the lock uploads take,
one file at a time and for at most 10 seconds. A file that is in use is skipped
until the next run, and a run that stops half way is continued by the next one.
A run ends after 3 removals in a row that timed out, so S3 storage that hangs
holds up the worker for about 30 seconds of removals. This limit does not cover
listing the storage, nor removals by the `local` driver, which cannot be
interrupted.
`STORAGE_GC_INTERVAL`
(default `6h`) sets the cadence and `STORAGE_GC_ENABLED=false` disables it.
Identical bytes are shared, so a blob is removed only when its last
reference is gone.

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
