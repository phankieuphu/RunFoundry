package services

import (
	"fmt"
	"slices"
	"time"

	"runfoundry/internal/domain/entity"
)

// DecisionInput is everything the decision engine may consider about one
// failure. It is plain data: deciding never calls out.
type DecisionInput struct {
	Config  entity.SupervisionConfig
	StepID  string
	Failure Failure
	// RetryCount is the automatic retries this step already used.
	RetryCount int
	Context    EvalContext
	Checkpoint entity.ExecutionCheckpoint
	Now        time.Time
	// Deadline is when the execution's active time runs out.
	Deadline time.Time
	// Capabilities are the effective (granted) capabilities.
	Capabilities []string
	Jitter       func() float64
	// StepOptional is set when the failed step is optional: continuing
	// past its failure does not leave a required prerequisite unmet.
	StepOptional bool
}

// Recommendation is a decision the engine proposes and the safety guard
// approved, possibly by replacing the original proposal (Blocked).
type Recommendation struct {
	Action      string
	Source      string
	RuleID      string
	Explanation string
	Category    string
	// Wait is the delay before a retry or recheck.
	Wait time.Duration
	// LoopID is the while rule whose body asked to wait.
	LoopID string
	// Blocked is the proposal the safety guard refused, if any.
	Blocked *Recommendation
	// Fix is the diagnosed correction instruction for fix_and_retry.
	Fix string
	// Verified is set on a continue whose outcome the supervisor verified
	// itself (a pull request GitHub reports merged); Output is then the
	// step's result.
	Verified bool
	Output   string
	// actor is the principal of a human decision.
	actor string
}

// defaultCIWait is how long the default policy waits for pending checks.
var defaultCIWait = 30 * time.Second

// Decide picks the action for a failure. Precedence: mandatory safety
// restrictions, then the user's rules in order, then the default recovery
// policy, then a pause for a person. Every result passes the safety guard.
func Decide(input DecisionInput) Recommendation {
	return guard(propose(input), input)
}

func propose(input DecisionInput) Recommendation {
	category := input.Failure.Category
	base := Recommendation{Category: category}
	if !input.Deadline.IsZero() && !input.Now.Before(input.Deadline) {
		base.Action, base.Source = entity.ActionPause, entity.DecisionSourceSafety
		base.Category = "execution_timeout"
		base.Explanation = "The execution reached its time limit; a person must decide how to continue."
		return base
	}
	if slices.Contains(protectedCategories, category) {
		base.Action, base.Source = entity.ActionPause, entity.DecisionSourceSafety
		base.Explanation = protectedExplanation(category)
		return base
	}
	for _, rule := range input.Config.Rules {
		if rule.Trigger() != entity.TriggerFailure {
			continue // evaluated after steps succeed, not on failures
		}
		if rec, matched := applyRule(rule, input); matched {
			rec.Category = category
			return rec
		}
	}
	return defaultRecovery(input)
}

func protectedExplanation(category string) string {
	switch category {
	case CategoryMergeConflict:
		return "The change conflicts with its target branch. Automatic conflict resolution is disabled, so a person must resolve it."
	case CategoryApprovalRequired:
		return "A required approval is missing. Obtain it, then resume."
	case CategoryPermissionDenied:
		return "The account lacks a permission this step needs. Grant it, then resume."
	case CategoryBranchProtection:
		return "Branch protection refused the change. RunFoundry never bypasses branch protection."
	}
	return "A person must resolve this failure."
}

