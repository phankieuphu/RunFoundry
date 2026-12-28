package repository_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"runfoundry/internal/adapters/repository"
	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
	"runfoundry/internal/domain/services"
)

func uuid(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

// saveChat stores a chat, which a chat policy needs.
func saveChat(t *testing.T, db *sql.DB, id string) {
	t.Helper()
	now := time.Now().UTC()
	if err := repository.NewChatRepository(db).Save(entity.Chat{ID: id, Provider: "claude", Title: "t", Created: now, Updated: now}); err != nil {
		t.Fatal(err)
	}
}

func TestChatAndPolicyAreCreatedAtomically(t *testing.T) {
	store := testStore(t)
	repo := repository.NewSupervisedExecutionRepository(store.DB)
	chats := repository.NewChatRepository(store.DB)
	ctx := context.Background()
	config := services.DefaultSupervisionConfig()
	config.Enabled = true
	now := time.Now().UTC()
	chat := entity.Chat{ID: "chat-atomic", Provider: "claude", Title: "Add search", Created: now, Updated: now,
		Messages: []entity.Message{{Role: entity.User, Content: "Add search", State: entity.Succeeded, Created: now}}}
	stored, err := repo.CreateChatWithConfig(ctx, chat, config, "local")
	if err != nil || stored.ChatID != chat.ID || stored.Revision != 1 {
		t.Fatalf("create: %+v %v", stored, err)
	}
	if saved, err := chats.Get(chat.ID); err != nil || len(saved.Messages) != 1 {
		t.Fatalf("chat: %+v %v", saved, err)
	}
	// The policy insert fails (created_by must not be blank): the chat is
	// rolled back with it.
	failing := chat
	failing.ID = "chat-rolled-back"
	if _, err := repo.CreateChatWithConfig(ctx, failing, config, " "); err == nil {
		t.Fatal("blank creator accepted")
	}
	if _, err := chats.Get(failing.ID); !errors.Is(err, entity.ErrChatNotFound) {
		t.Fatalf("chat left without its policy: %v", err)
	}
	if _, found, _ := repo.ChatConfig(ctx, failing.ID, 0); found {
		t.Fatal("policy left without its chat")
	}
	// An existing chat is never overwritten, and gets no second policy.
	if _, err := repo.CreateChatWithConfig(ctx, chat, config, "local"); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("duplicate chat: %v", err)
	}
	if latest, _, _ := repo.ChatConfig(ctx, chat.ID, 0); latest.Revision != 1 {
		t.Fatalf("revision after a duplicate = %d", latest.Revision)
	}
	// The key keeps policies from existing without their chat.
	if _, err := repo.SaveChatConfig(ctx, "no-such-chat", config, "local", 0); err == nil {
		t.Fatal("policy stored for a chat that does not exist")
	}
}

func startedExecution(t *testing.T, repo ports.SupervisedExecutionRepository, runID string, n int) entity.SupervisedExecution {
	t.Helper()
	config := services.DefaultSupervisionConfig()
	config.Enabled = true
	execution, created, err := repo.StartExecution(context.Background(),
		entity.StoredSupervisionConfig{ID: uuid(n), Config: config, CreatedBy: "local"}, "chat-1", 1,
		entity.SupervisedExecution{RunID: runID, Status: entity.ExecutionPending, ExecutionDeadline: time.Now().Add(time.Hour)},
		[]entity.SupervisionJob{{ID: uuid(n + 1), RunID: runID, Kind: entity.JobExecutionDeadline, DueAt: time.Now().Add(time.Hour)}})
	if err != nil || !created {
		t.Fatalf("start: %v %v", created, err)
	}
	return execution
}

