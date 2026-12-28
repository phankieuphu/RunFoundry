package services

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// ---- Pull request and CI state (pr.*, ci.*) ----

// externalContext reads the run's pull request and its checks when the
// policy's rules use them, or always with force: recovering from a failure
// about checks, approvals, conflicts or a merge requires verifying that
// state whatever the rules say. Without an adapter, a pull request or a
// successful read, it returns nil: the fields stay unavailable, and rules
// and recoveries that need them pause instead of guessing.
func (s *SupervisedExecutionService) externalContext(ctx context.Context, run entity.Run, config entity.SupervisionConfig, force bool) EvalContext {
	if s.opts.PullRequests == nil || !(force || policyReadsExternal(config)) {
		return nil
	}
	repo, number, ok := pullRequestOf(run)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, s.opts.ExternalTimeout)
	defer cancel()
	state, err := s.opts.PullRequests.PullRequestState(ctx, repo, number)
	if err != nil {
		if ctx.Err() == nil || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			s.log.Warn("could not read pull request state; rules that need it pause", "run", run.ID, "repo", repo,
				"number", number, "error", SanitizeEvidence(err.Error()))
		}
		return nil
	}
	failed := state.FailedChecks
	if failed == nil {
		failed = []string{}
	}
	return EvalContext{
		"pr.number":         float64(number),
		"pr.status":         state.Status,
		"pr.mergeable":      state.Mergeable,
		"pr.merged":         state.Merged,
		"pr.reviewDecision": state.ReviewDecision,
		"ci.status":         state.CIStatus,
		"ci.failedChecks":   failed,
	}
}

// verifiedCategories are failures whose recovery depends on the pull
// request's state on GitHub, which is read before deciding, rechecking or
// resuming.
var verifiedCategories = []string{CategoryCIPending, CategoryCIFailed, CategoryApprovalRequired, CategoryMergeConflict, CategoryAlreadyMerged}

// failureNeedsVerification reports whether one of run's newest failed
// attempts is about state only GitHub can confirm.
func failureNeedsVerification(run entity.Run) bool {
	for _, a := range latestAttempts(run) {
		if a < 0 {
			continue
		}
		attempt := run.Attempts[a]
		if attempt.State == entity.Failed && slices.Contains(verifiedCategories, ClassifyFailure(attempt.Error).Category) {
			return true
		}
	}
	return false
}

// executionNeedsVerification reports whether the execution waits on, or
// paused for, state only GitHub can confirm.
func executionNeedsVerification(execution entity.SupervisedExecution) bool {
	if execution.Intervention != nil && slices.Contains(verifiedCategories, execution.Intervention.Reason) {
		return true
	}
	failure := execution.Checkpoint.LastFailure
	return failure != nil && slices.Contains(verifiedCategories, failure.Category)
}

// blockingCondition explains why GitHub still blocks resuming after an
// intervention for reason, or "" when it no longer does. Unreadable
// state blocks: resuming must never rely on a condition nobody checked.
func blockingCondition(reason string, external EvalContext) string {
	if !slices.Contains(verifiedCategories, reason) {
		return ""
	}
	if external == nil {
		return "the pull request's state could not be read from GitHub to confirm the blocking condition is resolved"
	}
	switch reason {
	case CategoryApprovalRequired:
		if decision, _ := external["pr.reviewDecision"].(string); decision != "APPROVED" {
			return "GitHub still reports the required approval missing (review decision " + cmp.Or(decision, "none") + ")"
		}
	case CategoryMergeConflict:
		if mergeable, _ := external["pr.mergeable"].(bool); !mergeable {
			if merged, _ := external["pr.merged"].(bool); !merged {
				return "GitHub still reports the pull request is not mergeable (conflicts unresolved)"
			}
		}
	case CategoryCIPending, CategoryCIFailed:
		if status, _ := external["ci.status"].(string); status != entity.CISuccess && status != entity.CINone {
			return "GitHub reports the checks as " + cmp.Or(status, "unknown")
		}
	case CategoryAlreadyMerged:
		if merged, _ := external["pr.merged"].(bool); !merged {
			return "GitHub does not report the pull request as merged"
		}
	}
	return ""
}

