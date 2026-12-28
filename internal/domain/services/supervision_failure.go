package services

import (
	"math"
	"math/rand/v2"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"runfoundry/internal/domain/entity"
)

// Normalized failure categories. Provider errors, CLI messages and
// repository evidence are mapped onto these before any decision.
const (
	CategoryNetworkTimeout    = "network_timeout"
	CategoryRateLimited       = "rate_limited"
	CategoryServerError       = "server_error"
	CategoryPRAlreadyExists   = "pr_already_exists"
	CategoryNoChanges         = "no_changes"
	CategoryInvalidPRMetadata = "invalid_pr_metadata"
	CategoryMergeConflict     = "merge_conflict"
	CategoryCIPending         = "ci_pending"
	CategoryCIFailed          = "ci_failed"
	CategoryApprovalRequired  = "approval_required"
	CategoryPermissionDenied  = "permission_denied"
	CategoryBranchProtection  = "branch_protection"
	CategoryAlreadyMerged     = "already_merged"
	CategoryRetryExhausted    = "retry_exhausted"
	CategoryUnknown           = "unknown"
)

// FailureCategories lists every category.
var FailureCategories = []string{CategoryNetworkTimeout, CategoryRateLimited, CategoryServerError, CategoryPRAlreadyExists,
	CategoryNoChanges, CategoryInvalidPRMetadata, CategoryMergeConflict, CategoryCIPending, CategoryCIFailed,
	CategoryApprovalRequired, CategoryPermissionDenied, CategoryBranchProtection, CategoryAlreadyMerged,
	CategoryRetryExhausted, CategoryUnknown}

// retryableCategories are the only categories a policy may retry
// automatically: transient failures whose retry cannot bypass a control.
var retryableCategories = []string{CategoryNetworkTimeout, CategoryRateLimited, CategoryServerError}

// protectedCategories always need a person: the safety guard pauses on
// them whatever the rules say.
var protectedCategories = []string{CategoryMergeConflict, CategoryApprovalRequired, CategoryPermissionDenied, CategoryBranchProtection}

// Failure is a classified failure.
type Failure struct {
	Category string
	// Message is the sanitized error text.
	Message string
	// RetryAfter is a wait the provider asked for; zero when none.
	RetryAfter time.Duration
}

type classifierRule struct {
	category string
	patterns []string
}

// classifierRules are checked in order; earlier, more specific rules win.
// They match the messages of the GitHub adapter, gh, git and the provider
// CLIs, lower-cased.
var classifierRules = []classifierRule{
	{CategoryBranchProtection, []string{"protected branch", "branch protection", "gh006", "protected ref"}},
	{CategoryAlreadyMerged, []string{"already merged", "pull request is merged", "was already merged"}},
	{CategoryPRAlreadyExists, []string{"a pull request for branch", "pull request already exists", "already exists:"}},
	{CategoryNoChanges, []string{"no commits between", "has no commits that are not already in the base branch", "nothing to commit"}},
	{CategoryMergeConflict, []string{"merge conflict", "conflicts with the base", "not mergeable", "automatic merge failed", "conflict ("}},
	{CategoryApprovalRequired, []string{"review required", "approving review", "approval required", "requires approval", "changes requested"}},
	{CategoryCIPending, []string{"checks pending", "checks are pending", "status checks are pending", "expected — waiting", "waiting for status"}},
	{CategoryCIFailed, []string{"required status check", "checks failed", "check failed", "ci failed", "status check failed", "failing checks"}},
	{CategoryRateLimited, []string{"rate limit", "too many requests", "429", "secondary rate", "abuse detection", "quota exceeded"}},
	{CategoryPermissionDenied, []string{"may not write to", "permission denied", "must have push access", "resource not accessible",
		"403", "forbidden", "not signed in", "authentication", "unauthorized", "401", "cannot see it"}},
	{CategoryInvalidPRMetadata, []string{"validation failed", "unprocessable", "422", "title can't be blank", "a label does not exist",
		"head ref must be a branch", "was not found in", "invalid base"}},
	{CategoryNetworkTimeout, []string{"timeout", "timed out", "deadline exceeded", "connection reset", "connection refused",
		"no such host", "tls handshake", "unexpected eof", "network is unreachable", "temporary failure in name resolution", "i/o timeout"}},
	{CategoryServerError, []string{"500", "502", "503", "504", "internal server error", "bad gateway", "service unavailable",
		"gateway timeout", "server error", "overloaded"}},
}