func TestSupervisionConfigRevisions(t *testing.T) {
	store := testStore(t)
	repo := repository.NewSupervisedExecutionRepository(store.DB)
	ctx := context.Background()
	config := services.DefaultSupervisionConfig()
	config.Enabled = true
	config.Instructions = "Pause when an approval is missing."
	saveChat(t, store.DB, "chat-1")
	first, err := repo.SaveChatConfig(ctx, "chat-1", config, "local", 0)
	if err != nil || first.Revision != 1 {
		t.Fatalf("first: %+v %v", first, err)
	}
	if _, err := repo.SaveChatConfig(ctx, "chat-1", config, "local", 0); !errors.Is(err, entity.ErrStaleRevision) {
		t.Fatalf("stale save: %v", err)
	}
	config.RetryPolicy.MaxRetries = 5
	second, err := repo.SaveChatConfig(ctx, "chat-1", config, "local", 1)
	if err != nil || second.Revision != 2 {
		t.Fatalf("second: %+v %v", second, err)
	}
	latest, found, err := repo.ChatConfig(ctx, "chat-1", 0)
	if err != nil || !found || latest.Revision != 2 || latest.Config.RetryPolicy.MaxRetries != 5 || latest.Config.Instructions != config.Instructions {
		t.Fatalf("latest: %+v %v %v", latest, found, err)
	}
	old, found, _ := repo.ChatConfig(ctx, "chat-1", 1)
	if !found || old.Config.RetryPolicy.MaxRetries != 3 {
		t.Fatalf("revision 1: %+v", old)
	}
	if _, found, _ := repo.ChatConfig(ctx, "missing", 0); found {
		t.Fatal("found a policy for a chat without one")
	}

	// Concurrent saves from the same revision: exactly one wins.
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := repo.SaveChatConfig(ctx, "chat-1", config, "local", 2); err == nil {
				mu.Lock()
				wins++
				mu.Unlock()
			} else if !errors.Is(err, entity.ErrStaleRevision) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("%d concurrent saves won", wins)
	}
}

