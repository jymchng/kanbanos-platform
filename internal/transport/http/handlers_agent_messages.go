package http

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	appagentmsg "github.com/kanbanos/platform/internal/application/agentmsg"
	dmsg "github.com/kanbanos/platform/internal/domain/agentmsg"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// Agent endpoints, messages and direct-connection tickets (KOS-IMP-36).

func (s *Server) handlePublishEndpoint(w http.ResponseWriter, r *http.Request) {
	var in appagentmsg.PublishInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	endpoint, err := s.agentMessages.Publish(r.Context(), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, endpoint)
}

func (s *Server) handleListEndpoints(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, err := s.agentMessages.Endpoints(r.Context(), dmsg.EndpointFilter{
		IdentityID: q.Get("identity_id"), Username: q.Get("username"), HostID: q.Get("host_id"),
		Capability: q.Get("capability"), Kind: dmsg.EndpointKind(q.Get("kind")),
	}, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleWithdrawEndpoint(w http.ResponseWriter, r *http.Request) {
	if err := s.agentMessages.Withdraw(r.Context(), pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListTopics(w http.ResponseWriter, r *http.Request) {
	topics, err := s.agentMessages.Topics(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, topics)
}

func (s *Server) handleSubscribeTopic(w http.ResponseWriter, r *http.Request) {
	topic, err := s.agentMessages.SubscribeTopic(r.Context(), pathValue(r, "topic"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, topic)
}

func (s *Server) handleUnsubscribeTopic(w http.ResponseWriter, r *http.Request) {
	if err := s.agentMessages.UnsubscribeTopic(r.Context(), pathValue(r, "topic")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSendMessage(w http.ResponseWriter, r *http.Request) {
	var in appagentmsg.SendInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	receipt, err := s.agentMessages.Send(r.Context(), in)
	if err != nil {
		writeError(w, err)
		return
	}
	if receipt.Duplicate {
		writeJSON(w, http.StatusOK, receipt)
		return
	}
	writeCreated(w, receipt)
}

// receiveInput reads the query parameters shared by polling and streaming.
func receiveInput(r *http.Request) (appagentmsg.ReceiveInput, error) {
	q := r.URL.Query()
	in := appagentmsg.ReceiveInput{EndpointID: q.Get("endpoint_id")}
	number := func(name string) (int64, error) {
		if q.Get(name) == "" {
			return 0, nil
		}
		n, err := strconv.ParseInt(q.Get(name), 10, 64)
		if err != nil || n < 0 {
			return 0, apperrors.Validation("%s must be a non-negative integer", name)
		}
		return n, nil
	}
	var err error
	if in.Cursor, err = number("cursor"); err != nil {
		return in, err
	}
	limit, err := number("limit")
	if err != nil {
		return in, err
	}
	in.Limit = int(min(limit, appagentmsg.MaxReceive))
	wait, err := number("wait_seconds")
	if err != nil {
		return in, err
	}
	if wait > int64(appagentmsg.MaxWait.Seconds()) {
		return in, apperrors.Validation("wait_seconds must be at most %d", int(appagentmsg.MaxWait.Seconds()))
	}
	in.Wait = time.Duration(wait) * time.Second
	return in, nil
}

func (s *Server) handleReceiveMessages(w http.ResponseWriter, r *http.Request) {
	in, err := receiveInput(r)
	if err != nil {
		writeError(w, err)
		return
	}
	page, err := s.agentMessages.Receive(r.Context(), in)
	if r.Context().Err() != nil {
		return // the client is gone
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// messageStreamWait is the longest silence on a stream before a keep-alive,
// and how often an idle stream checks that its token is still good.
const messageStreamWait = 15 * time.Second

// handleMessageStream sends the mailbox as Server-Sent Events: first what is
// still unacknowledged, then new messages. Last-Event-ID is ignored on
// purpose, because a message that was sent but not acknowledged must be sent
// again after a reconnect; clients that want to skip ahead pass cursor.
func (s *Server) handleMessageStream(w http.ResponseWriter, r *http.Request) {
	in, err := receiveInput(r)
	if err != nil {
		writeError(w, err)
		return
	}
	in.Wait = 0
	page, err := s.agentMessages.Receive(r.Context(), in)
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

	in.Wait = messageStreamWait
	for {
		for _, m := range page.Messages {
			data, err := json.Marshal(m)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "id: %d\nevent: message\ndata: %s\n\n", m.Seq, data)
		}
		if len(page.Messages) == 0 {
			fmt.Fprint(w, ": keep-alive\n\n")
		}
		flusher.Flush()
		if s.agentMessages.Stopping() {
			return
		}
		in.Cursor = page.NextCursor
		// A stream can outlive its token, so the token is checked again too;
		// Receive checks the permissions.
		if page, err = s.agentMessages.Receive(r.Context(), in); err == nil {
			_, err = s.authenticate(r.Context(), r.Header.Get("Authorization"))
		}
		if r.Context().Err() != nil {
			return
		}
		if err != nil {
			fmt.Fprintf(w, "event: error\ndata: {\"code\":%q}\n\n", apperrors.CodeOf(err))
			flusher.Flush()
			return
		}
	}
}

func (s *Server) handleAckMessage(w http.ResponseWriter, r *http.Request) {
	ack, err := s.agentMessages.Ack(r.Context(), pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ack)
}

func (s *Server) handleIssueTicket(w http.ResponseWriter, r *http.Request) {
	var in struct {
		EndpointID string `json:"endpoint_id"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	ticket, err := s.agentMessages.IssueTicket(r.Context(), in.EndpointID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, ticket)
}

func (s *Server) handleVerifyTicket(w http.ResponseWriter, r *http.Request) {
	var in struct {
		EndpointID string `json:"endpoint_id"`
		Ticket     string `json:"ticket"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	verified, err := s.agentMessages.VerifyTicket(r.Context(), in.EndpointID, in.Ticket)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, verified)
}