var retryAfterPattern = regexp.MustCompile(`(?i)(?:retry[- ]after|try again in|retry in)[:\s]*(\d{1,5})\s*(s|sec|second|seconds|m|min|minute|minutes)?`)

// ClassifyFailure normalizes an attempt's error text.
func ClassifyFailure(message string) Failure {
	failure := Failure{Category: CategoryUnknown, Message: SanitizeEvidence(message)}
	lower := strings.ToLower(message)
	for _, rule := range classifierRules {
		for _, pattern := range rule.patterns {
			if strings.Contains(lower, pattern) {
				failure.Category = rule.category
				goto classified
			}
		}
	}
classified:
	if match := retryAfterPattern.FindStringSubmatch(message); match != nil {
		n, _ := strconv.Atoi(match[1])
		unit := time.Second
		if strings.HasPrefix(strings.ToLower(match[2]), "m") {
			unit = time.Minute
		}
		failure.RetryAfter = time.Duration(n) * unit
	}
	return failure
}

// evidencePatterns add to RedactSecrets: more token formats and URL
// credentials.
var evidencePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(gh[pousr]_[A-Za-z0-9]{16,}|github_pat_[A-Za-z0-9_]{20,})`),
	regexp.MustCompile(`(?i)\b(sk-[A-Za-z0-9_-]{16,}|xox[abpr]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16})`),
	regexp.MustCompile(`(?i)(bearer|token|password|passwd|secret|api[_-]?key)(\s*[:=]\s*|\s+)("[^"]*"|'[^']*'|\S+)`),
	regexp.MustCompile(`(?i)(https?://)[^/\s:@]+:[^/\s@]+@`),
}

// maxEvidenceRunes bounds stored and displayed failure evidence.
const maxEvidenceRunes = 500

// SanitizeEvidence removes credentials and control characters from text
// shown to people or stored in the audit trail, and shortens it.
func SanitizeEvidence(text string) string {
	text = RedactSecrets(text)
	for i, pattern := range evidencePatterns {
		switch i {
		case 2:
			text = pattern.ReplaceAllString(text, "$1$2[redacted]")
		case 3:
			text = pattern.ReplaceAllString(text, "$1[redacted]@")
		default:
			text = pattern.ReplaceAllString(text, "[redacted]")
		}
	}
	text = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > maxEvidenceRunes {
		text = string(runes[:maxEvidenceRunes-1]) + "…"
	}
	return text
}

// RetryDelay is how long to wait before retry number retry (1-based) under
// policy. jitter returns a value in [0, 1); nil uses no jitter. The
// result spreads ±10% around the nominal delay and never exceeds the
// policy's maximum, except to honor a wait the provider asked for.
func RetryDelay(policy entity.RetryPolicy, retry int, providerWait time.Duration, jitter func() float64) time.Duration {
	if retry < 1 {
		retry = 1
	}
	initial := float64(policy.InitialDelaySeconds)
	var nominal float64
	switch policy.Backoff {
	case entity.BackoffFixed:
		nominal = initial
	case entity.BackoffLinear:
		nominal = initial * float64(retry)
	default:
		nominal = initial * math.Pow(2, float64(min(retry-1, 30)))
	}
	maxDelay := float64(policy.MaxDelaySeconds)
	nominal = min(nominal, maxDelay)
	if jitter != nil && nominal > 0 {
		nominal *= 0.9 + 0.2*jitter()
		nominal = min(nominal, maxDelay)
	}
	delay := time.Duration(nominal * float64(time.Second))
	if providerWait > delay {
		delay = providerWait
	}
	return delay
}

// defaultJitter is the jitter source of the running service.
func defaultJitter() float64 { return rand.Float64() }
