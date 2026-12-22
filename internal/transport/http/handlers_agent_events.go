package http

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	appagentevents "github.com/kanbanos/platform/internal/application/agentevents"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// Agent event subscriptions and the agent-scoped event stream (KOS-IMP-28).

func (s *Server) handleCreateAgentSubscription(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in appagentevents.CreateInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	if err := appagentevents.ValidateBoardOrTaskID("board_id", in.BoardID); err != nil {
		writeError(w, err)
		return
	}
	if err := appagentevents.ValidateBoardOrTaskID("task_id", in.TaskID); err != nil {
		writeError(w, err)
		return
	}
	sub, err := s.agentEvents.Create(r.Context(), tenantID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, sub)
}

func (s *Server) handleListAgentSubscriptions(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	page, err := s.agentEvents.List(r.Context(), tenantID, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleGetAgentSubscription(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	sub, err := s.agentEvents.Get(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sub)
}

func (s *Server) handleUpdateAgentSubscription(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in appagentevents.UpdateInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	if in.BoardID != nil {
		if err := appagentevents.ValidateBoardOrTaskID("board_id", *in.BoardID); err != nil {
			writeError(w, err)
			return
		}
	}
	if in.TaskID != nil {
		if err := appagentevents.ValidateBoardOrTaskID("task_id", *in.TaskID); err != nil {
			writeError(w, err)
			return
		}
	}
	sub, err := s.agentEvents.Update(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sub)
}

func (s *Server) handleDeleteAgentSubscription(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.agentEvents.Delete(r.Context(), tenantID, pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleListAgentEvents is the poll fallback: deliveries after a cursor,
// with replay and a next cursor for the client to advance.
func (s *Server) handleListAgentEvents(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	subscriptionID := r.URL.Query().Get("subscription_id")
	if subscriptionID == "" {
		writeError(w, apperrors.Validation("subscription_id is required"))
		return
	}
	cursor := int64(-1)
	if v := r.URL.Query().Get("cursor"); v != "" {
		cursor, err = strconv.ParseInt(v, 10, 64)
		if err != nil || cursor < 0 {
			writeError(w, apperrors.Validation("cursor must be a non-negative integer"))
			return
		}
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	page, err := s.agentEvents.Events(r.Context(), tenantID, subscriptionID, cursor, limit)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleAckAgentEvent(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	delivery, err := s.agentEvents.Ack(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, delivery)
}

// handleAgentEventStream streams deliveries as Server-Sent Events. The
// token is a bearer header (fetch-based clients); EventSource clients should
// use the poll fallback. Last-Event-ID is honored for reconnects.
func (s *Server) handleAgentEventStream(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	subscriptionID := r.URL.Query().Get("subscription_id")
	if subscriptionID == "" {
		writeError(w, apperrors.Validation("subscription_id is required"))
		return
	}
	cursor := int64(-1)
	if v := r.URL.Query().Get("cursor"); v != "" {
		cursor, err = strconv.ParseInt(v, 10, 64)
		if err != nil || cursor < 0 {
			writeError(w, apperrors.Validation("cursor must be a non-negative integer"))
			return
		}
	} else if v := r.Header.Get("Last-Event-ID"); v != "" {
		if parsed, parseErr := strconv.ParseInt(v, 10, 64); parseErr == nil && parsed >= 0 {
			cursor = parsed
		}
	}

	// Resolve and authorize the subscription before switching protocols so
	// errors keep the normal JSON envelope.
	initial, err := s.agentEvents.Events(r.Context(), tenantID, subscriptionID, cursor, appagentevents.MaxPollLimit)
	if err != nil {
		writeError(w, err)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, apperrors.Internal("streaming is not supported by this server"))
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "retry: 3000\n\n")

	writeEvents := func(page *appagentevents.EventPage) {
		for _, delivery := range page.Events {
			data, marshalErr := json.Marshal(delivery)
			if marshalErr != nil {
				continue
			}
			fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", delivery.EventSeq, delivery.EventType, data)
		}
		cursor = page.NextCursor
		flusher.Flush()
	}
	writeEvents(initial)

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	ticks := 0
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			// A stream outlives many permission changes: authorize each
			// round afresh so a revocation ends it.
			page, pollErr := s.agentEvents.Events(apppolicy.WithRequestMemo(r.Context()), tenantID, subscriptionID, cursor, appagentevents.MaxPollLimit)
			if pollErr != nil {
				fmt.Fprintf(w, "event: error\ndata: {\"message\":%q}\n\n", pollErr.Error())
				flusher.Flush()
				return
			}
			writeEvents(page)
			ticks++
			if ticks%15 == 0 {
				fmt.Fprint(w, ": keep-alive\n\n")
				flusher.Flush()
			}
		}
	}
}
