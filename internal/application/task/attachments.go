package task

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
)

// MaxAttachmentBytes bounds an uploaded screenshot (10 MiB).
const MaxAttachmentBytes int64 = 10 << 20

const (
	// blobLockTimeout bounds how long slow storage can keep a database
	// connection and the lock on one stored file.
	blobLockTimeout  = 5 * time.Second
	maxStoreAttempts = 3
)

var (
	errBlobRemoved = apperrors.ConcurrencyConflict("the stored file was removed during the upload; try again")
	errBlobBusy    = apperrors.ConcurrencyConflict("the same file is being stored or removed; try again")
)

// allowedImageTypes is the magic-byte-derived MIME allowlist. Extensions and
// client-declared content types are never trusted on their own.
var allowedImageTypes = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/webp": true,
	"image/gif":  true,
}

// UploadAttachmentInput carries one image upload. Data is the decoded bytes;
// ContentType is what the client claimed and is only cross-checked.
type UploadAttachmentInput struct {
	TaskID      string
	FileName    string
	ContentType string
	Data        []byte
}

// UploadAttachment validates an image, stores its bytes content-addressed and
// records the attachment metadata. The returned Checksum is the sha256 hex
// digest and doubles as the storage key.
func (s *Service) UploadAttachment(ctx context.Context, tenantID string, in UploadAttachmentInput) (*dtask.Attachment, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if s.blobs == nil {
		return nil, apperrors.Internal("attachment storage is not configured")
	}
	if s.attachments == nil {
		return nil, apperrors.Internal("attachment repository is not configured")
	}
	t, err := s.card(ctx, tenantID, in.TaskID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionAttach, taskResource(t)); err != nil {
		return nil, err
	}
	if len(in.Data) == 0 {
		return nil, apperrors.Validation("attachment file is empty")
	}
	if int64(len(in.Data)) > MaxAttachmentBytes {
		return nil, apperrors.Validation("attachment exceeds the %d byte limit", MaxAttachmentBytes).
			WithDetail("max_bytes", MaxAttachmentBytes)
	}
	detected := normalizeMediaType(http.DetectContentType(in.Data))
	if !allowedImageTypes[detected] {
		return nil, apperrors.Validation("unsupported attachment type %q; allowed: png, jpeg, webp, gif", detected).
			WithDetail("allowed", []string{"image/png", "image/jpeg", "image/webp", "image/gif"})
	}
	declared := normalizeMediaType(in.ContentType)
	if declared != "" && declared != "application/octet-stream" && declared != detected {
		return nil, apperrors.Validation("declared content type %q does not match the file contents (%q)", declared, detected)
	}
	fileName := sanitizeFileName(in.FileName)
	if err := s.checkAttachmentLimits(ctx, tenantID, in.TaskID, int64(len(in.Data))); err != nil {
		return nil, err
	}

	sum := sha256.Sum256(in.Data)
	key := hex.EncodeToString(sum[:])
	a := &dtask.Attachment{
		ID:          id.NewID(),
		TenantID:    tenantID,
		TaskID:      in.TaskID,
		FileName:    fileName,
		ContentType: detected,
		SizeBytes:   int64(len(in.Data)),
		StorageKey:  key,
		Checksum:    key,
		UploadedBy:  idn.ID,
		CreatedAt:   clock.Now(),
	}
	record := func(ctx context.Context) error {
		if err := s.holdBlob(ctx, key); err != nil {
			return err
		}
		if err := s.repo.AddAttachment(ctx, a); err != nil {
			return err
		}
		return s.events.Publish(ctx, devent.New(tenantID, devent.TypeAttachmentCreated, "task", in.TaskID,
			string(idn.Type), idn.ID, mustJSON(map[string]any{
				"attachment_id": a.ID, "file_name": a.FileName, "content_type": a.ContentType, "size_bytes": a.SizeBytes,
			})))
	}
	// Storage can be slow, so the bytes are written before the transaction and
	// written again if a removal of the same file came in between.
	for attempt := 1; ; attempt++ {
		stored, err := s.blobs.Put(ctx, in.Data)
		if err != nil {
			return nil, apperrors.Internal("failed to store attachment: %v", err)
		}
		if stored != key {
			return nil, apperrors.Internal("attachment stored under an unexpected key")
		}
		// Metadata and the attachment.created event commit together.
		err = s.tx.InTx(ctx, record)
		if err == nil {
			return a, nil
		}
		if errors.Is(err, errBlobRemoved) && attempt < maxStoreAttempts {
			continue
		}
		// Whoever holds the lock decides about the bytes, or the worker's
		// garbage collection does later; waiting again would not help.
		if !errors.Is(err, errBlobBusy) {
			s.releaseBlob(ctx, key)
		}
		return nil, err
	}
}

// holdBlob locks stored bytes until the transaction ends, so that nothing
// removes them before the caller's row is visible. It returns errBlobRemoved
// when they are already gone, and errBlobBusy when the lock stays taken.
func (s *Service) holdBlob(ctx context.Context, key string) error {
	request := ctx
	ctx, cancel := context.WithTimeout(request, blobLockTimeout)
	defer cancel()
	if err := s.attachments.LockStorageKey(ctx, key); err != nil {
		if ctx.Err() != nil && request.Err() == nil {
			return errBlobBusy
		}
		return err
	}
	rc, err := s.blobs.Get(ctx, key)
	if errors.Is(err, fs.ErrNotExist) {
		return errBlobRemoved
	}
	if err != nil {
		return apperrors.Internal("failed to check stored attachment: %v", err)
	}
	_ = rc.Close()
	return nil
}