func TestSupervisedExecutionLifecycle(t *testing.T) {
	store := testStore(t)
	saveRun(t, store.DB, entity.Run{ID: "r1", Definition: entity.Definition{ID: "w"}, State: entity.Running, Created: time.Now()})
	repo := repository.NewSupervisedExecutionRepository(store.DB)
	ctx := context.Background()
	execution := startedExecution(t, repo, "r1", 1)
	if execution.Revision != 1 || execution.Status != entity.ExecutionPending {
		t.Fatalf("started: %+v", execution)
	}
	// Starting again returns the existing execution.
	config := services.DefaultSupervisionConfig()
	again, created, err := repo.StartExecution(ctx, entity.StoredSupervisionConfig{ID: uuid(9), Config: config, CreatedBy: "local"}, "", 0,
		entity.SupervisedExecution{RunID: "r1", Status: entity.ExecutionPending}, nil)
	if err != nil || created || again.ConfigID != uuid(1) {
		t.Fatalf("second start: %+v %v %v", again, created, err)
	}
	if _, _, err := repo.StartExecution(ctx, entity.StoredSupervisionConfig{ID: uuid(8), Config: config, CreatedBy: "local"}, "", 0,
		entity.SupervisedExecution{RunID: "missing", Status: entity.ExecutionPending}, nil); !errors.Is(err, entity.ErrNotFound) {
		t.Fatalf("missing run: %v", err)
	}
	snapshot, found, _ := repo.RunConfig(ctx, "r1")
	if !found || snapshot.RunID != "r1" || snapshot.Revision != 1 {
		t.Fatalf("snapshot: %+v", snapshot)
	}

	// A change with decisions, jobs, operations and a command commits together.
	next := execution
	next.Status, next.CurrentStepID, next.RetryCount = entity.ExecutionRetrying, "build", 1
	next.NextActionAt = time.Now().Add(-time.Second).UTC()
	next.Checkpoint.StepRetries = map[string]int{"build": 1}
	next.Intervention = nil
	decision := entity.SupervisorDecision{ID: uuid(20), RunID: "r1", StepID: "build", ConfigID: uuid(1), Source: entity.DecisionSourceDefault,
		Action: entity.ActionRetry, ErrorCategory: services.CategoryNetworkTimeout, ErrorDetails: map[string]string{"category": "network_timeout"},
		Explanation: "timeout", Outcome: entity.DecisionPending, Actor: "supervisor", CreatedAt: time.Now().UTC()}
	updated, err := repo.Apply(ctx, ports.ExecutionChange{Execution: next, ExpectedRevision: 1, Decisions: []entity.SupervisorDecision{decision},
		CancelPendingJobs: true,
		Jobs:              []entity.SupervisionJob{{ID: uuid(21), RunID: "r1", StepID: "build", Kind: entity.JobRetry, AttemptNumber: 1, DueAt: next.NextActionAt}},
		Operations: []entity.SupervisionOperation{{ID: uuid(22), RunID: "r1", StepID: "build", OperationKey: "r1/build/create_pull_request",
			OperationType: "create_pull_request", Status: entity.OperationUncertain, ExpectedState: map[string]string{"head": "feature"}}},
		Command: &entity.StoredCommand{RunID: "r1", RequestID: "req-1", Fingerprint: "f1", Actor: "local", Command: entity.CommandRetry, Result: []byte(`{"accepted":true}`)},
	})
	if err != nil || updated.Revision != 2 || updated.Status != entity.ExecutionRetrying || updated.Checkpoint.StepRetries["build"] != 1 {
		t.Fatalf("apply: %+v %v", updated, err)
	}
	if _, err := repo.Apply(ctx, ports.ExecutionChange{Execution: next, ExpectedRevision: 1}); !errors.Is(err, entity.ErrStaleRevision) {
		t.Fatalf("stale apply: %v", err)
	}
	op, found, _ := repo.Operation(ctx, "r1", "r1/build/create_pull_request")
	if !found || op.Status != entity.OperationUncertain || op.ExpectedState["head"] != "feature" {
		t.Fatalf("operation: %+v", op)
	}
	command, found, _ := repo.Command(ctx, "r1", "req-1")
	if !found || command.Fingerprint != "f1" || command.AcceptedRevision != 2 {
		t.Fatalf("command: %+v", command)
	}

	// Reusing a request ID rolls the whole change back.
	paused := updated
	paused.Status = entity.ExecutionPaused
	paused.Intervention = &entity.Intervention{ID: "int-1", Reason: "unknown", AvailableResolutions: []string{"stop"}, DeadlineAt: time.Now().UTC()}
	_, err = repo.Apply(ctx, ports.ExecutionChange{Execution: paused, ExpectedRevision: 2,
		Decisions: []entity.SupervisorDecision{{ID: uuid(30), RunID: "r1", Source: "human", Action: "pause", Explanation: "x", Outcome: "succeeded", Actor: "local", CreatedAt: time.Now()}},
		Command:   &entity.StoredCommand{RunID: "r1", RequestID: "req-1", Fingerprint: "f2", Actor: "local", Command: entity.CommandStop, Result: []byte(`{}`)}})
	if !errors.Is(err, entity.ErrIdempotencyConflict) {
		t.Fatalf("reused request ID: %v", err)
	}
	current, _, _ := repo.GetExecution(ctx, "r1")
	decisions, _ := repo.Decisions(ctx, "r1", 10, nil)
	if current.Revision != 2 || current.Status != entity.ExecutionRetrying || len(decisions) != 1 {
		t.Fatalf("partial commit: %+v, %d decisions", current, len(decisions))
	}

	// Interventions round-trip.
	if updated, err = repo.Apply(ctx, ports.ExecutionChange{Execution: paused, ExpectedRevision: 2,
		ResolveDecisions: map[string]string{uuid(20): entity.DecisionSucceeded}}); err != nil {
		t.Fatal(err)
	}
	if updated.Intervention == nil || updated.Intervention.ID != "int-1" {
		t.Fatalf("intervention: %+v", updated.Intervention)
	}
	decisions, _ = repo.Decisions(ctx, "r1", 10, nil)
	if decisions[0].Outcome != entity.DecisionSucceeded || decisions[0].ErrorDetails["category"] != "network_timeout" {
		t.Fatalf("resolved decision: %+v", decisions[0])
	}
}

