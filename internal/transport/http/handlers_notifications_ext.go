package http

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	appnotification "github.com/kanbanos/platform/internal/application/notification"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// Notification preferences, mutes and grouped/live inbox (KOS-NEXT-6).
// Every handler resolves the owner from the authenticated identity; none of
// these endpoints accepts an identity id as an argument.

func (s *Server) handleInboxGroups(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	groups, err := s.notifications.Groups(r.Context(), idn.TenantID, idn.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, groups)
}

func (s *Server) handleMarkInboxGroupRead(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	marked, err := s.notifications.MarkGroupRead(r.Context(), idn.TenantID, idn.ID,
		pathValue(r, "resourceType"), pathValue(r, "resourceId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"marked_read": marked})
}

// handleInboxStream streams the caller's new notifications as server-sent
// events. The server polls the recipient-scoped inbox table, so it also sees
// notifications created by the worker process. Reconnects send Last-Event-ID
// (the created_at of the last event) and replay from that point; replayed
// duplicates are harmless because clients refresh by query.
func (s *Server) handleInboxStream(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	// ResponseController reaches the underlying writer through middleware
	// wrappers that expose Unwrap (statusRecorder does).
	rc := http.NewResponseController(w)

	since := time.Now()
	if last := r.Header.Get("Last-Event-ID"); last != "" {
		if t, err := time.Parse(time.RFC3339Nano, last); err == nil {
			since = t
		}
	}
	if raw := r.URL.Query().Get("since"); raw != "" {
		if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			since = t
		}
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "retry: 3000\n\n")
	if err := rc.Flush(); err != nil {
		return
	}

	seen := make(map[string]bool)
	poll := time.NewTicker(2 * time.Second)
	defer poll.Stop()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			fmt.Fprint(w, ": keep-alive\n\n")
			if err := rc.Flush(); err != nil {
				return
			}
		case <-poll.C:
			items, err := s.notifications.Since(apppolicy.WithRequestMemo(r.Context()), idn.TenantID, idn.ID, since, 100)
			if err != nil {
				// Surface the failure as an event and let the client retry.
				noteFailure(w, err)
				fmt.Fprintf(w, "event: error\ndata: %q\n\n", apperrors.PublicMessage(err))
				if err := rc.Flush(); err != nil {
					return
				}
				return
			}
			if len(items) == 0 {
				continue
			}
			for _, n := range items {
				if seen[n.ID] {
					continue
				}
				seen[n.ID] = true
				if n.CreatedAt.After(since) {
					since = n.CreatedAt
				}
				payload, _ := json.Marshal(n)
				fmt.Fprintf(w, "id: %s\nevent: notification\ndata: %s\n\n",
					n.CreatedAt.UTC().Format(time.RFC3339Nano), payload)
			}
			if len(seen) > 5000 {
				// Bound memory on very long-lived connections; a replayed
				// duplicate is harmless because clients refresh by query.
				seen = make(map[string]bool)
			}
			if err := rc.Flush(); err != nil {
				return
			}
		}
	}
}

func (s *Server) handleListNotificationPreferences(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	prefs, err := s.notifications.ListPreferences(r.Context(), idn.TenantID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, prefs)
}

func (s *Server) handleUpdateNotificationPreferences(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	var in []appnotification.PreferenceInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	prefs, err := s.notifications.UpdatePreferences(r.Context(), idn.TenantID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, prefs)
}

func (s *Server) handleDeleteNotificationPreference(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	channel := dnotification.Channel(pathValue(r, "channel"))
	if err := s.notifications.DeletePreference(r.Context(), idn.TenantID, pathValue(r, "eventType"), channel); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleListNotificationMutes(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	mutes, err := s.notifications.ListMutes(r.Context(), idn.TenantID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, mutes)
}

func (s *Server) handleCreateNotificationMute(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	var in appnotification.MuteInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	mute, err := s.notifications.MuteResource(r.Context(), idn.TenantID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, mute)
}

func (s *Server) handleDeleteNotificationMute(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	if err := s.notifications.Unmute(r.Context(), idn.TenantID, pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}
