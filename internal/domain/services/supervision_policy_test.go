package services

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"runfoundry/internal/domain/entity"
)

func issueCodes(issues []entity.PolicyIssue) []string {
	codes := make([]string, len(issues))
	for i, issue := range issues {
		codes[i] = issue.Path + ":" + issue.Code
	}
	return codes
}

func validate(t *testing.T, raw string, steps []string) (entity.SupervisionConfig, []entity.PolicyIssue) {
	t.Helper()
	config, issues := DecodeSupervisionConfig(json.RawMessage(raw))
	if len(issues) > 0 {
		return config, issues
	}
	errs, _ := ValidateSupervisionConfig(config, DefaultSupervisionBounds, steps)
	return config, errs
}

func TestSupervisionDefaultsAndPartialDrafts(t *testing.T) {
	config, issues := validate(t, `{"schemaVersion":1,"enabled":true,"rules":[]}`, nil)
	if len(issues) != 0 {
		t.Fatalf("issues: %v", issues)
	}
	want := DefaultSupervisionConfig()
	want.Enabled = true
	if config.RetryPolicy.MaxRetries != 3 || config.RetryPolicy.InitialDelaySeconds != 5 || config.RetryPolicy.MaxDelaySeconds != 300 ||
		config.RetryPolicy.Backoff != entity.BackoffExponential || config.RetryPolicy.Fallback != entity.ActionPause ||
		config.Limits.MaxLoopIterations != 100 || config.Limits.ExecutionTimeoutSeconds != 3600 ||
		config.Limits.InterventionTimeoutSeconds != 86400 || config.DecisionMode != entity.DecisionModeRules {
		t.Fatalf("defaults not applied: %+v", config)
	}
	// A partial nested object keeps the other defaults.
	config, issues = validate(t, `{"retryPolicy":{"maxRetries":1}}`, nil)
	if len(issues) != 0 || config.RetryPolicy.MaxRetries != 1 || config.RetryPolicy.InitialDelaySeconds != 5 {
		t.Fatalf("partial retry policy: %+v %v", config.RetryPolicy, issues)
	}
	if config.Enabled {
		t.Fatal("supervision must default to disabled")
	}
}

