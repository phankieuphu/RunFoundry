package entity

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// SupervisionSchemaVersion is the only supervision configuration schema
// version this build understands.
const SupervisionSchemaVersion = 1

// Decision modes of a supervision policy.
const (
	DecisionModeRules  = "rules"
	DecisionModeHybrid = "hybrid"
)

// Backoff strategies of a retry policy.
const (
	BackoffFixed       = "fixed"
	BackoffLinear      = "linear"
	BackoffExponential = "exponential"
)

// SupervisionConfig is a supervise-mode policy as the shared API contract
// describes it. The JSON form is the contract and is also what the
// database stores, so its tags must not change without a schema version.
type SupervisionConfig struct {
	SchemaVersion int               `json:"schemaVersion"`
	Enabled       bool              `json:"enabled"`
	Instructions  string            `json:"instructions"`
	DecisionMode  string            `json:"decisionMode"`
	Rules         []SupervisionRule `json:"rules"`
	RetryPolicy   RetryPolicy       `json:"retryPolicy"`
	Limits        ExecutionLimits   `json:"limits"`
	// RequestedCapabilities is what the user asks the supervisor to be
	// allowed to do; the backend computes the effective capabilities.
	RequestedCapabilities []string `json:"requestedCapabilities"`
}

// RetryPolicy bounds automatic retries of a failed step.
type RetryPolicy struct {
	MaxRetries          int      `json:"maxRetries"`
	InitialDelaySeconds int      `json:"initialDelaySeconds"`
	MaxDelaySeconds     int      `json:"maxDelaySeconds"`
	Backoff             string   `json:"backoff"`
	EligibleErrors      []string `json:"eligibleErrors"`
	// Fallback is what happens once retries are exhausted: pause or stop.
	Fallback string `json:"fallback"`
}

// ExecutionLimits bound a supervised execution.
type ExecutionLimits struct {
	MaxLoopIterations          int `json:"maxLoopIterations"`
	ExecutionTimeoutSeconds    int `json:"executionTimeoutSeconds"`
	InterventionTimeoutSeconds int `json:"interventionTimeoutSeconds"`
}

// Rule block types.
const (
	RuleIf    = "if"
	RuleWhile = "while"
)

// Rule triggers: when a rule is evaluated.
const (
	// TriggerFailure rules decide how to recover from a failed step (the
	// default).
	TriggerFailure = "failure"
	// TriggerSuccess rules are evaluated after each step succeeds, during
	// normal execution; they may stop or pause the workflow, or continue.
	TriggerSuccess = "success"
)

// SupervisionRule is a conditional (if) or loop (while) block.
type SupervisionRule struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	// On is when the rule is evaluated: "failure" (default, also when
	// empty) or "success".
	On             string       `json:"on,omitempty"`
	Condition      *Expression  `json:"condition,omitempty"`
	Then           []RuleAction `json:"then,omitempty"`
	ElseIf         []RuleBranch `json:"elseIf,omitempty"`
	Else           []RuleAction `json:"else,omitempty"`
	Body           []RuleAction `json:"body,omitempty"`
	MaxIterations  int          `json:"maxIterations,omitempty"`
	TimeoutSeconds int          `json:"timeoutSeconds,omitempty"`
}

// Trigger returns when the rule is evaluated.
func (r SupervisionRule) Trigger() string {
	if r.On == TriggerSuccess {
		return TriggerSuccess
	}
	return TriggerFailure
}

// RuleBranch is one else-if branch of a conditional rule.
type RuleBranch struct {
	Condition *Expression  `json:"condition"`
	Then      []RuleAction `json:"then"`
}

// Rule actions. The supervisor decisions (retry, continue, wait, pause,
// stop, fix_and_retry) plus refreshChecks, which only rereads external
// state inside a loop.
const (
	ActionRetry         = "retry"
	ActionFixAndRetry   = "fix_and_retry"
	ActionContinue      = "continue"
	ActionWait          = "wait"
	ActionPause         = "pause"
	ActionStop          = "stop"
	ActionRefreshChecks = "refreshChecks"
)

// RuleAction is one action of a rule branch or loop body.
type RuleAction struct {
	Action  string `json:"action"`
	Seconds int    `json:"seconds,omitempty"`
}

// Expression is a node of the restricted condition language: exactly one
// of a logical group (all, any, not) or a comparison (field, operator,
// value).
type Expression struct {
	All      []Expression    `json:"all,omitempty"`
	Any      []Expression    `json:"any,omitempty"`
	Not      *Expression     `json:"not,omitempty"`
	Field    string          `json:"field,omitempty"`
	Operator string          `json:"operator,omitempty"`
	Value    json.RawMessage `json:"value,omitempty"`
}

// Capabilities a policy may request. Only the backend grants them.
const (
	CapabilityAutoFix         = "auto_fix"
	CapabilityMetadataFix     = "metadata_fix"
	CapabilityConflictResolve = "conflict_resolution"
)

// StoredSupervisionConfig is a saved policy: a revision of a chat's policy
// (ChatID set) or the immutable snapshot a run executes with (RunID set).
type StoredSupervisionConfig struct {
	ID        string
	ChatID    string
	RunID     string
	Revision  int64
	Config    SupervisionConfig
	CreatedBy string
	CreatedAt time.Time
}

// PolicyIssue is one validation finding, addressed by a JSON-ish path such
// as rules[0].condition.field.
type PolicyIssue struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Policy issue codes.
const (
	IssueRequired           = "REQUIRED"
	IssueUnknownField       = "UNKNOWN_FIELD"
	IssueUnknownOperator    = "UNKNOWN_OPERATOR"
	IssueTypeMismatch       = "TYPE_MISMATCH"
	IssueUnknownAction      = "UNKNOWN_ACTION"
	IssueUnknownStep        = "UNKNOWN_STEP"
	IssueOutOfRange         = "OUT_OF_RANGE"
	IssueTooComplex         = "TOO_COMPLEX"
	IssueUnsafeExpression   = "UNSAFE_EXPRESSION"
	IssueUnsupportedVersion = "UNSUPPORTED_SCHEMA_VERSION"
	IssueInvalidValue       = "INVALID_VALUE"
	IssueDuplicateID        = "DUPLICATE_ID"
)

// PolicyError reports an invalid policy with every finding. It matches
// ErrInvalidPolicy, and ErrUnsafeExpression when any finding is unsafe.
type PolicyError struct {
	Issues []PolicyIssue
}

func (e *PolicyError) Error() string {
	parts := make([]string, 0, len(e.Issues))
	for _, issue := range e.Issues {
		parts = append(parts, issue.Path+": "+issue.Message)
	}
	return "invalid supervision policy: " + strings.Join(parts, "; ")
}

func (e *PolicyError) Is(target error) bool {
	if target == ErrInvalidPolicy {
		return true
	}
	if target == ErrUnsafeExpression {
		for _, issue := range e.Issues {
			if issue.Code == IssueUnsafeExpression {
				return true
			}
		}
	}
	return false
}

var (
	// ErrInvalidPolicy marks a supervision policy that failed validation.
	ErrInvalidPolicy = errors.New("invalid supervision policy")
	// ErrUnsafeExpression marks a policy that tries to run code.
	ErrUnsafeExpression = errors.New("unsafe supervision expression")
)
