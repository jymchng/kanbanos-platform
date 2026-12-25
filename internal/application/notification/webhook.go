package notification

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"time"
	"unicode/utf8"

	devent "github.com/kanbanos/platform/internal/domain/event"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	"github.com/kanbanos/platform/internal/shared/clock"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	appid "github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

const (
	// maxResponseBody is how many bytes of a receiver's answer are recorded.
	maxResponseBody = 4096
	// maxLastError bounds the recorded error text of a webhook or email.
	maxLastError = 4096
)

// WebhookRepository is the persistence surface for webhook endpoints and
// their delivery records. It is embedded in Repository so the notification
// service keeps a single dependency.
type WebhookRepository interface {
	CreateWebhook(ctx context.Context, w *dnotification.WebhookEndpoint) error
	GetWebhook(ctx context.Context, tenantID, webhookID string) (*dnotification.WebhookEndpoint, error)
	UpdateWebhook(ctx context.Context, w *dnotification.WebhookEndpoint) error
	DeleteWebhook(ctx context.Context, tenantID, webhookID string) error
	ListWebhooks(ctx context.Context, tenantID string) ([]dnotification.WebhookEndpoint, error)

	CreateWebhookDeliveries(ctx context.Context, deliveries []dnotification.WebhookDelivery) error
	ClaimWebhookDeliveries(ctx context.Context, now time.Time, limit int) ([]dnotification.WebhookDelivery, error)
	CompleteWebhookDelivery(ctx context.Context, id string, result WebhookAttemptResult) error
	GetWebhookDelivery(ctx context.Context, tenantID, deliveryID string) (*dnotification.WebhookDelivery, error)
	ListWebhookDeliveries(ctx context.Context, tenantID, endpointID string, page pagination.PageRequest) ([]dnotification.WebhookDelivery, int64, error)
}

// WebhookAttemptResult records the outcome of one delivery attempt.
type WebhookAttemptResult struct {
	Status         dnotification.WebhookDeliveryStatus
	Attempts       int
	NextAttemptAt  time.Time
	ResponseStatus int
	ResponseBody   string
	LastError      string
	DeliveredAt    *time.Time
}

// WebhookConfig tunes delivery. Zero values are replaced by defaults.
type WebhookConfig struct {
	MaxAttempts int
	BackoffBase time.Duration
	BackoffMax  time.Duration
	HTTPTimeout time.Duration
	// AllowedCIDRs opts internal ranges in; by default deliveries only reach
	// public addresses.
	AllowedCIDRs []netip.Prefix
}

// DefaultWebhookConfig returns the production delivery settings.
func DefaultWebhookConfig() WebhookConfig {
	return WebhookConfig{
		MaxAttempts: 8,
		BackoffBase: 30 * time.Second,
		BackoffMax:  time.Hour,
		HTTPTimeout: 10 * time.Second,
	}
}

func (c WebhookConfig) withDefaults() WebhookConfig {
	d := DefaultWebhookConfig()
	if c.MaxAttempts <= 0 {
		c.MaxAttempts = d.MaxAttempts
	}
	if c.BackoffBase <= 0 {
		c.BackoffBase = d.BackoffBase
	}
	if c.BackoffMax <= 0 {
		c.BackoffMax = d.BackoffMax
	}
	if c.HTTPTimeout <= 0 {
		c.HTTPTimeout = d.HTTPTimeout
	}
	return c
}

// Option customizes the notification service.
type Option func(*Service)

// WithWebhookConfig overrides delivery settings (tests use tiny backoffs).
func WithWebhookConfig(cfg WebhookConfig) Option {
	return func(s *Service) { s.webhook = cfg.withDefaults() }
}

// WithHTTPClient injects the webhook HTTP client. The caller's client replaces
// the destination checks and the redirect policy of the default one.
func WithHTTPClient(c *http.Client) Option {
	return func(s *Service) { s.httpClient = c }
}

// CreateWebhookInput is the endpoint creation payload.
type CreateWebhookInput struct {
	URL    string   `json:"url"`
	Events []string `json:"events"`
}

