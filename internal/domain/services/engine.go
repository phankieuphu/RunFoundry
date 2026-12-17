package services

import (
	"context"
	"regexp"
	"strings"
	"sync"
)

// EvalCondition evaluates a step's optional `when` expression against the run
// brief and completed step outputs.
//
// Supported expressions:
//   - "" / "always" / "on_success": true
//   - "never": false
//   - "contains:<needle>": true if the brief or any prior output contains <needle> (case-insensitive)
//   - "not_contains:<needle>": negation of contains
func EvalCondition(when, brief string, outputs map[string]string) bool {
	expr := strings.TrimSpace(when)
	switch strings.ToLower(expr) {
	case "", "always", "on_success":
		return true
	case "never":
		return false
	}
	if needle, ok := cutPrefixFold(expr, "contains:"); ok {
		return textContainsAny(strings.TrimSpace(needle), brief, outputs)
	}
	if needle, ok := cutPrefixFold(expr, "not_contains:"); ok {
		return !textContainsAny(strings.TrimSpace(needle), brief, outputs)
	}
	return true
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return "", false
	}
	return s[len(prefix):], true
}

func textContainsAny(needle, brief string, outputs map[string]string) bool {
	if needle == "" {
		return true
	}
	lower := strings.ToLower(needle)
	if strings.Contains(strings.ToLower(brief), lower) {
		return true
	}
	for _, out := range outputs {
		if strings.Contains(strings.ToLower(out), lower) {
			return true
		}
	}
	return false
}

// ProviderLimiter enforces per-provider concurrency limits using buffered
// channels so a slow or rate-limited provider cannot starve others. Each
// profile (account) of a provider gets its own slots, with the provider's
// limit, since providers limit each account on its own.
type ProviderLimiter struct {
	limits     map[string]int
	mu         sync.Mutex
	semaphores map[string]chan struct{}
}

// NewProviderLimiter constructs a limiter from providerID -> maxConcurrent.
// Non-positive limits are ignored (unlimited).
func NewProviderLimiter(limits map[string]int) *ProviderLimiter {
	kept := make(map[string]int, len(limits))
	for id, max := range limits {
		if max > 0 {
			kept[id] = max
		}
	}
	return &ProviderLimiter{limits: kept, semaphores: make(map[string]chan struct{})}
}

// Acquire blocks until a slot is available for providerID or ctx is canceled.
// The returned release function must be called once when work finishes.
func (l *ProviderLimiter) Acquire(ctx context.Context, providerID string) (func(), error) {
	return l.AcquireProfile(ctx, providerID, "")
}

// AcquireProfile is Acquire for one profile of providerID; "" is the
// provider's default account.
func (l *ProviderLimiter) AcquireProfile(ctx context.Context, providerID, profile string) (func(), error) {
	if l == nil {
		return func() {}, nil
	}
	max, ok := l.limits[providerID]
	if !ok {
		return func() {}, nil
	}
	key := providerID
	if profile != "" {
		key += "/" + profile
	}
	l.mu.Lock()
	sem, ok := l.semaphores[key]
	if !ok {
		sem = make(chan struct{}, max)
		l.semaphores[key] = sem
	}
	l.mu.Unlock()
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(authorization:\s*bearer\s+)[A-Za-z0-9._\-+/=]+`),
	regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._\-+/=]{16,}`),
	regexp.MustCompile(`\b(ghp_[A-Za-z0-9]{20,}|gho_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})\b`),
	regexp.MustCompile(`\b(sk-[A-Za-z0-9\-_]{20,})\b`),
	regexp.MustCompile(`(?i)((?:api[_-]?key|api[_-]?token|secret|password)\s*[:=]\s*["']?)[^\s"']{8,}`),
}

// RedactSecrets masks common API keys, bearer tokens, and credentials before
// text is persisted to logs or artifacts.
func RedactSecrets(text string) string {
	redacted := text
	for _, re := range secretPatterns {
		redacted = re.ReplaceAllStringFunc(redacted, func(match string) string {
			sub := re.FindStringSubmatchIndex(match)
			if len(sub) >= 4 && sub[2] >= 0 && sub[3] >= 0 {
				// Preserve prefix group (e.g. "Bearer " or "api_token=") and mask the secret value.
				prefix := match[sub[2]:sub[3]]
				if strings.HasPrefix(prefix, "ghp_") || strings.HasPrefix(prefix, "gho_") ||
					strings.HasPrefix(prefix, "github_pat_") || strings.HasPrefix(prefix, "sk-") {
					return "[REDACTED]"
				}
				return prefix + "[REDACTED]"
			}
			return "[REDACTED]"
		})
	}
	return redacted
}
