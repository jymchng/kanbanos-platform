package notification_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	appnotification "github.com/kanbanos/platform/internal/application/notification"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

func envFrom(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestEmailConfigFromEnv(t *testing.T) {
	t.Run("disabled without a host", func(t *testing.T) {
		cfg, err := appnotification.EmailConfigFromEnv(envFrom(map[string]string{"SMTP_FROM": "n@example.test"}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Enabled() {
			t.Fatal("email must be disabled without SMTP_HOST")
		}
	})

	t.Run("defaults", func(t *testing.T) {
		cfg, err := appnotification.EmailConfigFromEnv(envFrom(map[string]string{
			"SMTP_HOST": "smtp.example.test", "SMTP_FROM": "KanbanOS <n@example.test>",
		}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !cfg.Enabled() || cfg.Port != 587 || cfg.TLSMode != appnotification.EmailTLSStartTLS {
			t.Fatalf("unexpected defaults: %+v", cfg.Masked())
		}
		if cfg.Timeout != 10*time.Second || cfg.MaxAttempts != 5 {
			t.Fatalf("unexpected retry defaults: %+v", cfg.Masked())
		}
	})

	t.Run("full override", func(t *testing.T) {
		cfg, err := appnotification.EmailConfigFromEnv(envFrom(map[string]string{
			"SMTP_HOST": "smtp.example.test", "SMTP_PORT": "465", "SMTP_USERNAME": "u",
			"SMTP_PASSWORD": "p", "SMTP_FROM": "n@example.test", "SMTP_TLS_MODE": "tls",
			"SMTP_TIMEOUT": "3s", "EMAIL_MAX_ATTEMPTS": "2",
			"EMAIL_BACKOFF_BASE": "1s", "EMAIL_BACKOFF_MAX": "4s",
		}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Port != 465 || cfg.TLSMode != appnotification.EmailTLSImplicit || cfg.Timeout != 3*time.Second ||
			cfg.MaxAttempts != 2 || cfg.BackoffBase != time.Second || cfg.BackoffMax != 4*time.Second {
			t.Fatalf("override not applied: %+v", cfg.Masked())
		}
	})

	invalid := map[string]map[string]string{
		"missing from":           {"SMTP_HOST": "h"},
		"bad from":               {"SMTP_HOST": "h", "SMTP_FROM": "not-an-address"},
		"bad port":               {"SMTP_HOST": "h", "SMTP_FROM": "n@example.test", "SMTP_PORT": "0"},
		"non-numeric port":       {"SMTP_HOST": "h", "SMTP_FROM": "n@example.test", "SMTP_PORT": "smtp"},
		"unknown tls":            {"SMTP_HOST": "h", "SMTP_FROM": "n@example.test", "SMTP_TLS_MODE": "ssl3"},
		"password without user":  {"SMTP_HOST": "h", "SMTP_FROM": "n@example.test", "SMTP_PASSWORD": "p"},
		"bad timeout":            {"SMTP_HOST": "h", "SMTP_FROM": "n@example.test", "SMTP_TIMEOUT": "soon"},
		"zero attempts":          {"SMTP_HOST": "h", "SMTP_FROM": "n@example.test", "EMAIL_MAX_ATTEMPTS": "0"},
		"backoff max below base": {"SMTP_HOST": "h", "SMTP_FROM": "n@example.test", "EMAIL_BACKOFF_BASE": "10s", "EMAIL_BACKOFF_MAX": "1s"},
	}
	for name, env := range invalid {
		t.Run(name, func(t *testing.T) {
			if _, err := appnotification.EmailConfigFromEnv(envFrom(env)); err == nil {
				t.Fatal("expected a validation error")
			}
		})
	}
}

func TestEmailConfigMaskedHidesPassword(t *testing.T) {
	cfg := appnotification.DefaultEmailConfig()
	cfg.Host, cfg.From, cfg.Username, cfg.Password = "smtp.example.test", "n@example.test", "user", "s3cret"
	masked := cfg.Masked()
	if masked.Password == cfg.Password || strings.Contains(masked.Password, "s3cret") {
		t.Fatalf("masked password = %q", masked.Password)
	}
	if strings.Contains(fmt.Sprintf("%+v", masked), "s3cret") {
		t.Fatal("masked config must not contain the password anywhere")
	}
	if cfg.Password != "s3cret" {
		t.Fatal("Masked must not mutate the original")
	}
}

func TestRenderEmailEscapesHTML(t *testing.T) {
	rendered := appnotification.RenderEmail(appnotification.EmailTemplateData{
		Title: "Task <assigned>", Body: "Use <b>this</b> & that", ResourceType: "task", ResourceID: "t1",
	})
	if !strings.Contains(rendered.Text, "Task <assigned>") || !strings.Contains(rendered.Text, "Use <b>this</b> & that") {
		t.Fatalf("text body not plain: %q", rendered.Text)
	}
	if strings.Contains(rendered.HTML, "<assigned>") || strings.Contains(rendered.HTML, "<b>this</b>") {
		t.Fatalf("html body must escape interpolated values: %q", rendered.HTML)
	}
	if !strings.Contains(rendered.HTML, "&lt;assigned&gt;") || !strings.Contains(rendered.HTML, "task/t1") {
		t.Fatalf("html body missing escaped content: %q", rendered.HTML)
	}
	if rendered.Subject != "Task <assigned>" {
		t.Fatalf("subject = %q", rendered.Subject)
	}
}

func senderConfig(host string, port int) appnotification.EmailConfig {
	cfg := appnotification.DefaultEmailConfig()
	cfg.Host, cfg.Port, cfg.From = host, port, "KanbanOS <notify@kanbanos.test>"
	cfg.Username, cfg.Password = "user", "pass"
	cfg.TLSMode = appnotification.EmailTLSNone
	cfg.Timeout = 2 * time.Second
	return cfg
}

func TestSMTPSenderDelivers(t *testing.T) {
	server := newSMTPTestServer(t, "user", "pass", false)
	host, port := server.hostPort()
	sender := appnotification.NewSMTPSender(senderConfig(host, port))
	if err := sender.Send(context.Background(), appnotification.EmailMessage{
		To: "someone@example.test", Subject: "Test subject", Text: "plain body", HTML: "<p>html body</p>",
	}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	messages := server.received()
	if len(messages) != 1 {
		t.Fatalf("server received %d messages, want 1", len(messages))
	}
	raw := messages[0].Data
	for _, want := range []string{"Subject: Test subject", "plain body", "<p>html body</p>", "multipart/alternative"} {
		if !strings.Contains(raw, want) {
			t.Errorf("message missing %q:\n%s", want, raw)
		}
	}
}

func TestSMTPSenderAuthFailureIsPermanent(t *testing.T) {
	server := newSMTPTestServer(t, "user", "right-pass", false)
	host, port := server.hostPort()
	cfg := senderConfig(host, port)
	cfg.Password = "wrong-pass"
	err := appnotification.NewSMTPSender(cfg).Send(context.Background(), appnotification.EmailMessage{
		To: "someone@example.test", Subject: "s", Text: "t",
	})
	if err == nil {
		t.Fatal("expected an auth error")
	}
	if !appnotification.IsPermanentEmailError(err) {
		t.Fatalf("auth failure must be permanent, got %v", err)
	}
}

func TestSMTPSenderTimeoutIsTransient(t *testing.T) {
	server := newSMTPTestServer(t, "", "", true)
	host, port := server.hostPort()
	cfg := senderConfig(host, port)
	cfg.Username, cfg.Password = "", ""
	cfg.Timeout = 150 * time.Millisecond
	start := time.Now()
	err := appnotification.NewSMTPSender(cfg).Send(context.Background(), appnotification.EmailMessage{
		To: "someone@example.test", Subject: "s", Text: "t",
	})
	if err == nil {
		t.Fatal("expected a timeout")
	}
	if appnotification.IsPermanentEmailError(err) {
		t.Fatalf("a timeout must be retried, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("send took %v, timeout was not honoured", elapsed)
	}
}

// fakeSender fails the queued attempts in order, then succeeds.
type fakeSender struct {
	errs []error
	sent []appnotification.EmailMessage
}

func (s *fakeSender) Send(_ context.Context, msg appnotification.EmailMessage) error {
	s.sent = append(s.sent, msg)
	if len(s.errs) == 0 {
		return nil
	}
	err := s.errs[0]
	s.errs = s.errs[1:]
	return err
}

func queuedEmail(id string, attempts, max int) dnotification.EmailDelivery {
	return dnotification.EmailDelivery{
		ID: id, TenantID: "t1", RecipientID: "u1", ToAddress: "u@example.test",
		EventType: dnotification.EventAssigned, Subject: "Subject", TextBody: "text", HTMLBody: "<p>text</p>",
		Status: dnotification.EmailPending, Attempts: attempts, MaxAttempts: max, NextAttemptAt: time.Now(),
	}
}

func TestDeliverDueEmailsRetriesThenSucceeds(t *testing.T) {
	repo := &fakeRepo{claimedEmails: []dnotification.EmailDelivery{queuedEmail("d1", 0, 3)}}
	sender := &fakeSender{errs: []error{errors.New("connection reset")}}
	svc := appnotification.NewService(repo, testPolicy(),
		appnotification.WithEmailConfig(appnotification.DefaultEmailConfig()),
		appnotification.WithEmailSender(sender))

	if n, err := svc.DeliverDueEmails(context.Background(), 10); err != nil || n != 1 {
		t.Fatalf("first deliver = %d, %v", n, err)
	}
	if len(repo.completedEmails) != 1 || repo.completedEmails[0].Result.Status != dnotification.EmailRetrying {
		t.Fatalf("first attempt must retry: %+v", repo.completedEmails)
	}
	if !repo.completedEmails[0].Result.NextAttemptAt.After(time.Now().Add(-time.Second)) {
		t.Fatalf("retry must be scheduled in the future: %+v", repo.completedEmails[0].Result)
	}

	repo.claimedEmails[0].Attempts = 1
	if n, err := svc.DeliverDueEmails(context.Background(), 10); err != nil || n != 1 {
		t.Fatalf("second deliver = %d, %v", n, err)
	}
	if len(repo.completedEmails) != 2 || repo.completedEmails[1].Result.Status != dnotification.EmailDelivered {
		t.Fatalf("second attempt must deliver: %+v", repo.completedEmails)
	}
	if repo.completedEmails[1].Result.DeliveredAt == nil {
		t.Fatal("delivered attempt must record delivered_at")
	}
	if len(sender.sent) != 2 {
		t.Fatalf("sender calls = %d, want 2", len(sender.sent))
	}
}

func TestDeliverDueEmailsDeadLettersPermanentFailure(t *testing.T) {
	repo := &fakeRepo{claimedEmails: []dnotification.EmailDelivery{queuedEmail("d1", 0, 5)}}
	sender := &fakeSender{errs: []error{&appnotification.EmailError{Err: errors.New("535 auth"), Permanent: true}}}
	svc := appnotification.NewService(repo, testPolicy(),
		appnotification.WithEmailConfig(appnotification.DefaultEmailConfig()),
		appnotification.WithEmailSender(sender))
	if _, err := svc.DeliverDueEmails(context.Background(), 10); err != nil {
		t.Fatalf("deliver: %v", err)
	}
	if len(repo.completedEmails) != 1 || repo.completedEmails[0].Result.Status != dnotification.EmailDeadLetter {
		t.Fatalf("permanent failure must dead-letter: %+v", repo.completedEmails)
	}
}

func TestDeliverDueEmailsDeadLettersExhaustedBudget(t *testing.T) {
	repo := &fakeRepo{claimedEmails: []dnotification.EmailDelivery{queuedEmail("d1", 2, 3)}}
	sender := &fakeSender{errs: []error{errors.New("timeout")}}
	svc := appnotification.NewService(repo, testPolicy(),
		appnotification.WithEmailConfig(appnotification.DefaultEmailConfig()),
		appnotification.WithEmailSender(sender))
	if _, err := svc.DeliverDueEmails(context.Background(), 10); err != nil {
		t.Fatalf("deliver: %v", err)
	}
	if len(repo.completedEmails) != 1 || repo.completedEmails[0].Result.Status != dnotification.EmailDeadLetter {
		t.Fatalf("exhausted budget must dead-letter: %+v", repo.completedEmails)
	}
}

func emailService(repo *fakeRepo, resolver appnotification.EmailResolver, opts ...appnotification.Option) *appnotification.Service {
	cfg := appnotification.DefaultEmailConfig()
	cfg.Host, cfg.From = "smtp.example.test", "n@example.test"
	options := []appnotification.Option{
		appnotification.WithEmailConfig(cfg),
		appnotification.WithEmailResolver(resolver),
	}
	options = append(options, opts...)
	return appnotification.NewService(repo, testPolicy(), options...)
}

func fixedResolver(address string) appnotification.EmailResolver {
	return func(context.Context, string, string) (string, error) { return address, nil }
}

func TestDispatchEventRoutesEmailToOptedInRecipient(t *testing.T) {
	repo := &fakeRepo{rules: []dnotification.Rule{{
		ID: "r1", TenantID: "t1", OwnerID: "u1", Enabled: true,
		Channels: []dnotification.Channel{dnotification.ChannelEmail},
	}}}
	svc := emailService(repo, fixedResolver("user@example.test"))
	if err := svc.DispatchEvent(context.Background(), map[string]any{
		"assignee_ids": []any{"u1"}, "title": "Fix it",
	}, "t1", "task.assigned", "task", "task1"); err != nil {
		t.Fatalf("DispatchEvent: %v", err)
	}
	if len(repo.emails) != 1 {
		t.Fatalf("email deliveries = %d, want 1", len(repo.emails))
	}
	got := repo.emails[0]
	if got.ToAddress != "user@example.test" || got.RecipientID != "u1" || got.EventType != dnotification.EventAssigned {
		t.Fatalf("unexpected delivery: %+v", got)
	}
	if got.Subject != "Task assigned to you" || !strings.Contains(got.TextBody, "Fix it") || !strings.Contains(got.HTMLBody, "Fix it") {
		t.Fatalf("unexpected rendered content: %+v", got)
	}
	if len(repo.created) != 1 {
		t.Fatalf("in-app notification should still be created, got %d", len(repo.created))
	}
}

func TestDispatchEventDoesNotEmailWithoutOptIn(t *testing.T) {
	t.Run("no rules", func(t *testing.T) {
		repo := &fakeRepo{}
		svc := emailService(repo, fixedResolver("user@example.test"))
		if err := svc.DispatchEvent(context.Background(), map[string]any{"assignee_ids": []any{"u1"}}, "t1", "task.assigned", "task", "task1"); err != nil {
			t.Fatalf("DispatchEvent: %v", err)
		}
		if len(repo.emails) != 0 {
			t.Fatalf("email is opt-in, got %d deliveries", len(repo.emails))
		}
	})

	t.Run("rule without the email channel", func(t *testing.T) {
		repo := &fakeRepo{rules: []dnotification.Rule{{
			ID: "r1", TenantID: "t1", OwnerID: "u1", Enabled: true,
			Channels: []dnotification.Channel{dnotification.ChannelInApp},
		}}}
		svc := emailService(repo, fixedResolver("user@example.test"))
		if err := svc.DispatchEvent(context.Background(), map[string]any{"assignee_ids": []any{"u1"}}, "t1", "task.assigned", "task", "task1"); err != nil {
			t.Fatalf("DispatchEvent: %v", err)
		}
		if len(repo.emails) != 0 {
			t.Fatalf("got %d deliveries, want none", len(repo.emails))
		}
	})

	t.Run("explicit preference disables email", func(t *testing.T) {
		repo := &fakeRepo{
			rules: []dnotification.Rule{{ID: "r1", TenantID: "t1", OwnerID: "u1", Enabled: true, Channels: []dnotification.Channel{dnotification.ChannelEmail}}},
			preferences: map[string][]dnotification.Preference{
				"u1": {{EventType: dnotification.EventAssigned, Channel: dnotification.ChannelEmail, Enabled: false}},
			},
		}
		svc := emailService(repo, fixedResolver("user@example.test"))
		if err := svc.DispatchEvent(context.Background(), map[string]any{"assignee_ids": []any{"u1"}}, "t1", "task.assigned", "task", "task1"); err != nil {
			t.Fatalf("DispatchEvent: %v", err)
		}
		if len(repo.emails) != 0 {
			t.Fatalf("a disabled preference must win, got %d deliveries", len(repo.emails))
		}
	})

	t.Run("no address", func(t *testing.T) {
		repo := &fakeRepo{rules: []dnotification.Rule{{ID: "r1", TenantID: "t1", OwnerID: "u1", Enabled: true, Channels: []dnotification.Channel{dnotification.ChannelEmail}}}}
		svc := emailService(repo, fixedResolver(""))
		if err := svc.DispatchEvent(context.Background(), map[string]any{"assignee_ids": []any{"u1"}}, "t1", "task.assigned", "task", "task1"); err != nil {
			t.Fatalf("DispatchEvent: %v", err)
		}
		if len(repo.emails) != 0 {
			t.Fatalf("got %d deliveries, want none without an address", len(repo.emails))
		}
	})
}

func TestDispatchEventEmailIndependentOfInAppPreference(t *testing.T) {
	repo := &fakeRepo{
		rules: []dnotification.Rule{{ID: "r1", TenantID: "t1", OwnerID: "u1", Enabled: true, Channels: []dnotification.Channel{dnotification.ChannelEmail}}},
		preferences: map[string][]dnotification.Preference{
			"u1": {{EventType: dnotification.EventAssigned, Channel: dnotification.ChannelInApp, Enabled: false}},
		},
	}
	svc := emailService(repo, fixedResolver("user@example.test"))
	if err := svc.DispatchEvent(context.Background(), map[string]any{"assignee_ids": []any{"u1"}}, "t1", "task.assigned", "task", "task1"); err != nil {
		t.Fatalf("DispatchEvent: %v", err)
	}
	if len(repo.created) != 0 {
		t.Fatalf("in-app is disabled, got %d notifications", len(repo.created))
	}
	if len(repo.emails) != 1 {
		t.Fatalf("email must still be delivered, got %d", len(repo.emails))
	}
}

func TestEmailDeliveryAuditIsRecipientScoped(t *testing.T) {
	repo := &fakeRepo{emails: []dnotification.EmailDelivery{
		{ID: "d1", TenantID: "t1", RecipientID: "u1"},
		{ID: "d2", TenantID: "t1", RecipientID: "u2"},
	}}
	svc := appnotification.NewService(repo, testPolicy())
	page, err := svc.ListEmailDeliveries(agentCtx("u1"), "t1", "u1", pagination.PageRequest{})
	if err != nil {
		t.Fatalf("ListEmailDeliveries: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != "d1" {
		t.Fatalf("unexpected page: %+v", page.Items)
	}
	if _, err := svc.GetEmailDelivery(agentCtx("u1"), "t1", "u1", "d2"); err == nil {
		t.Fatal("must not read another recipient's delivery")
	}
	if _, err := svc.GetEmailDelivery(agentCtx("u1"), "t1", "u2", "d2"); err == nil {
		t.Fatal("must not act for another recipient")
	}
}

// limitedTo is a tenant that limits reading; nobody there reads everything.
type limitedTo struct{ apppolicy.Enforcer }

func (limitedTo) ReadScope(ctx context.Context, _ string) (dpolicy.ReadScope, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return dpolicy.ReadScope{}, errors.New("asked without the recipient")
	}
	return dpolicy.ReadScope{Boards: []string{idn.ID}}, nil
}

func TestEmailAboutAHiddenCardIsCancelled(t *testing.T) {
	hidden, shown := queuedEmail("d1", 1, 3), queuedEmail("d2", 1, 3)
	hidden.ResourceType, hidden.ResourceID = "task", "secret"
	shown.ResourceType, shown.ResourceID = "task", "own"
	repo := &fakeRepo{claimedEmails: []dnotification.EmailDelivery{hidden}, hidden: map[string]bool{"secret": true}}
	sender := &fakeSender{}
	svc := appnotification.NewService(repo, limitedTo{}, appnotification.WithEmailSender(sender))
	deliver := func() appnotification.EmailAttemptResult {
		t.Helper()
		repo.completedEmails = nil
		if _, err := svc.DeliverDueEmails(context.Background(), 10); err != nil || len(repo.completedEmails) != 1 {
			t.Fatalf("deliver: %v, %+v", err, repo.completedEmails)
		}
		return repo.completedEmails[0].Result
	}
	if got := deliver(); got.Status != dnotification.EmailCancelled || got.Attempts != 1 || len(sender.sent) != 0 {
		t.Errorf("hidden card: %+v, sent %d", got, len(sender.sent))
	}
	repo.claimedEmails[0] = shown
	if got := deliver(); got.Status != dnotification.EmailDelivered || len(sender.sent) != 1 {
		t.Errorf("visible card: %+v, sent %d", got, len(sender.sent))
	}
}

func TestAlertNamesTheRunOnlyToReadersOfItsCard(t *testing.T) {
	repo := &fakeRepo{hidden: map[string]bool{"secret": true}}
	svc := appnotification.NewService(repo, limitedTo{})
	for _, card := range []string{"secret", "own", ""} {
		repo.created = nil
		if err := svc.DispatchAutomationAlert(context.Background(), dautomation.Alert{TenantID: "t1", TaskID: card, Title: "Rule failed",
			Body: "Run r1 failed.", Link: "/automations?run=r1", RuleLink: "/automations", Channels: []string{"in_app"}, Recipients: []string{"u1"}}); err != nil || len(repo.created) != 1 {
			t.Fatalf("card %q: %v, %+v", card, err, repo.created)
		}
		if got := repo.created[0].Body; (got == "/automations") != (card == "secret") {
			t.Errorf("card %q: %q", card, got)
		}
	}
}
