package services

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"runfoundry/internal/domain/entity"
)

// SupervisionBounds are the deployment-level maximums that every policy
// must stay within, whatever a user configures.
type SupervisionBounds struct {
	MaxRetries                 int
	MaxDelaySeconds            int
	MaxLoopIterations          int
	MaxExecutionTimeoutSeconds int
	MaxInterventionSeconds     int
}

// DefaultSupervisionBounds are the deployment maximums when none are set.
var DefaultSupervisionBounds = SupervisionBounds{
	MaxRetries:                 10,
	MaxDelaySeconds:            3600,
	MaxLoopIterations:          1000,
	MaxExecutionTimeoutSeconds: 24 * 3600,
	MaxInterventionSeconds:     7 * 24 * 3600,
}

// Structural limits of a policy, so evaluating one stays cheap.
const (
	maxRules             = 50
	maxBranchActions     = 10
	maxElseIf            = 10
	maxExpressionDepth   = 8
	maxExpressionNodes   = 64
	maxValueBytes        = 1024
	maxInListValues      = 50
	maxInstructionsRunes = 4000
	maxRuleIDBytes       = 64
	maxWaitSeconds       = 3600
	maxPolicyBytes       = 64 << 10
)

// DefaultSupervisionConfig is the policy a draft starts from: supervision
// off, three retries of transient errors with exponential backoff, then a
// pause for a person.
func DefaultSupervisionConfig() entity.SupervisionConfig {
	return entity.SupervisionConfig{
		SchemaVersion: entity.SupervisionSchemaVersion,
		Enabled:       false,
		DecisionMode:  entity.DecisionModeRules,
		Rules:         []entity.SupervisionRule{},
		RetryPolicy: entity.RetryPolicy{
			MaxRetries: 3, InitialDelaySeconds: 5, MaxDelaySeconds: 300, Backoff: entity.BackoffExponential,
			EligibleErrors: []string{CategoryNetworkTimeout, CategoryRateLimited, CategoryServerError},
			Fallback:       entity.ActionPause,
		},
		Limits: entity.ExecutionLimits{
			MaxLoopIterations: 100, ExecutionTimeoutSeconds: 3600, InterventionTimeoutSeconds: 86400,
		},
		RequestedCapabilities: []string{},
	}
}

// fieldType is the type of a condition context field.
type fieldType int

const (
	typeString fieldType = iota
	typeNumber
	typeBool
	typeStringList
)

func (t fieldType) String() string {
	return [...]string{"string", "number", "boolean", "list of strings"}[t]
}

// contextFields are the fields a condition may read. steps.<id>.status and
// steps.<id>.output are matched separately.
var contextFields = map[string]fieldType{
	"step.id":           typeString,
	"step.status":       typeString,
	"step.output":       typeString,
	"step.required":     typeBool,
	"error.category":    typeString,
	"error.message":     typeString,
	"retry.count":       typeNumber,
	"retry.max":         typeNumber,
	"loop.iteration":    typeNumber,
	"pr.number":         typeNumber,
	"pr.reviewDecision": typeString,
	"pr.status":         typeString,
	"pr.mergeable":      typeBool,
	"pr.merged":         typeBool,
	"ci.status":         typeString,
	"ci.failedChecks":   typeStringList,
}

// ContextFieldNames lists the condition fields, for documentation and
// editors; steps.<stepId>.status and steps.<stepId>.output are patterns.
func ContextFieldNames() []string {
	names := make([]string, 0, len(contextFields)+2)
	for name := range contextFields {
		names = append(names, name)
	}
	names = append(names, "steps.<stepId>.status", "steps.<stepId>.output")
	slices.Sort(names)
	return names
}

// lookupField returns the type of field and, for steps.<id>.*, the step ID.
func lookupField(field string) (fieldType, string, bool) {
	if t, ok := contextFields[field]; ok {
		return t, "", true
	}
	if rest, ok := strings.CutPrefix(field, "steps."); ok {
		if id, attr, ok := cutLast(rest, "."); ok && validStepRef(id) && (attr == "status" || attr == "output") {
			return typeString, id, true
		}
	}
	return 0, "", false
}