func TestSupervisionValidationRejectsBadPolicies(t *testing.T) {
	cases := []struct {
		name, raw string
		want      string
	}{
		{"unknown field", `{"rules":[{"id":"r","type":"if","condition":{"field":"error.nope","operator":"eq","value":"x"},"then":[{"action":"retry"}]}]}`,
			"rules[0].condition.field:UNKNOWN_FIELD"},
		{"unknown operator", `{"rules":[{"id":"r","type":"if","condition":{"field":"error.category","operator":"like","value":"x"},"then":[{"action":"retry"}]}]}`,
			"rules[0].condition.operator:UNKNOWN_OPERATOR"},
		{"script key", `{"rules":[{"id":"r","type":"if","script":"rm -rf /","condition":{"field":"error.category","operator":"eq","value":"x"},"then":[{"action":"retry"}]}]}`,
			"rules[0].script:UNSAFE_EXPRESSION"},
		{"eval operator", `{"rules":[{"id":"r","type":"if","condition":{"field":"error.category","operator":"eval","value":"1"},"then":[{"action":"retry"}]}]}`,
			"rules[0].condition.operator:UNSAFE_EXPRESSION"},
		{"code in field", `{"rules":[{"id":"r","type":"if","condition":{"field":"os.exit(1)","operator":"eq","value":"x"},"then":[{"action":"retry"}]}]}`,
			"rules[0].condition.field:UNSAFE_EXPRESSION"},
		{"shell action", `{"rules":[{"id":"r","type":"if","condition":{"field":"error.category","operator":"eq","value":"x"},"then":[{"action":"shell"}]}]}`,
			"rules[0].then[0].action:UNSAFE_EXPRESSION"},
		{"unknown action", `{"rules":[{"id":"r","type":"if","condition":{"field":"error.category","operator":"eq","value":"x"},"then":[{"action":"merge"}]}]}`,
			"rules[0].then[0].action:UNKNOWN_ACTION"},
		{"type mismatch", `{"rules":[{"id":"r","type":"if","condition":{"field":"retry.count","operator":"lt","value":"three"},"then":[{"action":"retry"}]}]}`,
			"rules[0].condition.value:TYPE_MISMATCH"},
		{"string operator on number", `{"rules":[{"id":"r","type":"if","condition":{"field":"retry.count","operator":"startsWith","value":"1"},"then":[{"action":"retry"}]}]}`,
			"rules[0].condition.operator:TYPE_MISMATCH"},
		{"unbounded loop", `{"rules":[{"id":"l","type":"while","condition":{"field":"ci.status","operator":"eq","value":"pending"},"maxIterations":0,"timeoutSeconds":60,"body":[{"action":"wait","seconds":5}]}]}`,
			"rules[0].maxIterations:OUT_OF_RANGE"},
		{"loop over the policy limit", `{"limits":{"maxLoopIterations":10},"rules":[{"id":"l","type":"while","condition":{"field":"ci.status","operator":"eq","value":"pending"},"maxIterations":11,"timeoutSeconds":60,"body":[{"action":"wait","seconds":5}]}]}`,
			"rules[0].maxIterations:OUT_OF_RANGE"},
		{"busy loop", `{"rules":[{"id":"l","type":"while","condition":{"field":"ci.status","operator":"eq","value":"pending"},"maxIterations":3,"timeoutSeconds":60,"body":[{"action":"refreshChecks"}]}]}`,
			"rules[0].body:INVALID_VALUE"},
		{"too many retries", `{"retryPolicy":{"maxRetries":50}}`, "retryPolicy.maxRetries:OUT_OF_RANGE"},
		{"retrying a protected error", `{"retryPolicy":{"eligibleErrors":["merge_conflict"]}}`, "retryPolicy.eligibleErrors[0]:INVALID_VALUE"},
		{"bad fallback", `{"retryPolicy":{"fallback":"retry"}}`, "retryPolicy.fallback:INVALID_VALUE"},
		{"wrong type", `{"retryPolicy":{"maxRetries":"3"}}`, "retryPolicy.maxRetries:TYPE_MISMATCH"},
		{"schema version", `{"schemaVersion":2}`, "schemaVersion:UNSUPPORTED_SCHEMA_VERSION"},
		{"duplicate rule", `{"rules":[{"id":"r","type":"if","condition":{"field":"retry.count","operator":"lt","value":1},"then":[{"action":"retry"}]},{"id":"r","type":"if","condition":{"field":"retry.count","operator":"lt","value":1},"then":[{"action":"retry"}]}]}`,
			"rules[1].id:DUPLICATE_ID"},
		{"unknown top-level key", `{"enabled":true,"extra":1}`, "extra:UNKNOWN_FIELD"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, issues := validate(t, c.raw, nil)
			if !slices.Contains(issueCodes(issues), c.want) {
				t.Fatalf("issues = %v, want %s", issueCodes(issues), c.want)
			}
		})
	}
}

func TestSupervisionValidationLimitsNesting(t *testing.T) {
	condition := `{"field":"retry.count","operator":"lt","value":1}`
	for range maxExpressionDepth + 1 {
		condition = `{"not":` + condition + `}`
	}
	_, issues := validate(t, `{"rules":[{"id":"deep","type":"if","condition":`+condition+`,"then":[{"action":"pause"}]}]}`, nil)
	if !slices.ContainsFunc(issues, func(i entity.PolicyIssue) bool { return i.Code == entity.IssueTooComplex }) {
		t.Fatalf("deep nesting accepted: %v", issues)
	}
}

func TestSupervisionValidationChecksStepReferences(t *testing.T) {
	raw := `{"rules":[{"id":"r","type":"if","condition":{"field":"steps.build.status","operator":"eq","value":"failed"},"then":[{"action":"pause"}]}]}`
	if _, issues := validate(t, raw, nil); len(issues) != 0 {
		t.Fatalf("without a workflow, step references are not checked: %v", issues)
	}
	if _, issues := validate(t, raw, []string{"build"}); len(issues) != 0 {
		t.Fatalf("known step rejected: %v", issues)
	}
	_, issues := validate(t, raw, []string{"test"})
	if !slices.Contains(issueCodes(issues), "rules[0].condition.field:UNKNOWN_STEP") {
		t.Fatalf("unknown step accepted: %v", issues)
	}
}

func TestPolicyErrorMatchesUnsafeExpression(t *testing.T) {
	err := error(&entity.PolicyError{Issues: []entity.PolicyIssue{{Code: entity.IssueUnsafeExpression}}})
	if !errors.Is(err, entity.ErrInvalidPolicy) || !errors.Is(err, entity.ErrUnsafeExpression) {
		t.Fatal("unsafe policy error does not match")
	}
	if errors.Is(&entity.PolicyError{Issues: []entity.PolicyIssue{{Code: entity.IssueUnknownField}}}, entity.ErrUnsafeExpression) {
		t.Fatal("unknown field reported as unsafe")
	}
}

