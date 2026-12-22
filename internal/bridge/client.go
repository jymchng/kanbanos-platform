package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	appagentmsg "github.com/kanbanos/platform/internal/application/agentmsg"
	dmsg "github.com/kanbanos/platform/internal/domain/agentmsg"
)

// TokenSource returns a bearer token. It is asked again when KanbanOS refuses
// the current one, because tokens expire after a day.
type TokenSource func(ctx context.Context) (string, error)

// refreshInterval is the shortest time between two questions to the source.
const refreshInterval = 5 * time.Second

// Client talks to the KanbanOS REST API as one identity. Credentials are never
// put into an error or a log line.
type Client struct {
	base   string
	source TokenSource
	hc     *http.Client

	mu    sync.Mutex
	token string
	asked time.Time
}

// NewClient builds a client for base (for example http://localhost:8080/api/v1)
// with a fixed token.
func NewClient(base, token string) *Client {
	return NewClientFrom(base, func(context.Context) (string, error) { return token, nil })
}

// NewClientFrom builds a client that gets its token from source.
func NewClientFrom(base string, source TokenSource) *Client {
	return &Client{
		base: strings.TrimRight(base, "/"), source: source,
		hc: &http.Client{
			Timeout: 70 * time.Second, // longer than the 30 s long poll
			// The API does not redirect; following one could hand the
			// credentials to another host.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// PasswordLogin returns a source that logs in for every new token.
func PasswordLogin(base, tenant, username, password string) TokenSource {
	c := NewClient(base, "")
	return func(ctx context.Context) (string, error) {
		var out struct {
			Token string `json:"token"`
		}
		err := c.request(ctx, "", http.MethodPost, "/auth/login",
			map[string]string{"tenant_slug": tenant, "username": username, "password": password}, &out)
		if err != nil {
			return "", fmt.Errorf("log in: %w", err)
		}
		return out.Token, nil
	}
}

// currentToken returns the token to use. refused is the token KanbanOS just
// refused, if any.
func (c *Client) currentToken(ctx context.Context, refused string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && (c.token != refused || time.Since(c.asked) < refreshInterval) {
		return c.token, nil
	}
	token, err := c.source(ctx)
	if err != nil {
		return "", err
	}
	c.token, c.asked = token, time.Now()
	return token, nil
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
	// A refused token can be replaced while the bridge runs.
	return e.Status == http.StatusUnauthorized || e.Status == http.StatusTooManyRequests || e.Status >= 500
}

// Retryable reports whether err is worth retrying.
func Retryable(err error) bool {
	var api *APIError
	if ok := asAPI(err, &api); ok {
		return api.Retryable()
	}
	return true // network errors and timeouts
}

func asAPI(err error, target **APIError) bool { return errors.As(err, target) }

// do runs one request, once more with a new token if the first was refused.
func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	token, err := c.currentToken(ctx, "")
	if err != nil {
		return err
	}
	err = c.request(ctx, token, method, path, in, out)
	var api *APIError
	if !asAPI(err, &api) || api.Status != http.StatusUnauthorized {
		return err
	}
	renewed, sourceErr := c.currentToken(ctx, token)
	if sourceErr != nil || renewed == token {
		return err
	}
	return c.request(ctx, renewed, method, path, in, out)
}

// request encodes in as JSON when not nil, and decodes the "data" member of the
// response into out when not nil.
func (c *Client) request(ctx context.Context, token, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := encodeJSON(in)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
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

// Me returns the caller's identity name.
func (c *Client) Me(ctx context.Context) (string, error) {
	var out struct {
		Identity struct {
			Username string `json:"username"`
		} `json:"identity"`
	}
	if err := c.do(ctx, http.MethodGet, "/me", nil, &out); err != nil {
		return "", err
	}
	return out.Identity.Username, nil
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
