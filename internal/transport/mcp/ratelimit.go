package mcp

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"

	"github.com/kanbanos/platform/internal/shared/ratelimit"
)

// RateLimitConfig configures the MCP tool-call rate limiter. Limits apply per
// authenticated identity and transport session, so one agent cannot exhaust
// another agent's budget.
type RateLimitConfig struct {
	Enabled       bool
	RatePerSecond float64
	Burst         int
}

// DefaultRateLimitConfig returns the built-in defaults: enabled, 50 calls per
// second with a burst of 100.
func DefaultRateLimitConfig() RateLimitConfig {
	return RateLimitConfig{
		Enabled:       true,
		RatePerSecond: ratelimit.DefaultConfig.RatePerSecond,
		Burst:         ratelimit.DefaultConfig.Burst,
	}
}

// RateLimitConfigFromEnv reads MCP_RATE_LIMIT_ENABLED, MCP_RATE_LIMIT_RPS and
// MCP_RATE_LIMIT_BURST, falling back to defaults for unset or invalid values.
func RateLimitConfigFromEnv() RateLimitConfig {
	return ParseRateLimitConfig(os.Getenv)
}

// ParseRateLimitConfig is the testable form of RateLimitConfigFromEnv.
func ParseRateLimitConfig(getenv func(string) string) RateLimitConfig {
	cfg := DefaultRateLimitConfig()
	if v := strings.TrimSpace(getenv("MCP_RATE_LIMIT_ENABLED")); v != "" {
		if enabled, err := strconv.ParseBool(v); err == nil {
			cfg.Enabled = enabled
		}
	}
	if v := strings.TrimSpace(getenv("MCP_RATE_LIMIT_RPS")); v != "" {
		if rps, err := strconv.ParseFloat(v, 64); err == nil && rps > 0 {
			cfg.RatePerSecond = rps
		}
	}
	if v := strings.TrimSpace(getenv("MCP_RATE_LIMIT_BURST")); v != "" {
		if burst, err := strconv.Atoi(v); err == nil && burst > 0 {
			cfg.Burst = burst
		}
	}
	return cfg
}

// RateLimitMetrics receives one observation per limiter decision. It is
// satisfied by *observability.Metrics; nil disables metric recording.
type RateLimitMetrics interface {
	ObserveMCPRateLimit(tool, status string)
}

// RateLimiter wraps the token bucket and records metrics for MCP tool calls.
type RateLimiter struct {
	enabled bool
	limiter *ratelimit.Limiter
	metrics RateLimitMetrics
}

// NewRateLimiter builds a limiter.
func NewRateLimiter(cfg RateLimitConfig, m RateLimitMetrics) *RateLimiter {
	return &RateLimiter{
		enabled: cfg.Enabled,
		limiter: ratelimit.New(ratelimit.Config{RatePerSecond: cfg.RatePerSecond, Burst: cfg.Burst}),
		metrics: m,
	}
}

// Allow decides whether one tool call for identity/session may proceed.
func (r *RateLimiter) Allow(identityID, sessionID, tool string) ratelimit.Decision {
	if r == nil || !r.enabled {
		return ratelimit.Decision{Allowed: true}
	}
	key := identityID
	if sessionID != "" {
		key += "/" + sessionID
	}
	d := r.limiter.Allow(key)
	status := "allowed"
	if !d.Allowed {
		status = "limited"
	}
	if r.metrics != nil {
		r.metrics.ObserveMCPRateLimit(tool, status)
	}
	return d
}

// rateLimitData is the structured payload of a rate-limit JSON-RPC error.
type rateLimitData struct {
	Code         string `json:"code"`
	Tool         string `json:"tool"`
	RetryAfterMS int64  `json:"retry_after_ms"`
	Limit        int    `json:"limit"`
	Remaining    int    `json:"remaining"`
}

// rateLimitResponse builds a JSON-RPC error carrying a machine-readable
// rate_limited code and a retry hint.
func rateLimitResponse(id json.RawMessage, tool string, d ratelimit.Decision) *rpcResponse {
	ms := d.RetryAfter.Milliseconds()
	if ms < 1 {
		ms = 1
	}
	return errorResponse(id, codeRateLimited, "rate limit exceeded", rateLimitData{
		Code:         "rate_limited",
		Tool:         tool,
		RetryAfterMS: ms,
		Limit:        d.Limit,
		Remaining:    d.Remaining,
	})
}

// retryAfterSeconds extracts the HTTP Retry-After hint from a rate-limit
// response.
func retryAfterSeconds(resp *rpcResponse) (int, bool) {
	if resp == nil || resp.Error == nil || resp.Error.Code != codeRateLimited {
		return 0, false
	}
	data, ok := resp.Error.Data.(rateLimitData)
	if !ok {
		return 1, true
	}
	seconds := int((data.RetryAfterMS + 999) / 1000)
	if seconds < 1 {
		seconds = 1
	}
	return seconds, true
}
