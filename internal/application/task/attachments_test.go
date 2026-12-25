package task_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"testing"

	apptask "github.com/kanbanos/platform/internal/application/task"
	devent "github.com/kanbanos/platform/internal/domain/event"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// fakeBlobs is an in-memory BlobStore keyed like the local driver.
type fakeBlobs struct {
	objects map[string][]byte
	deleted []string
}

func (f *fakeBlobs) Put(_ context.Context, data []byte) (string, error) {
	sum := sha256.Sum256(data)
	key := hex.EncodeToString(sum[:])
	f.objects[key] = append([]byte(nil), data...)
	return key, nil
}

func (f *fakeBlobs) Get(_ context.Context, key string) (io.ReadCloser, error) {
	data, ok := f.objects[key]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (f *fakeBlobs) Delete(_ context.Context, key string) error {
	delete(f.objects, key)
	f.deleted = append(f.deleted, key)
	return nil
}

var (
	pngBytes  = []byte("\x89PNG\r\n\x1a\n")
	jpegBytes = []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01")
	gifBytes  = []byte("GIF89a\x01\x00\x01\x00")
	webpBytes = []byte("RIFF\x1a\x00\x00\x00WEBPVP8 ")
)

func TestUploadAttachmentStoresContentAddressedImage(t *testing.T) {
	f := newTaskFixture()
	seedTask(f)
	ctx := identityCtx()

	att, err := f.svc.UploadAttachment(ctx, "t1", apptask.UploadAttachmentInput{
		TaskID: "task-1", FileName: "../../shot 1.png", ContentType: "image/png", Data: pngBytes,
	})
	if err != nil {
		t.Fatalf("UploadAttachment: %v", err)
	}
	sum := sha256.Sum256(pngBytes)
	wantKey := hex.EncodeToString(sum[:])
	if att.Checksum != wantKey || att.StorageKey != wantKey {
		t.Fatalf("checksum/key = %q/%q, want %q", att.Checksum, att.StorageKey, wantKey)
	}
	if att.ContentType != "image/png" || att.SizeBytes != int64(len(pngBytes)) {
		t.Fatalf("metadata = %s %d", att.ContentType, att.SizeBytes)
	}
	if att.FileName != "shot 1.png" {
		t.Errorf("filename = %q, want path stripped", att.FileName)
	}
	if att.UploadedBy != "u1" || att.TenantID != "t1" || att.TaskID != "task-1" {
		t.Errorf("ownership metadata = %+v", att)
	}
	if _, ok := f.blobs.objects[wantKey]; !ok {
		t.Errorf("bytes not stored under %s", wantKey)
	}
	if len(f.events.published) != 1 || f.events.published[0].Type != devent.TypeAttachmentCreated {
		t.Fatalf("events = %+v", f.events.published)
	}
}

func TestUploadAttachmentAcceptsEveryAllowedType(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want string
	}{
		{"png", pngBytes, "image/png"},
		{"jpeg", jpegBytes, "image/jpeg"},
		{"gif", gifBytes, "image/gif"},
		{"webp", webpBytes, "image/webp"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newTaskFixture()
			seedTask(f)
			att, err := f.svc.UploadAttachment(identityCtx(), "t1", apptask.UploadAttachmentInput{
				TaskID: "task-1", FileName: "shot." + tc.name, ContentType: "application/octet-stream", Data: tc.data,
			})
			if err != nil {
				t.Fatalf("UploadAttachment: %v", err)
			}
			if att.ContentType != tc.want {
				t.Errorf("content type = %q, want %q", att.ContentType, tc.want)
			}
		})
	}
}

func TestUploadAttachmentValidatesMagicBytesNotDeclaredMIME(t *testing.T) {
	f := newTaskFixture()
	seedTask(f)

	_, err := f.svc.UploadAttachment(identityCtx(), "t1", apptask.UploadAttachmentInput{
		TaskID: "task-1", FileName: "fake.png", ContentType: "image/png", Data: []byte("plain text, not an image"),
	})
	if !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("err = %v, want validation", err)
	}
	if len(f.blobs.objects) != 0 {
		t.Errorf("bytes must not be stored for a rejected upload")
	}
}

