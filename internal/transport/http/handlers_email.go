package http

import "net/http"

// Email delivery channel (KOS-IMP-35): the read-only audit view of queued and
// attempted emails. Sending runs in the worker, never in a handler, and the
// records are recipient-scoped because they carry personal addresses.

func (s *Server) handleListEmailDeliveries(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	page, err := s.notifications.ListEmailDeliveries(r.Context(), idn.TenantID, idn.ID, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleGetEmailDelivery(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	delivery, err := s.notifications.GetEmailDelivery(r.Context(), idn.TenantID, idn.ID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, delivery)
}
