package notification

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/clock"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// EmailTLSMode selects how the SMTP connection is protected.
type EmailTLSMode string

const (
	// EmailTLSNone sends in the clear. Only for a local relay or tests.
	EmailTLSNone EmailTLSMode = "none"
	// EmailTLSStartTLS upgrades a plaintext connection (port 587, the default).
	EmailTLSStartTLS EmailTLSMode = "starttls"
	// EmailTLSImplicit dials TLS directly (SMTPS, usually port 465).
	EmailTLSImplicit EmailTLSMode = "tls"
)

// EmailConfig is the SMTP delivery configuration. Host and From are empty
// when email is not configured; Enabled reports that. The password is a
// secret and must never be logged: use Masked for diagnostics.
type EmailConfig struct {
	Host        string
	Port        int
	Username    string
	Password    string
	From        string
	TLSMode     EmailTLSMode
	Timeout     time.Duration
	MaxAttempts int
	BackoffBase time.Duration
	BackoffMax  time.Duration
}

// DefaultEmailConfig returns the production delivery settings. Host and From
// stay empty: email is off until SMTP_HOST and SMTP_FROM are set.
func DefaultEmailConfig() EmailConfig {
	return EmailConfig{
		Port:        587,
		TLSMode:     EmailTLSStartTLS,
		Timeout:     10 * time.Second,
		MaxAttempts: 5,
		BackoffBase: 30 * time.Second,
		BackoffMax:  time.Hour,
	}
}

// withDefaults fills unset tuning fields, keeping Host/From as the on switch.
func (c EmailConfig) withDefaults() EmailConfig {
	d := DefaultEmailConfig()
	if c.Port == 0 {
		c.Port = d.Port
	}
	if c.TLSMode == "" {
		c.TLSMode = d.TLSMode
	}
	if c.Timeout <= 0 {
		c.Timeout = d.Timeout
	}
	if c.MaxAttempts <= 0 {
		c.MaxAttempts = d.MaxAttempts
	}
	if c.BackoffBase <= 0 {
		c.BackoffBase = d.BackoffBase
	}
	if c.BackoffMax <= 0 {
		c.BackoffMax = d.BackoffMax
	}
	return c
}

// Enabled reports whether enough is configured to send: a host and a sender.
func (c EmailConfig) Enabled() bool { return c.Host != "" && c.From != "" }

// Masked returns a copy safe to log or return: the password is replaced.
func (c EmailConfig) Masked() EmailConfig {
	if c.Password != "" {
		c.Password = "****"
	}
	return c
}

