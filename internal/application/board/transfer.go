package board

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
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
	b, err := s.board(ctx, tenantID, boardID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionView, boardResource(tenantID, b.ID, b.WorkspaceID)); err != nil {
		return nil, err
	}
	views, err := s.repo.ListViews(ctx, tenantID, ownerID, &b.ID, dpolicy.ReadScope{All: true})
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
			if err := s.requireReplaceableWorkflow(ctx, existing, exported.WorkflowKey); err != nil {
				return nil, err
			}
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
		views, err := s.repo.ListViews(ctx, tenantID, ownerID, &targetBoard.ID, dpolicy.ReadScope{All: true})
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
		clean, note, err := s.validateSavedViewExport(view)
		if err != nil {
			return nil, err
		}
		viewExports = append(viewExports, clean)
		action := dboard.TransferAction{
			Item: dboard.TransferItemView, Name: clean.Name, Target: clean.Name, Action: dboard.TransferActionCreate, Reason: note,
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

	// Apply the board first, then the views against its final id, in one
	// transaction: a failure leaves nothing of the import behind.
	if err := s.repo.InTx(ctx, func(ctx context.Context) error {
		result.BoardID, err = s.applyImport(ctx, tenantID, ownerID, in.WorkspaceID, idn.ID, exported, existing, boardAction, viewExports, viewActions, existingViews)
		return err
	}); err != nil {
		return nil, err
	}
	return result, nil
}

// applyImport writes a planned import and returns the board's id, or "" when
// the board is skipped.
func (s *Service) applyImport(
	ctx context.Context,
	tenantID, ownerID, workspaceID, createdBy string,
	exported dboard.BoardExport,
	existing *dboard.BoardDefinition,
	boardAction dboard.TransferAction,
	viewExports []dboard.SavedViewExport,
	viewActions []dboard.TransferAction,
	existingViews map[string]*dboard.SavedView,
) (string, error) {
	var board *dboard.BoardDefinition
	switch boardAction.Action {
	case dboard.TransferActionCreate, dboard.TransferActionRename:
		board = newBoardFromExport(tenantID, workspaceID, createdBy, boardAction.Target, exported)
		if err := s.repo.CreateDefinition(ctx, board); err != nil {
			return "", err
		}
	case dboard.TransferActionReplace:
		board = applyExportToBoard(existing, exported)
		if err := s.repo.UpdateDefinition(ctx, board); err != nil {
			return "", err
		}
	default:
		return "", nil
	}

	for i, action := range viewActions {
		exportedView := viewExports[i]
		switch action.Action {
		case dboard.TransferActionCreate, dboard.TransferActionRename:
			v := &dboard.SavedView{
				ID: id.NewID(), TenantID: tenantID, BoardID: &board.ID, OwnerID: ownerID,
				Name: action.Target, ViewType: exportedView.ViewType, Config: exportedView.Config,
				Sharing: orDefaultStr(exportedView.Sharing, "private"), SharedWith: exportedView.SharedWith,
				CreatedAt: clock.Now(), UpdatedAt: clock.Now(),
			}
			if err := s.repo.CreateView(ctx, v); err != nil {
				return "", err
			}
		case dboard.TransferActionReplace:
			current := existingViews[exportedView.Name]
			current.ViewType = exportedView.ViewType
			current.Config = exportedView.Config
			current.Sharing = orDefaultStr(exportedView.Sharing, "private")
			current.SharedWith = exportedView.SharedWith
			current.UpdatedAt = clock.Now()
			if err := s.repo.UpdateView(ctx, current); err != nil {
				return "", err
			}
		}
	}
	return board.ID, nil
}

