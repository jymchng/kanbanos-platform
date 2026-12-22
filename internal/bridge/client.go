package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	appagentmsg "github.com/kanbanos/platform/internal/application/agentmsg"
	dmsg "github.com/kanbanos/platform/internal/domain/agentmsg"
)

// Client talks to the KanbanOS REST API with one identity's bearer token.
// The token is never put into an error or a log line.
type Client struct {
	base  string
	token string
	hc    *http.Client
}

// NewClient builds a client for base (for example http://localhost:8080/api/v1).
func NewClient(base, token string) *Client {
	return &Client{
		base:  strings.TrimRight(base, "/"),
		token: token,
		hc:    &http.Client{Timeout: 70 * time.Second}, // longer than the 30 s long poll
	}
}

// APIError is a refused request. It carries no token or body.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("KanbanOS API: %s (%s, HTTP %d)", e.Message, e.Code, e.Status)
}

// Retryable reports whether the same request may succeed later.
func (e *APIError) Retryable() bool {
	return e.Status == http.StatusTooManyRequests || e.Status >= 500 || e.Status == 0
}

// Retryable reports whether err is worth retrying.
func Retryable(err error) bool {
	var api *APIError
	if ok := asAPI(err, &api); ok {
		return api.Retryable()
	}
	return true // network errors and timeouts
}

func asAPI(err error, target **APIError) bool {
	for err != nil {
		if e, ok := err.(*APIError); ok {
			*target = e
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// do runs one request. in is encoded as JSON when not nil, and out receives
// the "data" member of the response when not nil.
func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		var failure struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(raw, &failure)
		if failure.Error.Code == "" {
			failure.Error.Code = "http_" + strconv.Itoa(res.StatusCode)
		}
		if failure.Error.Message == "" {
			failure.Error.Message = http.StatusText(res.StatusCode)
		}
		return &APIError{Status: res.StatusCode, Code: failure.Error.Code, Message: failure.Error.Message}
	}
	if out == nil {
		return nil
	}
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	if err := json.Unmarshal(envelope.Data, out); err != nil {
		return fmt.Errorf("decode response data: %w", err)
	}
	return nil
}

// Me returns the caller's identity id from GET /agent/me.
func (c *Client) Me(ctx context.Context) (string, error) {
	var out struct {
		Profile struct {
			ID string `json:"id"`
		} `json:"profile"`
	}
	if err := c.do(ctx, http.MethodGet, "/agent/me", nil, &out); err != nil {
		return "", err
	}
	if out.Profile.ID == "" {
		return "", &APIError{Status: 500, Code: "invalid_response", Message: "the profile has no identity id"}
	}
	return out.Profile.ID, nil
}

// Identity is one identity of the tenant, as the directory shows it.
type Identity struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Type        string `json:"type"`
}

// Identity returns one identity of the caller's tenant.
func (c *Client) Identity(ctx context.Context, identityID string) (*Identity, error) {
	var out struct {
		Identity Identity `json:"identity"`
	}
	if err := c.do(ctx, http.MethodGet, "/identities/"+url.PathEscape(identityID), nil, &out); err != nil {
		return nil, err
	}
	return &out.Identity, nil
}

// PublishEndpoint registers or renews this bridge's endpoint.
func (c *Client) PublishEndpoint(ctx context.Context, in appagentmsg.PublishInput) (*dmsg.Endpoint, error) {
	var out dmsg.Endpoint
	if err := c.do(ctx, http.MethodPut, "/agent/endpoints", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// WithdrawEndpoint removes one of the caller's endpoints.
func (c *Client) WithdrawEndpoint(ctx context.Context, endpointID string) error {
	err := c.do(ctx, http.MethodDelete, "/agent/endpoints/"+url.PathEscape(endpointID), nil, nil)
	var api *APIError
	if asAPI(err, &api) && api.Status == http.StatusNotFound {
		return nil
	}
	return err
}

// Endpoints lists live endpoints of the caller's tenant.
func (c *Client) Endpoints(ctx context.Context, f dmsg.EndpointFilter, limit int) ([]dmsg.Endpoint, error) {
	q := url.Values{}
	set := func(k, v string) {
		if v != "" {
			q.Set(k, v)
		}
	}
	set("identity_id", f.IdentityID)
	set("username", f.Username)
	set("host_id", f.HostID)
	set("capability", f.Capability)
	set("kind", string(f.Kind))
	if limit <= 0 {
		limit = 100
	}
	q.Set("limit", strconv.Itoa(limit))
	var out []dmsg.Endpoint
	if err := c.do(ctx, http.MethodGet, "/agent/endpoints?"+q.Encode(), nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Send stores a message for its recipients.
func (c *Client) Send(ctx context.Context, in appagentmsg.SendInput) (*dmsg.Receipt, error) {
	var out dmsg.Receipt
	if err := c.do(ctx, http.MethodPost, "/agent/messages", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Receive reads the caller's unacknowledged mailbox, waiting up to in.Wait.
func (c *Client) Receive(ctx context.Context, in appagentmsg.ReceiveInput) (*appagentmsg.MessagePage, error) {
	q := url.Values{}
	if in.Cursor > 0 {
		q.Set("cursor", strconv.FormatInt(in.Cursor, 10))
	}
	if in.Limit > 0 {
		q.Set("limit", strconv.Itoa(in.Limit))
	}
	if in.Wait > 0 {
		q.Set("wait_seconds", strconv.Itoa(int(in.Wait.Seconds())))
	}
	if in.EndpointID != "" {
		q.Set("endpoint_id", in.EndpointID)
	}
	var out appagentmsg.MessagePage
	if err := c.do(ctx, http.MethodGet, "/agent/messages?"+q.Encode(), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Ack marks a message as processed.
func (c *Client) Ack(ctx context.Context, messageID string) (*dmsg.Ack, error) {
	var out dmsg.Ack
	if err := c.do(ctx, http.MethodPost, "/agent/messages/"+url.PathEscape(messageID)+"/ack", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// IssueTicket asks for a short-lived proof of the caller's identity for one
// endpoint.
func (c *Client) IssueTicket(ctx context.Context, endpointID string) (*dmsg.Ticket, error) {
	var out dmsg.Ticket
	if err := c.do(ctx, http.MethodPost, "/agent/tickets", map[string]string{"endpoint_id": endpointID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// VerifyTicket checks a ticket presented to one of the caller's endpoints.
func (c *Client) VerifyTicket(ctx context.Context, endpointID, ticket string) (*dmsg.VerifiedTicket, error) {
	var out dmsg.VerifiedTicket
	if err := c.do(ctx, http.MethodPost, "/agent/tickets/verify",
		map[string]string{"endpoint_id": endpointID, "ticket": ticket}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
