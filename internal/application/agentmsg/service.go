// Package agentmsg implements the agent endpoint registry, agent-to-agent
// messages and direct-connection tickets (KOS-IMP-36).
//
// The caller's identity always comes from the authenticated context. Message
// bodies must never be put into errors, logs, events or audit records.
package agentmsg

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dmsg "github.com/kanbanos/platform/internal/domain/agentmsg"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

const (
	// MaxSocketPath is the longest path that fits sockaddr_un with its NUL.
	MaxSocketPath   = 107
	MaxCapabilities = 32
	DefaultLease    = 60 * time.Second
	MinLease        = 10 * time.Second
	MaxLease        = 10 * time.Minute
	// MaxLiveEndpoints and MaxTopics bound what one identity can register.
	MaxLiveEndpoints = 32
	MaxTopics        = 100

	MaxBodyBytes   = 64 << 10
	DefaultTTL     = 24 * time.Hour
	MaxTTL         = 7 * 24 * time.Hour
	DefaultReceive = 50
	MaxReceive     = 100
	MaxWait        = 30 * time.Second

	TicketTTL = time.Minute

	// wakePoll bounds the delay when a notification is lost; blindPoll is the
	// interval of a process without a notification listener.
	wakePoll  = 5 * time.Second
	blindPoll = time.Second
)

// Limits are the tunable abuse limits.
type Limits struct {
	// RatePerMinute and Burst describe the token bucket of one sender.
	RatePerMinute int
	Burst         int
	// Mailbox is the most unacknowledged messages one identity can hold.
	Mailbox int
}

// DefaultLimits applies where the environment sets nothing valid.
var DefaultLimits = Limits{RatePerMinute: 120, Burst: 60, Mailbox: 1000}

// LimitsFromEnv reads AGENT_MESSAGE_RATE_PER_MINUTE, AGENT_MESSAGE_BURST and
// AGENT_MAILBOX_LIMIT. Values that are not positive integers are ignored.
func LimitsFromEnv() Limits {
	limits := DefaultLimits
	for key, target := range map[string]*int{
		"AGENT_MESSAGE_RATE_PER_MINUTE": &limits.RatePerMinute,
		"AGENT_MESSAGE_BURST":           &limits.Burst,
		"AGENT_MAILBOX_LIMIT":           &limits.Mailbox,
	} {
		if n, err := strconv.Atoi(os.Getenv(key)); err == nil && n > 0 {
			*target = n
		}
	}
	return limits
}

// SendParams is a validated message for the repository. Exactly one of
// IdentityID, EndpointID and Topic is set.
type SendParams struct {
	ID, TenantID, SenderID        string
	IdentityID, EndpointID, Topic string
	Kind                          dmsg.MessageKind
	ReplyTo, TaskID               string
	CorrelationID                 string
	IdempotencyKey                string
	// RequestHash detects an idempotency key reused for another message.
	RequestHash string
	Body        json.RawMessage
	TTL         time.Duration
	Limits      Limits
}

// Repository persists endpoints, topics and messages. Expiry is judged by the
// database clock, so all processes agree on it.
type Repository interface {
	UpsertEndpoint(ctx context.Context, e *dmsg.Endpoint, lease time.Duration, maxLive int) (*dmsg.Endpoint, error)
	ListEndpoints(ctx context.Context, tenantID string, f dmsg.EndpointFilter, page pagination.PageRequest) ([]dmsg.Endpoint, int64, error)
	GetLiveEndpoint(ctx context.Context, tenantID, endpointID string) (*dmsg.Endpoint, error)
	DeleteEndpoint(ctx context.Context, tenantID, identityID, endpointID string) error

	SubscribeTopic(ctx context.Context, tenantID, identityID, topic string, maxTopics int) (*dmsg.TopicSubscription, error)
	UnsubscribeTopic(ctx context.Context, tenantID, identityID, topic string) error
	ListTopics(ctx context.Context, tenantID, identityID string) ([]dmsg.TopicSubscription, error)

	// Send enforces the limits and stores the message atomically.
	Send(ctx context.Context, p SendParams) (*dmsg.Receipt, error)
	// ListPending returns unacknowledged, unexpired messages after cursor.
	ListPending(ctx context.Context, tenantID, recipientID, endpointID string, cursor int64, limit int) ([]dmsg.Message, error)
	Ack(ctx context.Context, tenantID, recipientID, messageID string) (*dmsg.Ack, error)
	// ActiveParty returns an active identity of the tenant.
	ActiveParty(ctx context.Context, tenantID, identityID string) (*dmsg.Party, error)
}