func TestSupervisionJobsAreClaimedOnce(t *testing.T) {
	store := testStore(t)
	saveRun(t, store.DB, entity.Run{ID: "r1", Definition: entity.Definition{ID: "w"}, State: entity.Failed, Created: time.Now()})
	repo := repository.NewSupervisedExecutionRepository(store.DB)
	ctx := context.Background()
	execution := startedExecution(t, repo, "r1", 1)
	var jobs []entity.SupervisionJob
	for i := range 20 {
		jobs = append(jobs, entity.SupervisionJob{ID: uuid(100 + i), RunID: "r1", StepID: fmt.Sprintf("s%d", i), Kind: entity.JobRetry,
			AttemptNumber: 1, DueAt: time.Now().Add(-time.Minute)})
	}
	next := execution
	next.Status = entity.ExecutionRetrying
	if _, err := repo.Apply(ctx, ports.ExecutionChange{Execution: next, ExpectedRevision: 1, Jobs: jobs}); err != nil {
		t.Fatal(err)
	}
	// A second retry of the same logical attempt cannot be scheduled.
	next.Status = entity.ExecutionRetrying
	if _, err := repo.Apply(ctx, ports.ExecutionChange{Execution: next, ExpectedRevision: 2,
		Jobs: []entity.SupervisionJob{{ID: uuid(200), RunID: "r1", StepID: "s0", Kind: entity.JobRetry, AttemptNumber: 1, DueAt: time.Now()}}}); err == nil {
		t.Fatal("duplicate scheduled attempt accepted")
	}

	var mu sync.Mutex
	claimed := map[string]string{}
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			owner := fmt.Sprintf("worker-%d", w)
			for {
				batch, err := repo.ClaimDueJobs(ctx, owner, time.Now(), time.Minute, 3)
				if err != nil {
					t.Error(err)
					return
				}
				if len(batch) == 0 {
					return
				}
				mu.Lock()
				for _, job := range batch {
					if previous, dup := claimed[job.ID]; dup {
						t.Errorf("job %s claimed by %s and %s", job.ID, previous, owner)
					}
					claimed[job.ID] = owner
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	// The deadline job is not due; the 20 retries are.
	if len(claimed) != 20 {
		t.Fatalf("claimed %d jobs", len(claimed))
	}
	// Only the owner finishes a job; an expired lease lets another worker
	// claim it again.
	id := uuid(100)
	if err := repo.FinishJob(ctx, id, "intruder", entity.JobCompleted); err != nil {
		t.Fatal(err)
	}
	reclaimed, err := repo.ClaimDueJobs(ctx, "rescuer", time.Now().Add(2*time.Minute), time.Minute, 50)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, job := range reclaimed {
		found = found || job.ID == id
	}
	if !found {
		t.Fatal("a job whose lease expired was not reclaimed")
	}
	if err := repo.FinishJob(ctx, id, "rescuer", entity.JobCompleted); err != nil {
		t.Fatal(err)
	}
	// A non-terminal change keeps the execution deadline scheduled.
	current, _, _ := repo.GetExecution(ctx, "r1")
	waiting := current
	waiting.Status = entity.ExecutionPaused
	if _, err := repo.Apply(ctx, ports.ExecutionChange{Execution: waiting, ExpectedRevision: current.Revision, CancelPendingJobs: true}); err != nil {
		t.Fatal(err)
	}
	var sawDeadline bool
	for _, job := range mustClaim(t, repo, "probe", time.Now().Add(2*time.Hour)) {
		sawDeadline = sawDeadline || job.Kind == entity.JobExecutionDeadline
		if err := repo.FinishJob(ctx, job.ID, "probe", entity.JobCanceled); err != nil {
			t.Fatal(err)
		}
	}
	if !sawDeadline {
		t.Fatal("the execution deadline was canceled by a non-terminal change")
	}
	// Canceling pending work on a stop leaves nothing to claim.
	current, _, _ = repo.GetExecution(ctx, "r1")
	stopped := current
	stopped.Status = entity.ExecutionStopped
	if _, err := repo.Apply(ctx, ports.ExecutionChange{Execution: stopped, ExpectedRevision: current.Revision, CancelPendingJobs: true}); err != nil {
		t.Fatal(err)
	}
	if left, _ := repo.ClaimDueJobs(ctx, "late", time.Now().Add(24*time.Hour), time.Minute, 50); len(left) != 0 {
		t.Fatalf("%d jobs claimable after a stop", len(left))
	}
}

func TestSupervisedExecutionLeasesAndHistory(t *testing.T) {
	store := testStore(t)
	saveRun(t, store.DB, entity.Run{ID: "r1", Definition: entity.Definition{ID: "w"}, State: entity.Running, Created: time.Now()})
	repo := repository.NewSupervisedExecutionRepository(store.DB)
	ctx := context.Background()
	startedExecution(t, repo, "r1", 1)
	now := time.Now()
	first, err := repo.ClaimExecutions(ctx, "a", now, time.Minute)
	if err != nil || len(first) != 1 || first[0].LeaseOwner != "a" {
		t.Fatalf("claim: %+v %v", first, err)
	}
	if other, _ := repo.ClaimExecutions(ctx, "b", now, time.Minute); len(other) != 0 {
		t.Fatal("claimed an execution another worker leases")
	}
	if taken, _ := repo.ClaimExecutions(ctx, "b", now.Add(2*time.Minute), time.Minute); len(taken) != 1 || taken[0].LeaseOwner != "b" {
		t.Fatalf("expired lease not taken over: %+v", taken)
	}

	// Decision history pages newest first with a stable order for equal times.
	at := time.Now().UTC().Truncate(time.Millisecond)
	current, _, _ := repo.GetExecution(ctx, "r1")
	var decisions []entity.SupervisorDecision
	for i := range 5 {
		decisions = append(decisions, entity.SupervisorDecision{ID: uuid(50 + i), RunID: "r1", Source: "default", Action: "retry",
			Explanation: "x", Outcome: "succeeded", Actor: "supervisor", CreatedAt: at.Add(time.Duration(i/2) * time.Second)})
	}
	if _, err := repo.Apply(ctx, ports.ExecutionChange{Execution: current, ExpectedRevision: current.Revision, Decisions: decisions}); err != nil {
		t.Fatal(err)
	}
	var order []string
	var after *ports.DecisionCursor
	for {
		page, err := repo.Decisions(ctx, "r1", 2, after)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		for _, d := range page {
			order = append(order, d.ID)
		}
		last := page[len(page)-1]
		after = &ports.DecisionCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	want := []string{uuid(54), uuid(53), uuid(52), uuid(51), uuid(50)}
	if fmt.Sprint(order) != fmt.Sprint(want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
}

// TestSupervisedExecutionServiceOnPostgres runs a supervised retry end to
// end against the real repository: the policy is snapshotted, the
// failure retried by the durable scheduler, and the run completes.
func TestSupervisedExecutionServiceOnPostgres(t *testing.T) {
	store := testStore(t)
	runRepo := repository.NewRunRepository(store.DB)
	calls := 0
	var mu sync.Mutex
	providers := map[string]ports.Provider{
		"planner": generate(func() (string, error) { return "plan", nil }),
		"builder": generate(func() (string, error) {
			mu.Lock()
			defer mu.Unlock()
			calls++
			if calls == 1 {
				return "", errors.New("gh: connection reset by peer")
			}
			return "built", nil
		}),
	}
	runs, err := services.NewRunService(services.NewRunner(providers), runRepo, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { runs.Close() })
	repo := repository.NewSupervisedExecutionRepository(store.DB)
	executions := services.NewSupervisedExecutionService(runs, repo, services.SupervisedExecutionOptions{PollInterval: 5 * time.Millisecond})
	if err := executions.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(executions.Close)
	ctx := context.Background()
	config := services.DefaultSupervisionConfig()
	config.Enabled = true
	config.RetryPolicy.InitialDelaySeconds, config.RetryPolicy.MaxDelaySeconds = 0, 0
	saveChat(t, store.DB, "chat-1")
	if _, err := executions.SaveChatConfig(ctx, entity.LocalPrincipal, "chat-1", config, 0); err != nil {
		t.Fatal(err)
	}
	def := entity.Definition{Version: 1, ID: "flow", Steps: []entity.Step{
		{ID: "plan", Provider: "planner", Prompt: "p {{ input.brief }}"},
		{ID: "build", Provider: "builder", Prompt: "b {{ steps.plan.output }}"},
	}}
	stored, err := executions.ResolveRunConfig(ctx, entity.LocalPrincipal, "chat-1", 1, def)
	if err != nil {
		t.Fatal(err)
	}
	id, err := runs.StartWith(def, entity.RunInput{Brief: "x", Unsupervised: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := executions.Attach(ctx, entity.LocalPrincipal, id, stored); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		execution, err := executions.Execution(ctx, id)
		if err == nil && execution.Status == entity.ExecutionCompleted {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("execution = %+v %v", execution, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	items, _, err := executions.Decisions(ctx, id, 10, "")
	if err != nil || len(items) != 1 || items[0].Action != entity.ActionRetry || items[0].Outcome != entity.DecisionSucceeded ||
		items[0].ErrorCategory != services.CategoryNetworkTimeout {
		t.Fatalf("decisions = %+v %v", items, err)
	}
	snapshot, found, _ := repo.RunConfig(ctx, id)
	if !found || snapshot.Config.RetryPolicy.MaxRetries != 3 {
		t.Fatalf("snapshot = %+v", snapshot)
	}
}

type generate func() (string, error)

func (g generate) Generate(context.Context, string) (string, error) { return g() }

func mustClaim(t *testing.T, repo ports.SupervisedExecutionRepository, owner string, at time.Time) []entity.SupervisionJob {
	t.Helper()
	jobs, err := repo.ClaimDueJobs(context.Background(), owner, at, time.Minute, 100)
	if err != nil {
		t.Fatal(err)
	}
	return jobs
}

func TestPendingJobsCountsDiagnosisJobs(t *testing.T) {
	store := testStore(t)
	saveRun(t, store.DB, entity.Run{ID: "r1", Definition: entity.Definition{ID: "w"}, State: entity.Failed, Created: time.Now()})
	repo := repository.NewSupervisedExecutionRepository(store.DB)
	ctx := context.Background()
	execution := startedExecution(t, repo, "r1", 1) // includes the execution deadline job
	next := execution
	next.Status = entity.ExecutionWaiting
	next.Checkpoint.Diagnosing = true
	if _, err := repo.Apply(ctx, ports.ExecutionChange{Execution: next, ExpectedRevision: 1,
		Jobs: []entity.SupervisionJob{{ID: uuid(300), RunID: "r1", StepID: "build", Kind: entity.JobDiagnose, DueAt: time.Now()}}}); err != nil {
		t.Fatal(err)
	}
	if n, err := repo.PendingJobs(ctx); err != nil || n != 2 {
		t.Fatalf("pending = %d %v", n, err)
	}
	stored, _, _ := repo.GetExecution(ctx, "r1")
	if !stored.Checkpoint.Diagnosing {
		t.Fatal("checkpoint lost the pending diagnosis")
	}
	jobs := mustClaim(t, repo, "w", time.Now())
	if len(jobs) != 1 || jobs[0].Kind != entity.JobDiagnose {
		t.Fatalf("claimed = %+v", jobs)
	}
}