// EmailConfigFromEnv reads and validates the SMTP settings. An empty
// SMTP_HOST disables email and returns the defaults. getenv is os.Getenv in
// production and a map lookup in tests.
func EmailConfigFromEnv(getenv func(string) string) (EmailConfig, error) {
	cfg := DefaultEmailConfig()
	cfg.Host = strings.TrimSpace(getenv("SMTP_HOST"))
	cfg.Username = getenv("SMTP_USERNAME")
	cfg.Password = getenv("SMTP_PASSWORD")
	cfg.From = strings.TrimSpace(getenv("SMTP_FROM"))
	if cfg.Host == "" {
		return cfg, nil
	}

	port, err := envInt(getenv, "SMTP_PORT", cfg.Port)
	if err != nil {
		return EmailConfig{}, fmt.Errorf("SMTP_PORT: %w", err)
	}
	if port < 1 || port > 65535 {
		return EmailConfig{}, fmt.Errorf("SMTP_PORT: %d is not a valid port", port)
	}
	cfg.Port = port

	switch raw := strings.ToLower(strings.TrimSpace(getenv("SMTP_TLS_MODE"))); raw {
	case "", string(EmailTLSStartTLS):
		cfg.TLSMode = EmailTLSStartTLS
	case string(EmailTLSNone):
		cfg.TLSMode = EmailTLSNone
	case string(EmailTLSImplicit), "implicit", "smtps":
		cfg.TLSMode = EmailTLSImplicit
	default:
		return EmailConfig{}, fmt.Errorf("SMTP_TLS_MODE: %q is not one of none, starttls, tls", raw)
	}

	if cfg.From == "" {
		return EmailConfig{}, errors.New("SMTP_FROM is required when SMTP_HOST is set")
	}
	addr, err := mail.ParseAddress(cfg.From)
	if err != nil || !strings.Contains(addr.Address, "@") {
		return EmailConfig{}, fmt.Errorf("SMTP_FROM: %q is not an email address", cfg.From)
	}
	if cfg.Username == "" && cfg.Password != "" {
		return EmailConfig{}, errors.New("SMTP_PASSWORD is set without SMTP_USERNAME")
	}

	if cfg.Timeout, err = envDurationSetting(getenv, "SMTP_TIMEOUT", cfg.Timeout); err != nil {
		return EmailConfig{}, err
	}
	if cfg.MaxAttempts, err = envInt(getenv, "EMAIL_MAX_ATTEMPTS", cfg.MaxAttempts); err != nil {
		return EmailConfig{}, fmt.Errorf("EMAIL_MAX_ATTEMPTS: %w", err)
	}
	if cfg.MaxAttempts < 1 {
		return EmailConfig{}, errors.New("EMAIL_MAX_ATTEMPTS must be at least 1")
	}
	if cfg.BackoffBase, err = envDurationSetting(getenv, "EMAIL_BACKOFF_BASE", cfg.BackoffBase); err != nil {
		return EmailConfig{}, err
	}
	if cfg.BackoffMax, err = envDurationSetting(getenv, "EMAIL_BACKOFF_MAX", cfg.BackoffMax); err != nil {
		return EmailConfig{}, err
	}
	if cfg.BackoffMax < cfg.BackoffBase {
		return EmailConfig{}, errors.New("EMAIL_BACKOFF_MAX must not be smaller than EMAIL_BACKOFF_BASE")
	}
	return cfg, nil
}

// envInt parses an optional integer setting, falling back to def.
func envInt(getenv func(string) string, key string, def int) (int, error) {
	raw := strings.TrimSpace(getenv(key))
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%q is not an integer", raw)
	}
	return n, nil
}

// envDurationSetting parses an optional positive Go duration, falling back to
// def. A non-positive value is rejected rather than silently disabled.
func envDurationSetting(getenv func(string) string, key string, def time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(getenv(key))
	if raw == "" {
		return def, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%s: %q is not a duration", key, raw)
	}
	if d <= 0 {
		return 0, fmt.Errorf("%s must be positive", key)
	}
	return d, nil
}

// EmailMessage is one rendered email ready to send.
type EmailMessage struct {
	To      string
	Subject string
	Text    string
	HTML    string
}

// EmailSender delivers one message. It must honour ctx cancellation and
// return an error that IsPermanentEmailError can classify.
type EmailSender interface {
	Send(ctx context.Context, msg EmailMessage) error
}

// EmailResolver maps a recipient identity to its email address. It returns an
// empty address (and no error) when the identity has none.
type EmailResolver func(ctx context.Context, tenantID, identityID string) (string, error)

// EmailError carries whether a send failure is worth retrying. SMTP 4xx
// replies, timeouts and connection errors are transient; 5xx replies and
// authentication failures are permanent.
type EmailError struct {
	Err       error
	Permanent bool
}

func (e *EmailError) Error() string { return e.Err.Error() }
func (e *EmailError) Unwrap() error { return e.Err }

// IsPermanentEmailError reports whether err should be dead-lettered instead of
// retried.
func IsPermanentEmailError(err error) bool {
	var emailErr *EmailError
	return errors.As(err, &emailErr) && emailErr.Permanent
}

func permanentEmailError(format string, args ...any) error {
	return &EmailError{Err: fmt.Errorf(format, args...), Permanent: true}
}

func transientEmailError(format string, args ...any) error {
	return &EmailError{Err: fmt.Errorf(format, args...)}
}

// classifySMTPError marks 5xx SMTP replies permanent and everything else
// transient (4xx replies, network failures, timeouts).
func classifySMTPError(prefix string, err error) error {
	var tp *textproto.Error
	if errors.As(err, &tp) && tp.Code >= 500 {
		return &EmailError{Err: fmt.Errorf("%s: %w", prefix, err), Permanent: true}
	}
	return &EmailError{Err: fmt.Errorf("%s: %w", prefix, err)}
}