// Enforcer is the authorization boundary (implemented by application/policy).
type Enforcer interface {
	Authorize(ctx context.Context, action, resourceType string, res dpolicy.Resource) dpolicy.Decision
}

// TaskViewer checks that the caller may view a task.
type TaskViewer interface {
	RequireView(ctx context.Context, tenantID, taskID string) error
}

// Wakeups registers for a signal whenever a message for the identity is
// committed. The signal is a hint; the returned function unregisters.
type Wakeups func(identityID string) (<-chan struct{}, func())

// Options carries the optional collaborators.
type Options struct {
	Limits Limits
	// Wakeups is nil in processes without a notification listener; waiting
	// reads then poll.
	Wakeups Wakeups
	// Stopping, when closed, ends waiting reads so the process can shut down.
	Stopping <-chan struct{}
}

// Service implements the messaging use cases.
type Service struct {
	repo     Repository
	enforcer Enforcer
	tasks    TaskViewer
	tickets  ticketSigner
	opts     Options
	now      func() time.Time
}

func NewService(repo Repository, enforcer Enforcer, tasks TaskViewer, authSecret string, opts Options) *Service {
	if opts.Limits == (Limits{}) {
		opts.Limits = DefaultLimits
	}
	return &Service{repo: repo, enforcer: enforcer, tasks: tasks, tickets: newTicketSigner(authSecret), opts: opts, now: clock.Now}
}

// authorize returns the caller when it holds action. Endpoints, topics and
// messages belong to no board, so a membership of any scope counts.
func (s *Service) authorize(ctx context.Context, action string) (appctx.IdentityContext, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok || idn.ID == "" || idn.TenantID == "" {
		return idn, apperrors.Unauthorized("authentication required")
	}
	return idn, apppolicy.DenyError(s.enforcer.Authorize(ctx, action, "agent_message", dpolicy.Resource{
		Type: "agent_message", TenantID: idn.TenantID, AnyMembership: true,
	}))
}

// --- endpoints ---

// PublishInput registers or renews one endpoint of the caller.
type PublishInput struct {
	Kind         dmsg.EndpointKind `json:"kind"`
	Address      string            `json:"address"`
	HostID       string            `json:"host_id"`
	SessionLabel string            `json:"session_label"`
	Capabilities []string          `json:"capabilities"`
	LeaseSeconds int               `json:"lease_seconds"`
}

var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

// Publish creates the endpoint identified by kind, host and session label, or
// replaces it and renews its lease. Repeating the call is the heartbeat.
func (s *Service) Publish(ctx context.Context, in PublishInput) (*dmsg.Endpoint, error) {
	idn, err := s.authorize(ctx, dpolicy.ActionComment)
	if err != nil {
		return nil, err
	}
	switch in.Kind {
	case dmsg.EndpointUDS:
		if err := validateSocketPath(in.Address); err != nil {
			return nil, err
		}
	case dmsg.EndpointRelay:
		if in.Address != "" {
			return nil, apperrors.Validation("a relay endpoint has no address: messages reach it through KanbanOS")
		}
	default:
		return nil, apperrors.Validation("kind must be uds or relay")
	}
	if !tokenPattern.MatchString(in.HostID) {
		return nil, apperrors.Validation("host_id must be 1-128 letters, digits, '.', '_', ':' or '-'")
	}
	if err := validateText("session_label", in.SessionLabel, 128); err != nil {
		return nil, err
	}
	if len(in.Capabilities) > MaxCapabilities {
		return nil, apperrors.Validation("at most %d capabilities are allowed", MaxCapabilities)
	}
	capabilities := []string{}
	for _, c := range in.Capabilities {
		if !tokenPattern.MatchString(c) {
			return nil, apperrors.Validation("capabilities must be 1-128 letters, digits, '.', '_', ':' or '-'")
		}
		if !slices.Contains(capabilities, c) {
			capabilities = append(capabilities, c)
		}
	}
	lease := DefaultLease
	if in.LeaseSeconds != 0 {
		if in.LeaseSeconds < int(MinLease.Seconds()) || in.LeaseSeconds > int(MaxLease.Seconds()) {
			return nil, apperrors.Validation("lease_seconds must be between %d and %d", int(MinLease.Seconds()), int(MaxLease.Seconds()))
		}
		lease = time.Duration(in.LeaseSeconds) * time.Second
	}
	return s.repo.UpsertEndpoint(ctx, &dmsg.Endpoint{
		ID: id.NewID(), TenantID: idn.TenantID, IdentityID: idn.ID, Kind: in.Kind, Address: in.Address,
		HostID: in.HostID, SessionLabel: in.SessionLabel, Capabilities: capabilities,
	}, lease, MaxLiveEndpoints)
}

