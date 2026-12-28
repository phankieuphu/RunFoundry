package services

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// ---- Crash-safe retry dispatch ----

// crashingRuns makes the next RetryStep fail as if the process stopped
// before the engine was reached.
type crashingRuns struct {
	ports.RunService
	crash atomic.Bool
}

func (c *crashingRuns) RetryStep(id, step string, resend bool) error {
	if c.crash.Swap(false) {
		return errors.New("process stopped")
	}
	return c.RunService.RetryStep(id, step, resend)
}

// crashingExecutions fails the next change that records a dispatch's
// outcome, as if the process stopped right after the engine call.
type crashingExecutions struct {
	*memoryExecutions
	failRecord atomic.Bool
	failed     chan struct{}
}

func (c *crashingExecutions) Apply(ctx context.Context, change ports.ExecutionChange) (entity.SupervisedExecution, error) {
	current, _, _ := c.memoryExecutions.GetExecution(ctx, change.Execution.RunID)
	if current.Checkpoint.Dispatch != nil && change.Execution.Checkpoint.Dispatch == nil && c.failRecord.Swap(false) {
		close(c.failed)
		return entity.SupervisedExecution{}, errors.New("process stopped")
	}
	return c.memoryExecutions.Apply(ctx, change)
}

func restartAfterDispatchCrash(t *testing.T, builder *failing, engineReached bool) (*RunService, *SupervisedExecutionService, string) {
	t.Helper()
	runs := newRetryService(t, map[string]ports.Provider{
		"planner": providerFunc(func(context.Context, string) (string, error) { return "p", nil }), "builder": builder,
	})
	wrapped := &crashingRuns{RunService: runs}
	wrapped.crash.Store(!engineReached)
	repo := &crashingExecutions{memoryExecutions: newMemoryExecutions(), failed: make(chan struct{})}
	repo.failRecord.Store(true)
	first := NewSupervisedExecutionService(wrapped, repo, SupervisedExecutionOptions{Owner: "first",
		PollInterval: 2 * time.Millisecond, LeaseTTL: 200 * time.Millisecond, Jitter: func() float64 { return 0.5 }})
	if err := first.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	id, err := runs.StartWith(twoSteps(), entity.RunInput{Brief: "x", Unsupervised: true, Hold: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := first.Attach(context.Background(), entity.LocalPrincipal, id, testPolicy(nil)); err != nil {
		t.Fatal(err)
	}
	if err := runs.Resume(id); err != nil {
		t.Fatal(err)
	}
	select {
	case <-repo.failed:
	case <-time.After(5 * time.Second):
		t.Fatal("the dispatch was never recorded")
	}
	first.Close() // the process stops here
	execution, _, _ := repo.GetExecution(context.Background(), id)
	if execution.Checkpoint.Dispatch == nil || execution.Status != entity.ExecutionRetrying {
		t.Fatalf("after the crash: %s, intent %+v", execution.Status, execution.Checkpoint.Dispatch)
	}
	time.Sleep(250 * time.Millisecond) // the job's lease expires
	second := NewSupervisedExecutionService(runs, repo, SupervisedExecutionOptions{Owner: "second",
		PollInterval: 2 * time.Millisecond, LeaseTTL: time.Second, Jitter: func() float64 { return 0.5 }})
	if err := second.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(second.Close)
	return runs, second, id
}

func TestRestartBeforeTheEngineCallStillRetries(t *testing.T) {
	builder := &failing{failures: 1, message: "i/o timeout"}
	_, second, id := restartAfterDispatchCrash(t, builder, false)
	waitExecution(t, second, id, status(entity.ExecutionCompleted))
	// The stored intent was carried out after the restart, exactly once.
	if builder.calls.Load() != 2 {
		t.Fatalf("builder calls = %d", builder.calls.Load())
	}
}

func TestRestartAfterTheEngineCallDoesNotDispatchAgain(t *testing.T) {
	// The retry the crashed process dispatched fails again, so the run
	// stops with an attempt the stored intent did not know about.
	builder := &failing{failures: 2, message: "i/o timeout"}
	runs, second, id := restartAfterDispatchCrash(t, builder, true)
	execution := waitExecution(t, second, id, status(entity.ExecutionCompleted))
	run, _ := runs.Get(id)
	// Initial attempt, the dispatched retry (reconciled, not repeated) and
	// one retry decided about the second failure.
	if builder.calls.Load() != 3 || len(attemptsOf(run, 1)) != 3 || execution.Checkpoint.StepRetries["build"] != 2 {
		t.Fatalf("builder calls %d, attempts %d, retries %v", builder.calls.Load(), len(attemptsOf(run, 1)), execution.Checkpoint.StepRetries)
	}
}

// ---- Verified CI waits and resumes ----

type scriptedPullRequests struct {
	mu     sync.Mutex
	states []entity.PullRequestState
	calls  int
}

func (f *scriptedPullRequests) PullRequestState(_ context.Context, repo string, number int) (entity.PullRequestState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	state := f.states[min(f.calls, len(f.states)-1)]
	f.calls++
	state.Repo, state.Number = repo, number
	return state, nil
}

func (f *scriptedPullRequests) set(states ...entity.PullRequestState) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.states, f.calls = states, 0
}

func TestCIPendingPollsChecksWithoutRepeatingTheStep(t *testing.T) {
	previous := defaultCIWait
	defaultCIWait = 5 * time.Millisecond
	t.Cleanup(func() { defaultCIWait = previous })
	merger := &failing{failures: 1, message: "the merge waits: required status checks are pending"}
	pending := entity.PullRequestState{Status: entity.PullRequestOpen, CIStatus: entity.CIPending}
	passed := entity.PullRequestState{Status: entity.PullRequestOpen, CIStatus: entity.CISuccess}
	// The failure's own read, then three rechecks still pending.
	prs := &scriptedPullRequests{states: []entity.PullRequestState{pending, pending, pending, pending, passed}}
	runs := newGitHubRunService(t, &fakeGitHub{}, map[string]ports.Provider{"builder": merger})
	s, _ := extendedService(t, runs, SupervisedExecutionOptions{PullRequests: prs})
	// No rule reads ci.*: the default wait still rereads the checks.
	id := attachRun(t, runs, s, prDefinition(), entity.RunInput{}, testPolicy(nil))
	waitExecution(t, s, id, status(entity.ExecutionCompleted))
	if merger.calls.Load() != 2 {
		t.Fatalf("the waiting step ran %d times; it must run once more only after the checks pass", merger.calls.Load())
	}
	prs.mu.Lock()
	defer prs.mu.Unlock()
	if prs.calls < 5 {
		t.Fatalf("checks read %d times", prs.calls)
	}
}

func TestCIPendingWithUnreadableChecksPauses(t *testing.T) {
	previous := defaultCIWait
	defaultCIWait = 5 * time.Millisecond
	t.Cleanup(func() { defaultCIWait = previous })
	merger := &failing{failures: 1, message: "status checks are pending"}
	runs := newGitHubRunService(t, &fakeGitHub{}, map[string]ports.Provider{"builder": merger})
	s, _ := extendedService(t, runs, SupervisedExecutionOptions{PullRequests: &fakePullRequests{err: errors.New("gh: HTTP 502")}})
	id := attachRun(t, runs, s, prDefinition(), entity.RunInput{}, testPolicy(nil))
	execution := waitExecution(t, s, id, status(entity.ExecutionPaused))
	if merger.calls.Load() != 1 || execution.Intervention == nil || !strings.Contains(execution.Intervention.Message, "could not be read") {
		t.Fatalf("calls %d, intervention %+v", merger.calls.Load(), execution.Intervention)
	}
}

func TestResumeWhileApprovalIsMissingStaysBlocked(t *testing.T) {
	merger := &failing{failures: 1, message: "GraphQL: At least 1 approving review is required by reviewers with write access (review required)"}
	prs := &scriptedPullRequests{states: []entity.PullRequestState{{Status: entity.PullRequestOpen, ReviewDecision: "REVIEW_REQUIRED"}}}
	runs := newGitHubRunService(t, &fakeGitHub{}, map[string]ports.Provider{"builder": merger})
	s, _ := extendedService(t, runs, SupervisedExecutionOptions{PullRequests: prs})
	id := attachRun(t, runs, s, prDefinition(), entity.RunInput{}, testPolicy(nil))
	execution := waitExecution(t, s, id, status(entity.ExecutionPaused))
	if execution.Intervention == nil || execution.Intervention.Reason != CategoryApprovalRequired {
		t.Fatalf("intervention = %+v", execution.Intervention)
	}
	ctx := context.Background()
	for _, request := range []entity.ExecutionCommandRequest{
		{Command: entity.CommandResume, ExpectedRevision: execution.Revision, RequestID: "resume-1"},
		{Command: entity.CommandRetry, ExpectedRevision: execution.Revision, RequestID: "retry-1"},
		{Command: entity.CommandResolve, ExpectedRevision: execution.Revision, RequestID: "resolve-1",
			InterventionID: execution.Intervention.ID, Resolution: entity.ResolutionRecheckApprove},
	} {
		if _, err := s.Command(ctx, entity.LocalPrincipal, id, request); !errors.Is(err, entity.ErrActionForbidden) ||
			!strings.Contains(err.Error(), "approval missing") {
			t.Fatalf("%s while the approval is missing: %v", request.Command, err)
		}
	}
	// The run controls cannot skip the check either.
	if _, err := s.GuardRunControl(ctx, entity.LocalPrincipal, id, "resume"); !errors.Is(err, entity.ErrActionForbidden) {
		t.Fatalf("legacy resume while the approval is missing: %v", err)
	}
	if merger.calls.Load() != 1 {
		t.Fatalf("the step ran again: %d", merger.calls.Load())
	}
	prs.set(entity.PullRequestState{Status: entity.PullRequestOpen, ReviewDecision: "APPROVED"})
	if _, err := s.Command(ctx, entity.LocalPrincipal, id, entity.ExecutionCommandRequest{
		Command: entity.CommandResume, ExpectedRevision: execution.Revision, RequestID: "resume-2"}); err != nil {
		t.Fatalf("resume once approved: %v", err)
	}
	waitExecution(t, s, id, status(entity.ExecutionCompleted))
}

// ---- Optional steps and conditional control flow ----

func optionalLint() entity.Definition {
	return entity.Definition{Version: 1, ID: "flow", Steps: []entity.Step{
		{ID: "plan", Provider: "planner", Prompt: "plan {{ input.brief }}"},
		{ID: "lint", Provider: "linter", Prompt: "lint", Optional: true, Needs: needs("plan")},
		{ID: "build", Provider: "builder", Prompt: "build {{ steps.lint.output }}", Needs: needs("lint")},
	}}
}

func TestContinuePastAnOptionalStepRunsItsDependents(t *testing.T) {
	linter := &failing{failures: 100, message: "the model refused"}
	var built atomic.Value
	builder := providerFunc(func(_ context.Context, prompt string) (string, error) { built.Store(prompt); return "b", nil })
	runs := newRetryService(t, map[string]ports.Provider{"planner": &failing{}, "linter": linter, "builder": builder})
	s, _ := extendedService(t, runs, SupervisedExecutionOptions{})
	id := attachRun(t, runs, s, optionalLint(), entity.RunInput{}, testPolicy(nil))
	execution := waitExecution(t, s, id, status(entity.ExecutionPaused))
	if execution.Checkpoint.SkippableStep != "lint" || !containsString(execution.AllowedCommands(), entity.CommandContinue) {
		t.Fatalf("paused = %+v, commands %v", execution.Checkpoint, execution.AllowedCommands())
	}
	if _, err := s.Command(context.Background(), entity.LocalPrincipal, id, entity.ExecutionCommandRequest{
		Command: entity.CommandContinue, ExpectedRevision: execution.Revision, RequestID: "skip-lint"}); err != nil {
		t.Fatal(err)
	}
	waitExecution(t, s, id, status(entity.ExecutionCompleted))
	prompt, _ := built.Load().(string)
	if linter.calls.Load() != 1 || !strings.Contains(prompt, "Skipped by supervise mode") {
		t.Fatalf("lint calls %d, build prompt %q", linter.calls.Load(), prompt)
	}
}

func TestRuleContinuesPastOptionalStepsOnlyAndRequiredStepsCannotBeSkipped(t *testing.T) {
	skipOptional := func(c *entity.SupervisionConfig) {
		c.Rules = []entity.SupervisionRule{{ID: "skip-optional", Type: entity.RuleIf,
			Condition: &entity.Expression{Field: "step.required", Operator: "eq", Value: json.RawMessage(`false`)},
			Then:      []entity.RuleAction{{Action: entity.ActionContinue}}}}
	}
	// Optional: continued automatically.
	linter := &failing{failures: 100, message: "the model refused"}
	runs := newRetryService(t, map[string]ports.Provider{"planner": &failing{}, "linter": linter, "builder": &failing{}})
	s, _ := extendedService(t, runs, SupervisedExecutionOptions{})
	id := attachRun(t, runs, s, optionalLint(), entity.RunInput{}, testPolicy(skipOptional))
	waitExecution(t, s, id, status(entity.ExecutionCompleted))
	if got := actions(allDecisions(t, s, id)); len(got) != 1 || got[0] != "rule:continue:succeeded" {
		t.Fatalf("decisions = %v", got)
	}
	// Required: the same rule does not match, the failure pauses and
	// Continue is refused.
	builder := &failing{failures: 100, message: "the model refused"}
	runs = newRetryService(t, map[string]ports.Provider{"planner": &failing{}, "builder": builder})
	s, _ = extendedService(t, runs, SupervisedExecutionOptions{})
	id = attachRun(t, runs, s, twoSteps(), entity.RunInput{}, testPolicy(skipOptional))
	execution := waitExecution(t, s, id, status(entity.ExecutionPaused))
	if containsString(execution.AllowedCommands(), entity.CommandContinue) {
		t.Fatalf("continue offered for a required step: %v", execution.AllowedCommands())
	}
	if _, err := s.Command(context.Background(), entity.LocalPrincipal, id, entity.ExecutionCommandRequest{
		Command: entity.CommandContinue, ExpectedRevision: execution.Revision, RequestID: "skip-build"}); err == nil {
		t.Fatal("continue past a required step was accepted")
	}
}

func onSuccess(thenAction, elseAction string) func(*entity.SupervisionConfig) {
	return func(c *entity.SupervisionConfig) {
		rule := entity.SupervisionRule{ID: "gate", Type: entity.RuleIf, On: entity.TriggerSuccess,
			Condition: &entity.Expression{Field: "steps.plan.output", Operator: "contains", Value: json.RawMessage(`"STOP"`)},
			Then:      []entity.RuleAction{{Action: thenAction}}}
		if elseAction != "" {
			rule.Else = []entity.RuleAction{{Action: elseAction}}
		}
		c.Rules = []entity.SupervisionRule{rule}
	}
}

func TestSuccessRuleTrueBranchStopsBeforeLaterSteps(t *testing.T) {
	release := make(chan struct{})
	planner := providerFunc(func(context.Context, string) (string, error) { return "STOP: nothing to build", nil })
	builder := providerFunc(func(ctx context.Context, _ string) (string, error) {
		select {
		case <-release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		return "b", nil
	})
	runs := newRetryService(t, map[string]ports.Provider{"planner": planner, "builder": builder})
	s, _ := extendedService(t, runs, SupervisedExecutionOptions{})
	t.Cleanup(func() { close(release) })
	id := attachRun(t, runs, s, twoSteps(), entity.RunInput{}, testPolicy(onSuccess(entity.ActionStop, entity.ActionContinue)))
	waitExecution(t, s, id, status(entity.ExecutionStopped))
	run := waitRun(t, runs, id, func(r entity.Run) bool { return r.State == entity.Canceled })
	if _, built := run.Outputs()["build"]; built {
		t.Fatal("the step after the stop produced output")
	}
	decisions := allDecisions(t, s, id)
	if d := decisions[len(decisions)-1]; d.Source != entity.DecisionSourceRule || d.Action != entity.ActionStop || d.StepID != "plan" {
		t.Fatalf("decisions = %v", actions(decisions))
	}
}

func TestSuccessRuleFalseBranchContinues(t *testing.T) {
	builder := &failing{}
	runs := newRetryService(t, map[string]ports.Provider{"planner": &failing{}, "builder": builder})
	s, _ := extendedService(t, runs, SupervisedExecutionOptions{})
	id := attachRun(t, runs, s, twoSteps(), entity.RunInput{}, testPolicy(onSuccess(entity.ActionStop, entity.ActionContinue)))
	waitExecution(t, s, id, status(entity.ExecutionCompleted))
	if builder.calls.Load() != 1 {
		t.Fatalf("builder calls = %d", builder.calls.Load())
	}
	// Only the else branch ran, once per succeeded step.
	if got := actions(allDecisions(t, s, id)); len(got) != 2 || got[0] != "rule:continue:succeeded" || got[1] != "rule:continue:succeeded" {
		t.Fatalf("decisions = %v", got)
	}
}

func TestSuccessRulesOnlyStopPauseOrContinue(t *testing.T) {
	config := DefaultSupervisionConfig()
	config.Enabled = true
	onSuccess(entity.ActionRetry, "")(&config)
	errs, _ := ValidateSupervisionConfig(config, DefaultSupervisionBounds, nil)
	if len(errs) == 0 || errs[0].Path != "rules[0].on" {
		t.Fatalf("errors = %+v", errs)
	}
}

func containsString(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}
