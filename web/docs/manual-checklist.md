# Manual web checklist -- screenshot attachments

Run against a migrated backend with `STORAGE_LOCAL_DIR` writable and the web
app pointed at it (`npm run dev` in `web/`, proxy to `:8080`).

Setup: log in as a user who can attach to a task (`alice` /
`password123` in the demo seed) and open a task drawer.

## Upload

- [ ] Click **Choose image**, pick a PNG -> progress bar runs, thumbnail
      appears, file input can be used again for the same file.
- [ ] Drag a JPEG from the desktop onto the dashed dropzone -> border
      highlights while dragging and the upload starts on drop.
- [ ] Paste a screenshot from the clipboard into the comment textarea
      (`Ctrl+V`) -> upload starts and, when it finishes, a
      `![name](.../attachments/<id>/content)` markdown line is appended to
      the draft.
- [ ] Paste a screenshot while the drawer (not the textarea) is focused:
      use the dropzone/file picker fallback; no duplicate uploads occur.
- [ ] Upload a WebP and a GIF -> both accepted.
- [ ] Try a `.txt` / PDF -> client-side error "Only PNG, JPEG, WebP or GIF".
- [ ] Try an image over 10 MiB -> client-side size error.
- [ ] Rename a PNG to `.txt` (or fake a text file as `image/png`) and upload
      through `curl` -> server rejects it with `validation_failed` (magic
      bytes, not the declared MIME).

## Gallery

- [ ] Thumbnails render (authenticated blob fetch, not a broken image).
- [ ] Click a thumbnail -> lightbox opens with the full image, content type,
      size and checksum prefix.
- [ ] **MD** / **Copy markdown** -> clipboard contains
      `![file](http://.../api/v1/attachments/<id>/content)` and a
      "Markdown link copied." hint appears.
- [ ] **×** / **Delete** -> confirmation, then the thumbnail disappears;
      deleting the last copy of identical bytes removes the stored file
      from `STORAGE_LOCAL_DIR`.
- [ ] Escape / backdrop closes the lightbox.

## Thread & details

- [ ] The "Screenshots & attachments" section lives in the drawer details
      and survives closing/reopening the drawer (server-backed).
- [ ] Comment thread still renders around the composer; posting a comment
      with an attachment link works.
- [ ] A second browser logged in as another tenant cannot fetch the
      attachment URL (403/404) and does not see the thumbnail.

## Regression

- [ ] Uploading a 10 MiB image succeeds; 10 MiB + 1 byte fails with the
      server's limit message.
- [ ] Deleting a task cascades its attachment rows (blob cleanup is
      best-effort; document leftovers).
- [ ] `npm run build` passes with no TypeScript errors.