// Endpoints lists live endpoints of the caller's tenant.
func (s *Service) Endpoints(ctx context.Context, f dmsg.EndpointFilter, page pagination.PageRequest) (pagination.Page[dmsg.Endpoint], error) {
	none := pagination.Page[dmsg.Endpoint]{}
	idn, err := s.authorize(ctx, dpolicy.ActionView)
	if err != nil {
		return none, err
	}
	if err := optionalUUID("identity_id", f.IdentityID); err != nil {
		return none, err
	}
	if f.Kind != "" && !f.Kind.Valid() {
		return none, apperrors.Validation("kind must be uds or relay")
	}
	for name, v := range map[string]string{"username": f.Username, "host_id": f.HostID, "capability": f.Capability} {
		if err := validateText(name, v, 256); err != nil {
			return none, err
		}
	}
	req := page.Normalize()
	items, total, err := s.repo.ListEndpoints(ctx, idn.TenantID, f, req)
	if err != nil {
		return none, err
	}
	return pagination.NewPage(items, total, req), nil
}

// Withdraw removes one of the caller's endpoints.
func (s *Service) Withdraw(ctx context.Context, endpointID string) error {
	idn, err := s.authorize(ctx, dpolicy.ActionView)
	if err != nil {
		return err
	}
	if err := requiredUUID("endpoint id", endpointID); err != nil {
		return err
	}
	return s.repo.DeleteEndpoint(ctx, idn.TenantID, idn.ID, endpointID)
}

// --- topics ---

// SubscribeTopic makes the caller a recipient of messages to topic.
func (s *Service) SubscribeTopic(ctx context.Context, topic string) (*dmsg.TopicSubscription, error) {
	idn, err := s.authorize(ctx, dpolicy.ActionView)
	if err != nil {
		return nil, err
	}
	if err := validateTopic(topic); err != nil {
		return nil, err
	}
	return s.repo.SubscribeTopic(ctx, idn.TenantID, idn.ID, topic, MaxTopics)
}

// UnsubscribeTopic is idempotent.
func (s *Service) UnsubscribeTopic(ctx context.Context, topic string) error {
	idn, err := s.authorize(ctx, dpolicy.ActionView)
	if err != nil {
		return err
	}
	if err := validateTopic(topic); err != nil {
		return err
	}
	return s.repo.UnsubscribeTopic(ctx, idn.TenantID, idn.ID, topic)
}

// Topics lists the caller's topic subscriptions.
func (s *Service) Topics(ctx context.Context) ([]dmsg.TopicSubscription, error) {
	idn, err := s.authorize(ctx, dpolicy.ActionView)
	if err != nil {
		return nil, err
	}
	return s.repo.ListTopics(ctx, idn.TenantID, idn.ID)
}

// --- messages ---

// Target names the recipient; exactly one field must be set.
type Target struct {
	IdentityID string `json:"identity_id,omitempty"`
	EndpointID string `json:"endpoint_id,omitempty"`
	Topic      string `json:"topic,omitempty"`
}