// applyRule evaluates one rule; matched is false when the rule does not
// apply and the next one should be tried.
func applyRule(rule entity.SupervisionRule, input DecisionInput) (Recommendation, bool) {
	unavailable := func(err error) (Recommendation, bool) {
		return Recommendation{Action: entity.ActionPause, Source: entity.DecisionSourceRule, RuleID: rule.ID,
			Explanation: fmt.Sprintf("Rule %s could not be evaluated safely (%v), so the supervisor paused.", rule.ID, SanitizeEvidence(err.Error()))}, true
	}
	if rule.Condition == nil {
		return Recommendation{}, false
	}
	holds, err := EvaluateExpression(*rule.Condition, input.Context)
	if err != nil {
		return unavailable(err)
	}
	switch rule.Type {
	case entity.RuleIf:
		if holds {
			return fromActions(rule.Then, rule.ID, "then")
		}
		for i, branch := range rule.ElseIf {
			if branch.Condition == nil {
				continue
			}
			ok, err := EvaluateExpression(*branch.Condition, input.Context)
			if err != nil {
				return unavailable(err)
			}
			if ok {
				return fromActions(branch.Then, rule.ID, fmt.Sprintf("else-if %d", i+1))
			}
		}
		if len(rule.Else) > 0 {
			return fromActions(rule.Else, rule.ID, "else")
		}
		return Recommendation{}, false
	case entity.RuleWhile:
		if !holds {
			return Recommendation{}, false
		}
		iteration := input.Checkpoint.LoopIterations[rule.ID]
		started, ok := input.Checkpoint.LoopStarted[rule.ID]
		if !ok {
			started = input.Now
		}
		pause := func(why string) (Recommendation, bool) {
			return Recommendation{Action: entity.ActionPause, Source: entity.DecisionSourceSafety, RuleID: rule.ID, LoopID: rule.ID,
				Category: "loop_limit", Explanation: fmt.Sprintf("Loop %s %s, so the supervisor paused.", rule.ID, why)}, true
		}
		switch {
		case iteration >= rule.MaxIterations:
			return pause(fmt.Sprintf("reached its limit of %d iterations", rule.MaxIterations))
		case input.Checkpoint.TotalIterations >= input.Config.Limits.MaxLoopIterations:
			return pause(fmt.Sprintf("would exceed the execution's budget of %d loop iterations", input.Config.Limits.MaxLoopIterations))
		case input.Now.Sub(started) >= time.Duration(rule.TimeoutSeconds)*time.Second:
			return pause(fmt.Sprintf("ran longer than %s", formatSeconds(rule.TimeoutSeconds)))
		}
		rec, matched := fromActions(rule.Body, rule.ID, fmt.Sprintf("iteration %d", iteration+1))
		rec.LoopID = rule.ID
		return rec, matched
	}
	return Recommendation{}, false
}

// fromActions turns a branch's actions into a decision: the first action
// that decides (refreshChecks only rereads state, which every recheck does).
func fromActions(actions []entity.RuleAction, ruleID, branch string) (Recommendation, bool) {
	for _, action := range actions {
		if action.Action == entity.ActionRefreshChecks {
			continue
		}
		rec := Recommendation{Action: action.Action, Source: entity.DecisionSourceRule, RuleID: ruleID,
			Explanation: fmt.Sprintf("Rule %s (%s) chose %s.", ruleID, branch, action.Action)}
		if action.Action == entity.ActionWait {
			rec.Wait = time.Duration(action.Seconds) * time.Second
			rec.Explanation = fmt.Sprintf("Rule %s (%s) waits %s before checking again.", ruleID, branch, formatSeconds(action.Seconds))
		}
		return rec, true
	}
	return Recommendation{}, false
}

