package http

import (
	"net/http"

	dnotification "github.com/kanbanos/platform/internal/domain/notification"
)

// Agent inbox (KOS-IMP-03). The inbox is the identity-scoped view of the
// notification stream: every operation resolves the recipient from the
// authenticated token and never accepts an identity id as an argument.

// inboxFilterFrom parses ?filter= (alias ?category=) and ?unread=true.
func inboxFilterFrom(r *http.Request) dnotification.InboxFilter {
	q := r.URL.Query()
	category := q.Get("filter")
	if category == "" {
		category = q.Get("category")
	}
	return dnotification.InboxFilter{
		Category:   category,
		UnreadOnly: q.Get("unread") == "true",
	}
}

func (s *Server) handleGetInbox(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	page, err := s.notifications.List(r.Context(), idn.TenantID, idn.ID, inboxFilterFrom(r), pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleInboxCounts(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	counts, err := s.notifications.Counts(r.Context(), idn.TenantID, idn.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, counts)
}

func (s *Server) handleMarkInboxRead(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	if err := s.notifications.MarkRead(r.Context(), idn.TenantID, idn.ID, pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"read": true})
}

func (s *Server) handleMarkAllInboxRead(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	marked, err := s.notifications.MarkAllRead(r.Context(), idn.TenantID, idn.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"marked_read": marked})
}