// SMTPSender delivers email over SMTP using net/smtp.
type SMTPSender struct {
	cfg EmailConfig
}

// NewSMTPSender returns a sender for cfg. Sending refuses when the config is
// not enabled.
func NewSMTPSender(cfg EmailConfig) *SMTPSender { return &SMTPSender{cfg: cfg} }

// Config returns the sender's configuration (with the real password).
func (s *SMTPSender) Config() EmailConfig { return s.cfg }

// Send dials the SMTP server, optionally upgrades to TLS, authenticates and
// delivers msg. The context deadline (or Timeout) bounds the whole exchange.
func (s *SMTPSender) Send(ctx context.Context, msg EmailMessage) error {
	cfg := s.cfg
	if !cfg.Enabled() {
		return permanentEmailError("email is not configured")
	}
	to, err := mail.ParseAddress(msg.To)
	if err != nil {
		return permanentEmailError("invalid recipient %q: %v", msg.To, err)
	}
	from, err := mail.ParseAddress(cfg.From)
	if err != nil {
		return permanentEmailError("invalid sender %q: %v", cfg.From, err)
	}
	deadline := time.Now().Add(cfg.Timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}

	dialer := &net.Dialer{Timeout: cfg.Timeout}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)))
	if err != nil {
		return transientEmailError("smtp dial %s: %v", cfg.Host, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(deadline)

	// Unblock a blocked SMTP read/write when the context is cancelled; the
	// deadline alone only covers timeouts. The watcher holds the raw
	// connection, not the TLS wrapper assigned below.
	watchConn := conn
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-ctx.Done():
			_ = watchConn.SetDeadline(time.Now())
		case <-stop:
		}
	}()

	if cfg.TLSMode == EmailTLSImplicit {
		tlsConn := tls.Client(conn, &tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return transientEmailError("smtp tls handshake: %v", err)
		}
		conn = tlsConn
	}

	client, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		return classifySMTPError("smtp greeting", err)
	}
	defer func() { _ = client.Close() }()

	if cfg.TLSMode == EmailTLSStartTLS {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return transientEmailError("smtp server does not offer STARTTLS")
		}
		if err := client.StartTLS(&tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12}); err != nil {
			return classifySMTPError("smtp starttls", err)
		}
	}
	if cfg.Username != "" {
		auth := smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)
		if err := client.Auth(auth); err != nil {
			return &EmailError{Err: fmt.Errorf("smtp auth: %w", err), Permanent: true}
		}
	}
	if err := client.Mail(from.Address); err != nil {
		return classifySMTPError("smtp mail from", err)
	}
	if err := client.Rcpt(to.Address); err != nil {
		return classifySMTPError("smtp rcpt to", err)
	}
	w, err := client.Data()
	if err != nil {
		return classifySMTPError("smtp data", err)
	}
	if _, err := w.Write(buildEmailMIME(cfg.From, msg, time.Now())); err != nil {
		_ = w.Close()
		return transientEmailError("smtp write body: %v", err)
	}
	if err := w.Close(); err != nil {
		return classifySMTPError("smtp close body", err)
	}
	if err := client.Quit(); err != nil {
		return classifySMTPError("smtp quit", err)
	}
	return nil
}

// EmailRepository is the persistence surface for queued email deliveries. It
// is embedded in Repository so the notification service keeps one dependency.
type EmailRepository interface {
	CreateEmailDeliveries(ctx context.Context, deliveries []dnotification.EmailDelivery) error
	ClaimEmailDeliveries(ctx context.Context, now time.Time, limit int) ([]dnotification.EmailDelivery, error)
	CompleteEmailDelivery(ctx context.Context, id string, result EmailAttemptResult) error
	GetEmailDelivery(ctx context.Context, tenantID, deliveryID string, scope dpolicy.ReadScope) (*dnotification.EmailDelivery, error)
	ListEmailDeliveries(ctx context.Context, tenantID, recipientID string, scope dpolicy.ReadScope, page pagination.PageRequest) ([]dnotification.EmailDelivery, int64, error)
}