// SendInput is a message to send. There is deliberately no sender field.
type SendInput struct {
	To             Target           `json:"to"`
	Kind           dmsg.MessageKind `json:"kind"`
	ReplyTo        string           `json:"reply_to"`
	CorrelationID  string           `json:"correlation_id"`
	TaskID         string           `json:"task_id"`
	Body           json.RawMessage  `json:"body"`
	TTLSeconds     int              `json:"ttl_seconds"`
	IdempotencyKey string           `json:"idempotency_key"`
}

// Send stores a message for its recipients and wakes them.
func (s *Service) Send(ctx context.Context, in SendInput) (*dmsg.Receipt, error) {
	idn, err := s.authorize(ctx, dpolicy.ActionComment)
	if err != nil {
		return nil, err
	}
	p, err := s.sendParams(idn, in)
	if err != nil {
		return nil, err
	}
	if in.TaskID != "" {
		if err := s.tasks.RequireView(ctx, idn.TenantID, in.TaskID); err != nil {
			return nil, err
		}
	}
	return s.repo.Send(ctx, p)
}

// Normalize validates a message, compacts its body and fills in the default
// time to live. kanbanos-bridge applies the same rules to messages that two
// agents on one host exchange directly.
func (in SendInput) Normalize() (SendInput, error) {
	var none SendInput
	targets := 0
	for _, v := range []string{in.To.IdentityID, in.To.EndpointID, in.To.Topic} {
		if v != "" {
			targets++
		}
	}
	if targets != 1 {
		return none, apperrors.Validation("to must name exactly one of identity_id, endpoint_id and topic")
	}
	if in.To.Topic != "" {
		if err := validateTopic(in.To.Topic); err != nil {
			return none, err
		}
	}
	for name, v := range map[string]string{
		"to.identity_id": in.To.IdentityID, "to.endpoint_id": in.To.EndpointID, "reply_to": in.ReplyTo, "task_id": in.TaskID,
	} {
		if err := optionalUUID(name, v); err != nil {
			return none, err
		}
	}
	if !in.Kind.Valid() {
		return none, apperrors.Validation("kind must be request, reply or event")
	}
	if in.Kind == dmsg.KindReply && in.ReplyTo == "" {
		return none, apperrors.Validation("a reply needs reply_to")
	}
	if err := validateText("correlation_id", in.CorrelationID, 128); err != nil {
		return none, err
	}
	if err := validateText("idempotency_key", in.IdempotencyKey, 128); err != nil {
		return none, err
	}
	ttl := DefaultTTL
	if in.TTLSeconds != 0 {
		if in.TTLSeconds < 1 || in.TTLSeconds > int(MaxTTL.Seconds()) {
			return none, apperrors.Validation("ttl_seconds must be between 1 and %d", int(MaxTTL.Seconds()))
		}
		ttl = time.Duration(in.TTLSeconds) * time.Second
	}
	if len(in.Body) == 0 {
		return none, apperrors.Validation("body is required")
	}
	// The error of a failed parse can quote the body, so it is not passed on.
	var body bytes.Buffer
	if !utf8.Valid(in.Body) || json.Compact(&body, in.Body) != nil {
		return none, apperrors.Validation("body must be valid JSON in UTF-8")
	}
	if body.Len() > MaxBodyBytes {
		return none, apperrors.Validation("body must be at most %d bytes of JSON", MaxBodyBytes)
	}
	in.Body = body.Bytes()
	in.TTLSeconds = int(ttl.Seconds())
	return in, nil
}

func (s *Service) sendParams(idn appctx.IdentityContext, in SendInput) (SendParams, error) {
	var none SendParams
	in, err := in.Normalize()
	if err != nil {
		return none, err
	}
	canonical, err := json.Marshal(in)
	if err != nil {
		return none, apperrors.Validation("message cannot be encoded")
	}
	hash := sha256.Sum256(canonical)
	return SendParams{
		ID: id.NewID(), TenantID: idn.TenantID, SenderID: idn.ID,
		IdentityID: in.To.IdentityID, EndpointID: in.To.EndpointID, Topic: in.To.Topic,
		Kind: in.Kind, ReplyTo: in.ReplyTo, TaskID: in.TaskID, CorrelationID: in.CorrelationID,
		IdempotencyKey: in.IdempotencyKey, RequestHash: hex.EncodeToString(hash[:]),
		Body: in.Body, TTL: time.Duration(in.TTLSeconds) * time.Second, Limits: s.opts.Limits,
	}, nil
}