func defaultRecovery(input DecisionInput) Recommendation {
	category := input.Failure.Category
	rec := Recommendation{Source: entity.DecisionSourceDefault, Category: category}
	switch {
	case slices.Contains(input.Config.RetryPolicy.EligibleErrors, category):
		rec.Action, rec.Explanation = entity.ActionRetry, fmt.Sprintf("The step failed with a transient error (%s).", category)
	case category == CategoryPRAlreadyExists:
		// The step's retry first looks the pull request up on GitHub and
		// reuses it; it writes only when none is open.
		rec.Action = entity.ActionRetry
		rec.Explanation = "The pull request already exists; the retry first verifies it on GitHub and reuses it instead of opening another."
	case category == CategoryAlreadyMerged:
		// Never retried: the merge is verified on GitHub and its outcome
		// reused, or a person checks it.
		merged, verified := input.Context["pr.merged"].(bool)
		number, _ := input.Context["pr.number"].(float64)
		if verified && merged {
			rec.Action, rec.Verified = entity.ActionContinue, true
			rec.Output = fmt.Sprintf("Supervise mode verified on GitHub that pull request #%d is merged, so the step was not run again.", int(number))
			rec.Explanation = fmt.Sprintf("GitHub confirms pull request #%d is merged; the step's outcome is reused without running it again.", int(number))
		} else {
			rec.Action = entity.ActionPause
			rec.Explanation = "The step reports that the pull request is already merged, but GitHub did not confirm it. A person must verify the merge."
		}
	case category == CategoryCIPending:
		rec.Action, rec.Wait = entity.ActionWait, defaultCIWait
		rec.Explanation = "Checks are still running; the supervisor checks again later."
	case category == CategoryInvalidPRMetadata || category == CategoryCIFailed:
		rec.Action = entity.ActionFixAndRetry
		rec.Explanation = fmt.Sprintf("The failure (%s) needs a correction before a retry.", category)
	case category == CategoryNoChanges:
		rec.Action = entity.ActionPause
		rec.Explanation = "There are no changes to propose. Check whether the intended changes already exist."
	default:
		rec.Action = entity.ActionPause
		rec.Explanation = fmt.Sprintf("No rule covers this failure (%s), so a person must decide.", category)
	}
	return rec
}

// guard is the safety guard: it validates the proposal against the
// policy's limits and the effective permissions, and replaces anything it
// refuses with a pause (or the configured fallback once retries run out).
func guard(rec Recommendation, input DecisionInput) Recommendation {
	block := func(action, explanation string) Recommendation {
		original := rec
		original.Blocked = nil
		source := entity.DecisionSourceSafety
		return Recommendation{Action: action, Source: source, RuleID: rec.RuleID, Category: rec.Category,
			Explanation: explanation, Blocked: &original}
	}
	policy := input.Config.RetryPolicy
	switch rec.Action {
	case entity.ActionRetry, entity.ActionFixAndRetry:
		if slices.Contains(protectedCategories, rec.Category) {
			return block(entity.ActionPause, protectedExplanation(rec.Category))
		}
		if input.RetryCount >= policy.MaxRetries {
			fallback := policy.Fallback
			if fallback != entity.ActionStop {
				fallback = entity.ActionPause
			}
			exhausted := block(fallback, fmt.Sprintf("The step used all %d automatic retries; applying the fallback (%s).", policy.MaxRetries, fallback))
			exhausted.Source = entity.DecisionSourceDefault
			exhausted.Category = CategoryRetryExhausted
			return exhausted
		}
		if rec.Action == entity.ActionFixAndRetry && len(input.Capabilities) == 0 {
			return block(entity.ActionPause, "Automatic corrections are not authorized for this run (no correction capability is granted); a person must make the fix.")
		}
		rec.Wait = RetryDelay(policy, input.RetryCount+1, input.Failure.RetryAfter, input.Jitter)
		rec.Explanation += fmt.Sprintf(" Retry %d of %d in %s.", input.RetryCount+1, policy.MaxRetries, rec.Wait.Round(time.Second))
	case entity.ActionContinue:
		if rec.LoopID == "" && input.Checkpoint.ActiveLoop == "" && !rec.Verified && !input.StepOptional {
			return block(entity.ActionPause, "Continuing would skip a required step, which would leave its dependents without their prerequisite.")
		}
	case entity.ActionWait:
		if rec.Wait <= 0 || rec.Wait > maxWaitSeconds*time.Second {
			return block(entity.ActionPause, "The requested wait is outside the allowed range.")
		}
	case entity.ActionPause, entity.ActionStop:
	default:
		return block(entity.ActionPause, "The proposed action is not supported.")
	}
	return rec
}
