package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// memoryExecutions is an in-memory ports.SupervisedExecutionRepository
// with the same atomicity and revision rules as the Postgres one.
type memoryExecutions struct {
	mu         sync.Mutex
	configs    []entity.StoredSupervisionConfig
	executions map[string]entity.SupervisedExecution
	jobs       map[string]entity.SupervisionJob
	decisions  map[string]entity.SupervisorDecision
	commands   map[string]entity.StoredCommand
	operations map[string]entity.SupervisionOperation
	now        func() time.Time
}

func newMemoryExecutions() *memoryExecutions {
	return &memoryExecutions{executions: map[string]entity.SupervisedExecution{}, jobs: map[string]entity.SupervisionJob{},
		decisions: map[string]entity.SupervisorDecision{}, commands: map[string]entity.StoredCommand{},
		operations: map[string]entity.SupervisionOperation{}, now: time.Now}
}

func (m *memoryExecutions) SaveChatConfig(_ context.Context, chatID string, config entity.SupervisionConfig, createdBy string, expected int64) (entity.StoredSupervisionConfig, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var current int64
	for _, c := range m.configs {
		if c.ChatID == chatID && c.Revision > current {
			current = c.Revision
		}
	}
	if current != expected {
		return entity.StoredSupervisionConfig{}, entity.ErrStaleRevision
	}
	id, _ := newUUID()
	stored := entity.StoredSupervisionConfig{ID: id, ChatID: chatID, Revision: current + 1, Config: config, CreatedBy: createdBy, CreatedAt: m.now()}
	m.configs = append(m.configs, stored)
	return stored, nil
}

// CreateChatWithConfig stores only the policy: the chat lives in the
// chat service's own store in these tests.
func (m *memoryExecutions) CreateChatWithConfig(ctx context.Context, chat entity.Chat, config entity.SupervisionConfig, createdBy string) (entity.StoredSupervisionConfig, error) {
	return m.SaveChatConfig(ctx, chat.ID, config, createdBy, 0)
}

func (m *memoryExecutions) ChatConfig(_ context.Context, chatID string, revision int64) (entity.StoredSupervisionConfig, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var best entity.StoredSupervisionConfig
	found := false
	for _, c := range m.configs {
		if c.ChatID == chatID && (revision == 0 && c.Revision > best.Revision || c.Revision == revision) {
			best, found = c, true
		}
	}
	return best, found, nil
}

func (m *memoryExecutions) RunConfig(_ context.Context, runID string) (entity.StoredSupervisionConfig, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.configs {
		if c.RunID == runID {
			return c, true, nil
		}
	}
	return entity.StoredSupervisionConfig{}, false, nil
}

func (m *memoryExecutions) StartExecution(_ context.Context, snapshot entity.StoredSupervisionConfig, _ string, _ int64,
	execution entity.SupervisedExecution, jobs []entity.SupervisionJob) (entity.SupervisedExecution, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.executions[execution.RunID]; ok {
		return existing, false, nil
	}
	m.configs = append(m.configs, snapshot)
	execution.Revision, execution.UpdatedAt = 1, m.now()
	m.executions[execution.RunID] = cloneExecution(execution)
	for _, job := range jobs {
		job.ExecutionRevision = 1
		m.jobs[job.ID] = job
	}
	return execution, true, nil
}

func (m *memoryExecutions) GetExecution(_ context.Context, runID string) (entity.SupervisedExecution, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.executions[runID]
	return cloneExecution(e), ok, nil
}

func (m *memoryExecutions) Apply(_ context.Context, change ports.ExecutionChange) (entity.SupervisedExecution, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	current, ok := m.executions[change.Execution.RunID]
	if !ok || current.Revision != change.ExpectedRevision {
		return entity.SupervisedExecution{}, entity.ErrStaleRevision
	}
	if c := change.Command; c != nil {
		if _, used := m.commands[c.RunID+"/"+c.RequestID]; used {
			return entity.SupervisedExecution{}, entity.ErrIdempotencyConflict
		}
	}
	next := cloneExecution(change.Execution)
	next.Revision, next.UpdatedAt = current.Revision+1, m.now()
	next.LeaseOwner, next.LeaseExpiresAt, next.ConfigID = current.LeaseOwner, current.LeaseExpiresAt, current.ConfigID
	if next.ExecutionDeadline.IsZero() {
		next.ExecutionDeadline = current.ExecutionDeadline
	}
	m.executions[next.RunID] = next
	if change.CancelPendingJobs {
		for id, job := range m.jobs {
			if job.RunID == next.RunID && (job.Status == entity.JobPending || job.Status == entity.JobClaimed) && (job.Kind != entity.JobExecutionDeadline || next.Status.Terminal()) {
				job.Status = entity.JobCanceled
				m.jobs[id] = job
			}
		}
	}
	for _, job := range change.Jobs {
		job.ExecutionRevision = next.Revision
		m.jobs[job.ID] = job
	}
	for _, d := range change.Decisions {
		m.decisions[d.ID] = d
	}
	for id, outcome := range change.ResolveDecisions {
		d := m.decisions[id]
		d.Outcome = outcome
		m.decisions[id] = d
	}
	for _, op := range change.Operations {
		m.operations[op.RunID+"/"+op.OperationKey] = op
	}
	if c := change.Command; c != nil {
		c.AcceptedRevision = next.Revision
		m.commands[c.RunID+"/"+c.RequestID] = *c
	}
	return cloneExecution(next), nil
}