func TestUploadAttachmentRejectsDeclaredMismatch(t *testing.T) {
	f := newTaskFixture()
	seedTask(f)

	_, err := f.svc.UploadAttachment(identityCtx(), "t1", apptask.UploadAttachmentInput{
		TaskID: "task-1", FileName: "shot.png", ContentType: "image/png", Data: jpegBytes,
	})
	if !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("err = %v, want validation", err)
	}
}

func TestUploadAttachmentRejectsOversizeAndEmpty(t *testing.T) {
	f := newTaskFixture()
	seedTask(f)

	_, err := f.svc.UploadAttachment(identityCtx(), "t1", apptask.UploadAttachmentInput{
		TaskID: "task-1", FileName: "big.png", Data: make([]byte, int(apptask.MaxAttachmentBytes)+1),
	})
	if !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("oversize err = %v, want validation", err)
	}
	_, err = f.svc.UploadAttachment(identityCtx(), "t1", apptask.UploadAttachmentInput{TaskID: "task-1", FileName: "empty.png"})
	if !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("empty err = %v, want validation", err)
	}
}

func TestGetAttachmentIsTenantScoped(t *testing.T) {
	f := newTaskFixture()
	seedTask(f)
	att, err := f.svc.UploadAttachment(identityCtx(), "t1", apptask.UploadAttachmentInput{
		TaskID: "task-1", FileName: "shot.png", Data: pngBytes,
	})
	if err != nil {
		t.Fatalf("UploadAttachment: %v", err)
	}

	got, content, err := f.svc.GetAttachment(identityCtx(), "t1", att.ID)
	if err != nil {
		t.Fatalf("GetAttachment: %v", err)
	}
	body, _ := io.ReadAll(content)
	_ = content.Close()
	if got.ID != att.ID || !bytes.Equal(body, pngBytes) {
		t.Fatalf("content mismatch: %q", body)
	}

	if _, _, err := f.svc.GetAttachment(identityCtx(), "t2", att.ID); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Fatalf("cross-tenant err = %v, want not_found", err)
	}
}

func TestDeleteAttachmentKeepsSharedBlobUntilLastReference(t *testing.T) {
	f := newTaskFixture()
	seedTask(f)
	ctx := identityCtx()

	first, err := f.svc.UploadAttachment(ctx, "t1", apptask.UploadAttachmentInput{TaskID: "task-1", FileName: "a.png", Data: pngBytes})
	if err != nil {
		t.Fatalf("first upload: %v", err)
	}
	second, err := f.svc.UploadAttachment(ctx, "t1", apptask.UploadAttachmentInput{TaskID: "task-1", FileName: "b.png", Data: pngBytes})
	if err != nil {
		t.Fatalf("second upload: %v", err)
	}
	if first.StorageKey != second.StorageKey {
		t.Fatalf("identical bytes must deduplicate: %q vs %q", first.StorageKey, second.StorageKey)
	}

	if err := f.svc.DeleteAttachment(ctx, "t1", first.ID); err != nil {
		t.Fatalf("delete first: %v", err)
	}
	if _, ok := f.blobs.objects[first.StorageKey]; !ok {
		t.Fatalf("blob deleted while still referenced")
	}
	if err := f.svc.DeleteAttachment(ctx, "t1", second.ID); err != nil {
		t.Fatalf("delete second: %v", err)
	}
	if _, ok := f.blobs.objects[first.StorageKey]; ok {
		t.Fatalf("blob kept after last reference was deleted")
	}
}