// UpdateWebhookInput toggles or edits an endpoint; nil fields are unchanged.
type UpdateWebhookInput struct {
	URL    *string   `json:"url"`
	Events *[]string `json:"events"`
	Active *bool     `json:"active"`
}

// CreateWebhook stores an endpoint and returns it with its HMAC secret. The
// secret is shown exactly once; only the endpoint itself is serialized later.
func (s *Service) CreateWebhook(ctx context.Context, tenantID string, in CreateWebhookInput) (*dnotification.WebhookEndpoint, string, error) {
	if err := s.requireConfigure(ctx, tenantID, "webhook"); err != nil {
		return nil, "", err
	}
	if err := validateURL(in.URL); err != nil {
		return nil, "", err
	}
	secret, err := newWebhookSecret()
	if err != nil {
		return nil, "", err
	}
	now := clock.Now()
	w := &dnotification.WebhookEndpoint{
		ID:        appid.NewID(),
		TenantID:  tenantID,
		URL:       in.URL,
		Secret:    secret,
		Events:    in.Events,
		Active:    true,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.repo.CreateWebhook(ctx, w); err != nil {
		return nil, "", err
	}
	return w, secret, nil
}

// UpdateWebhook edits URL/events or enables/disables an endpoint.
func (s *Service) UpdateWebhook(ctx context.Context, tenantID, webhookID string, in UpdateWebhookInput) (*dnotification.WebhookEndpoint, error) {
	if err := s.requireConfigure(ctx, tenantID, "webhook"); err != nil {
		return nil, err
	}
	w, err := s.repo.GetWebhook(ctx, tenantID, webhookID)
	if err != nil {
		return nil, err
	}
	if in.URL != nil {
		if err := validateURL(*in.URL); err != nil {
			return nil, err
		}
		w.URL = *in.URL
	}
	if in.Events != nil {
		w.Events = *in.Events
	}
	if in.Active != nil {
		w.Active = *in.Active
	}
	w.UpdatedAt = clock.Now()
	if err := s.repo.UpdateWebhook(ctx, w); err != nil {
		return nil, err
	}
	return w, nil
}

// GetWebhook returns one endpoint. The HMAC secret is loaded for delivery
// but never serialized (json:"-").
func (s *Service) GetWebhook(ctx context.Context, tenantID, webhookID string) (*dnotification.WebhookEndpoint, error) {
	if err := s.requireConfigure(ctx, tenantID, "webhook"); err != nil {
		return nil, err
	}
	return s.repo.GetWebhook(ctx, tenantID, webhookID)
}

// ListWebhooks returns the tenant's endpoints (secrets omitted).
func (s *Service) ListWebhooks(ctx context.Context, tenantID string) ([]dnotification.WebhookEndpoint, error) {
	if err := s.requireConfigure(ctx, tenantID, "webhook"); err != nil {
		return nil, err
	}
	return s.repo.ListWebhooks(ctx, tenantID)
}

// DeleteWebhook removes an endpoint and cascades its delivery records.
func (s *Service) DeleteWebhook(ctx context.Context, tenantID, webhookID string) error {
	if err := s.requireConfigure(ctx, tenantID, "webhook"); err != nil {
		return err
	}
	return s.repo.DeleteWebhook(ctx, tenantID, webhookID)
}

// TestWebhook queues a signed test delivery for an endpoint and returns the
// delivery record. The worker performs the HTTP call and records the result.
func (s *Service) TestWebhook(ctx context.Context, tenantID, webhookID string) (*dnotification.WebhookDelivery, error) {
	if err := s.requireConfigure(ctx, tenantID, "webhook"); err != nil {
		return nil, err
	}
	w, err := s.repo.GetWebhook(ctx, tenantID, webhookID)
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(map[string]any{
		"event":       "webhook.test",
		"endpoint_id": w.ID,
		"message":     "KanbanOS webhook test delivery",
		"sent_at":     clock.Now().UTC(),
	})
	if err != nil {
		return nil, apperrors.Internal("encode webhook test payload: %v", err)
	}
	d := dnotification.WebhookDelivery{
		ID:            appid.NewID(),
		TenantID:      tenantID,
		EndpointID:    w.ID,
		EventType:     "webhook.test",
		Payload:       payload,
		Status:        dnotification.WebhookPending,
		MaxAttempts:   s.webhook.MaxAttempts,
		NextAttemptAt: clock.Now(),
		CreatedAt:     clock.Now(),
		UpdatedAt:     clock.Now(),
	}
	if err := s.repo.CreateWebhookDeliveries(ctx, []dnotification.WebhookDelivery{d}); err != nil {
		return nil, err
	}
	return &d, nil
}

// ListWebhookDeliveries returns delivery records for one endpoint (or all
// endpoints of the tenant when endpointID is empty).
func (s *Service) ListWebhookDeliveries(ctx context.Context, tenantID, endpointID string, page pagination.PageRequest) (pagination.Page[dnotification.WebhookDelivery], error) {
	if err := s.requireConfigure(ctx, tenantID, "webhook"); err != nil {
		return pagination.Page[dnotification.WebhookDelivery]{}, err
	}
	items, total, err := s.repo.ListWebhookDeliveries(ctx, tenantID, endpointID, page.Normalize())
	if err != nil {
		return pagination.Page[dnotification.WebhookDelivery]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

// GetWebhookDelivery returns one delivery record.
func (s *Service) GetWebhookDelivery(ctx context.Context, tenantID, deliveryID string) (*dnotification.WebhookDelivery, error) {
	if err := s.requireConfigure(ctx, tenantID, "webhook"); err != nil {
		return nil, err
	}
	return s.repo.GetWebhookDelivery(ctx, tenantID, deliveryID)
}

// EnqueueWebhookEvent fans one domain event out to every active endpoint of
// the tenant that subscribed to it. Running inside the outbox consumer
// transaction makes the delivery rows atomic with event consumption.
func (s *Service) EnqueueWebhookEvent(ctx context.Context, evt devent.Event) error {
	endpoints, err := s.repo.ListWebhooks(ctx, evt.TenantID)
	if err != nil {
		return err
	}
	now := clock.Now()
	deliveries := make([]dnotification.WebhookDelivery, 0, len(endpoints))
	for _, ep := range endpoints {
		if !ep.Active || !dnotification.WebhookEventMatches(ep.Events, evt.Type) {
			continue
		}
		deliveryID := appid.NewID()
		payload, err := json.Marshal(map[string]any{
			"id":             deliveryID,
			"event":          evt.Type,
			"event_id":       evt.ID,
			"tenant_id":      evt.TenantID,
			"workspace_id":   evt.WorkspaceID,
			"aggregate_type": evt.AggregateType,
			"aggregate_id":   evt.AggregateID,
			"occurred_at":    evt.OccurredAt,
			"data":           json.RawMessage(evt.Payload),
		})
		if err != nil {
			return apperrors.Internal("encode webhook payload: %v", err)
		}
		deliveries = append(deliveries, dnotification.WebhookDelivery{
			ID:            deliveryID,
			TenantID:      evt.TenantID,
			EndpointID:    ep.ID,
			EventID:       evt.ID,
			EventType:     evt.Type,
			Payload:       payload,
			Status:        dnotification.WebhookPending,
			MaxAttempts:   s.webhook.MaxAttempts,
			NextAttemptAt: now,
			CreatedAt:     now,
			UpdatedAt:     now,
		})
	}
	if len(deliveries) == 0 {
		return nil
	}
	return s.repo.CreateWebhookDeliveries(ctx, deliveries)
}

// DeliverDueWebhooks claims due deliveries and performs their HTTP calls.
// It must run outside any database transaction: network I/O never holds a
// transaction open. It returns how many deliveries were processed. A delivery
// whose outcome cannot be recorded does not stop the others; the errors are
// returned together and its lease makes it due again.
func (s *Service) DeliverDueWebhooks(ctx context.Context, limit int) (int, error) {
	if limit <= 0 {
		limit = 20
	}
	claimed, err := s.repo.ClaimWebhookDeliveries(ctx, clock.Now(), limit)
	if err != nil {
		return 0, err
	}
	return deliverEach(ctx, claimed, s.deliverOne)
}

// deliverEach delivers a claimed batch. It stops early only when ctx ends.
func deliverEach[D any](ctx context.Context, claimed []D, deliver func(context.Context, *D) error) (int, error) {
	processed := 0
	var errs []error
	for i := range claimed {
		if err := deliver(ctx, &claimed[i]); err != nil {
			errs = append(errs, err)
			if ctx.Err() != nil {
				break
			}
			continue
		}
		processed++
	}
	return processed, errors.Join(errs...)
}

// deliverOne sends one claimed delivery and records the outcome.
func (s *Service) deliverOne(ctx context.Context, d *dnotification.WebhookDelivery) error {
	now := clock.Now()
	attempts := d.Attempts + 1
	if !d.EndpointActive {
		return s.repo.CompleteWebhookDelivery(ctx, d.ID, WebhookAttemptResult{
			Status:        dnotification.WebhookCancelled,
			Attempts:      d.Attempts,
			NextAttemptAt: now,
			LastError:     "endpoint disabled",
		})
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.TargetURL, bytes.NewReader(d.Payload))
	if err != nil {
		return s.recordAttempt(ctx, d, attempts, 0, "", "build request: "+err.Error())
	}
	timestamp := strconv.FormatInt(now.Unix(), 10)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", dnotification.WebhookUserAgent)
	req.Header.Set(dnotification.WebhookTimestampHeader, timestamp)
	req.Header.Set(dnotification.WebhookDeliveryHeader, d.ID)
	req.Header.Set(dnotification.WebhookEventHeader, d.EventType)
	req.Header.Set(dnotification.WebhookSignatureHeader, dnotification.SignWebhookPayload(d.Secret, timestamp, d.Payload))

	resp, err := s.httpClient.Do(req)
	if errors.Is(err, errWebhookAddressRefused) {
		return s.recordAttempt(ctx, d, attempts, 0, "", errWebhookAddressRefused.Error())
	}
	if err != nil {
		return s.recordAttempt(ctx, d, attempts, 0, "", "request failed: "+err.Error())
	}
	defer func() { _ = resp.Body.Close() }()
	// Read a little more than is stored, to see the character at the cut.
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody+utf8.UTFMax))
	body := storableText(string(raw), maxResponseBody)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return s.repo.CompleteWebhookDelivery(ctx, d.ID, WebhookAttemptResult{
			Status:         dnotification.WebhookDelivered,
			Attempts:       attempts,
			NextAttemptAt:  now,
			ResponseStatus: resp.StatusCode,
			ResponseBody:   body,
			DeliveredAt:    &now,
		})
	}
	reason := "non-2xx response"
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		reason = "non-2xx response: redirects are not followed"
	}
	return s.recordAttempt(ctx, d, attempts, resp.StatusCode, body, reason)
}

