package board

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	dboard "github.com/kanbanos/platform/internal/domain/board"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/validate"
)

// Export returns a portable document for one board and the caller's saved
// views on it. Ids, tenant/owner fields, timestamps and secret-looking config
// values are deliberately omitted.
func (s *Service) Export(ctx context.Context, tenantID, ownerID, boardID string) (*dboard.TransferDocument, error) {
	b, err := s.repo.GetDefinition(ctx, tenantID, boardID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionView, boardResource(tenantID, b.ID, b.WorkspaceID)); err != nil {
		return nil, err
	}
	views, err := s.repo.ListViews(ctx, tenantID, ownerID, &b.ID)
	if err != nil {
		return nil, err
	}
	doc := &dboard.TransferDocument{
		Format:        dboard.TransferFormat,
		FormatVersion: dboard.CurrentTransferVersion,
		ExportedAt:    clock.Now().UTC(),
		Board: dboard.BoardExport{
			Key: b.Key, Name: b.Name, Description: b.Description, Icon: b.Icon, Color: b.Color,
			TypeKey: b.TypeKey, WorkflowKey: b.WorkflowKey, TaskTypes: b.TaskTypes, OwnerNodeID: b.OwnerNodeID,
			Columns: b.Columns, Swimlanes: b.Swimlanes, Filters: sanitizeTransferJSON(b.Filters),
			WIP: b.WIP, DefaultView: b.DefaultView, AllowedViews: b.AllowedViews, CardFields: b.CardFields,
		},
		SavedViews: []dboard.SavedViewExport{},
	}
	for _, v := range views {
		if v.OwnerID != ownerID {
			continue
		}
		doc.SavedViews = append(doc.SavedViews, dboard.SavedViewExport{
			Name: v.Name, ViewType: v.ViewType, Config: sanitizeTransferJSON(v.Config),
			Sharing: v.Sharing, SharedWith: v.SharedWith,
		})
	}
	return doc, nil
}

// ImportInput is one validated import request.
type ImportInput struct {
	WorkspaceID string                  `json:"workspace_id"`
	Conflict    string                  `json:"conflict"` // rename | replace | skip
	DryRun      bool                    `json:"dry_run"`
	Document    dboard.TransferDocument `json:"document"`
}

