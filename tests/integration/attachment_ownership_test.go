package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	devent "github.com/kanbanos/platform/internal/domain/event"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/infrastructure/storage"
	"github.com/kanbanos/platform/internal/shared/authx"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	"github.com/kanbanos/platform/internal/shared/id"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
)

// attachmentRig is the real service, database and local storage, with one card
// in each of two tenants.
type attachmentRig struct {
	t       *testing.T
	ctx     context.Context
	store   *postgres.Store
	blobs   *storage.Local
	url     string
	acme    attachmentUser
	other   attachmentUser
	service func(apptask.Events) *apptask.Service
}

type attachmentUser struct{ identity, tenant, task string }

func newAttachmentRig(t *testing.T) *attachmentRig {
	t.Helper()
	ctx, store := requireDatabase(t)
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, ids := fixtureBoard(t, ctx, store, 1)
	const otherTenantID = "a0000000-0000-4000-8000-000000000002"
	otherTask := id.NewID()
	mustExec(ctx, t, store, `
		INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id)
		VALUES ($1,$2,'b0000000-0000-4000-8000-000000000002',990274,'task','Other tenant card','research',1,'proposed','a1000000-0000-4000-8000-000000000011')`,
		otherTask, otherTenantID)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM tasks WHERE id=$1`, otherTask)
	})
	r := &attachmentRig{t: t, ctx: ctx, store: store, blobs: blobs,
		acme:  attachmentUser{seedAdminID, seedTenantID, ids[0]},
		other: attachmentUser{"a1000000-0000-4000-8000-000000000011", otherTenantID, otherTask},
	}
	r.service = func(events apptask.Events) *apptask.Service {
		repo := postgres.NewTaskRepo(store)
		return apptask.NewService(repo, nil, nil, apppolicy.NewService(postgres.NewPolicyRepo(store)),
			events, store, nil, apptask.WithBlobStore(blobs), apptask.WithAttachmentStore(repo))
	}
	srv := httptest.NewServer(httpserver.NewServer(httpserver.Config{AuthSecret: authSecret},
		httpserver.ServerDeps{Logger: quietLogger(), Tasks: r.service(postgres.NewOutboxPublisher(store))}).Handler())
	t.Cleanup(srv.Close)
	r.url = srv.URL + "/api/v1"
	return r
}

// in reports failures on a subtest.
func (r attachmentRig) in(t *testing.T) *attachmentRig {
	r.t = t
	return &r
}

func (r *attachmentRig) do(who attachmentUser, method, path string, body any) (int, http.Header, []byte) {
	r.t.Helper()
	token, err := authx.IssueToken([]byte(authSecret), map[string]any{
		authx.ClaimSub: who.identity, authx.ClaimTenant: who.tenant, authx.ClaimType: "human",
	}, time.Hour)
	if err != nil {
		r.t.Fatal(err)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		r.t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(r.ctx, method, r.url+path, bytes.NewReader(raw))
	if err != nil {
		r.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		r.t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, out
}

type attachmentRecord struct {
	ID       string `json:"id"`
	Checksum string `json:"checksum"`
}

func (r *attachmentRig) upload(who attachmentUser, data []byte) attachmentRecord {
	r.t.Helper()
	status, _, body := r.do(who, http.MethodPost, "/tasks/"+who.task+"/attachments", map[string]any{
		"file_name": "shot.png", "data_base64": base64.StdEncoding.EncodeToString(data),
	})
	var out struct{ Data attachmentRecord }
	if err := json.Unmarshal(body, &out); err != nil || status != http.StatusCreated {
		r.t.Fatalf("upload: status %d, %s", status, body)
	}
	return out.Data
}

func (r *attachmentRig) wantContent(who attachmentUser, attachmentID string, want []byte) {
	r.t.Helper()
	status, _, body := r.do(who, http.MethodGet, "/attachments/"+attachmentID+"/content", nil)
	if status != http.StatusOK || !bytes.Equal(body, want) {
		r.t.Fatalf("download: status %d, %d bytes; want 200 with the %d uploaded bytes", status, len(body), len(want))
	}
}

// uniquePNG returns PNG-typed bytes no other test stores.
func uniquePNG() []byte { return []byte("\x89PNG\r\n\x1a\n" + id.NewID()) }

// A card only gets a file from bytes in the request, never from a reference to
// something already stored.
func TestAttachmentNeedsItsOwnBytes(t *testing.T) {
	r := newAttachmentRig(t)
	data := uniquePNG()
	stored := r.upload(r.acme, data)

	status, _, body := r.do(r.other, http.MethodPost, "/tasks/"+r.other.task+"/attachments", map[string]any{
		"file_name": "shot.png", "content_type": "image/png", "size_bytes": len(data), "storage_key": stored.Checksum,
	})
	if status != http.StatusBadRequest {
		t.Errorf("register a stored file: status %d, want 400", status)
	}
	var created struct{ Data attachmentRecord }
	if json.Unmarshal(body, &created) == nil && created.Data.ID != "" {
		if _, _, got := r.do(r.other, http.MethodGet, "/attachments/"+created.Data.ID+"/content", nil); bytes.Equal(got, data) {
			t.Error("the other tenant read the file")
		}
	}
	if n := scalar[int64](r.ctx, t, r.store, `SELECT count(*) FROM task_attachments WHERE task_id=$1`, r.other.task); n != 0 {
		t.Errorf("the other tenant's card has %d attachments, want 0", n)
	}
	r.wantContent(r.acme, stored.ID, data)
}

// Rows from before uploads were the only way in may hold any content type.
func TestAttachmentServedContentType(t *testing.T) {
	r := newAttachmentRig(t)
	data := uniquePNG()
	for _, tc := range []struct{ stored, served, disposition string }{
		{"image/png", "image/png", "inline; filename=shot.png"},
		{"text/html", "application/octet-stream", "attachment; filename=shot.png"},
		{"image/svg+xml", "application/octet-stream", "attachment; filename=shot.png"},
		{"", "application/octet-stream", "attachment; filename=shot.png"},
	} {
		t.Run(tc.stored, func(t *testing.T) {
			r := r.in(t)
			att := r.upload(r.acme, data)
			mustExec(r.ctx, t, r.store, `UPDATE task_attachments SET content_type=$2 WHERE id=$1`, att.ID, tc.stored)
			status, h, body := r.do(r.acme, http.MethodGet, "/attachments/"+att.ID+"/content", nil)
			if status != http.StatusOK || !bytes.Equal(body, data) {
				t.Fatalf("download: status %d, %d bytes", status, len(body))
			}
			if got := h.Get("Content-Type"); got != tc.served {
				t.Errorf("Content-Type = %q, want %q", got, tc.served)
			}
			if got := h.Get("Content-Disposition"); got != tc.disposition {
				t.Errorf("Content-Disposition = %q, want %q", got, tc.disposition)
			}
			if got := h.Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
			}
		})
	}
}

// Identical bytes are stored once for all tenants, so each way of dropping one
// reference must leave the others readable.
func TestAttachmentSharedBytesSurvive(t *testing.T) {
	r := newAttachmentRig(t)
	stored := func(key string) bool {
		rc, err := r.blobs.Get(r.ctx, key)
		if err != nil {
			return false
		}
		_ = rc.Close()
		return true
	}

	t.Run("another tenant deletes its copy", func(t *testing.T) {
		r := r.in(t)
		data := uniquePNG()
		mine, theirs := r.upload(r.acme, data), r.upload(r.other, data)
		if status, _, body := r.do(r.other, http.MethodDelete, "/attachments/"+theirs.ID, nil); status != http.StatusOK {
			t.Fatalf("delete: status %d, %s", status, body)
		}
		r.wantContent(r.acme, mine.ID, data)
		if status, _, body := r.do(r.acme, http.MethodDelete, "/attachments/"+mine.ID, nil); status != http.StatusOK {
			t.Fatalf("delete: status %d, %s", status, body)
		}
		if stored(mine.Checksum) {
			t.Error("bytes kept after the last reference was deleted")
		}
	})

	otherCtx := appctx.WithIdentity(r.ctx, appctx.IdentityContext{
		ID: r.other.identity, TenantID: r.other.tenant, Type: appctx.ActorHuman,
	})
	t.Run("another tenant's upload fails", func(t *testing.T) {
		r := r.in(t)
		data := uniquePNG()
		failing := r.service(failingPublisher{})
		input := apptask.UploadAttachmentInput{TaskID: r.other.task, FileName: "shot.png", Data: data}
		mine := r.upload(r.acme, data)
		if _, err := failing.UploadAttachment(otherCtx, r.other.tenant, input); err == nil {
			t.Fatal("upload succeeded without its event")
		}
		r.wantContent(r.acme, mine.ID, data)

		input.Data = uniquePNG()
		if _, err := failing.UploadAttachment(otherCtx, r.other.tenant, input); err == nil {
			t.Fatal("upload succeeded without its event")
		}
		sum := sha256.Sum256(input.Data)
		if stored(hex.EncodeToString(sum[:])) {
			t.Error("a failed upload left unreferenced bytes")
		}
	})

	t.Run("the last copy is deleted during an upload", func(t *testing.T) {
		r := r.in(t)
		data := uniquePNG()
		mine := r.upload(r.acme, data)
		paused := pausingPublisher{next: postgres.NewOutboxPublisher(r.store), reached: make(chan struct{}), resume: make(chan struct{})}
		type result struct {
			id  string
			err error
		}
		uploaded := make(chan result, 1)
		go func() {
			att, err := r.service(paused).UploadAttachment(otherCtx, r.other.tenant,
				apptask.UploadAttachmentInput{TaskID: r.other.task, FileName: "shot.png", Data: data})
			if err != nil {
				uploaded <- result{err: err}
				return
			}
			uploaded <- result{id: att.ID}
		}()
		select {
		case <-paused.reached:
		case res := <-uploaded:
			t.Fatalf("upload ended early: %v", res.err)
		}
		acmeCtx := appctx.WithIdentity(r.ctx, appctx.IdentityContext{
			ID: r.acme.identity, TenantID: r.acme.tenant, Type: appctx.ActorHuman,
		})
		deleted := make(chan error, 1)
		go func() {
			deleted <- r.service(postgres.NewOutboxPublisher(r.store)).DeleteAttachment(acmeCtx, r.acme.tenant, mine.ID)
		}()
		// The delete either finishes now or waits for the upload.
		var deleteErr error
		finished := false
		select {
		case deleteErr = <-deleted:
			finished = true
		case <-time.After(500 * time.Millisecond):
		}
		close(paused.resume)
		res := <-uploaded
		if !finished {
			deleteErr = <-deleted
		}
		if res.err != nil || deleteErr != nil {
			t.Fatalf("upload: %v; delete: %v", res.err, deleteErr)
		}
		r.wantContent(r.other, res.id, data)
	})
}

// pausingPublisher stops inside the caller's transaction until resumed.
type pausingPublisher struct {
	next            apptask.Events
	reached, resume chan struct{}
}

func (p pausingPublisher) Publish(ctx context.Context, e devent.Event) error {
	close(p.reached)
	<-p.resume
	return p.next.Publish(ctx, e)
}
