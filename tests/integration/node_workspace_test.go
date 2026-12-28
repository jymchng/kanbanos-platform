package integration

import (
	"bytes"
	"encoding/json"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	appaudit "github.com/kanbanos/platform/internal/application/audit"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	"github.com/kanbanos/platform/internal/shared/id"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
)

// A node is created in its parent's workspace, and the parent decides who may
// do it. MCP has no tool that writes nodes.
func TestCreateNodeInItsParentsWorkspaceOverREST(t *testing.T) {
	d := newDestinations(t)
	srv := httptest.NewServer(httpserver.NewServer(httpserver.Config{AuthSecret: authSecret}, httpserver.ServerDeps{
		Logger: quietLogger(), Hierarchy: d.nodes, Audit: appaudit.NewService(postgres.NewAuditRepo(d.store), policytest.AllowAll{}),
	}).Handler())
	defer srv.Close()
	_, otherMember := viewerWith(d.ctx, t, d.store, "workspace", d.otherWorkspace)

	for _, tc := range []struct {
		name, who string
		workspace any // nil leaves the field out
		status    int
		says      string
	}{
		{"the parent's workspace", seedHumanID, seedWorkspaceID, http.StatusCreated, ""},
		{"the same id in capitals", seedHumanID, strings.ToUpper(seedWorkspaceID), http.StatusCreated, ""},
		{"no workspace", seedHumanID, nil, http.StatusCreated, ""},
		{"an empty workspace", seedHumanID, "", http.StatusCreated, ""},
		{"another workspace", seedHumanID, d.otherWorkspace, http.StatusBadRequest, "same workspace as its parent"},
		{"a member of only the named workspace", otherMember, d.otherWorkspace, http.StatusForbidden, ""},
		{"a member of only another workspace, naming none", otherMember, nil, http.StatusForbidden, ""},
	} {
		body := map[string]any{"schema_id": seedSchemaID, "node_type_key": "project", "name": "Node workspace", "parent_id": productTeamNode}
		if tc.workspace != nil {
			body["workspace_id"] = tc.workspace
		}
		token, err := authx.IssueToken([]byte(authSecret), map[string]any{
			authx.ClaimSub: tc.who, authx.ClaimTenant: seedTenantID, authx.ClaimType: "human"}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		encoded, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(d.ctx, http.MethodPost, srv.URL+"/api/v1/hierarchy-nodes", bytes.NewReader(encoded))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		var created struct {
			Data struct {
				ID          string `json:"id"`
				WorkspaceID string `json:"workspace_id"`
			} `json:"data"`
		}
		_ = json.Unmarshal(raw, &created)
		if created.Data.ID != "" {
			mustExec(d.ctx, t, d.store, `DELETE FROM hierarchy_nodes WHERE id=$1`, created.Data.ID)
		}
		if resp.StatusCode != tc.status || !strings.Contains(string(raw), tc.says) {
			t.Errorf("%s: %d %s, want %d and %q", tc.name, resp.StatusCode, raw, tc.status, tc.says)
		}
		if tc.status == http.StatusCreated && created.Data.WorkspaceID != seedWorkspaceID {
			t.Errorf("%s: created in workspace %q, want the parent's", tc.name, created.Data.WorkspaceID)
		}
	}
}

func TestMisplacedNodesQuery(t *testing.T) {
	d := newDestinations(t)
	query, err := os.ReadFile(filepath.Join("..", "..", "scripts", "misplaced-nodes.sql"))
	if err != nil {
		t.Fatal(err)
	}
	misplaced, below := id.NewID(), id.NewID()
	insert := `INSERT INTO hierarchy_nodes (id, tenant_id, workspace_id, schema_id, node_type_key, parent_id, name, path, created_by)
		VALUES ($1::uuid,$2,$3,$4,'project',$5,'Misplaced','/'||$1::text||'/','test')`
	mustExec(d.ctx, t, d.store, insert, misplaced, seedTenantID, d.otherWorkspace, seedSchemaID, productTeamNode)
	mustExec(d.ctx, t, d.store, insert, below, seedTenantID, d.otherWorkspace, seedSchemaID, misplaced)
	rows, err := d.store.Query(d.ctx, `SELECT node_id::text FROM (`+strings.TrimSuffix(strings.TrimSpace(string(query)), ";")+`) q`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var found []string
	for rows.Next() {
		var nodeID string
		if err := rows.Scan(&nodeID); err != nil {
			t.Fatal(err)
		}
		found = append(found, nodeID)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(found, []string{misplaced}) {
		t.Errorf("listed %v, want only %s", found, misplaced)
	}
}