func cutLast(s, sep string) (string, string, bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return "", "", false
	}
	return s[:i], s[i+len(sep):], true
}

func validStepRef(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, r := range id {
		if !(r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}

var (
	comparisonOperators = []string{"eq", "ne", "gt", "gte", "lt", "lte", "contains", "startsWith", "endsWith", "in", "exists"}
	// codeWords are keys and operators that ask for code to run; they are
	// reported as unsafe instead of merely unknown.
	codeWords = []string{"script", "code", "eval", "exec", "execute", "shell", "command", "cmd", "javascript", "js",
		"function", "func", "lambda", "expr", "expression", "template", "run", "call", "go", "bash", "sh", "python", "regex", "matches"}
	ruleActions = []string{entity.ActionRetry, entity.ActionFixAndRetry, entity.ActionContinue, entity.ActionWait,
		entity.ActionPause, entity.ActionStop, entity.ActionRefreshChecks}
	knownCapabilities = []string{entity.CapabilityAutoFix, entity.CapabilityMetadataFix, entity.CapabilityConflictResolve}
)

// policyKeys describes the JSON object keys each part of a policy allows.
var policyKeys = map[string][]string{
	"config":      {"schemaVersion", "enabled", "instructions", "decisionMode", "rules", "retryPolicy", "limits", "requestedCapabilities"},
	"retryPolicy": {"maxRetries", "initialDelaySeconds", "maxDelaySeconds", "backoff", "eligibleErrors", "fallback"},
	"limits":      {"maxLoopIterations", "executionTimeoutSeconds", "interventionTimeoutSeconds"},
	"rule":        {"id", "type", "on", "condition", "then", "elseIf", "else", "body", "maxIterations", "timeoutSeconds"},
	"branch":      {"condition", "then"},
	"action":      {"action", "seconds"},
	"expression":  {"all", "any", "not", "field", "operator", "value"},
}

// DecodeSupervisionConfig reads a policy draft over the defaults, so a
// partial draft is completed. It reports unknown keys (unsafe ones as
// UNSAFE_EXPRESSION) and wrongly typed values as issues.
func DecodeSupervisionConfig(raw json.RawMessage) (entity.SupervisionConfig, []entity.PolicyIssue) {
	config := DefaultSupervisionConfig()
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return config, nil
	}
	if len(raw) > maxPolicyBytes {
		return config, []entity.PolicyIssue{{Path: "config", Code: entity.IssueTooComplex, Message: "The policy is too large."}}
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return config, []entity.PolicyIssue{{Path: "config", Code: entity.IssueInvalidValue, Message: "The policy is not valid JSON."}}
	}
	var issues []entity.PolicyIssue
	checkKeys(generic, "config", "", &issues)
	if len(issues) > 0 {
		return config, issues
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		var typeErr *json.UnmarshalTypeError
		path := "config"
		if errors.As(err, &typeErr) && typeErr.Field != "" {
			path = typeErr.Field
		}
		return config, []entity.PolicyIssue{{Path: path, Code: entity.IssueTypeMismatch, Message: "The value has the wrong type."}}
	}
	if config.Rules == nil {
		config.Rules = []entity.SupervisionRule{}
	}
	if config.RequestedCapabilities == nil {
		config.RequestedCapabilities = []string{}
	}
	if config.RetryPolicy.EligibleErrors == nil {
		config.RetryPolicy.EligibleErrors = []string{}
	}
	return config, nil
}

func joinPath(base, key string) string {
	if base == "" {
		return key
	}
	return base + "." + key
}

// checkKeys walks value as the policy part kind and reports unknown keys.
func checkKeys(value any, kind, path string, issues *[]entity.PolicyIssue) {
	object, ok := value.(map[string]any)
	if !ok {
		if value != nil && kind == "config" {
			*issues = append(*issues, entity.PolicyIssue{Path: "config", Code: entity.IssueTypeMismatch, Message: "The policy must be an object."})
		}
		return
	}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		child := object[key]
		at := joinPath(path, key)
		if !slices.Contains(policyKeys[kind], key) {
			if slices.Contains(codeWords, strings.ToLower(key)) {
				*issues = append(*issues, entity.PolicyIssue{Path: at, Code: entity.IssueUnsafeExpression,
					Message: "Policies cannot contain code; use the supported conditions and actions."})
			} else {
				*issues = append(*issues, entity.PolicyIssue{Path: at, Code: entity.IssueUnknownField, Message: "This setting is not supported."})
			}
			continue
		}
		switch {
		case kind == "config" && (key == "retryPolicy" || key == "limits"):
			checkKeys(child, key, at, issues)
		case kind == "config" && key == "rules":
			eachItem(child, at, func(item any, p string) { checkKeys(item, "rule", p, issues) })
		case kind == "rule" && key == "condition", kind == "branch" && key == "condition", kind == "expression" && key == "not":
			checkKeys(child, "expression", at, issues)
		case kind == "rule" && (key == "then" || key == "else" || key == "body"), kind == "branch" && key == "then":
			eachItem(child, at, func(item any, p string) { checkKeys(item, "action", p, issues) })
		case kind == "rule" && key == "elseIf":
			eachItem(child, at, func(item any, p string) { checkKeys(item, "branch", p, issues) })
		case kind == "expression" && (key == "all" || key == "any"):
			eachItem(child, at, func(item any, p string) { checkKeys(item, "expression", p, issues) })
		}
	}
}