// Import validates a transfer document and plans (dry run) or applies it.
// Nothing is written until the board and every saved view have been
// validated, and a conflict never silently overwrites data.
func (s *Service) Import(ctx context.Context, tenantID, ownerID string, in ImportInput) (*dboard.TransferResult, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if err := validate.RequiredString("workspace_id", in.WorkspaceID, 64); err != nil {
		return nil, err
	}
	conflict := in.Conflict
	if conflict == "" {
		conflict = dboard.ConflictRename
	}
	switch conflict {
	case dboard.ConflictRename, dboard.ConflictReplace, dboard.ConflictSkip:
	default:
		return nil, apperrors.Validation("conflict must be rename, replace or skip")
	}
	version := dboard.CheckTransferVersion(in.Document)
	if version.Status == dboard.TransferVersionIncompatible {
		return nil, apperrors.Validation("%s", strings.Join(version.Warnings, "; "))
	}
	if !version.Compatible {
		if !in.DryRun {
			// A preview shows the warning; an actual import refuses to guess
			// at fields a newer format may have added.
			return nil, apperrors.Validation("%s", strings.Join(version.Warnings, "; "))
		}
		return &dboard.TransferResult{
			DryRun: true, Version: version, Actions: []dboard.TransferAction{},
		}, nil
	}
	// Older documents are upgraded in memory; their content is still
	// validated below before anything is written.
	in.Document = dboard.UpgradeTransferDocument(in.Document)
	exported, err := s.validateBoardExport(ctx, tenantID, in.Document.Board)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionConfigure, boardResource(tenantID, "", in.WorkspaceID)); err != nil {
		return nil, err
	}

	existing, err := s.repo.GetDefinitionByKey(ctx, tenantID, in.WorkspaceID, exported.Key)
	if err != nil && !apperrors.Is(err, apperrors.CodeNotFound) {
		return nil, err
	}
	if existing != nil {
		if err := s.require(ctx, dpolicy.ActionConfigure, boardResource(tenantID, existing.ID, existing.WorkspaceID)); err != nil {
			return nil, err
		}
	}

	result := &dboard.TransferResult{DryRun: in.DryRun, Version: version, Actions: []dboard.TransferAction{}}
	boardAction := dboard.TransferAction{
		Item: dboard.TransferItemBoard, Name: exported.Key, Target: exported.Key, Action: dboard.TransferActionCreate,
	}
	var targetBoard *dboard.BoardDefinition
	if existing != nil {
		boardAction.Conflict = true
		switch conflict {
		case dboard.ConflictRename:
			key, err := s.uniqueBoardKey(ctx, tenantID, in.WorkspaceID, exported.Key)
			if err != nil {
				return nil, err
			}
			boardAction.Action, boardAction.Target = dboard.TransferActionRename, key
		case dboard.ConflictReplace:
			boardAction.Action, boardAction.Target = dboard.TransferActionReplace, existing.Key
			targetBoard = existing
		case dboard.ConflictSkip:
			boardAction.Action, boardAction.Target = dboard.TransferActionSkip, ""
			boardAction.Reason = "a board with this key already exists"
		}
	}

	if boardAction.Action != dboard.TransferActionSkip {
		exported.OwnerNodeID, boardAction.Reason, err = s.importedOwner(ctx, tenantID, in.WorkspaceID, targetBoard, exported.OwnerNodeID)
		if err != nil {
			return nil, err
		}
	}

	// Plan saved views. A replaced board reuses its existing view namespace;
	// created/renamed boards start empty.
	existingViews := map[string]*dboard.SavedView{}
	if targetBoard != nil {
		views, err := s.repo.ListViews(ctx, tenantID, ownerID, &targetBoard.ID)
		if err != nil {
			return nil, err
		}
		for i := range views {
			if views[i].OwnerID == ownerID {
				existingViews[views[i].Name] = &views[i]
			}
		}
	}
	viewActions := make([]dboard.TransferAction, 0, len(in.Document.SavedViews))
	viewExports := make([]dboard.SavedViewExport, 0, len(in.Document.SavedViews))
	takenViewNames := map[string]bool{}
	for name := range existingViews {
		takenViewNames[name] = true
	}
	for _, view := range in.Document.SavedViews {
		clean, err := s.validateSavedViewExport(view)
		if err != nil {
			return nil, err
		}
		viewExports = append(viewExports, clean)
		action := dboard.TransferAction{
			Item: dboard.TransferItemView, Name: clean.Name, Target: clean.Name, Action: dboard.TransferActionCreate,
		}
		if boardAction.Action == dboard.TransferActionSkip {
			action.Action, action.Target = dboard.TransferActionSkip, ""
			action.Reason = "the board was skipped"
		} else if current := existingViews[clean.Name]; current != nil {
			action.Conflict = true
			switch conflict {
			case dboard.ConflictRename:
				action.Action, action.Target = dboard.TransferActionRename, uniqueViewName(clean.Name, takenViewNames)
			case dboard.ConflictReplace:
				action.Action, action.Target = dboard.TransferActionReplace, current.Name
			case dboard.ConflictSkip:
				action.Action, action.Target = dboard.TransferActionSkip, ""
				action.Reason = "a saved view with this name already exists"
			}
		}
		if action.Target != "" {
			takenViewNames[action.Target] = true
		}
		viewActions = append(viewActions, action)
	}

	result.Actions = append(result.Actions, boardAction)
	result.Actions = append(result.Actions, viewActions...)
	countActions(result)
	if in.DryRun {
		return result, nil
	}

	// Apply the board first, then the views against its final id.
	var board *dboard.BoardDefinition
	switch boardAction.Action {
	case dboard.TransferActionCreate, dboard.TransferActionRename:
		board = newBoardFromExport(idn.TenantID, in.WorkspaceID, idn.ID, boardAction.Target, exported)
		if err := s.repo.CreateDefinition(ctx, board); err != nil {
			return nil, err
		}
	case dboard.TransferActionReplace:
		board = applyExportToBoard(existing, exported)
		if err := s.repo.UpdateDefinition(ctx, board); err != nil {
			return nil, err
		}
	default:
		return result, nil
	}
	result.BoardID = board.ID

	for i, action := range viewActions {
		exportedView := viewExports[i]
		switch action.Action {
		case dboard.TransferActionCreate, dboard.TransferActionRename:
			v := &dboard.SavedView{
				ID: id.NewID(), TenantID: tenantID, BoardID: &board.ID, OwnerID: ownerID,
				Name: action.Target, ViewType: orViewType(exportedView.ViewType), Config: exportedView.Config,
				Sharing: orDefaultStr(exportedView.Sharing, "private"), SharedWith: exportedView.SharedWith,
				CreatedAt: clock.Now(), UpdatedAt: clock.Now(),
			}
			if err := s.repo.CreateView(ctx, v); err != nil {
				return nil, err
			}
		case dboard.TransferActionReplace:
			current := existingViews[exportedView.Name]
			current.ViewType = orViewType(exportedView.ViewType)
			current.Config = exportedView.Config
			current.Sharing = orDefaultStr(exportedView.Sharing, "private")
			current.SharedWith = exportedView.SharedWith
			current.UpdatedAt = clock.Now()
			if err := s.repo.UpdateView(ctx, current); err != nil {
				return nil, err
			}
		}
	}
	return result, nil
}