// policyReadsExternal reports whether any rule reads pr.* or ci.*.
func policyReadsExternal(config entity.SupervisionConfig) bool {
	var reads func(e *entity.Expression) bool
	reads = func(e *entity.Expression) bool {
		if e == nil {
			return false
		}
		if strings.HasPrefix(e.Field, "pr.") || strings.HasPrefix(e.Field, "ci.") {
			return true
		}
		for i := range e.All {
			if reads(&e.All[i]) {
				return true
			}
		}
		for i := range e.Any {
			if reads(&e.Any[i]) {
				return true
			}
		}
		return reads(e.Not)
	}
	for _, rule := range config.Rules {
		if reads(rule.Condition) {
			return true
		}
		for _, branch := range rule.ElseIf {
			if reads(branch.Condition) {
				return true
			}
		}
	}
	return false
}

// pullRequestOf finds the run's pull request: the newest one a
// create_pull_request step opened or reused, else the one a
// read_pull_request step reads.
func pullRequestOf(run entity.Run) (string, int, bool) {
	latest := latestAttempts(run)
	for i := len(run.Definition.Steps) - 1; i >= 0; i-- {
		step := run.Definition.Steps[i]
		if !step.IsGitHub() || step.Action != entity.ActionCreatePullRequest || latest[i] < 0 {
			continue
		}
		attempt := run.Attempts[latest[i]]
		if attempt.State != entity.Succeeded {
			continue
		}
		if match := githubItemURL.FindStringSubmatch(attempt.Output); match != nil && match[2] == "pull" {
			number, _ := strconv.Atoi(match[3])
			return match[1], number, true
		}
	}
	for _, step := range run.Definition.Steps {
		if !step.IsGitHub() || step.Action != entity.ActionReadPullRequest {
			continue
		}
		number := cmp.Or(step.Number, run.PullRequests[step.ID])
		repo := cmp.Or(step.Repo, run.GitHubRepo)
		if number > 0 && repo != "" {
			return repo, number, true
		}
	}
	return "", 0, false
}

// withExternal adds external state to a condition context.
func withExternal(values, external EvalContext) EvalContext {
	for key, value := range external {
		if _, set := values[key]; !set {
			values[key] = value
		}
	}
	return values
}

// ---- AI-assisted diagnosis ----

// needsDiagnosis reports whether a hybrid policy hands this decision to
// the AI diagnosis: the default policy found no recovery, and no safety
// restriction or exhausted budget decided it.
func (s *SupervisedExecutionService) needsDiagnosis(config entity.SupervisionConfig, rec Recommendation) bool {
	return config.DecisionMode == entity.DecisionModeHybrid && rec.Source == entity.DecisionSourceDefault &&
		rec.Action == entity.ActionPause && rec.Blocked == nil && !slices.Contains(protectedCategories, rec.Category) &&
		rec.Category != CategoryRetryExhausted && rec.Category != "execution_timeout"
}

// startDiagnosis schedules the diagnosis as a durable job instead of
// calling the AI while holding the run's lock, so stop stays available
// (the execution waits) and a restart does not lose the request.
func (s *SupervisedExecutionService) startDiagnosis(plan *executionPlan, next *entity.SupervisedExecution, runID, stepID string, stored entity.StoredSupervisionConfig, rec Recommendation, now time.Time) {
	if s.opts.Diagnoser == nil {
		rec.Explanation += " AI-assisted diagnosis is not configured, so the failure was escalated."
		run, err := s.runs.Get(runID)
		if err == nil {
			s.apply(plan, next, run, stepID, stored, rec, now)
		}
		return
	}
	next.Checkpoint.Diagnosing = true
	moveTo(next, entity.ExecutionWaiting)
	next.NextActionAt = now
	plan.change.CancelPendingJobs = true
	plan.change.Jobs = append(plan.change.Jobs, s.newJob(runID, stepID, entity.JobDiagnose, 0, now))
	plan.change.Decisions = append(plan.change.Decisions, s.newDecision(runID, stepID, stored.ID, Recommendation{
		Action: entity.ActionWait, Source: entity.DecisionSourceDefault, Category: rec.Category,
		Explanation: fmt.Sprintf("No rule resolves this failure (%s); asking the AI-assisted diagnosis.", rec.Category),
	}, "supervisor", entity.DecisionSucceeded, now))
}