func eachItem(value any, path string, visit func(any, string)) {
	items, ok := value.([]any)
	if !ok {
		return
	}
	for i, item := range items {
		visit(item, fmt.Sprintf("%s[%d]", path, i))
	}
}

// policyValidator collects the issues of one policy.
type policyValidator struct {
	bounds   SupervisionBounds
	steps    []string // nil: step references are not checked
	errors   []entity.PolicyIssue
	warnings []entity.PolicyIssue
	nodes    int
}

func (v *policyValidator) fail(path, code, message string) {
	v.errors = append(v.errors, entity.PolicyIssue{Path: path, Code: code, Message: message})
}

func (v *policyValidator) warn(path, code, message string) {
	v.warnings = append(v.warnings, entity.PolicyIssue{Path: path, Code: code, Message: message})
}

// ValidateSupervisionConfig checks a decoded policy against bounds. steps,
// when not nil, are the step IDs of the workflow the policy will run, and
// every step reference must name one of them.
func ValidateSupervisionConfig(config entity.SupervisionConfig, bounds SupervisionBounds, steps []string) (errs, warnings []entity.PolicyIssue) {
	v := &policyValidator{bounds: bounds, steps: steps}
	if config.SchemaVersion != entity.SupervisionSchemaVersion {
		v.fail("schemaVersion", entity.IssueUnsupportedVersion, fmt.Sprintf("Only schema version %d is supported.", entity.SupervisionSchemaVersion))
	}
	if utf8.RuneCountInString(config.Instructions) > maxInstructionsRunes {
		v.fail("instructions", entity.IssueOutOfRange, fmt.Sprintf("Instructions must be at most %d characters.", maxInstructionsRunes))
	}
	if config.DecisionMode != entity.DecisionModeRules && config.DecisionMode != entity.DecisionModeHybrid {
		v.fail("decisionMode", entity.IssueInvalidValue, "Choose rules or hybrid.")
	}
	v.retryPolicy(config.RetryPolicy)
	v.limits(config.Limits)
	for i, capability := range config.RequestedCapabilities {
		if !slices.Contains(knownCapabilities, capability) {
			v.fail(fmt.Sprintf("requestedCapabilities[%d]", i), entity.IssueInvalidValue, "Unknown capability.")
		} else {
			v.warn(fmt.Sprintf("requestedCapabilities[%d]", i), entity.IssueInvalidValue,
				"Requested capabilities are not granted automatically; actions that need them pause for a person.")
		}
	}
	if len(config.Rules) > maxRules {
		v.fail("rules", entity.IssueTooComplex, fmt.Sprintf("A policy may have at most %d rules.", maxRules))
	}
	seen := make(map[string]bool)
	for i, rule := range config.Rules {
		if i >= maxRules {
			break
		}
		v.rule(rule, fmt.Sprintf("rules[%d]", i), config.Limits, seen)
	}
	return v.errors, v.warnings
}