// importedOwner decides the owner node of an imported board. Documents travel
// between workspaces and installations, so an owner this workspace does not have
// is left out, with a note; a replaced board then keeps the one it has.
func (s *Service) importedOwner(ctx context.Context, tenantID, workspaceID string, replaced *dboard.BoardDefinition, owner *string) (*string, string, error) {
	var current *string
	if replaced != nil {
		current = replaced.OwnerNodeID
	}
	if owner == nil || current != nil && *current == *owner {
		return owner, "", nil
	}
	nodeWorkspace, err := s.repo.NodeWorkspace(ctx, tenantID, *owner)
	if err != nil && !apperrors.Is(err, apperrors.CodeNotFound) {
		return nil, "", err
	}
	if err != nil || nodeWorkspace != workspaceID {
		return current, "the owner node is not in this workspace and was left out", nil
	}
	return owner, "", s.requireOwnerNode(ctx, tenantID, workspaceID, *owner)
}

func (s *Service) validateBoardExport(ctx context.Context, tenantID string, in dboard.BoardExport) (dboard.BoardExport, error) {
	if err := validate.StableKey("board.key", in.Key); err != nil {
		return in, err
	}
	if err := validate.RequiredString("board.name", in.Name, 120); err != nil {
		return in, err
	}
	if strings.TrimSpace(in.WorkflowKey) == "" {
		return in, apperrors.Validation("board.workflow_key is required")
	}
	wf, err := s.workflows.GetPublished(ctx, tenantID, in.WorkflowKey)
	if err != nil {
		return in, apperrors.ConfigurationInvalid("workflow %q is not published", in.WorkflowKey)
	}
	if err := validateColumns(wf, in.Columns); err != nil {
		return in, err
	}
	if in.DefaultView == "" {
		in.DefaultView = dboard.ViewKanban
	}
	if len(in.AllowedViews) == 0 {
		in.AllowedViews = []dboard.ViewType{dboard.ViewKanban, dboard.ViewTable, dboard.ViewList}
	}
	if err := validateViews(in.DefaultView, in.AllowedViews); err != nil {
		return in, err
	}
	if in.WIP.Behavior == "" {
		in.WIP.Behavior = "warn"
	}
	if in.Swimlanes.Mode == "" {
		in.Swimlanes.Mode = "none"
	}
	if in.TypeKey == "" {
		in.TypeKey = "kanban"
	}
	if len(in.Filters) > 0 && !json.Valid(in.Filters) {
		return in, apperrors.Validation("board.filters is not valid JSON")
	}
	in.Filters = sanitizeTransferJSON(in.Filters)
	return in, nil
}

func (s *Service) validateSavedViewExport(in dboard.SavedViewExport) (dboard.SavedViewExport, error) {
	if err := validate.RequiredString("saved_views[].name", in.Name, 120); err != nil {
		return in, err
	}
	if in.ViewType != "" && !knownViewType(in.ViewType) {
		return in, apperrors.Validation("saved view %q has unsupported view_type %q", in.Name, in.ViewType)
	}
	switch in.Sharing {
	case "", "private", "users", "team", "workspace", "tenant":
	default:
		return in, apperrors.Validation("saved view %q has invalid sharing %q", in.Name, in.Sharing)
	}
	if len(in.Config) > 0 {
		if !json.Valid(in.Config) {
			return in, apperrors.Validation("saved view %q config is not valid JSON", in.Name)
		}
		var object map[string]any
		if err := json.Unmarshal(in.Config, &object); err != nil {
			return in, apperrors.Validation("saved view %q config must be a JSON object", in.Name)
		}
	}
	in.Config = sanitizeTransferJSON(in.Config)
	return in, nil
}

