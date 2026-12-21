package http

import (
	"net/http"

	appnotification "github.com/kanbanos/platform/internal/application/notification"
)

// Webhook delivery channel (KOS-IMP-19): endpoint management, enable/disable,
// a test delivery, and the delivery record log. The worker performs the HTTP
// calls; handlers only read and write records.

func (s *Server) handleListWebhooks(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	endpoints, err := s.notifications.ListWebhooks(r.Context(), idn.TenantID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, endpoints)
}

func (s *Server) handleCreateWebhook(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	var in appnotification.CreateWebhookInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	endpoint, secret, err := s.notifications.CreateWebhook(r.Context(), idn.TenantID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	// The HMAC secret is returned exactly once; it is never serialized with
	// the endpoint afterwards.
	writeCreated(w, map[string]any{"endpoint": endpoint, "secret": secret})
}

func (s *Server) handleGetWebhook(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	endpoint, err := s.notifications.GetWebhook(r.Context(), idn.TenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, endpoint)
}

func (s *Server) handleUpdateWebhook(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	var in appnotification.UpdateWebhookInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	endpoint, err := s.notifications.UpdateWebhook(r.Context(), idn.TenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, endpoint)
}

func (s *Server) handleDeleteWebhook(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	if err := s.notifications.DeleteWebhook(r.Context(), idn.TenantID, pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleTestWebhook(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	delivery, err := s.notifications.TestWebhook(r.Context(), idn.TenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, delivery)
}

func (s *Server) handleListWebhookDeliveries(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	endpointID := r.URL.Query().Get("endpoint_id")
	page, err := s.notifications.ListWebhookDeliveries(r.Context(), idn.TenantID, endpointID, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleGetWebhookDelivery(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	delivery, err := s.notifications.GetWebhookDelivery(r.Context(), idn.TenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, delivery)
}
