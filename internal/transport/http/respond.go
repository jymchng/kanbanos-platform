// Package http implements the REST transport adapter. Handlers are thin:
// they decode input, delegate to application services, and encode results
// (PRD 5.2). All business logic lives in the application layer.
package http

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// envelope is the standard response envelope.
type envelope struct {
	Data any `json:"data"`
	Meta any `json:"meta,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(envelope{Data: v})
}

func writePage[T any](w http.ResponseWriter, page pagination.Page[T]) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(envelope{Data: page.Items, Meta: map[string]any{
		"total": page.Total, "limit": page.Limit, "offset": page.Offset,
	}})
}

// writeCursorPage writes a keyset-paginated page. The items stay in `data` so
// existing clients keep working, while `meta` carries the next cursor.
func writeCursorPage[T any](w http.ResponseWriter, page pagination.CursorPage[T]) {
	meta := map[string]any{
		"limit":    page.Limit,
		"has_more": page.HasMore,
	}
	if page.NextCursor != "" {
		meta["next_cursor"] = page.NextCursor
	} else {
		meta["next_cursor"] = nil
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(envelope{Data: page.Items, Meta: meta})
}

// writeTaskPage keeps the offset task list envelope and adds an opaque
// next_cursor for the last row, so clients can continue with keyset paging.
// hiddenPending is reported only when the implicit board triage default hid
// cards, and unknown names the query parameters that were ignored.
func writeTaskPage[T any](w http.ResponseWriter, page pagination.Page[T], next string, hiddenPending int64, unknown []string) {
	meta := map[string]any{"total": page.Total, "limit": page.Limit, "offset": page.Offset, "next_cursor": nil}
	if next != "" {
		meta["next_cursor"] = next
	}
	if hiddenPending > 0 {
		meta["hidden_pending_triage"] = hiddenPending
	}
	if len(unknown) > 0 {
		meta["unknown_parameters"] = unknown
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(envelope{Data: page.Items, Meta: meta})
}

// writeTaskCursorPage writes a keyset task page. total and limit stay in meta
// for compatibility with the offset shape; offset is replaced by has_more and
// next_cursor. hiddenPending and unknown are reported as in writeTaskPage.
func writeTaskCursorPage[T any](w http.ResponseWriter, page pagination.CursorPage[T], total, hiddenPending int64, unknown []string) {
	meta := map[string]any{
		"total":       total,
		"limit":       page.Limit,
		"has_more":    page.HasMore,
		"next_cursor": nil,
	}
	if page.NextCursor != "" {
		meta["next_cursor"] = page.NextCursor
	}
	if hiddenPending > 0 {
		meta["hidden_pending_triage"] = hiddenPending
	}
	if len(unknown) > 0 {
		meta["unknown_parameters"] = unknown
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(envelope{Data: page.Items, Meta: meta})
}

func writeCreated(w http.ResponseWriter, v any) {
	writeJSON(w, http.StatusCreated, v)
}

// writeJSONConditional writes v in the standard envelope with a strong ETag
// derived from the exact response bytes. When the request's If-None-Match
// matches, it answers 304 Not Modified with no body, so an unchanged resource
// costs no payload. Callers that build the same representation from changed
// data automatically get a different ETag.
func writeJSONConditional(w http.ResponseWriter, r *http.Request, v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(envelope{Data: v}); err != nil {
		writeError(w, err)
		return
	}
	sum := sha256.Sum256(buf.Bytes())
	etag := `"` + hex.EncodeToString(sum[:]) + `"`
	w.Header().Set("ETag", etag)
	// The representation may be revalidated but must not be reused without
	// checking with the server.
	w.Header().Set("Cache-Control", "no-cache")
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

// etagMatches reports whether an If-None-Match header selects etag. It handles
// the "*" wildcard and weak validators (W/), using the weak comparison that
// RFC 9110 requires for If-None-Match.
func etagMatches(header, etag string) bool {
	if header == "" {
		return false
	}
	want := strings.TrimPrefix(etag, "W/")
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" {
			return true
		}
		if strings.TrimPrefix(candidate, "W/") == want {
			return true
		}
	}
	return false
}

// errorStatus maps application error codes to HTTP statuses.
func errorStatus(code apperrors.Code) int {
	switch code {
	case apperrors.CodeNotFound:
		return http.StatusNotFound
	case apperrors.CodeUnauthorized:
		return http.StatusUnauthorized
	case apperrors.CodeForbidden, apperrors.CodeTenantMismatch:
		return http.StatusForbidden
	case apperrors.CodeValidation, apperrors.CodeConfigurationInvalid, apperrors.CodeInvalidTransition:
		return http.StatusBadRequest
	case apperrors.CodeConflict, apperrors.CodeConcurrencyConflict:
		return http.StatusConflict
	case apperrors.CodeRateLimited:
		return http.StatusTooManyRequests
	case apperrors.CodeQuotaExceeded:
		return http.StatusRequestEntityTooLarge
	case apperrors.CodeUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

// writeError answers with the error's code and the text meant for callers. The
// request log gets the full text of a failure on our side.
func writeError(w http.ResponseWriter, err error) {
	if apperrors.CodeOf(err) == apperrors.CodeInternal {
		noteFailure(w, err)
	}
	var appErr *apperrors.AppError
	if errors.As(err, &appErr) {
		if appErr.Code == apperrors.CodeUnauthorized {
			// RFC 9110: a 401 must say which challenge the client should use.
			w.Header().Set("WWW-Authenticate", `Bearer realm="kanbanos"`)
		}
		if appErr.Code == apperrors.CodeRateLimited || appErr.Code == apperrors.CodeUnavailable {
			if retryAfter := retryAfterHeader(appErr.Details); retryAfter != "" {
				w.Header().Set("Retry-After", retryAfter)
			}
		}
		writeJSON(w, errorStatus(appErr.Code), map[string]any{
			"error": map[string]any{"code": appErr.Code, "message": appErr.Message, "details": appErr.Details},
		})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]any{
		"error": map[string]any{"code": "internal_error", "message": apperrors.PublicMessage(err)},
	})
}

// retryAfterHeader turns a producer's retry hint into the standard header.
// Only positive whole seconds are sent; milliseconds are rounded up.
func retryAfterHeader(details map[string]any) string {
	if value, ok := details["retry_after_seconds"]; ok {
		if seconds, ok := numericHint(value); ok && seconds > 0 {
			return strconv.Itoa(seconds)
		}
	}
	if value, ok := details["retry_after_ms"]; ok {
		if millis, ok := numericHint(value); ok && millis > 0 {
			return strconv.Itoa((millis + 999) / 1000)
		}
	}
	return ""
}

func numericHint(value any) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	case string:
		parsed, err := strconv.Atoi(v)
		return parsed, err == nil
	default:
		return 0, false
	}
}

// decodeJSON parses a request body into v with a strict size bound.
func decodeJSON(r *http.Request, v any) error {
	defer func() { _ = r.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return apperrors.Validation("failed to read request body")
	}
	if len(body) == 0 {
		return apperrors.Validation("request body is required")
	}
	if err := json.Unmarshal(body, v); err != nil {
		return apperrors.Validation("invalid JSON body: %v", err)
	}
	return nil
}

// pageFromRequest parses limit/offset query parameters.
func pageFromRequest(r *http.Request) pagination.PageRequest {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	return pagination.PageRequest{Limit: limit, Offset: offset}
}

// cursorFromRequest parses the limit/cursor query parameters shared by the
// keyset-paginated thread and timeline endpoints.
func cursorFromRequest(r *http.Request) (pagination.CursorRequest, error) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	cursor, err := pagination.DecodeCursor(q.Get("cursor"))
	if err != nil {
		return pagination.CursorRequest{}, err
	}
	return pagination.CursorRequest{Limit: limit, Cursor: cursor}.Normalize(), nil
}

// pathValue extracts a path parameter (Go 1.22 ServeMux).
func pathValue(r *http.Request, name string) string {
	return r.PathValue(name)
}

func trimSlashes(s string) string { return strings.Trim(s, "/") }