func knownViewType(v dboard.ViewType) bool {
	switch v {
	case dboard.ViewKanban, dboard.ViewTable, dboard.ViewList, dboard.ViewCalendar:
		return true
	default:
		return false
	}
}

func (s *Service) uniqueBoardKey(ctx context.Context, tenantID, workspaceID, base string) (string, error) {
	for i := 1; i <= 100; i++ {
		candidate := fmt.Sprintf("%s-import-%d", base, i)
		if _, err := s.repo.GetDefinitionByKey(ctx, tenantID, workspaceID, candidate); apperrors.Is(err, apperrors.CodeNotFound) {
			return candidate, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", apperrors.Conflict("could not find a free board key for %q", base)
}

func uniqueViewName(base string, taken map[string]bool) string {
	for i := 1; i <= 100; i++ {
		candidate := fmt.Sprintf("%s (imported %d)", base, i)
		if !taken[candidate] {
			return candidate
		}
	}
	return base + " (imported)"
}

func newBoardFromExport(tenantID, workspaceID, createdBy, key string, in dboard.BoardExport) *dboard.BoardDefinition {
	now := clock.Now()
	return &dboard.BoardDefinition{
		ID: id.NewID(), TenantID: tenantID, WorkspaceID: workspaceID, Key: key, Name: in.Name,
		Description: in.Description, Icon: in.Icon, Color: in.Color, TypeKey: in.TypeKey,
		WorkflowKey: in.WorkflowKey, TaskTypes: in.TaskTypes, OwnerNodeID: in.OwnerNodeID,
		Columns: in.Columns, Swimlanes: in.Swimlanes, Filters: in.Filters, WIP: in.WIP,
		DefaultView: in.DefaultView, AllowedViews: in.AllowedViews, CardFields: in.CardFields,
		CreatedBy: createdBy, CreatedAt: now, UpdatedAt: now,
	}
}

func applyExportToBoard(current *dboard.BoardDefinition, in dboard.BoardExport) *dboard.BoardDefinition {
	next := *current
	next.Name, next.Description, next.Icon, next.Color = in.Name, in.Description, in.Icon, in.Color
	next.TypeKey, next.WorkflowKey, next.TaskTypes = in.TypeKey, in.WorkflowKey, in.TaskTypes
	next.OwnerNodeID, next.Columns, next.Swimlanes = in.OwnerNodeID, in.Columns, in.Swimlanes
	next.Filters, next.WIP = in.Filters, in.WIP
	next.DefaultView, next.AllowedViews, next.CardFields = in.DefaultView, in.AllowedViews, in.CardFields
	next.UpdatedAt = clock.Now()
	return &next
}

func countActions(result *dboard.TransferResult) {
	for _, action := range result.Actions {
		switch action.Action {
		case dboard.TransferActionCreate:
			result.Created++
		case dboard.TransferActionReplace:
			result.Replaced++
		case dboard.TransferActionRename:
			result.Renamed++
		case dboard.TransferActionSkip:
			result.Skipped++
		}
	}
}

func orViewType(v dboard.ViewType) dboard.ViewType {
	if v == "" {
		return dboard.ViewKanban
	}
	return v
}

var secretKeyParts = []string{
	"password", "passwd", "secret", "token", "api_key", "apikey", "authorization",
	"credential", "private_key", "client_secret", "access_key",
}

func isSecretKey(key string) bool {
	lower := strings.ToLower(strings.ReplaceAll(key, "-", "_"))
	for _, part := range secretKeyParts {
		if lower == part || strings.HasSuffix(lower, "_"+part) || strings.HasPrefix(lower, part+"_") {
			return true
		}
	}
	return false
}

// stripSecrets recursively removes credential-looking keys from free-form
// saved-view config before it is exported or imported.
func stripSecrets(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			if isSecretKey(key) {
				continue
			}
			out[key] = stripSecrets(item)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = stripSecrets(item)
		}
		return out
	default:
		return value
	}
}

func sanitizeTransferJSON(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil
	}
	clean, err := json.Marshal(stripSecrets(value))
	if err != nil {
		return nil
	}
	return clean
}