func (v *policyValidator) retryPolicy(p entity.RetryPolicy) {
	if p.MaxRetries < 0 || p.MaxRetries > v.bounds.MaxRetries {
		v.fail("retryPolicy.maxRetries", entity.IssueOutOfRange, fmt.Sprintf("Use 0 to %d retries.", v.bounds.MaxRetries))
	}
	if p.InitialDelaySeconds < 0 || p.InitialDelaySeconds > v.bounds.MaxDelaySeconds {
		v.fail("retryPolicy.initialDelaySeconds", entity.IssueOutOfRange, fmt.Sprintf("Use 0 to %d seconds.", v.bounds.MaxDelaySeconds))
	}
	if p.MaxDelaySeconds < p.InitialDelaySeconds || p.MaxDelaySeconds > v.bounds.MaxDelaySeconds {
		v.fail("retryPolicy.maxDelaySeconds", entity.IssueOutOfRange,
			fmt.Sprintf("Use at least the initial delay and at most %d seconds.", v.bounds.MaxDelaySeconds))
	}
	if !slices.Contains([]string{entity.BackoffFixed, entity.BackoffLinear, entity.BackoffExponential}, p.Backoff) {
		v.fail("retryPolicy.backoff", entity.IssueInvalidValue, "Choose fixed, linear or exponential.")
	}
	for i, category := range p.EligibleErrors {
		if !slices.Contains(FailureCategories, category) {
			v.fail(fmt.Sprintf("retryPolicy.eligibleErrors[%d]", i), entity.IssueInvalidValue, "Unknown error category.")
		} else if !slices.Contains(retryableCategories, category) {
			v.fail(fmt.Sprintf("retryPolicy.eligibleErrors[%d]", i), entity.IssueInvalidValue,
				"This error is never retried automatically: a person or a safety check must resolve it.")
		}
	}
	if p.Fallback != entity.ActionPause && p.Fallback != entity.ActionStop {
		v.fail("retryPolicy.fallback", entity.IssueInvalidValue, "Choose pause or stop.")
	}
}

func (v *policyValidator) limits(l entity.ExecutionLimits) {
	if l.MaxLoopIterations < 1 || l.MaxLoopIterations > v.bounds.MaxLoopIterations {
		v.fail("limits.maxLoopIterations", entity.IssueOutOfRange, fmt.Sprintf("Use 1 to %d iterations.", v.bounds.MaxLoopIterations))
	}
	if l.ExecutionTimeoutSeconds < 60 || l.ExecutionTimeoutSeconds > v.bounds.MaxExecutionTimeoutSeconds {
		v.fail("limits.executionTimeoutSeconds", entity.IssueOutOfRange, fmt.Sprintf("Use 60 to %d seconds.", v.bounds.MaxExecutionTimeoutSeconds))
	}
	if l.InterventionTimeoutSeconds < 60 || l.InterventionTimeoutSeconds > v.bounds.MaxInterventionSeconds {
		v.fail("limits.interventionTimeoutSeconds", entity.IssueOutOfRange, fmt.Sprintf("Use 60 to %d seconds.", v.bounds.MaxInterventionSeconds))
	}
}

