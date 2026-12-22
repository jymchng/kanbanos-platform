package integration

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"

	appidentity "github.com/kanbanos/platform/internal/application/identity"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	didentity "github.com/kanbanos/platform/internal/domain/identity"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
)

type identityPage struct {
	Data []didentity.Identity `json:"data"`
	Meta struct {
		Limit      int     `json:"limit"`
		HasMore    bool    `json:"has_more"`
		NextCursor *string `json:"next_cursor"`
	} `json:"meta"`
}

// TestIdentityDirectorySearchPagination covers the assignee picker contract:
// q narrows the directory and cursor pages walk the whole filtered set
// without duplicates or gaps, even past the old fixed 500-row fetch.
func TestIdentityDirectorySearchPagination(t *testing.T) {
	ctx, store := requireDatabase(t)
	policy := apppolicy.NewService(postgres.NewPolicyRepo(store))
	server := httpserver.NewServer(httpserver.Config{AuthSecret: authSecret}, httpserver.ServerDeps{
		Logger:     quietLogger(),
		Store:      store,
		Identities: appidentity.NewService(postgres.NewIdentityRepo(store), policy),
	})
	handler := server.Handler()
	token := seededToken(t)

	if !scalar[bool](ctx, t, store, `SELECT EXISTS (
		SELECT 1 FROM pg_indexes
		WHERE schemaname = current_schema() AND indexname = 'identities_tenant_created_id_idx')`) {
		t.Error("identities_tenant_created_id_idx is missing; the keyset page would sort the directory")
	}

	marker := "card15-" + id.NewID()[:8]
	created := []string{id.NewID(), id.NewID(), id.NewID()}
	for n, identityID := range created {
		mustExec(ctx, t, store, `INSERT INTO identities (id, tenant_id, type, username, display_name, status, created_at, updated_at)
			VALUES ($1, $2, 'human', $3, $4, 'active', now() + ($5 * interval '1 second'), now())`,
			identityID, seedTenantID, marker+"-"+strconv.Itoa(n), "Searchable "+marker+" "+strconv.Itoa(n), n)
	}
	t.Cleanup(func() {
		for _, identityID := range created {
			_, _ = store.Exec(ctx, `DELETE FROM identities WHERE id=$1`, identityID)
		}
	})

	list := func(cursor string) identityPage {
		t.Helper()
		path := "/api/v1/identities?q=" + url.QueryEscape(marker) + "&limit=2&cursor=" + url.QueryEscape(cursor)
		rec := get(t, handler, path, token)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d: %s", path, rec.Code, rec.Body)
		}
		var page identityPage
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatalf("decode %s: %v", rec.Body, err)
		}
		for _, item := range page.Data {
			if item.TenantID != seedTenantID {
				t.Errorf("identity %s leaked from tenant %s", item.ID, item.TenantID)
			}
		}
		return page
	}

	first := list("")
	if len(first.Data) != 2 {
		t.Fatalf("first page has %d identities, want 2: %+v", len(first.Data), first.Data)
	}
	if first.Data[0].ID != created[0] || first.Data[1].ID != created[1] {
		t.Errorf("first page order = %s,%s, want %s,%s", first.Data[0].ID, first.Data[1].ID, created[0], created[1])
	}
	if !first.Meta.HasMore || first.Meta.NextCursor == nil || *first.Meta.NextCursor == "" {
		t.Fatalf("first page must advertise a next cursor: %+v", first.Meta)
	}

	second := list(*first.Meta.NextCursor)
	if len(second.Data) != 1 || second.Data[0].ID != created[2] {
		t.Fatalf("second page = %+v, want only %s", second.Data, created[2])
	}
	if second.Meta.HasMore || second.Meta.NextCursor != nil {
		t.Fatalf("last page must not advertise more: %+v", second.Meta)
	}

	// A malformed cursor is a validation error, not a silently restarted list.
	rec := get(t, handler, "/api/v1/identities?q="+url.QueryEscape(marker)+"&cursor=not-a-cursor", token)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad cursor status = %d, want 400: %s", rec.Code, rec.Body)
	}
	// A decodable cursor whose id is not a UUID must also be rejected before
	// it reaches the uuid-typed keyset query.
	notUUID := pagination.Cursor{At: time.Now().UTC(), ID: "not-a-uuid"}.Encode()
	rec = get(t, handler, "/api/v1/identities?q="+url.QueryEscape(marker)+"&cursor="+url.QueryEscape(notUUID), token)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("non-uuid cursor status = %d, want 400: %s", rec.Code, rec.Body)
	}
}