// recordAttempt schedules a retry or dead-letters the delivery once the
// attempt budget is exhausted (exponential backoff, capped).
func (s *Service) recordAttempt(ctx context.Context, d *dnotification.WebhookDelivery, attempts, status int, body, errMsg string) error {
	now := clock.Now()
	result := WebhookAttemptResult{
		Attempts:       attempts,
		ResponseStatus: status,
		ResponseBody:   body,
		LastError:      storableText(errMsg, maxLastError),
		NextAttemptAt:  now,
	}
	if attempts >= d.MaxAttempts {
		result.Status = dnotification.WebhookDeadLetter
	} else {
		result.Status = dnotification.WebhookRetrying
		result.NextAttemptAt = now.Add(s.backoff(attempts))
	}
	return s.repo.CompleteWebhookDelivery(ctx, d.ID, result)
}

// backoff returns base * 2^(attempts-1), capped at BackoffMax.
func (s *Service) backoff(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	d := s.webhook.BackoffBase
	for i := 1; i < attempts; i++ {
		if d >= s.webhook.BackoffMax/2 {
			return s.webhook.BackoffMax
		}
		d *= 2
	}
	if d > s.webhook.BackoffMax {
		return s.webhook.BackoffMax
	}
	return d
}

// newWebhookSecret returns 32 random bytes hex-encoded.
func newWebhookSecret() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", apperrors.Internal("generate webhook secret: %v", err)
	}
	return hex.EncodeToString(buf), nil
}
