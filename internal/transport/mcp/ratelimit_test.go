package mcp

import (
	"context"
	"encoding/json"
	"testing"

	appctx "github.com/kanbanos/platform/internal/shared/ctx"
)

func TestParseRateLimitConfig(t *testing.T) {
	env := map[string]string{}
	get := func(k string) string { return env[k] }

	cfg := ParseRateLimitConfig(get)
	if !cfg.Enabled || cfg.RatePerSecond != 50 || cfg.Burst != 100 {
		t.Errorf("defaults = %+v, want enabled 50/100", cfg)
	}

	env = map[string]string{
		"MCP_RATE_LIMIT_ENABLED": "false",
		"MCP_RATE_LIMIT_RPS":     "2.5",
		"MCP_RATE_LIMIT_BURST":   "7",
	}
	cfg = ParseRateLimitConfig(get)
	if cfg.Enabled || cfg.RatePerSecond != 2.5 || cfg.Burst != 7 {
		t.Errorf("env config = %+v, want disabled 2.5/7", cfg)
	}

	// Invalid values are ignored rather than disabling protection.
	env = map[string]string{
		"MCP_RATE_LIMIT_ENABLED": "maybe",
		"MCP_RATE_LIMIT_RPS":     "-1",
		"MCP_RATE_LIMIT_BURST":   "0",
	}
	cfg = ParseRateLimitConfig(get)
	if !cfg.Enabled || cfg.RatePerSecond != 50 || cfg.Burst != 100 {
		t.Errorf("invalid env = %+v, want defaults", cfg)
	}
}

type fakeMetrics struct {
	counts map[string]int
}

func (f *fakeMetrics) ObserveMCPRateLimit(tool, status string) {
	if f.counts == nil {
		f.counts = map[string]int{}
	}
	f.counts[tool+"/"+status]++
}

func TestRateLimiterAllowIsolatesSessionsAndCountsMetrics(t *testing.T) {
	fm := &fakeMetrics{}
	rl := NewRateLimiter(RateLimitConfig{Enabled: true, RatePerSecond: 0.001, Burst: 1}, fm)

	if d := rl.Allow("identity", "session-a", "echo"); !d.Allowed {
		t.Fatalf("first call should be allowed: %+v", d)
	}
	if d := rl.Allow("identity", "session-a", "echo"); d.Allowed {
		t.Fatal("second call in the same session should be limited")
	}
	// Another session (or identity) has its own bucket.
	if d := rl.Allow("identity", "session-b", "echo"); !d.Allowed {
		t.Fatalf("other session should be allowed: %+v", d)
	}
	if d := rl.Allow("other-identity", "session-a", "echo"); !d.Allowed {
		t.Fatalf("other identity should be allowed: %+v", d)
	}

	if got := fm.counts["echo/allowed"]; got != 3 {
		t.Errorf("allowed counter = %d, want 3 (%v)", got, fm.counts)
	}
	if got := fm.counts["echo/limited"]; got != 1 {
		t.Errorf("limited counter = %d, want 1 (%v)", got, fm.counts)
	}
}

func TestRateLimiterDisabled(t *testing.T) {
	rl := NewRateLimiter(RateLimitConfig{Enabled: false, RatePerSecond: 0.001, Burst: 1}, nil)
	for i := 0; i < 10; i++ {
		if d := rl.Allow("identity", "session", "echo"); !d.Allowed {
			t.Fatalf("call %d should be allowed when disabled: %+v", i, d)
		}
	}
}

func TestHandleToolsCallReturnsStructuredRateLimitError(t *testing.T) {
	echo := Tool{
		Name:        "echo",
		Description: "echo",
		InputSchema: map[string]any{"type": "object"},
		Handler: func(_ context.Context, args json.RawMessage) (any, error) {
			return map[string]any{"echo": string(args)}, nil
		},
	}
	srv := NewServer(Deps{
		Tools:       []Tool{echo},
		RateLimiter: NewRateLimiter(RateLimitConfig{Enabled: true, RatePerSecond: 0.001, Burst: 1}, nil),
	})
	ctx := appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: "agent-1", TenantID: "tenant-1", Type: appctx.ActorAgent})
	ctx = withSession(ctx, &session{id: "session-1"})
	raw := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{}}}`)

	first := srv.HandleJSONRPC(ctx, raw)
	if first == nil || first.Error != nil {
		t.Fatalf("first call = %+v, want success", first)
	}
	second := srv.HandleJSONRPC(ctx, raw)
	if second == nil || second.Error == nil {
		t.Fatalf("second call = %+v, want a rate-limit error", second)
	}
	if second.Error.Code != codeRateLimited {
		t.Errorf("error code = %d, want %d", second.Error.Code, codeRateLimited)
	}
	data, ok := second.Error.Data.(rateLimitData)
	if !ok {
		t.Fatalf("error data = %T, want rateLimitData", second.Error.Data)
	}
	if data.Code != "rate_limited" || data.Tool != "echo" || data.RetryAfterMS < 1 || data.Limit != 1 {
		t.Errorf("error data = %+v", data)
	}
	if seconds, limited := retryAfterSeconds(second); !limited || seconds < 1 {
		t.Errorf("retryAfterSeconds = %d, %v", seconds, limited)
	}
	if seconds, limited := retryAfterSeconds(first); limited || seconds != 0 {
		t.Errorf("success response must not be limited: %d, %v", seconds, limited)
	}
}