// EmailAttemptResult records the outcome of one delivery attempt.
type EmailAttemptResult struct {
	Status        dnotification.EmailDeliveryStatus
	Attempts      int
	NextAttemptAt time.Time
	LastError     string
	DeliveredAt   *time.Time
}

// WithEmailConfig sets the SMTP configuration used for routing decisions.
func WithEmailConfig(cfg EmailConfig) Option {
	return func(s *Service) { s.email = cfg.withDefaults() }
}

// WithEmailSender injects the sender used by DeliverDueEmails.
func WithEmailSender(sender EmailSender) Option {
	return func(s *Service) { s.emailSender = sender }
}

// WithEmailResolver injects the identity-to-address lookup used when routing.
func WithEmailResolver(resolver EmailResolver) Option {
	return func(s *Service) { s.emailResolver = resolver }
}

// wantsEmail decides whether a recipient opted in to email for one event.
// An explicit preference for the type/channel wins; otherwise an enabled rule
// whose channels include email opts in. With no preference and no such rule
// email stays off, so addresses are never mailed unsolicited.
func (s *Service) wantsEmail(ctx context.Context, tenantID, recipientID, eventType, notifType string) (bool, error) {
	prefs, err := s.repo.ListPreferences(ctx, tenantID, recipientID)
	if err != nil {
		return false, err
	}
	for _, p := range prefs {
		if p.Channel != dnotification.ChannelEmail {
			continue
		}
		if p.EventType == eventType || p.EventType == notifType {
			return p.Enabled, nil
		}
	}
	rules, err := s.repo.ListRules(ctx, tenantID, recipientID)
	if err != nil {
		return false, err
	}
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		if len(r.EventTypes) > 0 && !containsString(r.EventTypes, eventType) && !containsString(r.EventTypes, notifType) {
			continue
		}
		for _, ch := range r.Channels {
			if ch == dnotification.ChannelEmail {
				return true, nil
			}
		}
	}
	return false, nil
}