func (v *policyValidator) rule(rule entity.SupervisionRule, path string, limits entity.ExecutionLimits, seen map[string]bool) {
	switch {
	case strings.TrimSpace(rule.ID) == "":
		v.fail(path+".id", entity.IssueRequired, "Give the rule an ID.")
	case len(rule.ID) > maxRuleIDBytes || !validStepRef(rule.ID):
		v.fail(path+".id", entity.IssueInvalidValue, "Use letters, digits, - and _ in rule IDs.")
	case seen[rule.ID]:
		v.fail(path+".id", entity.IssueDuplicateID, "Another rule has this ID.")
	}
	seen[rule.ID] = true
	switch rule.On {
	case "", entity.TriggerFailure:
	case entity.TriggerSuccess:
		// A step that succeeded has nothing to retry, correct or wait for:
		// success rules only stop, pause or let the workflow continue.
		if rule.Type == entity.RuleWhile {
			v.fail(path+".on", entity.IssueInvalidValue, "Loops recover from failures; use an if rule on success.")
		}
		for _, branch := range append(append([][]entity.RuleAction{rule.Then, rule.Else}, branchActions(rule.ElseIf)...), rule.Body) {
			for _, action := range branch {
				if !slices.Contains(successActions, action.Action) {
					v.fail(path+".on", entity.IssueInvalidValue, "Rules on success may only stop, pause or continue.")
				}
			}
		}
	default:
		v.fail(path+".on", entity.IssueInvalidValue, "Choose failure or success.")
	}
	if rule.Condition == nil {
		v.fail(path+".condition", entity.IssueRequired, "Add a condition.")
	} else {
		v.nodes = 0
		v.expression(*rule.Condition, path+".condition", 1)
	}
	switch rule.Type {
	case entity.RuleIf:
		if len(rule.Body) > 0 || rule.MaxIterations != 0 || rule.TimeoutSeconds != 0 {
			v.fail(path, entity.IssueInvalidValue, "body, maxIterations and timeoutSeconds belong to while rules.")
		}
		if len(rule.Then) == 0 {
			v.fail(path+".then", entity.IssueRequired, "Add at least one action.")
		}
		v.actions(rule.Then, path+".then", false)
		if len(rule.ElseIf) > maxElseIf {
			v.fail(path+".elseIf", entity.IssueTooComplex, fmt.Sprintf("Use at most %d else-if branches.", maxElseIf))
		}
		for i, branch := range rule.ElseIf {
			at := fmt.Sprintf("%s.elseIf[%d]", path, i)
			if branch.Condition == nil {
				v.fail(at+".condition", entity.IssueRequired, "Add a condition.")
			} else {
				v.nodes = 0
				v.expression(*branch.Condition, at+".condition", 1)
			}
			if len(branch.Then) == 0 {
				v.fail(at+".then", entity.IssueRequired, "Add at least one action.")
			}
			v.actions(branch.Then, at+".then", false)
		}
		v.actions(rule.Else, path+".else", false)
	case entity.RuleWhile:
		if len(rule.Then) > 0 || len(rule.ElseIf) > 0 || len(rule.Else) > 0 {
			v.fail(path, entity.IssueInvalidValue, "then, elseIf and else belong to if rules.")
		}
		if rule.MaxIterations < 1 || rule.MaxIterations > limits.MaxLoopIterations {
			v.fail(path+".maxIterations", entity.IssueOutOfRange, fmt.Sprintf("Use 1 to %d iterations.", limits.MaxLoopIterations))
		}
		if rule.TimeoutSeconds < 1 || rule.TimeoutSeconds > limits.ExecutionTimeoutSeconds {
			v.fail(path+".timeoutSeconds", entity.IssueOutOfRange, fmt.Sprintf("Use 1 to %d seconds.", limits.ExecutionTimeoutSeconds))
		}
		if len(rule.Body) == 0 {
			v.fail(path+".body", entity.IssueRequired, "Add at least one action.")
		}
		v.actions(rule.Body, path+".body", true)
		hasWait := false
		for _, action := range rule.Body {
			hasWait = hasWait || action.Action == entity.ActionWait
		}
		if len(rule.Body) > 0 && !hasWait {
			v.fail(path+".body", entity.IssueInvalidValue, "A loop must wait between iterations.")
		}
	default:
		v.fail(path+".type", entity.IssueInvalidValue, "Choose if or while.")
	}
}