// GetAttachment authorizes and opens one attachment's bytes. The caller owns
// closing the returned reader.
func (s *Service) GetAttachment(ctx context.Context, tenantID, attachmentID string) (*dtask.Attachment, io.ReadCloser, error) {
	if s.attachments == nil {
		return nil, nil, apperrors.Internal("attachment repository is not configured")
	}
	a, err := s.attachments.GetAttachment(ctx, tenantID, attachmentID)
	if err != nil {
		return nil, nil, err
	}
	t, err := s.card(ctx, tenantID, a.TaskID)
	if apperrors.Is(err, apperrors.CodeNotFound) {
		err = apperrors.NotFound("attachment not found") // like a missing one
	}
	if err != nil {
		return nil, nil, err
	}
	if err := s.require(ctx, dpolicy.ActionView, taskResource(t)); err != nil {
		return nil, nil, err
	}
	if s.blobs == nil {
		return nil, nil, apperrors.Internal("attachment storage is not configured")
	}
	rc, err := s.blobs.Get(ctx, a.StorageKey)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, apperrors.NotFound("attachment content not found")
		}
		return nil, nil, apperrors.Internal("failed to read attachment: %v", err)
	}
	return a, rc, nil
}

// DeleteAttachment removes the metadata row and the stored bytes once no
// other attachment references the content-addressed key.
func (s *Service) DeleteAttachment(ctx context.Context, tenantID, attachmentID string) error {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return apperrors.Unauthorized("authentication required")
	}
	if s.attachments == nil {
		return apperrors.Internal("attachment repository is not configured")
	}
	a, err := s.attachments.GetAttachment(ctx, tenantID, attachmentID)
	if err != nil {
		return err
	}
	t, err := s.card(ctx, tenantID, a.TaskID)
	if apperrors.Is(err, apperrors.CodeNotFound) {
		err = apperrors.NotFound("attachment not found") // like a missing one
	}
	if err != nil {
		return err
	}
	if err := s.require(ctx, dpolicy.ActionDelete, taskResource(t)); err != nil {
		return err
	}
	var key string
	if err := s.tx.InTx(ctx, func(ctx context.Context) error {
		var err error
		key, err = s.attachments.DeleteAttachment(ctx, tenantID, attachmentID)
		if err != nil {
			return err
		}
		return s.events.Publish(ctx, devent.New(tenantID, devent.TypeAttachmentDeleted, "task", a.TaskID,
			string(idn.Type), idn.ID, mustJSON(map[string]any{"attachment_id": a.ID, "file_name": a.FileName})))
	}); err != nil {
		return err
	}
	s.releaseBlob(ctx, key)
	return nil
}

// releaseBlob removes stored bytes that no attachment of any tenant
// references. Call it after the metadata transaction ended. Bytes it fails to
// remove are left to the worker's garbage collection.
func (s *Service) releaseBlob(ctx context.Context, key string) {
	if s.blobs == nil || key == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, blobLockTimeout)
	defer cancel()
	_ = s.tx.InTx(ctx, func(ctx context.Context) error {
		if err := s.attachments.LockStorageKey(ctx, key); err != nil {
			return err
		}
		referenced, err := s.attachments.StorageKeyReferenced(ctx, key)
		if err != nil || referenced {
			return err
		}
		return s.blobs.Delete(ctx, key)
	})
}

// ServedAttachmentType is the content type to send for a stored one, and
// whether a browser may show it inline. Older rows can hold a type that was
// never checked; those are sent as a plain download.
func ServedAttachmentType(stored string) (contentType string, inline bool) {
	if allowedImageTypes[stored] {
		return stored, true
	}
	return "application/octet-stream", false
}

// checkAttachmentLimits enforces the configured per-task count and tenant
// byte quota before any bytes are stored. A zero limit is disabled.
func (s *Service) checkAttachmentLimits(ctx context.Context, tenantID, taskID string, add int64) error {
	limits := s.attachmentLimits
	if limits.MaxPerTask <= 0 && limits.TenantQuotaBytes <= 0 {
		return nil
	}
	if s.attachments == nil {
		return apperrors.Internal("attachment repository is not configured")
	}
	if limits.MaxPerTask > 0 {
		count, err := s.attachments.TaskAttachmentCount(ctx, tenantID, taskID)
		if err != nil {
			return err
		}
		if count >= limits.MaxPerTask {
			return apperrors.QuotaExceeded("task attachment limit reached (%d)", limits.MaxPerTask).
				WithDetail("scope", "task").
				WithDetail("limit", limits.MaxPerTask)
		}
	}
	if limits.TenantQuotaBytes > 0 && add > 0 {
		used, _, err := s.attachments.StorageUsage(ctx, tenantID)
		if err != nil {
			return err
		}
		if used+add > limits.TenantQuotaBytes {
			return apperrors.QuotaExceeded("tenant attachment storage quota exceeded").
				WithDetail("scope", "tenant").
				WithDetail("limit_bytes", limits.TenantQuotaBytes).
				WithDetail("used_bytes", used).
				WithDetail("requested_bytes", add)
		}
	}
	return nil
}

// normalizeMediaType lowercases a media type and drops parameters.
func normalizeMediaType(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if mt, _, err := mime.ParseMediaType(value); err == nil {
		return strings.ToLower(mt)
	}
	if i := strings.IndexByte(value, ';'); i >= 0 {
		value = value[:i]
	}
	return strings.ToLower(strings.TrimSpace(value))
}

// sanitizeFileName keeps a display name safe and bounded: no path segments,
// no control characters, at most 200 runes.
func sanitizeFileName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == "/" {
		name = "screenshot"
	}
	runes := []rune(name)
	if len(runes) > 200 {
		name = string(runes[:200])
	}
	return name
}