func containsString(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

// enqueueEmail renders and stores one delivery when email routing applies.
// Storing the same id again does nothing. It never sends: the worker drains
// the queue outside any transaction.
func (s *Service) enqueueEmail(ctx context.Context, id, tenantID, recipientID, eventType, notifType, title, body, resourceType, resourceID string) error {
	if !s.email.Enabled() || s.emailResolver == nil {
		return nil
	}
	wanted, err := s.wantsEmail(ctx, tenantID, recipientID, eventType, notifType)
	if err != nil || !wanted {
		return err
	}
	address, err := s.emailResolver(ctx, tenantID, recipientID)
	if err != nil || address == "" {
		return err
	}
	rendered := RenderEmail(EmailTemplateData{
		Title: title, Body: body, ResourceType: resourceType, ResourceID: resourceID,
	})
	now := clock.Now()
	d := dnotification.EmailDelivery{
		ID:            id,
		TenantID:      tenantID,
		RecipientID:   recipientID,
		ToAddress:     address,
		EventType:     notifType,
		Subject:       rendered.Subject,
		TextBody:      rendered.Text,
		HTMLBody:      rendered.HTML,
		Status:        dnotification.EmailPending,
		MaxAttempts:   s.email.MaxAttempts,
		NextAttemptAt: now,
		CreatedAt:     now,
		UpdatedAt:     now,
		ResourceType:  resourceType,
		ResourceID:    resourceID,
	}
	return s.repo.CreateEmailDeliveries(ctx, []dnotification.EmailDelivery{d})
}

// DeliverDueEmails claims due email deliveries and sends them. It runs in the
// worker, outside any transaction, and returns how many were processed. With
// no sender configured it is a no-op. As with webhooks, one delivery that
// cannot be recorded does not stop the others.
func (s *Service) DeliverDueEmails(ctx context.Context, limit int) (int, error) {
	if s.emailSender == nil {
		return 0, nil
	}
	if limit <= 0 {
		limit = 20
	}
	claimed, err := s.repo.ClaimEmailDeliveries(ctx, clock.Now(), limit)
	if err != nil {
		return 0, err
	}
	return deliverEach(ctx, claimed, emailConcurrency, s.deliverOneEmail)
}

// deliverOneEmail sends one claimed delivery and records the outcome. A
// permanent failure or an exhausted attempt budget dead-letters it; anything
// else is retried with exponential backoff. An email about something that the
// recipient may not read (any more) is cancelled before every attempt.
func (s *Service) deliverOneEmail(ctx context.Context, d *dnotification.EmailDelivery) error {
	attempts := d.Attempts + 1
	readable, err := s.mayReceive(ctx, d.TenantID, d.RecipientID, d.ResourceType, d.ResourceID)
	if err != nil && !deliveryStopped(ctx) {
		return err // it is due again when its lease ends
	}
	if err == nil && readable {
		err = s.emailSender.Send(ctx, EmailMessage{
			To: d.ToAddress, Subject: d.Subject, Text: d.TextBody, HTML: d.HTMLBody,
		})
	}
	if err != nil && deliveryStopped(ctx) {
		return errDeliveryStopped
	}
	now := clock.Now()
	ctx, cancel := recordContext(ctx)
	defer cancel()
	if err == nil && !readable {
		return s.repo.CompleteEmailDelivery(ctx, d.ID, EmailAttemptResult{
			Status: dnotification.EmailCancelled, Attempts: d.Attempts, NextAttemptAt: now,
			LastError: "the recipient may not read what the email is about",
		})
	}
	if err == nil {
		return s.repo.CompleteEmailDelivery(ctx, d.ID, EmailAttemptResult{
			Status: dnotification.EmailDelivered, Attempts: attempts, NextAttemptAt: now, DeliveredAt: &now,
		})
	}
	result := EmailAttemptResult{Attempts: attempts, LastError: storableText(err.Error(), maxLastError), NextAttemptAt: now}
	if IsPermanentEmailError(err) || attempts >= d.MaxAttempts {
		result.Status = dnotification.EmailDeadLetter
	} else {
		result.Status = dnotification.EmailRetrying
		result.NextAttemptAt = now.Add(s.emailBackoff(attempts))
	}
	return s.repo.CompleteEmailDelivery(ctx, d.ID, result)
}

// emailBackoff returns base * 2^(attempts-1), capped at BackoffMax.
func (s *Service) emailBackoff(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	d := s.email.BackoffBase
	if d <= 0 {
		d = DefaultEmailConfig().BackoffBase
	}
	max := s.email.BackoffMax
	if max <= 0 {
		max = DefaultEmailConfig().BackoffMax
	}
	for i := 1; i < attempts; i++ {
		if d >= max/2 {
			return max
		}
		d *= 2
	}
	if d > max {
		return max
	}
	return d
}

// ListEmailDeliveries returns the caller's own delivery records, newest
// first. Email carries personal addresses, so the audit view is
// recipient-scoped like the inbox.
func (s *Service) ListEmailDeliveries(ctx context.Context, tenantID, recipientID string, page pagination.PageRequest) (pagination.Page[dnotification.EmailDelivery], error) {
	scope, err := s.requireRecipient(ctx, tenantID, recipientID)
	if err != nil {
		return pagination.Page[dnotification.EmailDelivery]{}, err
	}
	items, total, err := s.repo.ListEmailDeliveries(ctx, tenantID, recipientID, scope, page.Normalize())
	if err != nil {
		return pagination.Page[dnotification.EmailDelivery]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

// GetEmailDelivery returns one of the caller's delivery records.
func (s *Service) GetEmailDelivery(ctx context.Context, tenantID, recipientID, deliveryID string) (*dnotification.EmailDelivery, error) {
	scope, err := s.requireRecipient(ctx, tenantID, recipientID)
	if err != nil {
		return nil, err
	}
	d, err := s.repo.GetEmailDelivery(ctx, tenantID, deliveryID, scope)
	if err != nil {
		return nil, err
	}
	if d.RecipientID != recipientID {
		// Keep a foreign delivery indistinguishable from a missing one.
		return nil, apperrors.NotFound("email delivery")
	}
	return d, nil
}