// diagnosisActions are the actions a diagnosis may propose.
func (s *SupervisedExecutionService) diagnosisActions(config entity.SupervisionConfig) []string {
	actions := []string{entity.ActionRetry, entity.ActionWait, entity.ActionPause, entity.ActionStop}
	if len(s.effectiveCapabilities(config)) > 0 {
		actions = append(actions, entity.ActionFixAndRetry)
	}
	return actions
}

// runDiagnosis carries out a diagnose job: it reads what the diagnosis
// needs under the lock, calls the AI without it, then applies the guarded
// result only if nothing changed meanwhile (a stop wins).
func (s *SupervisedExecutionService) runDiagnosis(ctx context.Context, job entity.SupervisionJob) error {
	unlock := s.locks.lock(job.RunID)
	execution, found, err := s.repo.GetExecution(ctx, job.RunID)
	if err != nil {
		unlock()
		return err
	}
	cp := execution.Checkpoint
	if !found || execution.Status != entity.ExecutionWaiting || !cp.Diagnosing || cp.LastFailure == nil || cp.LastFailure.StepID != job.StepID {
		unlock()
		return s.repo.FinishJob(ctx, job.ID, s.opts.Owner, entity.JobCanceled)
	}
	run, err := s.runs.Get(job.RunID)
	if err != nil {
		unlock()
		return err
	}
	stored, err := s.config(ctx, job.RunID)
	if err != nil {
		unlock()
		return err
	}
	output := ""
	latest := latestAttempts(run)
	for i, step := range run.Definition.Steps {
		if step.ID == job.StepID && latest[i] >= 0 {
			output = SanitizeEvidence(lastBytes(run.Attempts[latest[i]].Output, 4096))
		}
	}
	request := entity.DiagnosisRequest{Run: run, StepID: job.StepID, Category: cp.LastFailure.Category, Error: cp.LastFailure.Message,
		Output: output, AllowedActions: s.diagnosisActions(stored.Config), Instructions: stored.Config.Instructions,
		RetryCount: cp.StepRetries[job.StepID], MaxRetries: stored.Config.RetryPolicy.MaxRetries}
	revision := execution.Revision
	unlock()

	started := time.Now()
	diagnosis, diagnoseErr := s.opts.Diagnoser.Diagnose(ctx, request)
	elapsed := time.Since(started)
	if ctx.Err() != nil {
		return ctx.Err() // shutting down: the job is retried after its lease
	}

	unlock = s.locks.lock(job.RunID)
	defer unlock()
	current, found, err := s.repo.GetExecution(ctx, job.RunID)
	if err != nil {
		return err
	}
	if !found || current.Revision != revision {
		s.log.Info("AI diagnosis discarded: the execution changed meanwhile", "run", job.RunID, "step", job.StepID)
		return s.repo.FinishJob(ctx, job.ID, s.opts.Owner, entity.JobCanceled)
	}
	if run, err = s.runs.Get(job.RunID); err != nil {
		return err
	}
	now := s.now()
	next := cloneExecution(current)
	next.Checkpoint.Diagnosing = false
	next.Status = entity.ExecutionRunning
	failure := Failure{Category: cp.LastFailure.Category, Message: cp.LastFailure.Message,
		RetryAfter: time.Duration(cp.LastFailure.RetryAfterSeconds) * time.Second}
	rec := guard(recommendationFromDiagnosis(diagnosis, diagnoseErr, failure), DecisionInput{
		Config: stored.Config, StepID: job.StepID, Failure: failure, RetryCount: next.Checkpoint.StepRetries[job.StepID],
		Checkpoint: next.Checkpoint, Now: now, Deadline: next.ExecutionDeadline,
		Capabilities: s.effectiveCapabilities(stored.Config), Jitter: s.opts.Jitter,
	})
	plan := &executionPlan{change: ports.ExecutionChange{ExpectedRevision: revision}, mode: "ai", evaluation: elapsed}
	s.apply(plan, &next, run, job.StepID, stored, rec, now)
	plan.change.Execution = next
	updated, err := s.repo.Apply(ctx, plan.change)
	if errors.Is(err, entity.ErrStaleRevision) {
		return s.repo.FinishJob(ctx, job.ID, s.opts.Owner, entity.JobCanceled)
	}
	if err != nil {
		return err
	}
	if !plan.change.CancelPendingJobs {
		if err := s.repo.FinishJob(ctx, job.ID, s.opts.Owner, entity.JobCompleted); err != nil {
			s.log.Warn("could not finish supervision job", "job", job.ID, "error", err)
		}
	}
	s.afterCommit(run, current, updated, plan)
	return nil
}