// successActions are the actions a rule on success may take.
var successActions = []string{entity.ActionStop, entity.ActionPause, entity.ActionContinue}

func branchActions(branches []entity.RuleBranch) [][]entity.RuleAction {
	actions := make([][]entity.RuleAction, len(branches))
	for i, branch := range branches {
		actions[i] = branch.Then
	}
	return actions
}

func (v *policyValidator) actions(actions []entity.RuleAction, path string, loop bool) {
	if len(actions) > maxBranchActions {
		v.fail(path, entity.IssueTooComplex, fmt.Sprintf("Use at most %d actions.", maxBranchActions))
	}
	for i, action := range actions {
		at := fmt.Sprintf("%s[%d]", path, i)
		if !slices.Contains(ruleActions, action.Action) {
			if slices.Contains(codeWords, strings.ToLower(action.Action)) {
				v.fail(at+".action", entity.IssueUnsafeExpression, "Policies cannot run commands or code.")
			} else {
				v.fail(at+".action", entity.IssueUnknownAction, "This action is not supported.")
			}
			continue
		}
		if action.Action == entity.ActionRefreshChecks && !loop {
			v.fail(at+".action", entity.IssueInvalidValue, "refreshChecks is only available inside a while loop.")
		}
		if action.Action == entity.ActionWait {
			if action.Seconds < 1 || action.Seconds > maxWaitSeconds {
				v.fail(at+".seconds", entity.IssueOutOfRange, fmt.Sprintf("Wait 1 to %d seconds.", maxWaitSeconds))
			}
		} else if action.Seconds != 0 {
			v.fail(at+".seconds", entity.IssueInvalidValue, "Only wait takes seconds.")
		}
	}
}

func (v *policyValidator) expression(e entity.Expression, path string, depth int) {
	v.nodes++
	if v.nodes == maxExpressionNodes+1 {
		v.fail(path, entity.IssueTooComplex, fmt.Sprintf("A condition may have at most %d parts.", maxExpressionNodes))
	}
	if v.nodes > maxExpressionNodes {
		return
	}
	if depth > maxExpressionDepth {
		v.fail(path, entity.IssueTooComplex, fmt.Sprintf("Conditions may nest at most %d levels.", maxExpressionDepth))
		return
	}
	kinds := 0
	if e.All != nil {
		kinds++
	}
	if e.Any != nil {
		kinds++
	}
	if e.Not != nil {
		kinds++
	}
	comparison := e.Field != "" || e.Operator != "" || len(e.Value) > 0
	if comparison {
		kinds++
	}
	if kinds != 1 {
		v.fail(path, entity.IssueInvalidValue, "Use exactly one of all, any, not, or a field comparison.")
		return
	}
	switch {
	case e.All != nil || e.Any != nil:
		group, key := e.All, "all"
		if e.Any != nil {
			group, key = e.Any, "any"
		}
		if len(group) == 0 {
			v.fail(path+"."+key, entity.IssueRequired, "Add at least one condition.")
		}
		for i, child := range group {
			v.expression(child, fmt.Sprintf("%s.%s[%d]", path, key, i), depth+1)
		}
	case e.Not != nil:
		v.expression(*e.Not, path+".not", depth+1)
	default:
		v.comparison(e, path)
	}
}

func looksLikeCode(s string) bool {
	return strings.ContainsAny(s, "(){};`$\\|&<>") || strings.Contains(s, "{{")
}