func TestUploadAttachmentEnforcesTenantQuota(t *testing.T) {
	f := newTaskFixture(apptask.WithAttachmentLimits(apptask.AttachmentLimits{
		TenantQuotaBytes: int64(len(pngBytes)),
	}))
	seedTask(f)
	ctx := identityCtx()

	if _, err := f.svc.UploadAttachment(ctx, "t1", apptask.UploadAttachmentInput{TaskID: "task-1", FileName: "a.png", Data: pngBytes}); err != nil {
		t.Fatalf("first upload: %v", err)
	}
	_, err := f.svc.UploadAttachment(ctx, "t1", apptask.UploadAttachmentInput{TaskID: "task-1", FileName: "b.png", Data: pngBytes})
	if !apperrors.Is(err, apperrors.CodeQuotaExceeded) {
		t.Fatalf("second upload err = %v, want quota_exceeded", err)
	}
	if len(f.blobs.objects) != 1 {
		t.Errorf("rejected upload must not store bytes, objects = %d", len(f.blobs.objects))
	}
}

func TestUploadAttachmentEnforcesPerTaskCap(t *testing.T) {
	f := newTaskFixture(apptask.WithAttachmentLimits(apptask.AttachmentLimits{MaxPerTask: 1}))
	seedTask(f)
	ctx := identityCtx()

	if _, err := f.svc.UploadAttachment(ctx, "t1", apptask.UploadAttachmentInput{TaskID: "task-1", FileName: "a.png", Data: pngBytes}); err != nil {
		t.Fatalf("first upload: %v", err)
	}
	_, err := f.svc.UploadAttachment(ctx, "t1", apptask.UploadAttachmentInput{TaskID: "task-1", FileName: "b.png", Data: jpegBytes})
	if !apperrors.Is(err, apperrors.CodeQuotaExceeded) {
		t.Fatalf("second upload err = %v, want quota_exceeded", err)
	}
}

// vanishingBlobs loses every object before the upload can lock it.
type vanishingBlobs struct {
	fakeBlobs
	puts int
}

func (v *vanishingBlobs) Put(ctx context.Context, data []byte) (string, error) {
	v.puts++
	key, err := v.fakeBlobs.Put(ctx, data)
	delete(v.objects, key)
	return key, err
}

func TestUploadAttachmentGivesUpWhenBytesKeepVanishing(t *testing.T) {
	f := newTaskFixture()
	seedTask(f)
	blobs := &vanishingBlobs{fakeBlobs: fakeBlobs{objects: map[string][]byte{}}}
	svc := apptask.NewService(f.repo, f.wf, f.types, f.enforcer, f.events, f.tx, nil,
		apptask.WithBlobStore(blobs), apptask.WithAttachmentStore(f.repo))
	_, err := svc.UploadAttachment(identityCtx(), "t1", apptask.UploadAttachmentInput{TaskID: "task-1", FileName: "a.png", Data: pngBytes})
	if !apperrors.Is(err, apperrors.CodeConcurrencyConflict) {
		t.Fatalf("err = %v, want concurrency_conflict", err)
	}
	if blobs.puts != 3 || len(f.repo.attachments) != 0 {
		t.Errorf("puts = %d, attachments = %d; want 3 and 0", blobs.puts, len(f.repo.attachments))
	}
}

func TestListAttachmentsRequiresViewPermission(t *testing.T) {
	f := newTaskFixture()
	seedTask(f)
	svc := apptask.NewService(f.repo, f.wf, f.types, &denyEnforcer{}, f.events, f.tx, nil,
		apptask.WithBlobStore(f.blobs), apptask.WithAttachmentStore(f.repo))
	if _, err := svc.ListAttachments(identityCtx(), "t1", "task-1"); !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Fatalf("ListAttachments err = %v, want forbidden", err)
	}
}

func TestListAttachmentsReturnsMetadata(t *testing.T) {
	f := newTaskFixture()
	seedTask(f)
	att, err := f.svc.UploadAttachment(identityCtx(), "t1", apptask.UploadAttachmentInput{TaskID: "task-1", FileName: "a.png", Data: pngBytes})
	if err != nil {
		t.Fatalf("UploadAttachment: %v", err)
	}
	list, err := f.svc.ListAttachments(identityCtx(), "t1", "task-1")
	if err != nil {
		t.Fatalf("ListAttachments: %v", err)
	}
	if len(list) != 1 || list[0].ID != att.ID || list[0].Checksum != att.Checksum {
		t.Fatalf("list = %+v, want the uploaded attachment", list)
	}
}