// ReceiveInput reads the caller's mailbox.
type ReceiveInput struct {
	// Cursor skips messages up to this seq. Zero returns everything that is
	// still unacknowledged, which is how redelivery works.
	Cursor int64
	Limit  int
	// Wait is how long to wait for a message when there is none.
	Wait time.Duration
	// EndpointID leaves out messages addressed to other endpoints of the
	// caller; messages to the identity or a topic are always included.
	EndpointID string
}

// MessagePage is one read of the mailbox, in sequence order.
type MessagePage struct {
	Messages   []dmsg.Message `json:"messages"`
	NextCursor int64          `json:"next_cursor"`
	HasMore    bool           `json:"has_more"`
}

// Receive returns the caller's unacknowledged messages, waiting up to in.Wait
// for the first one. An empty page means the wait ended without a message.
func (s *Service) Receive(ctx context.Context, in ReceiveInput) (*MessagePage, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if in.Cursor < 0 {
		return nil, apperrors.Validation("cursor must be a non-negative integer")
	}
	if in.Wait < 0 || in.Wait > MaxWait {
		return nil, apperrors.Validation("the wait must be between 0 and %d seconds", int(MaxWait.Seconds()))
	}
	if err := optionalUUID("endpoint_id", in.EndpointID); err != nil {
		return nil, err
	}
	if in.Limit <= 0 {
		in.Limit = DefaultReceive
	}
	in.Limit = min(in.Limit, MaxReceive)

	poll := blindPoll
	var wake <-chan struct{}
	if in.Wait > 0 && s.opts.Wakeups != nil {
		// Registered before the first read, so no message falls in between.
		c, unregister := s.opts.Wakeups(idn.ID)
		defer unregister()
		wake, poll = c, wakePoll
	}
	deadline := time.NewTimer(in.Wait)
	defer deadline.Stop()
	for {
		// A new memo per round: a permission revoked meanwhile takes effect.
		page, err := s.read(apppolicy.WithRequestMemo(ctx), in)
		if err != nil || len(page.Messages) > 0 || in.Wait == 0 {
			return page, err
		}
		timer := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-s.opts.Stopping:
			timer.Stop()
			return page, nil
		case <-deadline.C:
			timer.Stop()
			return page, nil
		case <-wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// Stopping reports whether the process is shutting down.
func (s *Service) Stopping() bool {
	select {
	case <-s.opts.Stopping:
		return true
	default:
		return false
	}
}

func (s *Service) read(ctx context.Context, in ReceiveInput) (*MessagePage, error) {
	idn, err := s.authorize(ctx, dpolicy.ActionView)
	if err != nil {
		return nil, err
	}
	items, err := s.repo.ListPending(ctx, idn.TenantID, idn.ID, in.EndpointID, in.Cursor, in.Limit+1)
	if err != nil {
		return nil, err
	}
	page := &MessagePage{Messages: []dmsg.Message{}, NextCursor: in.Cursor, HasMore: len(items) > in.Limit}
	page.Messages = append(page.Messages, items[:min(len(items), in.Limit)]...)
	if n := len(page.Messages); n > 0 {
		page.NextCursor = page.Messages[n-1].Seq
	}
	return page, nil
}

// Ack marks a message of the caller's mailbox as processed. It is idempotent.
func (s *Service) Ack(ctx context.Context, messageID string) (*dmsg.Ack, error) {
	idn, err := s.authorize(ctx, dpolicy.ActionView)
	if err != nil {
		return nil, err
	}
	if err := requiredUUID("message id", messageID); err != nil {
		return nil, err
	}
	return s.repo.Ack(ctx, idn.TenantID, idn.ID, messageID)
}

// --- tickets ---

// IssueTicket returns a short-lived proof of the caller's identity for one
// live endpoint.
func (s *Service) IssueTicket(ctx context.Context, endpointID string) (*dmsg.Ticket, error) {
	idn, err := s.authorize(ctx, dpolicy.ActionComment)
	if err != nil {
		return nil, err
	}
	if err := requiredUUID("endpoint_id", endpointID); err != nil {
		return nil, err
	}
	endpoint, err := s.repo.GetLiveEndpoint(ctx, idn.TenantID, endpointID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	expires := now.Add(TicketTTL).Truncate(time.Second)
	ticket, err := s.tickets.sign(ticketClaims{
		ID: id.NewID(), TenantID: idn.TenantID, SenderID: idn.ID, SenderType: string(idn.Type),
		EndpointID: endpoint.ID, OwnerID: endpoint.IdentityID, IssuedAt: now.Unix(), ExpiresAt: expires.Unix(),
	})
	if err != nil {
		return nil, apperrors.Internal("issue ticket")
	}
	return &dmsg.Ticket{Ticket: ticket, EndpointID: endpoint.ID, ExpiresAt: expires.UTC()}, nil
}

// VerifyTicket checks a ticket presented to one of the caller's endpoints and
// returns who presented it. Every reason for refusal gives the same error.
func (s *Service) VerifyTicket(ctx context.Context, endpointID, ticket string) (*dmsg.VerifiedTicket, error) {
	idn, err := s.authorize(ctx, dpolicy.ActionView)
	if err != nil {
		return nil, err
	}
	refused := apperrors.Forbidden("the ticket is not valid for this endpoint")
	claims, ok := s.tickets.parse(ticket, s.now())
	if !ok || claims.TenantID != idn.TenantID || claims.OwnerID != idn.ID || claims.EndpointID != endpointID {
		return nil, refused
	}
	endpoint, err := s.repo.GetLiveEndpoint(ctx, idn.TenantID, endpointID)
	if err != nil {
		return nil, notFoundAs(err, refused)
	}
	if endpoint.IdentityID != idn.ID {
		return nil, refused
	}
	sender, err := s.repo.ActiveParty(ctx, idn.TenantID, claims.SenderID)
	if err != nil {
		return nil, notFoundAs(err, refused)
	}
	// The sender may have lost the right to send since the ticket was issued.
	if _, err := s.authorize(appctx.WithIdentity(ctx, appctx.IdentityContext{
		ID: claims.SenderID, TenantID: claims.TenantID, Type: appctx.ActorType(claims.SenderType),
	}), dpolicy.ActionComment); err != nil {
		return nil, refused
	}
	return &dmsg.VerifiedTicket{
		TicketID: claims.ID, EndpointID: endpointID, Sender: *sender,
		IssuedAt: time.Unix(claims.IssuedAt, 0).UTC(), ExpiresAt: time.Unix(claims.ExpiresAt, 0).UTC(),
	}, nil
}

func notFoundAs(err, refused error) error {
	if apperrors.Is(err, apperrors.CodeNotFound) {
		return refused
	}
	return err
}

// --- validation ---

// validateSocketPath checks only the shape of a path. The server must never
// open it, or check that it exists: it belongs to another machine.
func validateSocketPath(p string) error {
	if len(p) > MaxSocketPath {
		return apperrors.Validation("address must be at most %d bytes", MaxSocketPath)
	}
	if !strings.HasPrefix(p, "/") || p == "/" || path.Clean(p) != p {
		return apperrors.Validation("address must be an absolute, normalized socket path")
	}
	return validateText("address", p, MaxSocketPath)
}

func validateTopic(topic string) error {
	if !tokenPattern.MatchString(topic) {
		return apperrors.Validation("topic must be 1-128 letters, digits, '.', '_', ':' or '-'")
	}
	return nil
}

func validateText(field, v string, maxBytes int) error {
	if len(v) > maxBytes {
		return apperrors.Validation("%s must be at most %d bytes", field, maxBytes)
	}
	if !utf8.ValidString(v) || strings.ContainsFunc(v, unicode.IsControl) {
		return apperrors.Validation("%s must be printable UTF-8 text", field)
	}
	return nil
}

func optionalUUID(field, v string) error {
	if v == "" {
		return nil
	}
	return requiredUUID(field, v)
}

func requiredUUID(field, v string) error {
	if !id.IsValid(v) {
		return apperrors.Validation("%s must be a UUID", field)
	}
	return nil
}