func (m *memoryExecutions) ClaimExecutions(_ context.Context, owner string, now time.Time, ttl time.Duration) ([]entity.SupervisedExecution, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var claimed []entity.SupervisedExecution
	for id, e := range m.executions {
		if e.Status.Terminal() {
			continue
		}
		if e.LeaseOwner == "" || e.LeaseOwner == owner || e.LeaseExpiresAt.Before(now) {
			e.LeaseOwner, e.LeaseExpiresAt = owner, now.Add(ttl)
			m.executions[id] = e
			claimed = append(claimed, cloneExecution(e))
		}
	}
	return claimed, nil
}

func (m *memoryExecutions) ClaimDueJobs(_ context.Context, owner string, now time.Time, ttl time.Duration, limit int) ([]entity.SupervisionJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var due []entity.SupervisionJob
	for id, job := range m.jobs {
		if len(due) == limit {
			break
		}
		if job.Status == entity.JobPending && !job.DueAt.After(now) || job.Status == entity.JobClaimed && job.LeaseExpiresAt.Before(now) {
			job.Status, job.LeaseOwner, job.LeaseExpiresAt = entity.JobClaimed, owner, now.Add(ttl)
			m.jobs[id] = job
			due = append(due, job)
		}
	}
	sort.Slice(due, func(i, j int) bool { return due[i].DueAt.Before(due[j].DueAt) })
	return due, nil
}

func (m *memoryExecutions) FinishJob(_ context.Context, id, owner, status string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if job, ok := m.jobs[id]; ok && job.Status == entity.JobClaimed && job.LeaseOwner == owner {
		job.Status = status
		m.jobs[id] = job
	}
	return nil
}

func (m *memoryExecutions) Decisions(_ context.Context, runID string, limit int, after *ports.DecisionCursor) ([]entity.SupervisorDecision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var all []entity.SupervisorDecision
	for _, d := range m.decisions {
		if d.RunID == runID {
			all = append(all, d)
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].CreatedAt.Equal(all[j].CreatedAt) {
			return all[i].CreatedAt.After(all[j].CreatedAt)
		}
		return all[i].ID > all[j].ID
	})
	var page []entity.SupervisorDecision
	for _, d := range all {
		if after != nil && !(d.CreatedAt.Before(after.CreatedAt) || d.CreatedAt.Equal(after.CreatedAt) && d.ID < after.ID) {
			continue
		}
		if len(page) == limit {
			break
		}
		page = append(page, d)
	}
	return page, nil
}

func (m *memoryExecutions) Command(_ context.Context, runID, requestID string) (entity.StoredCommand, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.commands[runID+"/"+requestID]
	return c, ok, nil
}

func (m *memoryExecutions) Operation(_ context.Context, runID, key string) (entity.SupervisionOperation, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	op, ok := m.operations[runID+"/"+key]
	return op, ok, nil
}

func (m *memoryExecutions) PendingJobs(context.Context) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, job := range m.jobs {
		if job.Status == entity.JobPending || job.Status == entity.JobClaimed {
			n++
		}
	}
	return n, nil
}

func (m *memoryExecutions) jobsOf(runID string) []entity.SupervisionJob {
	m.mu.Lock()
	defer m.mu.Unlock()
	var jobs []entity.SupervisionJob
	for _, job := range m.jobs {
		if job.RunID == runID {
			jobs = append(jobs, job)
		}
	}
	return jobs
}

// ---- Helpers ----

func testPolicy(mutate func(*entity.SupervisionConfig)) entity.StoredSupervisionConfig {
	config := DefaultSupervisionConfig()
	config.Enabled = true
	config.RetryPolicy.InitialDelaySeconds, config.RetryPolicy.MaxDelaySeconds = 0, 0
	if mutate != nil {
		mutate(&config)
	}
	return entity.StoredSupervisionConfig{Config: config}
}

func newExecutions(t *testing.T, runs ports.RunService, repo *memoryExecutions) *SupervisedExecutionService {
	t.Helper()
	service := NewSupervisedExecutionService(runs, repo, SupervisedExecutionOptions{
		PollInterval: 2 * time.Millisecond, LeaseTTL: time.Second, BusyDelay: 5 * time.Millisecond,
		Jitter: func() float64 { return 0.5 },
	})
	if err := service.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	return service
}