func (v *policyValidator) comparison(e entity.Expression, path string) {
	t, stepID, ok := lookupField(e.Field)
	switch {
	case e.Field == "":
		v.fail(path+".field", entity.IssueRequired, "Choose a field.")
		return
	case looksLikeCode(e.Field):
		v.fail(path+".field", entity.IssueUnsafeExpression, "Fields cannot contain code.")
		return
	case !ok:
		v.fail(path+".field", entity.IssueUnknownField, "The selected field is unavailable.")
		return
	}
	if stepID != "" && v.steps != nil && !slices.Contains(v.steps, stepID) {
		v.fail(path+".field", entity.IssueUnknownStep, fmt.Sprintf("The workflow has no step %q.", stepID))
	}
	if !slices.Contains(comparisonOperators, e.Operator) {
		if slices.Contains(codeWords, strings.ToLower(e.Operator)) || looksLikeCode(e.Operator) {
			v.fail(path+".operator", entity.IssueUnsafeExpression, "Operators cannot run code.")
		} else {
			v.fail(path+".operator", entity.IssueUnknownOperator, "The selected operator is unavailable.")
		}
		return
	}
	if len(e.Value) > maxValueBytes {
		v.fail(path+".value", entity.IssueTooComplex, fmt.Sprintf("Values may be at most %d bytes.", maxValueBytes))
		return
	}
	value, err := decodeValue(e.Value)
	if err != nil {
		v.fail(path+".value", entity.IssueTypeMismatch, "The value must be a string, number, boolean or list.")
		return
	}
	mismatch := func(want string) {
		v.fail(path+".value", entity.IssueTypeMismatch, fmt.Sprintf("%s compares %s with %s.", e.Operator, e.Field, want))
	}
	switch e.Operator {
	case "exists":
		if value != nil {
			if _, isBool := value.(bool); !isBool {
				mismatch("true or false")
			}
		}
	case "eq", "ne":
		if !scalarMatches(t, value) {
			mismatch("a " + t.String())
		}
	case "gt", "gte", "lt", "lte":
		if t != typeNumber {
			v.fail(path+".operator", entity.IssueTypeMismatch, fmt.Sprintf("%s is not a number.", e.Field))
		} else if _, isNumber := value.(float64); !isNumber {
			mismatch("a number")
		}
	case "startsWith", "endsWith":
		if t != typeString {
			v.fail(path+".operator", entity.IssueTypeMismatch, fmt.Sprintf("%s is not text.", e.Field))
		} else if _, isString := value.(string); !isString {
			mismatch("text")
		}
	case "contains":
		if t != typeString && t != typeStringList {
			v.fail(path+".operator", entity.IssueTypeMismatch, fmt.Sprintf("%s is not text or a list.", e.Field))
		} else if _, isString := value.(string); !isString {
			mismatch("text")
		}
	case "in":
		list, isList := value.([]any)
		if !isList || len(list) == 0 || t == typeStringList {
			mismatch("a non-empty list")
			return
		}
		if len(list) > maxInListValues {
			v.fail(path+".value", entity.IssueTooComplex, fmt.Sprintf("Lists may have at most %d values.", maxInListValues))
		}
		for _, item := range list {
			if !scalarMatches(t, item) {
				mismatch("a list of " + t.String() + " values")
				return
			}
		}
	}
	if s, isString := value.(string); isString && looksLikeCode(s) && strings.Contains(s, "{{") {
		v.fail(path+".value", entity.IssueUnsafeExpression, "Values cannot contain templates.")
	}
}

func scalarMatches(t fieldType, value any) bool {
	switch value.(type) {
	case string:
		return t == typeString
	case float64:
		return t == typeNumber
	case bool:
		return t == typeBool
	}
	return false
}

// decodeValue reads a comparison value: absent is nil.
func decodeValue(raw json.RawMessage) (any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	if _, isObject := value.(map[string]any); isObject {
		return nil, errors.New("objects are not values")
	}
	if list, isList := value.([]any); isList {
		for _, item := range list {
			switch item.(type) {
			case string, float64, bool:
			default:
				return nil, errors.New("lists hold scalars")
			}
		}
	}
	return value, nil
}

// definitionStepIDs returns the IDs of the steps a run of def executes.
func definitionStepIDs(def entity.Definition) []string {
	ids := make([]string, len(def.Steps))
	for i, step := range def.Steps {
		ids[i] = step.ID
	}
	return ids
}

// formatSeconds is a short human duration for explanations.
func formatSeconds(seconds int) string {
	if seconds == 1 {
		return "1 second"
	}
	return strconv.Itoa(seconds) + " seconds"
}