func expr(t *testing.T, raw string) entity.Expression {
	t.Helper()
	var e entity.Expression
	if err := json.Unmarshal([]byte(raw), &e); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestEvaluateExpression(t *testing.T) {
	values := EvalContext{"error.category": "network_timeout", "retry.count": float64(1), "step.required": true,
		"error.message": "dial tcp: i/o timeout", "ci.failedChecks": []string{"lint", "test"}}
	cases := []struct {
		raw  string
		want bool
	}{
		{`{"field":"error.category","operator":"eq","value":"network_timeout"}`, true},
		{`{"field":"error.category","operator":"ne","value":"network_timeout"}`, false},
		{`{"field":"retry.count","operator":"lt","value":3}`, true},
		{`{"field":"retry.count","operator":"gte","value":1}`, true},
		{`{"field":"retry.count","operator":"gt","value":1}`, false},
		{`{"field":"retry.count","operator":"lte","value":0}`, false},
		{`{"field":"error.message","operator":"contains","value":"timeout"}`, true},
		{`{"field":"error.message","operator":"startsWith","value":"dial"}`, true},
		{`{"field":"error.message","operator":"endsWith","value":"dial"}`, false},
		{`{"field":"ci.failedChecks","operator":"contains","value":"lint"}`, true},
		{`{"field":"error.category","operator":"in","value":["server_error","network_timeout"]}`, true},
		{`{"field":"pr.merged","operator":"exists"}`, false},
		{`{"field":"pr.merged","operator":"exists","value":false}`, true},
		{`{"all":[{"field":"step.required","operator":"eq","value":true},{"field":"retry.count","operator":"lt","value":3}]}`, true},
		{`{"any":[{"field":"retry.count","operator":"gt","value":5},{"field":"step.required","operator":"eq","value":true}]}`, true},
		{`{"not":{"field":"step.required","operator":"eq","value":true}}`, false},
		// any: a branch that holds wins over one that cannot be read.
		{`{"any":[{"field":"ci.status","operator":"eq","value":"pending"},{"field":"step.required","operator":"eq","value":true}]}`, true},
	}
	for _, c := range cases {
		got, err := EvaluateExpression(expr(t, c.raw), values)
		if err != nil || got != c.want {
			t.Errorf("%s = %v, %v; want %v", c.raw, got, err, c.want)
		}
	}
	if _, err := EvaluateExpression(expr(t, `{"field":"ci.status","operator":"eq","value":"pending"}`), values); !errors.Is(err, ErrContextUnavailable) {
		t.Fatalf("missing value: %v", err)
	}
	if _, err := EvaluateExpression(expr(t, `{"field":"error.category","operator":"eval","value":"x"}`), values); !errors.Is(err, entity.ErrInvalidPolicy) {
		t.Fatalf("unknown operator evaluated: %v", err)
	}
}

func TestRetryDelay(t *testing.T) {
	policy := DefaultSupervisionConfig().RetryPolicy
	for retry, want := range map[int]time.Duration{1: 5 * time.Second, 2: 10 * time.Second, 3: 20 * time.Second, 10: 300 * time.Second} {
		if got := RetryDelay(policy, retry, 0, nil); got != want {
			t.Errorf("retry %d = %s, want %s", retry, got, want)
		}
	}
	linear, fixed := policy, policy
	linear.Backoff, fixed.Backoff = entity.BackoffLinear, entity.BackoffFixed
	if got := RetryDelay(linear, 3, 0, nil); got != 15*time.Second {
		t.Errorf("linear = %s", got)
	}
	if got := RetryDelay(fixed, 3, 0, nil); got != 5*time.Second {
		t.Errorf("fixed = %s", got)
	}
	for _, j := range []float64{0, 0.5, 0.999} {
		got := RetryDelay(policy, 2, 0, func() float64 { return j })
		if got < 9*time.Second || got > 11*time.Second {
			t.Errorf("jitter %v = %s, outside ±10%%", j, got)
		}
	}
	if got := RetryDelay(policy, 10, 0, func() float64 { return 0.999 }); got > 300*time.Second {
		t.Errorf("jitter exceeded the maximum: %s", got)
	}
	// A provider-mandated wait is honored even past the maximum.
	if got := RetryDelay(policy, 1, 10*time.Minute, nil); got != 10*time.Minute {
		t.Errorf("provider wait = %s", got)
	}
}

func TestClassifyFailure(t *testing.T) {
	cases := map[string]string{
		"gh pr create: Post https://api.github.com: dial tcp: i/o timeout":                        CategoryNetworkTimeout,
		"context deadline exceeded":                                                               CategoryNetworkTimeout,
		"HTTP 502: Bad Gateway":                                                                   CategoryServerError,
		"API rate limit exceeded for user. Retry after 60 seconds":                                CategoryRateLimited,
		"a pull request for branch \"feature\" into branch \"main\" already exists":               CategoryPRAlreadyExists,
		"branch feature has no commits that are not already in the base branch; push commits":     CategoryNoChanges,
		"Pull request is not mergeable: merge conflict":                                           CategoryMergeConflict,
		"At least 1 approving review is required by reviewers with write access. Review required": CategoryApprovalRequired,
		"the signed-in gh account may not write to owner/repo (HTTP 403)":                         CategoryPermissionDenied,
		"remote: error: GH006: Protected branch update failed for refs/heads/master":              CategoryBranchProtection,
		"Required status check \"build\" is failing":                                              CategoryCIFailed,
		"the agent produced nonsense":                                                             CategoryUnknown,
	}
	for message, want := range cases {
		if got := ClassifyFailure(message); got.Category != want {
			t.Errorf("%q = %s, want %s", message, got.Category, want)
		}
	}
	if got := ClassifyFailure("API rate limit exceeded. Retry after 60 seconds"); got.RetryAfter != time.Minute {
		t.Errorf("retry after = %s", got.RetryAfter)
	}
}

func TestSanitizeEvidence(t *testing.T) {
	text := "push failed: https://user:hunter2@github.com/o/r token=ghp_abcdefghijklmnopqrstuvwxyz0123 \x07\nnext line"
	got := SanitizeEvidence(text)
	for _, secret := range []string{"hunter2", "ghp_abcdefghijklmnopqrstuvwxyz0123", "\x07", "\n"} {
		if strings.Contains(got, secret) {
			t.Errorf("sanitized text still contains %q: %s", secret, got)
		}
	}
	if long := SanitizeEvidence(strings.Repeat("a", 2000)); len([]rune(long)) > maxEvidenceRunes {
		t.Errorf("evidence not shortened: %d runes", len([]rune(long)))
	}
}

func decisionInput(config entity.SupervisionConfig, message string, retries int) DecisionInput {
	failure := ClassifyFailure(message)
	return DecisionInput{Config: config, StepID: "create-pr", Failure: failure, RetryCount: retries, Now: time.Unix(1000, 0),
		Context: EvalContext{"error.category": failure.Category, "retry.count": float64(retries), "step.required": true}}
}

func TestDecideDefaultsAndPrecedence(t *testing.T) {
	config := DefaultSupervisionConfig()
	config.Enabled = true
	rec := Decide(decisionInput(config, "i/o timeout", 0))
	if rec.Action != entity.ActionRetry || rec.Source != entity.DecisionSourceDefault || rec.Wait != 5*time.Second {
		t.Fatalf("transient default = %+v", rec)
	}
	// Exhausted retries apply the fallback.
	rec = Decide(decisionInput(config, "i/o timeout", 3))
	if rec.Action != entity.ActionPause || rec.Category != CategoryRetryExhausted || rec.Blocked == nil {
		t.Fatalf("exhausted = %+v", rec)
	}
	config.RetryPolicy.Fallback = entity.ActionStop
	if rec = Decide(decisionInput(config, "i/o timeout", 3)); rec.Action != entity.ActionStop {
		t.Fatalf("stop fallback = %+v", rec)
	}
	// Unknown failures pause.
	if rec = Decide(decisionInput(config, "something odd", 0)); rec.Action != entity.ActionPause {
		t.Fatalf("unknown = %+v", rec)
	}
	// A rule cannot override a mandatory safety restriction.
	config.Rules = []entity.SupervisionRule{{ID: "always-retry", Type: entity.RuleIf,
		Condition: &entity.Expression{Field: "retry.count", Operator: "gte", Value: json.RawMessage(`0`)},
		Then:      []entity.RuleAction{{Action: entity.ActionRetry}}}}
	if rec = Decide(decisionInput(config, "GH006: Protected branch update failed", 0)); rec.Action != entity.ActionPause || rec.Source != entity.DecisionSourceSafety {
		t.Fatalf("branch protection = %+v", rec)
	}
	if rec = Decide(decisionInput(config, "merge conflict", 0)); rec.Action != entity.ActionPause || rec.Source != entity.DecisionSourceSafety {
		t.Fatalf("merge conflict = %+v", rec)
	}
	// User rules come before defaults: retry an unknown failure.
	if rec = Decide(decisionInput(config, "something odd", 0)); rec.Action != entity.ActionRetry || rec.Source != entity.DecisionSourceRule || rec.RuleID != "always-retry" {
		t.Fatalf("rule = %+v", rec)
	}
}

func TestDecideConditionalBranches(t *testing.T) {
	var rule entity.SupervisionRule
	if err := json.Unmarshal([]byte(`{"id":"retry-transient-error","type":"if",
		"condition":{"all":[{"field":"error.category","operator":"in","value":["network_timeout","server_error"]},{"field":"retry.count","operator":"lt","value":3}]},
		"then":[{"action":"retry"}],
		"elseIf":[{"condition":{"field":"step.required","operator":"eq","value":false},"then":[{"action":"continue"}]},
		          {"condition":{"field":"error.category","operator":"eq","value":"unknown"},"then":[{"action":"stop"}]}],
		"else":[{"action":"pause"}]}`), &rule); err != nil {
		t.Fatal(err)
	}
	config := DefaultSupervisionConfig()
	config.Rules = []entity.SupervisionRule{rule}
	if errs, _ := ValidateSupervisionConfig(config, DefaultSupervisionBounds, nil); len(errs) > 0 {
		t.Fatal(errs)
	}
	if rec := Decide(decisionInput(config, "HTTP 503 service unavailable", 0)); rec.Action != entity.ActionRetry {
		t.Fatalf("then = %+v", rec)
	}
	if rec := Decide(decisionInput(config, "weird", 0)); rec.Action != entity.ActionStop || rec.Source != entity.DecisionSourceRule {
		t.Fatalf("else-if = %+v", rec)
	}
	if rec := Decide(decisionInput(config, "no commits between", 0)); rec.Action != entity.ActionPause || rec.Source != entity.DecisionSourceRule {
		t.Fatalf("else = %+v", rec)
	}
}

func TestDecideLoopsAreBounded(t *testing.T) {
	var rule entity.SupervisionRule
	json.Unmarshal([]byte(`{"id":"monitor","type":"while","condition":{"field":"error.category","operator":"eq","value":"unknown"},
		"maxIterations":2,"timeoutSeconds":900,"body":[{"action":"wait","seconds":30},{"action":"refreshChecks"}]}`), &rule)
	config := DefaultSupervisionConfig()
	config.Rules = []entity.SupervisionRule{rule}
	input := decisionInput(config, "weird", 0)
	rec := Decide(input)
	if rec.Action != entity.ActionWait || rec.Wait != 30*time.Second || rec.LoopID != "monitor" {
		t.Fatalf("first iteration = %+v", rec)
	}
	input.Checkpoint.LoopIterations = map[string]int{"monitor": 2}
	if rec = Decide(input); rec.Action != entity.ActionPause || rec.Source != entity.DecisionSourceSafety {
		t.Fatalf("after the limit = %+v", rec)
	}
	// The aggregate budget across loops applies too.
	input.Checkpoint.LoopIterations = nil
	input.Checkpoint.TotalIterations = config.Limits.MaxLoopIterations
	if rec = Decide(input); rec.Action != entity.ActionPause {
		t.Fatalf("over the aggregate budget = %+v", rec)
	}
	// And the loop's time limit.
	input.Checkpoint.TotalIterations = 0
	input.Checkpoint.LoopStarted = map[string]time.Time{"monitor": input.Now.Add(-time.Hour)}
	if rec = Decide(input); rec.Action != entity.ActionPause {
		t.Fatalf("after the timeout = %+v", rec)
	}
	// A loop whose condition reads unavailable data pauses instead of guessing.
	json.Unmarshal([]byte(`{"id":"ci","type":"while","condition":{"field":"ci.status","operator":"eq","value":"pending"},
		"maxIterations":5,"timeoutSeconds":900,"body":[{"action":"wait","seconds":30}]}`), &rule)
	config.Rules = []entity.SupervisionRule{rule}
	if rec = Decide(decisionInput(config, "weird", 0)); rec.Action != entity.ActionPause || rec.Source != entity.DecisionSourceRule {
		t.Fatalf("unavailable condition = %+v", rec)
	}
}

func TestSafetyGuardBlocksUnauthorizedActions(t *testing.T) {
	config := DefaultSupervisionConfig()
	// fix_and_retry is never carried out without a constrained executor.
	rec := Decide(decisionInput(config, "Required status check \"build\" is failing", 0))
	if rec.Action != entity.ActionPause || rec.Blocked == nil || rec.Blocked.Action != entity.ActionFixAndRetry {
		t.Fatalf("ci failure = %+v", rec)
	}
	input := decisionInput(config, "Required status check failing", 0)
	input.Capabilities = []string{entity.CapabilityAutoFix}
	// With a granted capability the guard passes it on to the constrained
	// executor (which checks the step and capability), with retry timing.
	if rec = Decide(input); rec.Action != entity.ActionFixAndRetry || rec.Blocked != nil || rec.Wait != 5*time.Second {
		t.Fatalf("granted auto_fix = %+v", rec)
	}
	// Corrections use the retry budget.
	input.RetryCount = 3
	if rec = Decide(input); rec.Action != entity.ActionPause || rec.Category != CategoryRetryExhausted {
		t.Fatalf("correction past the budget = %+v", rec)
	}
	// Continue outside a loop would skip a required step.
	config.Rules = []entity.SupervisionRule{{ID: "skip", Type: entity.RuleIf,
		Condition: &entity.Expression{Field: "step.required", Operator: "eq", Value: json.RawMessage(`true`)},
		Then:      []entity.RuleAction{{Action: entity.ActionContinue}}}}
	if rec = Decide(decisionInput(config, "weird", 0)); rec.Action != entity.ActionPause || rec.Blocked == nil {
		t.Fatalf("continue past a required step = %+v", rec)
	}
	// The execution's time limit pauses everything.
	input = decisionInput(DefaultSupervisionConfig(), "i/o timeout", 0)
	input.Deadline = input.Now
	if rec = Decide(input); rec.Action != entity.ActionPause || rec.Category != "execution_timeout" {
		t.Fatalf("deadline = %+v", rec)
	}
}

func TestExecutionStatusTransitions(t *testing.T) {
	allowed := map[entity.ExecutionStatus][]entity.ExecutionStatus{
		entity.ExecutionPending:  {entity.ExecutionRunning, entity.ExecutionStopped, entity.ExecutionFailed},
		entity.ExecutionRunning:  {entity.ExecutionRetrying, entity.ExecutionWaiting, entity.ExecutionPaused, entity.ExecutionStopped, entity.ExecutionCompleted, entity.ExecutionFailed},
		entity.ExecutionRetrying: {entity.ExecutionRunning, entity.ExecutionPaused, entity.ExecutionStopped, entity.ExecutionFailed},
		entity.ExecutionWaiting:  {entity.ExecutionRunning, entity.ExecutionPaused, entity.ExecutionStopped, entity.ExecutionFailed},
		entity.ExecutionPaused:   {entity.ExecutionRunning, entity.ExecutionRetrying, entity.ExecutionStopped, entity.ExecutionFailed},
	}
	for _, from := range entity.ExecutionStatuses {
		for _, to := range entity.ExecutionStatuses {
			want := slices.Contains(allowed[from], to) || from == entity.ExecutionFailed && (to == entity.ExecutionRetrying || to == entity.ExecutionRunning)
			if got := from.CanTransition(to); got != want {
				t.Errorf("%s -> %s = %v, want %v", from, to, got, want)
			}
		}
	}
	for _, status := range []entity.ExecutionStatus{entity.ExecutionPending, entity.ExecutionRunning, entity.ExecutionRetrying, entity.ExecutionWaiting, entity.ExecutionPaused} {
		if !slices.Contains(entity.SupervisedExecution{Status: status}.AllowedCommands(), entity.CommandStop) {
			t.Errorf("stop unavailable while %s", status)
		}
	}
	for _, status := range []entity.ExecutionStatus{entity.ExecutionStopped, entity.ExecutionCompleted} {
		if len((entity.SupervisedExecution{Status: status}).AllowedCommands()) != 0 {
			t.Errorf("commands available while %s", status)
		}
	}
}