func waitExecution(t *testing.T, s *SupervisedExecutionService, runID string, done func(entity.SupervisedExecution) bool) entity.SupervisedExecution {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		execution, err := s.Execution(context.Background(), runID)
		if err == nil && done(execution) {
			return execution
		}
		if time.Now().After(deadline) {
			t.Fatalf("execution did not reach the expected state: %+v (%v)", execution, err)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func status(want entity.ExecutionStatus) func(entity.SupervisedExecution) bool {
	return func(e entity.SupervisedExecution) bool { return e.Status == want }
}

func allDecisions(t *testing.T, s *SupervisedExecutionService, runID string) []entity.SupervisorDecision {
	t.Helper()
	items, _, err := s.Decisions(context.Background(), runID, 200, "")
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(items)
	return items
}

func actions(decisions []entity.SupervisorDecision) []string {
	result := make([]string, len(decisions))
	for i, d := range decisions {
		result[i] = d.Source + ":" + d.Action + ":" + d.Outcome
	}
	return result
}

// failing fails its first failures calls with message, then succeeds.
type failing struct {
	failures int32
	message  string
	calls    atomic.Int32
}

func (f *failing) Generate(context.Context, string) (string, error) {
	if n := f.calls.Add(1); n <= f.failures {
		return "", errors.New(f.message)
	}
	return "done", nil
}

func twoSteps() entity.Definition {
	return entity.Definition{Version: 1, ID: "flow", Steps: []entity.Step{
		{ID: "plan", Provider: "planner", Prompt: "plan {{ input.brief }}"},
		{ID: "build", Provider: "builder", Prompt: "build {{ steps.plan.output }}"},
	}}
}

// startSupervised starts def and attaches policy, before the first step
// can finish (a gate holds the planner).
func startSupervised(t *testing.T, providers map[string]ports.Provider, policy entity.StoredSupervisionConfig) (*RunService, *SupervisedExecutionService, *memoryExecutions, string) {
	t.Helper()
	runs := newRetryService(t, providers)
	repo := newMemoryExecutions()
	executions := newExecutions(t, runs, repo)
	id, err := runs.StartWith(twoSteps(), entity.RunInput{Brief: "x", Unsupervised: true, Hold: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, created, err := executions.Attach(context.Background(), entity.LocalPrincipal, id, policy); err != nil || !created {
		t.Fatalf("attach: %v %v", created, err)
	}
	if err := runs.Resume(id); err != nil {
		t.Fatalf("release: %v", err)
	}
	return runs, executions, repo, id
}

func TestSupervisedRunOnHoldRunsNoStepBeforeSupervisionIsStored(t *testing.T) {
	var calls atomic.Int32
	step := providerFunc(func(context.Context, string) (string, error) { calls.Add(1); return "ok", nil })
	runs := newRetryService(t, map[string]ports.Provider{"planner": step, "builder": step})
	repo := newMemoryExecutions()
	executions := newExecutions(t, runs, repo)

	// Attaching fails (here: a disabled policy): the run on hold is
	// discarded without running a single step.
	id, err := runs.StartWith(twoSteps(), entity.RunInput{Brief: "x", Unsupervised: true, Hold: true})
	if err != nil {
		t.Fatal(err)
	}
	if run, _ := runs.Get(id); run.State != entity.Paused || len(run.Attempts) != 0 {
		t.Fatalf("on hold = %s with %d attempts", run.State, len(run.Attempts))
	}
	disabled := testPolicy(func(c *entity.SupervisionConfig) { c.Enabled = false })
	if _, _, err := executions.Attach(context.Background(), entity.LocalPrincipal, id, disabled); err == nil {
		t.Fatal("attach with a disabled policy succeeded")
	}
	if err := runs.Cancel(id); err != nil {
		t.Fatalf("cancel on hold: %v", err)
	}
	time.Sleep(20 * time.Millisecond)
	if run, _ := runs.Get(id); run.State != entity.Canceled || len(run.Attempts) != 0 || calls.Load() != 0 {
		t.Fatalf("after attach failure: %s, %d attempts, %d calls", run.State, len(run.Attempts), calls.Load())
	}

	// Attached: the execution waits for the release, then follows the run.
	id, err = runs.StartWith(twoSteps(), entity.RunInput{Brief: "x", Unsupervised: true, Hold: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := executions.Attach(context.Background(), entity.LocalPrincipal, id, testPolicy(nil)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if execution, _ := executions.Execution(context.Background(), id); execution.Status != entity.ExecutionPending || calls.Load() != 0 {
		t.Fatalf("before release: %s, %d calls", execution.Status, calls.Load())
	}
	if err := runs.Resume(id); err != nil {
		t.Fatal(err)
	}
	waitExecution(t, executions, id, status(entity.ExecutionCompleted))
}

func TestRecoveryReleasesASupervisedRunLeftOnHold(t *testing.T) {
	step := providerFunc(func(context.Context, string) (string, error) { return "ok", nil })
	runs := newRetryService(t, map[string]ports.Provider{"planner": step, "builder": step})
	repo := newMemoryExecutions()
	first := NewSupervisedExecutionService(runs, repo, SupervisedExecutionOptions{Owner: "first", PollInterval: time.Hour, LeaseTTL: 50 * time.Millisecond})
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
	// The process stops before the run is released.
	first.Close()
	time.Sleep(60 * time.Millisecond)
	if run, _ := runs.Get(id); len(run.Attempts) != 0 {
		t.Fatalf("a step ran before the release: %d attempts", len(run.Attempts))
	}
	second := NewSupervisedExecutionService(runs, repo, SupervisedExecutionOptions{Owner: "second", PollInterval: 2 * time.Millisecond, LeaseTTL: time.Second})
	if err := second.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(second.Close)
	waitExecution(t, second, id, status(entity.ExecutionCompleted))
}

// ---- Tests ----

func TestSupervisedTransientFailureIsRetriedUntilSuccess(t *testing.T) {
	builder := &failing{failures: 2, message: "gh: dial tcp: i/o timeout"}
	runs, executions, repo, id := startSupervised(t, map[string]ports.Provider{
		"planner": providerFunc(func(context.Context, string) (string, error) { return "p", nil }), "builder": builder,
	}, testPolicy(nil))
	execution := waitExecution(t, executions, id, status(entity.ExecutionCompleted))
	run := waitRun(t, runs, id, func(r entity.Run) bool { return r.State == entity.Succeeded })
	if builder.calls.Load() != 3 || execution.RetryCount != 2 {
		t.Fatalf("calls = %d, retry count = %d", builder.calls.Load(), execution.RetryCount)
	}
	// The completed planner step never ran again.
	if n := len(attemptsOf(run, 0)); n != 1 {
		t.Fatalf("planner attempts = %d", n)
	}
	got := actions(allDecisions(t, executions, id))
	want := []string{"default:retry:succeeded", "default:retry:succeeded"}
	if !slices.Equal(got, want) {
		t.Fatalf("decisions = %v, want %v", got, want)
	}
	for _, job := range repo.jobsOf(id) {
		if job.Status == entity.JobPending || job.Status == entity.JobClaimed {
			t.Fatalf("job left pending: %+v", job)
		}
	}
}

func TestSupervisedRetriesAreBoundedThenFallBack(t *testing.T) {
	builder := &failing{failures: 100, message: "HTTP 503 service unavailable"}
	_, executions, _, id := startSupervised(t, map[string]ports.Provider{
		"planner": providerFunc(func(context.Context, string) (string, error) { return "p", nil }), "builder": builder,
	}, testPolicy(nil))
	execution := waitExecution(t, executions, id, status(entity.ExecutionPaused))
	// Three retries mean four attempts.
	if builder.calls.Load() != 4 || execution.RetryCount != 3 {
		t.Fatalf("calls = %d, retries = %d", builder.calls.Load(), execution.RetryCount)
	}
	if execution.Intervention == nil || execution.Intervention.Reason != CategoryRetryExhausted ||
		!slices.Contains(execution.AllowedCommands(), entity.CommandStop) || !slices.Contains(execution.AllowedCommands(), entity.CommandRetry) {
		t.Fatalf("execution = %+v", execution)
	}
	if execution.Intervention.Details["errorCategory"] != CategoryServerError {
		t.Fatalf("intervention details = %v", execution.Intervention.Details)
	}
	time.Sleep(30 * time.Millisecond)
	if builder.calls.Load() != 4 {
		t.Fatalf("retried past the limit: %d calls", builder.calls.Load())
	}
	// A manual retry is a further attempt that keeps the history.
	result, err := executions.Command(context.Background(), entity.LocalPrincipal, id, entity.ExecutionCommandRequest{
		Command: entity.CommandRetry, ExpectedRevision: execution.Revision, RequestID: "manual-1"})
	if err != nil || result.Execution.Status != entity.ExecutionRetrying {
		t.Fatalf("manual retry: %+v %v", result, err)
	}
	execution = waitExecution(t, executions, id, func(e entity.SupervisedExecution) bool {
		return e.Status == entity.ExecutionPaused && e.Revision > result.Execution.Revision
	})
	if builder.calls.Load() != 5 || execution.Checkpoint.StepRetries["build"] != 3 || execution.Checkpoint.ManualRetries["build"] != 1 {
		t.Fatalf("after a manual retry: calls %d, checkpoint %+v", builder.calls.Load(), execution.Checkpoint)
	}
}

func TestSupervisedStopFallbackStopsExecution(t *testing.T) {
	builder := &failing{failures: 100, message: "i/o timeout"}
	_, executions, _, id := startSupervised(t, map[string]ports.Provider{
		"planner": providerFunc(func(context.Context, string) (string, error) { return "p", nil }), "builder": builder,
	}, testPolicy(func(c *entity.SupervisionConfig) {
		c.RetryPolicy.MaxRetries, c.RetryPolicy.Fallback = 1, entity.ActionStop
	}))
	// The stop fallback is terminal like the Stop command: stopped, not
	// failed, with nothing left to command and no automatic retry.
	execution := waitExecution(t, executions, id, status(entity.ExecutionStopped))
	if builder.calls.Load() != 2 || len(execution.AllowedCommands()) != 0 {
		t.Fatalf("calls %d, commands %v", builder.calls.Load(), execution.AllowedCommands())
	}
	time.Sleep(30 * time.Millisecond)
	if builder.calls.Load() != 2 {
		t.Fatalf("retried after the stop: %d calls", builder.calls.Load())
	}
	decisions := allDecisions(t, executions, id)
	if last := decisions[len(decisions)-1]; last.Action != entity.ActionStop || last.ErrorCategory != CategoryRetryExhausted {
		t.Fatalf("decisions = %v", actions(decisions))
	}
}

func TestSupervisedUnknownFailurePausesAndResumeSkipsCompletedWork(t *testing.T) {
	builder := &failing{failures: 1, message: "the model refused"}
	planner := &failing{}
	runs, executions, _, id := startSupervised(t, map[string]ports.Provider{"planner": planner, "builder": builder}, testPolicy(nil))
	execution := waitExecution(t, executions, id, status(entity.ExecutionPaused))
	if execution.Intervention == nil || execution.Intervention.Reason != CategoryUnknown || execution.CurrentStepID != "build" {
		t.Fatalf("paused = %+v", execution)
	}
	if !slices.Equal(execution.AllowedCommands(), []string{entity.CommandResume, entity.CommandRetry, entity.CommandResolve, entity.CommandStop}) {
		t.Fatalf("commands = %v", execution.AllowedCommands())
	}
	// Continue cannot skip the required build step.
	_, err := executions.Command(context.Background(), entity.LocalPrincipal, id, entity.ExecutionCommandRequest{
		Command: entity.CommandContinue, ExpectedRevision: execution.Revision, RequestID: "c1"})
	if !errors.Is(err, entity.ErrActionForbidden) {
		t.Fatalf("continue past a required step: %v", err)
	}
	if _, err := executions.Command(context.Background(), entity.LocalPrincipal, id, entity.ExecutionCommandRequest{
		Command: entity.CommandResume, ExpectedRevision: execution.Revision, RequestID: "r1", Reason: "Fixed the prompt."}); err != nil {
		t.Fatal(err)
	}
	waitExecution(t, executions, id, status(entity.ExecutionCompleted))
	run, _ := runs.Get(id)
	if planner.calls.Load() != 1 || len(attemptsOf(run, 0)) != 1 {
		t.Fatalf("resume repeated the completed step: %d calls", planner.calls.Load())
	}
	decisions := allDecisions(t, executions, id)
	last := decisions[len(decisions)-1]
	if last.Source != entity.DecisionSourceHuman || last.Actor != entity.LocalPrincipal || last.Explanation != "Fixed the prompt." || last.Outcome != entity.DecisionSucceeded {
		t.Fatalf("human decision = %+v", last)
	}
}

func TestSupervisedStopDuringRetryDelayNeverDispatches(t *testing.T) {
	builder := &failing{failures: 100, message: "i/o timeout"}
	_, executions, repo, id := startSupervised(t, map[string]ports.Provider{
		"planner": providerFunc(func(context.Context, string) (string, error) { return "p", nil }), "builder": builder,
	}, testPolicy(func(c *entity.SupervisionConfig) {
		c.RetryPolicy.InitialDelaySeconds, c.RetryPolicy.MaxDelaySeconds = 60, 60
	}))
	execution := waitExecution(t, executions, id, status(entity.ExecutionRetrying))
	if execution.NextActionAt.Before(time.Now().Add(50 * time.Second)) {
		t.Fatalf("next attempt = %s", execution.NextActionAt)
	}
	result, err := executions.Command(context.Background(), entity.LocalPrincipal, id, entity.ExecutionCommandRequest{
		Command: entity.CommandStop, ExpectedRevision: execution.Revision, RequestID: "stop-1"})
	if err != nil || result.Execution.Status != entity.ExecutionStopped || len(result.Execution.AllowedCommands()) != 0 {
		t.Fatalf("stop: %+v %v", result, err)
	}
	for _, job := range repo.jobsOf(id) {
		if job.Status == entity.JobPending || job.Status == entity.JobClaimed {
			t.Fatalf("scheduled work survived the stop: %+v", job)
		}
	}
	// Even a job that comes due is not dispatched.
	repo.mu.Lock()
	jobID, _ := newUUID()
	repo.jobs[jobID] = entity.SupervisionJob{ID: jobID, RunID: id, StepID: "build", Kind: entity.JobRetry, Status: entity.JobPending, DueAt: time.Now()}
	repo.mu.Unlock()
	time.Sleep(30 * time.Millisecond)
	if builder.calls.Load() != 1 {
		t.Fatalf("dispatched after stop: %d calls", builder.calls.Load())
	}
}

func TestSupervisedCommandIdempotencyAndRevisions(t *testing.T) {
	builder := &failing{failures: 100, message: "odd failure"}
	_, executions, _, id := startSupervised(t, map[string]ports.Provider{
		"planner": providerFunc(func(context.Context, string) (string, error) { return "p", nil }), "builder": builder,
	}, testPolicy(nil))
	execution := waitExecution(t, executions, id, status(entity.ExecutionPaused))
	ctx := context.Background()
	stop := entity.ExecutionCommandRequest{Command: entity.CommandStop, ExpectedRevision: execution.Revision, RequestID: "req-1"}
	if _, err := executions.Command(ctx, entity.LocalPrincipal, id, entity.ExecutionCommandRequest{
		Command: entity.CommandStop, ExpectedRevision: execution.Revision - 1, RequestID: "old"}); !errors.Is(err, entity.ErrStaleRevision) {
		t.Fatalf("stale revision: %v", err)
	}
	first, err := executions.Command(ctx, entity.LocalPrincipal, id, stop)
	if err != nil {
		t.Fatal(err)
	}
	again, err := executions.Command(ctx, entity.LocalPrincipal, id, stop)
	if err != nil || again.Execution.Revision != first.Execution.Revision || again.Execution.Status != entity.ExecutionStopped {
		t.Fatalf("repeat: %+v %v", again, err)
	}
	conflicting := stop
	conflicting.Reason = "different"
	if _, err := executions.Command(ctx, entity.LocalPrincipal, id, conflicting); !errors.Is(err, entity.ErrIdempotencyConflict) {
		t.Fatalf("reused request ID: %v", err)
	}
	// Terminal executions accept no more commands.
	if _, err := executions.Command(ctx, entity.LocalPrincipal, id, entity.ExecutionCommandRequest{
		Command: entity.CommandResume, ExpectedRevision: first.Execution.Revision, RequestID: "late"}); !errors.Is(err, entity.ErrInvalidTransition) {
		t.Fatalf("command after stop: %v", err)
	}
	stopped := 0
	for _, d := range allDecisions(t, executions, id) {
		if d.Action == entity.ActionStop {
			stopped++
		}
	}
	if stopped != 1 {
		t.Fatalf("stop decisions = %d", stopped)
	}
}

func TestSupervisedConcurrentCommandsAcceptOne(t *testing.T) {
	builder := &failing{failures: 100, message: "odd failure"}
	_, executions, _, id := startSupervised(t, map[string]ports.Provider{
		"planner": providerFunc(func(context.Context, string) (string, error) { return "p", nil }), "builder": builder,
	}, testPolicy(nil))
	execution := waitExecution(t, executions, id, status(entity.ExecutionPaused))
	var accepted, stale atomic.Int32
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := executions.Command(context.Background(), entity.LocalPrincipal, id, entity.ExecutionCommandRequest{
				Command: entity.CommandRetry, ExpectedRevision: execution.Revision, RequestID: fmt.Sprintf("retry-%d", i)})
			switch {
			case err == nil:
				accepted.Add(1)
			case errors.Is(err, entity.ErrStaleRevision):
				stale.Add(1)
			default:
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if accepted.Load() != 1 || stale.Load() != 7 {
		t.Fatalf("accepted %d, stale %d", accepted.Load(), stale.Load())
	}
}

func TestSupervisedCommandsNeedAuthorization(t *testing.T) {
	builder := &failing{failures: 100, message: "odd failure"}
	_, executions, _, id := startSupervised(t, map[string]ports.Provider{
		"planner": providerFunc(func(context.Context, string) (string, error) { return "p", nil }), "builder": builder,
	}, testPolicy(nil))
	execution := waitExecution(t, executions, id, status(entity.ExecutionPaused))
	request := entity.ExecutionCommandRequest{Command: entity.CommandStop, ExpectedRevision: execution.Revision, RequestID: "x"}
	if _, err := executions.Command(context.Background(), "", id, request); !errors.Is(err, entity.ErrUnauthenticated) {
		t.Fatalf("anonymous: %v", err)
	}
	if _, err := executions.Command(context.Background(), "user:mallory", id, request); !errors.Is(err, entity.ErrForbidden) {
		t.Fatalf("other principal: %v", err)
	}
	if _, err := executions.Command(context.Background(), entity.LocalPrincipal, id, entity.ExecutionCommandRequest{
		Command: "merge", ExpectedRevision: 1, RequestID: "x"}); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("unknown command: %v", err)
	}
	// Resolving needs the pending intervention and an offered resolution.
	if _, err := executions.Command(context.Background(), entity.LocalPrincipal, id, entity.ExecutionCommandRequest{
		Command: entity.CommandResolve, ExpectedRevision: execution.Revision, RequestID: "y", InterventionID: "other", Resolution: entity.ResolutionStop,
	}); !errors.Is(err, entity.ErrInvalidTransition) {
		t.Fatalf("wrong intervention: %v", err)
	}
	if _, err := executions.Command(context.Background(), entity.LocalPrincipal, id, entity.ExecutionCommandRequest{
		Command: entity.CommandResolve, ExpectedRevision: execution.Revision, RequestID: "z", InterventionID: execution.Intervention.ID, Resolution: entity.ResolutionSkip,
	}); !errors.Is(err, entity.ErrActionForbidden) {
		t.Fatalf("unoffered resolution: %v", err)
	}
	result, err := executions.Command(context.Background(), entity.LocalPrincipal, id, entity.ExecutionCommandRequest{
		Command: entity.CommandResolve, ExpectedRevision: execution.Revision, RequestID: "w", InterventionID: execution.Intervention.ID, Resolution: entity.ResolutionStop,
	})
	if err != nil || result.Execution.Status != entity.ExecutionStopped {
		t.Fatalf("resolve with stop: %+v %v", result, err)
	}
}

func TestSupervisedRecoveryAfterRestart(t *testing.T) {
	builder := &failing{failures: 1, message: "i/o timeout"}
	runs := newRetryService(t, map[string]ports.Provider{
		"planner": providerFunc(func(context.Context, string) (string, error) { return "p", nil }), "builder": builder,
	})
	repo := newMemoryExecutions()
	first := NewSupervisedExecutionService(runs, repo, SupervisedExecutionOptions{Owner: "first", PollInterval: time.Hour, LeaseTTL: 50 * time.Millisecond})
	if err := first.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	id, err := runs.StartWith(twoSteps(), entity.RunInput{Brief: "x", Unsupervised: true})
	if err != nil {
		t.Fatal(err)
	}
	delayed := testPolicy(func(c *entity.SupervisionConfig) {
		c.RetryPolicy.InitialDelaySeconds, c.RetryPolicy.MaxDelaySeconds = 1, 1
	})
	if _, _, err := first.Attach(context.Background(), entity.LocalPrincipal, id, delayed); err != nil {
		t.Fatal(err)
	}
	// The first process decides to retry, then stops before the retry is due.
	waitExecution(t, first, id, status(entity.ExecutionRetrying))
	first.Close()
	if builder.calls.Load() != 1 {
		t.Fatalf("retried before the restart: %d", builder.calls.Load())
	}
	time.Sleep(60 * time.Millisecond) // the first process's lease expires
	second := NewSupervisedExecutionService(runs, repo, SupervisedExecutionOptions{Owner: "second", PollInterval: 2 * time.Millisecond, LeaseTTL: time.Second})
	if err := second.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(second.Close)
	execution := waitExecution(t, second, id, status(entity.ExecutionCompleted))
	if builder.calls.Load() != 2 || execution.LeaseOwner != "second" {
		t.Fatalf("calls %d, lease %q", builder.calls.Load(), execution.LeaseOwner)
	}
}

func TestSupervisedRunControlsGoThroughSupervision(t *testing.T) {
	builder := &failing{failures: 100, message: "i/o timeout"}
	_, executions, _, id := startSupervised(t, map[string]ports.Provider{
		"planner": providerFunc(func(context.Context, string) (string, error) { return "p", nil }), "builder": builder,
	}, testPolicy(func(c *entity.SupervisionConfig) {
		c.RetryPolicy.InitialDelaySeconds, c.RetryPolicy.MaxDelaySeconds = 60, 60
	}))
	waitExecution(t, executions, id, status(entity.ExecutionRetrying))
	ctx := context.Background()
	if _, err := executions.GuardRunControl(ctx, "", id, "retry"); !errors.Is(err, entity.ErrUnauthenticated) {
		t.Fatalf("anonymous legacy retry: %v", err)
	}
	if _, err := executions.GuardRunControl(ctx, entity.LocalPrincipal, id, "retry"); !errors.Is(err, entity.ErrInvalidTransition) {
		t.Fatalf("legacy retry with a scheduled retry: %v", err)
	}
	handled, err := executions.GuardRunControl(ctx, entity.LocalPrincipal, id, "cancel")
	if err != nil || !handled {
		t.Fatalf("legacy cancel: %v %v", handled, err)
	}
	waitExecution(t, executions, id, status(entity.ExecutionStopped))
	// Unsupervised runs keep the legacy behaviour.
	if handled, err := executions.GuardRunControl(ctx, "", "other-run", "cancel"); handled || err != nil {
		t.Fatalf("unsupervised run: %v %v", handled, err)
	}
}

func TestSupervisedPolicySnapshotIsImmutable(t *testing.T) {
	runs := newRetryService(t, map[string]ports.Provider{
		"planner": providerFunc(func(context.Context, string) (string, error) { return "p", nil }),
		"builder": providerFunc(func(context.Context, string) (string, error) { return "b", nil }),
	})
	repo := newMemoryExecutions()
	executions := newExecutions(t, runs, repo)
	ctx := context.Background()
	config := testPolicy(nil).Config
	saved, err := executions.SaveChatConfig(ctx, entity.LocalPrincipal, "chat-1", config, 0)
	if err != nil || saved.Revision != 1 {
		t.Fatalf("save: %+v %v", saved, err)
	}
	if _, err := executions.SaveChatConfig(ctx, entity.LocalPrincipal, "chat-1", config, 0); !errors.Is(err, entity.ErrStaleRevision) {
		t.Fatalf("concurrent edit: %v", err)
	}
	resolved, err := executions.ResolveRunConfig(ctx, entity.LocalPrincipal, "chat-1", 1, twoSteps())
	if err != nil {
		t.Fatal(err)
	}
	id, _ := runs.StartWith(twoSteps(), entity.RunInput{Brief: "x", Unsupervised: true})
	if _, _, err := executions.Attach(ctx, entity.LocalPrincipal, id, resolved); err != nil {
		t.Fatal(err)
	}
	changed := config
	changed.RetryPolicy.MaxRetries = 7
	if _, err := executions.SaveChatConfig(ctx, entity.LocalPrincipal, "chat-1", changed, 1); err != nil {
		t.Fatal(err)
	}
	snapshot, found, _ := repo.RunConfig(ctx, id)
	if !found || snapshot.Config.RetryPolicy.MaxRetries != 3 || snapshot.ChatID != "" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	// Starting another run with the old revision is refused as stale.
	if _, err := executions.ResolveRunConfig(ctx, entity.LocalPrincipal, "chat-1", 1, twoSteps()); !errors.Is(err, entity.ErrStaleRevision) {
		t.Fatalf("stale revision: %v", err)
	}
	// A policy referring to a step the workflow lacks is refused for it.
	bad := config
	bad.Rules = []entity.SupervisionRule{{ID: "r", Type: entity.RuleIf, Condition: &entity.Expression{Field: "steps.deploy.status", Operator: "eq",
		Value: json.RawMessage(`"failed"`)}, Then: []entity.RuleAction{{Action: entity.ActionPause}}}}
	if _, err := executions.SaveChatConfig(ctx, entity.LocalPrincipal, "chat-1", bad, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := executions.ResolveRunConfig(ctx, entity.LocalPrincipal, "chat-1", 0, twoSteps()); !errors.Is(err, entity.ErrInvalidPolicy) {
		t.Fatalf("unknown step: %v", err)
	}
	// Enabled policies need a principal; disabled ones do not.
	if _, err := executions.SaveChatConfig(ctx, "", "chat-2", config, 0); !errors.Is(err, entity.ErrUnauthenticated) {
		t.Fatalf("anonymous enabled policy: %v", err)
	}
	disabled := config
	disabled.Enabled = false
	if stored, err := executions.SaveChatConfig(ctx, "", "chat-2", disabled, 0); err != nil || stored.CreatedBy != "anonymous" {
		t.Fatalf("anonymous disabled policy: %+v %v", stored, err)
	}
}

func TestSupervisedDecisionsPaginate(t *testing.T) {
	runs := newRetryService(t, map[string]ports.Provider{"planner": &failing{}, "builder": &failing{}})
	repo := newMemoryExecutions()
	executions := newExecutions(t, runs, repo)
	id, _ := runs.StartWith(twoSteps(), entity.RunInput{Brief: "x", Unsupervised: true})
	base := time.Now()
	for i := range 5 {
		d := entity.SupervisorDecision{ID: fmt.Sprintf("d%d", i), RunID: id, Action: entity.ActionRetry, CreatedAt: base.Add(time.Duration(i) * time.Second)}
		repo.decisions[d.ID] = d
	}
	page, cursor, err := executions.Decisions(context.Background(), id, 2, "")
	if err != nil || len(page) != 2 || page[0].ID != "d4" || cursor == "" {
		t.Fatalf("first page: %v %q %v", page, cursor, err)
	}
	var seen []string
	for cursor != "" {
		page, cursor, err = executions.Decisions(context.Background(), id, 2, cursor)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range page {
			seen = append(seen, d.ID)
		}
	}
	if !slices.Equal(seen, []string{"d2", "d1", "d0"}) {
		t.Fatalf("pages = %v", seen)
	}
	if _, _, err := executions.Decisions(context.Background(), id, 2, "garbage!"); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("bad cursor: %v", err)
	}
}

func TestSupervisedDisabledRunsAreUntouched(t *testing.T) {
	builder := &failing{failures: 1, message: "i/o timeout"}
	runs := newRetryService(t, map[string]ports.Provider{"planner": &failing{}, "builder": builder})
	executions := newExecutions(t, runs, newMemoryExecutions())
	id, _ := runs.StartWith(twoSteps(), entity.RunInput{Brief: "x"})
	waitRun(t, runs, id, func(r entity.Run) bool { return r.State == entity.Failed })
	time.Sleep(20 * time.Millisecond)
	if builder.calls.Load() != 1 {
		t.Fatalf("an unsupervised run was retried: %d", builder.calls.Load())
	}
	if _, err := executions.Execution(context.Background(), id); !errors.Is(err, entity.ErrExecutionNotFound) {
		t.Fatalf("execution of an unsupervised run: %v", err)
	}
}

// testClock is a clock tests move forward.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func TestSupervisedExecutionTimeLimitPausesAndResumeGrantsMore(t *testing.T) {
	release := make(chan struct{})
	var builds atomic.Int32
	runs := newRetryService(t, map[string]ports.Provider{
		"planner": providerFunc(func(context.Context, string) (string, error) { return "p", nil }),
		"builder": providerFunc(func(ctx context.Context, _ string) (string, error) {
			if builds.Add(1) == 1 {
				select {
				case <-release:
				case <-ctx.Done():
					return "", ctx.Err()
				}
			}
			return "b", nil
		}),
	})
	clock := &testClock{now: time.Now()}
	repo := newMemoryExecutions()
	repo.now = clock.Now
	executions := NewSupervisedExecutionService(runs, repo, SupervisedExecutionOptions{Now: clock.Now, PollInterval: 2 * time.Millisecond, LeaseTTL: time.Hour})
	if err := executions.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(executions.Close)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	id, _ := runs.StartWith(twoSteps(), entity.RunInput{Brief: "x", Unsupervised: true})
	if _, _, err := executions.Attach(context.Background(), entity.LocalPrincipal, id, testPolicy(func(c *entity.SupervisionConfig) {
		c.Limits.ExecutionTimeoutSeconds = 60
	})); err != nil {
		t.Fatal(err)
	}
	waitRun(t, runs, id, func(r entity.Run) bool { return builds.Load() == 1 })
	// A decision does not cancel the deadline job; when it comes due the
	// execution pauses and the engine pauses the run.
	clock.Advance(61 * time.Second)
	execution := waitExecution(t, executions, id, status(entity.ExecutionPaused))
	if execution.Intervention == nil || execution.Intervention.Reason != "execution_timeout" {
		t.Fatalf("paused = %+v", execution.Intervention)
	}
	waitRun(t, runs, id, func(r entity.Run) bool { return r.State == entity.Paused })
	// Resuming grants another period instead of pausing again at once.
	execution = waitExecution(t, executions, id, func(e entity.SupervisedExecution) bool { return len(e.Checkpoint.ActiveSteps) == 0 })
	if _, err := executions.Command(context.Background(), entity.LocalPrincipal, id, entity.ExecutionCommandRequest{
		Command: entity.CommandResume, ExpectedRevision: execution.Revision, RequestID: "resume"}); err != nil {
		t.Fatal(err)
	}
	execution = waitExecution(t, executions, id, status(entity.ExecutionCompleted))
	if !execution.ExecutionDeadline.After(clock.Now()) {
		t.Fatalf("deadline not extended: %s", execution.ExecutionDeadline)
	}
}