// importedKey accepts every key a board can have. New boards need a snake_case
// key, but seeded and imported ones ("<key>-import-1") contain dashes, and a
// rename could make a key longer than the 64 characters of a new one.
var importedKey = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,127}$`)

const (
	maxKeyLen          = 64
	maxNameLen         = 120
	maxImportedNameLen = 160 // earlier renames could exceed maxNameLen
)

// importedOwner decides the owner node of an imported board. Documents travel
// between workspaces and installations, so an owner this workspace does not have
// is left out, with a note. A replaced board keeps its owner, and so who can
// open it, unless the document names another one.
func (s *Service) importedOwner(ctx context.Context, tenantID, workspaceID string, replaced *dboard.BoardDefinition, owner *string) (*string, string, error) {
	var current *string
	if replaced != nil {
		current = replaced.OwnerNodeID
	}
	if owner == nil || current != nil && *current == *owner {
		return current, "", nil
	}
	const leftOut = "the owner node is not in this workspace and was left out"
	if !id.IsValid(*owner) {
		return current, leftOut, nil
	}
	nodeWorkspace, err := s.repo.NodeWorkspace(ctx, tenantID, *owner)
	if err != nil && !apperrors.Is(err, apperrors.CodeNotFound) {
		return nil, "", err
	}
	scope, scopeErr := s.enforcer.ReadScope(ctx, tenantID)
	if scopeErr != nil {
		return nil, "", scopeErr
	}
	if err != nil || nodeWorkspace != workspaceID || !scope.Node(nodeWorkspace, *owner) {
		return current, leftOut, nil
	}
	return owner, "", s.requireOwnerNode(ctx, tenantID, workspaceID, *owner)
}

// requireReplaceableWorkflow refuses to give a board with cards another
// workflow. Its columns would show the states of the new workflow, and cards
// keep the state and workflow they have, so they would vanish from the board.
func (s *Service) requireReplaceableWorkflow(ctx context.Context, current *dboard.BoardDefinition, workflowKey string) error {
	if current.WorkflowKey == workflowKey {
		return nil
	}
	used, err := s.repo.HasCards(ctx, current.TenantID, current.ID)
	if err != nil {
		return err
	}
	if used {
		return apperrors.Conflict("board %q has cards and uses workflow %q, so it cannot be replaced by a board with workflow %q; import with conflict rename instead",
			current.Key, current.WorkflowKey, workflowKey)
	}
	return nil
}

// validateBoardExport returns the board to import with defaults filled in.
func (s *Service) validateBoardExport(ctx context.Context, tenantID string, in dboard.BoardExport) (dboard.BoardExport, error) {
	if !importedKey.MatchString(in.Key) {
		return in, apperrors.Validation("board.key must be 2-128 lowercase letters, digits, underscores or dashes and start with a letter (got %q)", in.Key)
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

// validateSavedViewExport returns the view to import and a note about anything
// that was replaced. Views used to be stored with any view_type and config, so
// exports made then must still import.
func (s *Service) validateSavedViewExport(in dboard.SavedViewExport) (dboard.SavedViewExport, string, error) {
	if err := validate.RequiredString("saved_views[].name", in.Name, maxImportedNameLen); err != nil {
		return in, "", err
	}
	var notes []string
	if in.ViewType = in.ViewType.Canonical(); !in.ViewType.Known() {
		notes = append(notes, fmt.Sprintf("view_type %q is not supported, so the view becomes a kanban view", in.ViewType))
		in.ViewType = dboard.ViewKanban
	}
	switch in.Sharing {
	case "", "private", "users", "team", "workspace", "tenant":
	default:
		return in, "", apperrors.Validation("saved view %q has invalid sharing %q", in.Name, in.Sharing)
	}
	if len(in.Config) > 0 {
		if !json.Valid(in.Config) {
			return in, "", apperrors.Validation("saved view %q config is not valid JSON", in.Name)
		}
		var object map[string]any
		if json.Unmarshal(in.Config, &object) != nil || object == nil {
			notes = append(notes, "the config is not a JSON object and was left out")
			in.Config = nil
		}
	}
	in.Config = sanitizeTransferJSON(in.Config)
	return in, strings.Join(notes, "; "), nil
}

// importSuffix is what earlier imports added to a key or name. It is replaced
// rather than repeated, so that importing again and again does not grow it.
var importSuffix = regexp.MustCompile(`(-import-\d+)+$|( \(imported \d+\))+$`)

// importedAs adds suffix to base within max bytes.
func importedAs(base, suffix string, max int) string {
	base = importSuffix.ReplaceAllString(base, "")
	if len(base)+len(suffix) > max {
		base = strings.TrimRight(strings.ToValidUTF8(base[:max-len(suffix)], ""), " -_")
	}
	return base + suffix
}

func (s *Service) uniqueBoardKey(ctx context.Context, tenantID, workspaceID, base string) (string, error) {
	for i := 1; i <= 100; i++ {
		candidate := importedAs(base, fmt.Sprintf("-import-%d", i), maxKeyLen)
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
		candidate := importedAs(base, fmt.Sprintf(" (imported %d)", i), maxNameLen)
		if !taken[candidate] {
			return candidate
		}
	}
	return importedAs(base, " (imported)", maxNameLen)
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