// recommendationFromDiagnosis turns a diagnosis into a proposal for the
// safety guard. Only an inconclusive diagnosis (an error, an invalid or
// low-confidence answer) or one that concludes a person must act pauses.
func recommendationFromDiagnosis(d entity.Diagnosis, err error, failure Failure) Recommendation {
	switch {
	case err != nil:
		return Recommendation{Action: entity.ActionPause, Source: entity.DecisionSourceDefault, Category: failure.Category,
			Explanation: "The AI diagnosis was inconclusive (" + SanitizeEvidence(truncateRunes(err.Error(), 200)) + "), so a person must decide."}
	case d.Confidence == entity.ConfidenceLow:
		return Recommendation{Action: entity.ActionPause, Source: entity.DecisionSourceAI, Category: failure.Category,
			Explanation: "The AI diagnosis was inconclusive (low confidence): " + d.Reason + " A person must decide."}
	case d.Action == entity.ActionPause:
		return Recommendation{Action: entity.ActionPause, Source: entity.DecisionSourceAI, Category: cmp.Or(d.Category, failure.Category),
			Explanation: "AI diagnosis: " + d.Reason}
	}
	rec := Recommendation{Action: d.Action, Source: entity.DecisionSourceAI, Category: cmp.Or(d.Category, failure.Category),
		Explanation: fmt.Sprintf("AI diagnosis (%s confidence): %s", d.Confidence, d.Reason), Fix: d.Fix}
	if d.Action == entity.ActionWait {
		rec.Wait = defaultCIWait
	}
	return rec
}

// ---- Corrections ----

// correctedTarget is the agent step a verifying correction changed.
func correctedTarget(cp *entity.ExecutionCheckpoint, step string) string {
	return cp.VerifyingTargets[step]
}

// ---- Metrics ----

func (s *SupervisedExecutionService) recordDecisionMetrics(d entity.SupervisorDecision, plan *executionPlan) {
	mode, evaluation := "deterministic", time.Duration(0)
	if d.Source == entity.DecisionSourceAI {
		mode = "ai"
	}
	if d.Source != entity.DecisionSourceHuman {
		evaluation = plan.evaluation
		if plan.mode != "" && d.Source != entity.DecisionSourceAI {
			mode = "deterministic"
		}
	}
	s.opts.Metrics.Decision(d.Source, d.Action, d.Outcome, mode, evaluation)
	if d.Outcome == entity.DecisionBlocked {
		s.opts.Metrics.SafetyBlocked(d.Action)
	}
	if d.ErrorCategory == CategoryRetryExhausted {
		s.opts.Metrics.RetryExhausted()
	}
}

func (s *SupervisedExecutionService) recordInterventionMetrics(before, updated entity.SupervisedExecution) {
	if i := updated.Intervention; i != nil && (before.Intervention == nil || before.Intervention.ID != i.ID) {
		s.opts.Metrics.InterventionRequested(i.Reason)
	}
	if i := before.Intervention; i != nil && (updated.Intervention == nil || updated.Intervention.ID != i.ID) {
		waited := time.Duration(0)
		if !i.CreatedAt.IsZero() {
			waited = s.now().Sub(i.CreatedAt)
		}
		s.opts.Metrics.InterventionResolved(i.Reason, waited)
	}
}
