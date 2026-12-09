package busrun

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// rateLimitSignal is a secret-free summary of a quota/rate-limit event emitted
// by a child process (Claude stream-json rate_limit_event or error output).
type rateLimitSignal struct {
	Limited    bool
	RetryAfter time.Duration
	Detail     string
}

type rateLimitFields struct {
	Status          string          `json:"status"`
	OverageStatus   string          `json:"overageStatus"`
	RateLimitType   string          `json:"rateLimitType"`
	RateLimitTypeSN string          `json:"rate_limit_type"`
	ResetsAt        json.RawMessage `json:"resetsAt"`
	ResetsAtSN      json.RawMessage `json:"resets_at"`
	RetryAfter      json.RawMessage `json:"retry_after"`
	RetryAfterCC    json.RawMessage `json:"retryAfter"`
	RetryAfterSec   json.RawMessage `json:"retry_after_seconds"`
}

type rateLimitEnvelope struct {
	Type          string           `json:"type"`
	RateLimitInfo *rateLimitFields `json:"rate_limit_info"`
	Error         *struct {
		Type string `json:"type"`
	} `json:"error"`
	rateLimitFields
}

var rateLimitedStatuses = map[string]bool{
	"rejected":     true,
	"rate_limited": true,
	"limited":      true,
	"exhausted":    true,
	"exceeded":     true,
	"blocked":      true,
	"denied":       true,
	"throttled":    true,
}

func isRateLimitedStatus(s string) bool {
	return rateLimitedStatuses[strings.ToLower(strings.TrimSpace(s))]
}

// parseRateLimitEvent inspects a single stream-json line for a rate_limit_event
// (or a structured rate_limit_error). Allowed/healthy events return Limited=false.
func parseRateLimitEvent(line []byte, now time.Time) rateLimitSignal {
	trimmed := strings.TrimSpace(string(line))
	if !strings.HasPrefix(trimmed, "{") {
		return rateLimitSignal{}
	}
	var env rateLimitEnvelope
	if err := json.Unmarshal([]byte(trimmed), &env); err != nil {
		return rateLimitSignal{}
	}
	if env.Type == "error" && env.Error != nil && strings.EqualFold(env.Error.Type, "rate_limit_error") {
		retry := extractRetryDelay(&env.rateLimitFields, now)
		return rateLimitSignal{
			Limited:    true,
			RetryAfter: retry,
			Detail:     formatRateLimitDetail("error_event", "rate_limit_error", "", retry),
		}
	}
	if env.Type != "rate_limit_event" {
		return rateLimitSignal{}
	}
	f := &env.rateLimitFields
	if env.RateLimitInfo != nil {
		f = env.RateLimitInfo
	}
	status := f.Status
	if status == "" {
		status = f.OverageStatus
	}
	if !isRateLimitedStatus(status) {
		return rateLimitSignal{}
	}
	rlType := f.RateLimitType
	if rlType == "" {
		rlType = f.RateLimitTypeSN
	}
	retry := extractRetryDelay(f, now)
	return rateLimitSignal{
		Limited:    true,
		RetryAfter: retry,
		Detail:     formatRateLimitDetail("rate_limit_event", status, rlType, retry),
	}
}

func extractRetryDelay(f *rateLimitFields, now time.Time) time.Duration {
	for _, raw := range []json.RawMessage{f.RetryAfter, f.RetryAfterCC, f.RetryAfterSec} {
		if d := parseRetryAfterRaw(raw); d > 0 {
			return d
		}
	}
	for _, raw := range []json.RawMessage{f.ResetsAt, f.ResetsAtSN} {
		if d := parseResetsAtRaw(raw, now); d > 0 {
			return d
		}
	}
	return 0
}

func parseRetryAfterRaw(raw json.RawMessage) time.Duration {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0
	}
	var num float64
	if err := json.Unmarshal(raw, &num); err == nil && num > 0 && !math.IsInf(num, 0) && !math.IsNaN(num) {
		return time.Duration(num * float64(time.Second))
	}
	var str string
	if err := json.Unmarshal(raw, &str); err != nil {
		return 0
	}
	str = strings.TrimSpace(str)
	if d, err := time.ParseDuration(str); err == nil && d > 0 {
		return d
	}
	if sec, err := strconv.ParseFloat(str, 64); err == nil && sec > 0 {
		return time.Duration(sec * float64(time.Second))
	}
	return 0
}

func parseResetsAtRaw(raw json.RawMessage, now time.Time) time.Duration {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0
	}
	var num float64
	if err := json.Unmarshal(raw, &num); err == nil && num > 0 && !math.IsInf(num, 0) && !math.IsNaN(num) {
		var target time.Time
		if num > 1e12 {
			target = time.UnixMilli(int64(num))
		} else {
			sec := int64(num)
			nsec := int64((num - float64(sec)) * float64(time.Second))
			target = time.Unix(sec, nsec)
		}
		if d := target.Sub(now); d > 0 {
			return d
		}
		return 0
	}
	var str string
	if err := json.Unmarshal(raw, &str); err != nil {
		return 0
	}
	if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(str)); err == nil {
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

var (
	textRateLimitRe = regexp.MustCompile(`(?i)\b(rate_limit_error|rate[- ]limit(?:ed| exceeded)?|too many requests|http\s+429|status\s+429|429\s+too many|quota exceeded|usage limit reached)\b`)
	textRetrySecRe  = regexp.MustCompile(`(?i)retry[-_ ]after[:=\s]+(\d+)s?\b`)
)

// detectTextRateLimit checks error-only text (failed result or non-JSON stderr
// on non-zero exit) for clear rate-limit signals. Never call on normal output
// or message payloads.
func detectTextRateLimit(text, source string) rateLimitSignal {
	if !textRateLimitRe.MatchString(text) {
		return rateLimitSignal{}
	}
	var retry time.Duration
	if m := textRetrySecRe.FindStringSubmatch(text); len(m) == 2 {
		if sec, err := strconv.Atoi(m[1]); err == nil && sec > 0 {
			retry = time.Duration(sec) * time.Second
		}
	}
	return rateLimitSignal{
		Limited:    true,
		RetryAfter: retry,
		Detail:     formatRateLimitDetail(source, "rate_limited", "", retry),
	}
}

func formatRateLimitDetail(source, status, rlType string, retry time.Duration) string {
	parts := []string{
		"source=" + sanitizeToken(source, "unknown"),
		"status=" + sanitizeToken(status, "rejected"),
	}
	if t := sanitizeToken(rlType, ""); t != "" {
		parts = append(parts, "type="+t)
	}
	if retry > 0 {
		parts = append(parts, "retry_after="+retry.Round(time.Millisecond).String())
	}
	return strings.Join(parts, " ")
}

func computeQuotaCooldown(sig rateLimitSignal, cfg QuotaConfig) time.Duration {
	d := sig.RetryAfter
	if d <= 0 {
		d = cfg.Cooldown
	}
	if d <= 0 {
		d = time.Minute
	}
	if cfg.MaxCooldown > 0 && d > cfg.MaxCooldown {
		d = cfg.MaxCooldown
	}
	return d
}

// sanitizeToken restricts structured audit fields to safe identifier runes so
// no arbitrary text, whitespace, or secret can ever enter normalized tokens.
func sanitizeToken(s, fallback string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return fallback
	}
	var b strings.Builder
	for i := 0; i < len(s) && b.Len() < 48; i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == ':' || c == '.' {
			b.WriteByte(c)
		}
	}
	if b.Len() == 0 {
		return fallback
	}
	return b.String()
}
