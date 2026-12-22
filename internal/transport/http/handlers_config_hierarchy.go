package http

import (
	"encoding/json"
	"net/http"
	"strconv"

	appconfig "github.com/kanbanos/platform/internal/application/configuration"
	apphierarchy "github.com/kanbanos/platform/internal/application/hierarchy"
	dconfig "github.com/kanbanos/platform/internal/domain/configuration"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

func appErrValidation(msg string) error {
	return apperrors.Validation("%s", msg)
}

// Configuration engine handlers (PRD 8).

func (s *Server) handleListConfigurations(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var domain *dconfig.Domain
	if v := r.URL.Query().Get("domain"); v != "" {
		d := dconfig.Domain(v)
		domain = &d
	}
	var workspaceID *string
	if v := r.URL.Query().Get("workspace_id"); v != "" {
		workspaceID = &v
	}
	page, err := s.configs.List(r.Context(), tenantID, domain, workspaceID, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleCreateConfiguration(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in appconfig.CreateDraftInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	def, err := s.configs.CreateDraft(r.Context(), tenantID, actorFrom(r), in)
	if err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), auditEventFor(tenantID, "create", "configuration", def.ID))
	writeCreated(w, def)
}

func (s *Server) handleGetConfiguration(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	def, err := s.configs.Get(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, def)
}

func (s *Server) handleUpdateDraft(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in struct {
		Document      json.RawMessage `json:"document"`
		ChangeSummary string          `json:"change_summary"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	version, err := s.configs.UpdateDraft(r.Context(), tenantID, actorFrom(r), pathValue(r, "id"), in.Document, in.ChangeSummary)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, version)
}

func (s *Server) handlePublishConfiguration(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in struct {
		ChangeSummary string `json:"change_summary"`
	}
	_ = decodeJSON(r, &in) // body optional
	version, err := s.configs.Publish(r.Context(), tenantID, actorFrom(r), pathValue(r, "id"), in.ChangeSummary)
	if err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), auditEventFor(tenantID, "publish", "configuration", pathValue(r, "id")))
	writeJSON(w, http.StatusOK, version)
}

func (s *Server) handleListConfigurationVersions(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	versions, err := s.configs.ListVersions(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, versions)
}

func (s *Server) handleGetConfigurationVersion(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	version, err := strconv.Atoi(pathValue(r, "version"))
	if err != nil {
		writeError(w, appErrValidation("version must be an integer"))
		return
	}
	v, err := s.configs.GetVersion(r.Context(), tenantID, pathValue(r, "id"), version)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleEffectiveConfiguration(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	effective, chain, err := s.configs.GetEffective(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": effective, "inheritance_chain": chain})
}

func (s *Server) handleValidateConfiguration(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	issues, err := s.configs.Validate(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"issues": issues, "valid": len(issues) == 0})
}

func (s *Server) handleDiffConfiguration(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	from, _ := strconv.Atoi(r.URL.Query().Get("from"))
	to, _ := strconv.Atoi(r.URL.Query().Get("to"))
	if from == 0 || to == 0 {
		writeError(w, appErrValidation("from and to version parameters are required"))
		return
	}
	entries, err := s.configs.CompareVersions(r.Context(), tenantID, pathValue(r, "id"), from, to)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"diff": entries})
}

func (s *Server) handleImportConfigurations(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var doc dconfig.ImportDocument
	if err := decodeJSON(r, &doc); err != nil {
		writeError(w, err)
		return
	}
	created, skipped, err := s.configs.Import(r.Context(), tenantID, actorFrom(r), &doc)
	if err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), auditEventFor(tenantID, "import", "configuration", "batch"))
	writeJSON(w, http.StatusOK, map[string]any{"created": created, "skipped": skipped})
}

func (s *Server) handleExportConfigurations(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var domains []dconfig.Domain
	for _, d := range r.URL.Query()["domain"] {
		domains = append(domains, dconfig.Domain(d))
	}
	if len(domains) == 0 {
		domains = []dconfig.Domain{
			dconfig.DomainHierarchySchema, dconfig.DomainWorkflow, dconfig.DomainTaskType,
			dconfig.DomainEntityType, dconfig.DomainBoardType,
		}
	}
	doc, err := s.configs.Export(r.Context(), tenantID, domains)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

// Hierarchy engine handlers (PRD 9).

func (s *Server) handleListNodeTypes(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	types, err := s.hierarchy.ListNodeTypes(r.Context(), tenantID, pathValue(r, "schemaID"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, types)
}

func (s *Server) handleListRelationshipRules(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	rules, err := s.hierarchy.ListRelationshipRules(r.Context(), tenantID, pathValue(r, "schemaID"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rules)
}

func (s *Server) handleSearchNodes(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	q := r.URL.Query()
	var typeKeys []string
	typeKeys = append(typeKeys, q["type"]...)
	page, err := s.hierarchy.Search(r.Context(), tenantID, q.Get("workspace_id"), q.Get("q"), typeKeys, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleCreateNode(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in apphierarchy.CreateNodeInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	node, err := s.hierarchy.CreateNode(r.Context(), tenantID, actorFrom(r), in)
	if err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), auditEventFor(tenantID, "create", "hierarchy_node", node.ID))
	writeCreated(w, node)
}

func (s *Server) handleGetNode(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	node, err := s.hierarchy.GetNode(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) handleUpdateNode(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in apphierarchy.UpdateNodeInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	node, err := s.hierarchy.UpdateNode(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) handleArchiveNode(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.hierarchy.ArchiveNode(r.Context(), tenantID, pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"archived": true})
}

func (s *Server) handleRestoreNode(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.hierarchy.RestoreNode(r.Context(), tenantID, pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"restored": true})
}

func (s *Server) handleMoveNode(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in apphierarchy.MoveInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	result, err := s.hierarchy.MoveNode(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), auditEventFor(tenantID, "move", "hierarchy_node", pathValue(r, "id")))
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleNodeChildren(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	includeArchived := r.URL.Query().Get("include_archived") == "true"
	nodes, err := s.hierarchy.ListChildren(r.Context(), tenantID, pathValue(r, "id"), includeArchived)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, nodes)
}

func (s *Server) handleNodeAncestors(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	nodes, err := s.hierarchy.Ancestors(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, nodes)
}

func (s *Server) handleNodeDescendants(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	nodes, err := s.hierarchy.Descendants(r.Context(), tenantID, pathValue(r, "id"), 1000)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, nodes)
}

func (s *Server) handleNodeRelationships(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	rels, err := s.hierarchy.ListNodeRelationships(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rels)
}

func (s *Server) handleCreateNodeRelationship(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in apphierarchy.NodeRelationshipInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	rel, err := s.hierarchy.AddNodeRelationship(r.Context(), tenantID, actorFrom(r), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, rel)
}
