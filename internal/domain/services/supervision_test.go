package services

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// memorySupervisions is a SupervisionRepository with the same one-session-
// per-run and revision rules as the Postgres one.
type memorySupervisions struct {
	mu   sync.Mutex
	rows map[string]entity.Supervision
}

func newMemorySupervisions() *memorySupervisions {
	return &memorySupervisions{rows: make(map[string]entity.Supervision)}
}

func (m *memorySupervisions) Get(_ context.Context, runID string) (entity.Supervision, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.rows[runID]
	return s, ok, nil
}

func (m *memorySupervisions) CreateIfAbsent(_ context.Context, s entity.Supervision) (entity.Supervision, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.rows[s.RunID]; ok {
		return existing, false, nil
	}
	s.Revision, s.CreatedAt, s.UpdatedAt = 1, time.Now().UTC(), time.Now().UTC()
	m.rows[s.RunID] = s
	return s, true, nil
}

func (m *memorySupervisions) Transition(_ context.Context, runID string, expected int64, status entity.SupervisionStatus, code string) (entity.Supervision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.rows[runID]
	if !ok || s.Revision != expected {
		return entity.Supervision{}, entity.ErrStaleRevision
	}
	s.Status, s.ErrorCode, s.Revision, s.UpdatedAt = status, code, s.Revision+1, time.Now().UTC()
	m.rows[runID] = s
	return s, nil
}

func (m *memorySupervisions) ListOpen(context.Context) ([]entity.Supervision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var open []entity.Supervision
	for _, s := range m.rows {
		if s.Status.Open() {
			open = append(open, s)
		}
	}
	return open, nil
}

// failUntil fails every prompt until one contains fix.
type failUntil struct {
	mu    sync.Mutex
	fix   string
	calls int
}

func (a *failUntil) Generate(_ context.Context, prompt string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	if strings.Contains(prompt, a.fix) {
		return "fixed", nil
	}
	return "", errors.New("tests are red")
}

const retryDecision = `{"action":"retry","instruction":"apply FIX-42","reason":"the agent can fix it"}`

func newSupervision(t *testing.T, providers map[string]ports.Provider) (*RunService, *SupervisionService, *memorySupervisions) {
	t.Helper()
	runs := newRetryService(t, providers)
	repo := newMemorySupervisions()
	supervision := NewSupervisionService(runs, repo, nil, nil)
	t.Cleanup(supervision.Close)
	return runs, supervision, repo
}

func waitSupervision(t *testing.T, s *SupervisionService, id string, want entity.SupervisionStatus) entity.SupervisionView {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		view, err := s.Status(context.Background(), entity.LocalPrincipal, id)
		if err != nil {
			t.Fatal(err)
		}
		if view.Status == want {
			return view
		}
		if time.Now().After(deadline) {
			t.Fatalf("supervision = %+v, want %s", view, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSuperviseFailedRunLetsSupervisorRecover(t *testing.T) {
	agent := &failUntil{fix: "FIX-42"}
	supervisor := &scriptedSupervisor{replies: []string{retryDecision}}
	runs, supervision, _ := newSupervision(t, map[string]ports.Provider{"p": agent, "claude": supervisor})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "fix", Provider: "p", Prompt: "fix the tests"},
		{ID: "after", Provider: "p", Prompt: "FIX-42 then {{steps.fix.output}}"},
	}}
	id, err := runs.StartWith(def, entity.RunInput{Brief: "b", Unsupervised: true})
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, runs, id, func(run entity.Run) bool { return run.State == entity.Failed })
	if supervisor.calls() != 0 {
		t.Fatal("unsupervised run asked the supervisor")
	}
	view, err := supervision.Status(context.Background(), entity.LocalPrincipal, id)
	if err != nil || !view.Eligible || view.Status != entity.SupervisionInactive {
		t.Fatalf("before: %+v %v", view, err)
	}

	view, created, err := supervision.Activate(context.Background(), entity.LocalPrincipal, id)
	if err != nil || !created || view.SessionID == "" {
		t.Fatalf("Activate = %+v %v %v", view, created, err)
	}
	run := waitRun(t, runs, id, func(run entity.Run) bool { return run.State == entity.Succeeded })
	if !run.Supervise || run.Unsupervised {
		t.Fatalf("run flags: supervise=%v unsupervised=%v", run.Supervise, run.Unsupervised)
	}
	if supervisor.calls() != 1 {
		t.Fatalf("supervisor called %d times, want 1", supervisor.calls())
	}
	done := waitSupervision(t, supervision, id, entity.SupervisionCompleted)
	if done.SessionID != view.SessionID || done.Revision <= view.Revision {
		t.Fatalf("completed = %+v, activated = %+v", done, view)
	}
}

func TestSuperviseRunningRunAdoptsSupervisor(t *testing.T) {
	agent := &failUntil{fix: "FIX-42"}
	release := make(chan struct{})
	slow := providerFunc(func(ctx context.Context, _ string) (string, error) {
		select {
		case <-release:
			return "slow done", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})
	supervisor := &scriptedSupervisor{replies: []string{retryDecision}}
	runs, supervision, _ := newSupervision(t, map[string]ports.Provider{"p": agent, "slow": slow, "claude": supervisor})
	t.Cleanup(func() { close(release) })
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "fix", Provider: "p", Prompt: "fix", Needs: needs()},
		{ID: "wait", Provider: "slow", Prompt: "wait", Needs: needs()},
	}}
	id, err := runs.StartWith(def, entity.RunInput{Brief: "b", Unsupervised: true})
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, runs, id, func(run entity.Run) bool {
		return run.State == entity.Running && len(run.Attempts) == 2 && lastAttemptOf(run, 0).State == entity.Failed
	})
	view, created, err := supervision.Activate(context.Background(), entity.LocalPrincipal, id)
	if err != nil || !created || view.Status != entity.SupervisionActive {
		t.Fatalf("Activate = %+v %v %v", view, created, err)
	}
	waitRun(t, runs, id, func(run entity.Run) bool {
		a := lastAttemptOf(run, 0)
		return a != nil && a.State == entity.Succeeded
	})
	if supervisor.calls() != 1 {
		t.Fatalf("supervisor called %d times", supervisor.calls())
	}
	release <- struct{}{}
	waitRun(t, runs, id, func(run entity.Run) bool { return run.State == entity.Succeeded })
	waitSupervision(t, supervision, id, entity.SupervisionCompleted)
}

func TestSuperviseIsIdempotent(t *testing.T) {
	agent := &failUntil{fix: "never"}
	supervisor := &scriptedSupervisor{replies: []string{`{"action":"ask_human","reason":"which branch?"}`}}
	runs, supervision, repo := newSupervision(t, map[string]ports.Provider{"p": agent, "claude": supervisor})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "a", Provider: "p", Prompt: "x"}}}
	id, err := runs.StartWith(def, entity.RunInput{Brief: "b", Unsupervised: true})
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, runs, id, func(run entity.Run) bool { return run.State == entity.Failed })

	const n = 8
	var wg sync.WaitGroup
	sessions := make([]string, n)
	createdCount := 0
	var mu sync.Mutex
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			view, created, err := supervision.Activate(context.Background(), entity.LocalPrincipal, id)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			sessions[i] = view.SessionID
			if created {
				createdCount++
			}
		}()
	}
	wg.Wait()
	if createdCount != 1 {
		t.Fatalf("%d activations created a session, want 1", createdCount)
	}
	for _, s := range sessions {
		if s != sessions[0] || s == "" {
			t.Fatalf("sessions differ: %v", sessions)
		}
	}
	waitRun(t, runs, id, func(run entity.Run) bool { return run.State == entity.Failed && supervisor.calls() == 1 })
	view := waitSupervision(t, supervision, id, entity.SupervisionWaitingForUser)
	if view.Eligible || view.Reason != entity.ReasonWaitingForUser {
		t.Fatalf("view = %+v", view)
	}
	time.Sleep(20 * time.Millisecond)
	if supervisor.calls() != 1 || len(repo.rows) != 1 {
		t.Fatalf("supervisor calls = %d, sessions = %d", supervisor.calls(), len(repo.rows))
	}
}

func TestSuperviseIneligibleRuns(t *testing.T) {
	ok := providerFunc(func(context.Context, string) (string, error) { return "done", nil })
	runs, supervision, _ := newSupervision(t, map[string]ports.Provider{"p": ok, "claude": &scriptedSupervisor{replies: []string{"{}"}}})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "a", Provider: "p", Prompt: "x"}}}
	id, err := runs.StartWith(def, entity.RunInput{Brief: "b", Unsupervised: true})
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, runs, id, func(run entity.Run) bool { return run.State == entity.Succeeded })
	if _, _, err := supervision.Activate(context.Background(), entity.LocalPrincipal, id); !errors.Is(err, entity.ErrRunNotEligible) {
		t.Fatalf("completed run: %v", err)
	}
	view, _ := supervision.Status(context.Background(), entity.LocalPrincipal, id)
	if view.Eligible || view.Reason != entity.ReasonRunFinished {
		t.Fatalf("view = %+v", view)
	}
	if _, _, err := supervision.Activate(context.Background(), entity.LocalPrincipal, "missing"); !errors.Is(err, entity.ErrNotFound) {
		t.Fatalf("missing run: %v", err)
	}
	if _, _, err := supervision.Activate(context.Background(), "", id); !errors.Is(err, entity.ErrUnauthenticated) {
		t.Fatalf("no principal: %v", err)
	}
}

func TestSuperviseWithoutSupervisorProvider(t *testing.T) {
	agent := &failUntil{fix: "never"}
	runs, supervision, _ := newSupervision(t, map[string]ports.Provider{"p": agent})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "a", Provider: "p", Prompt: "x"}}}
	id, _ := runs.StartWith(def, entity.RunInput{Brief: "b"})
	waitRun(t, runs, id, func(run entity.Run) bool { return run.State == entity.Failed })
	if _, _, err := supervision.Activate(context.Background(), entity.LocalPrincipal, id); !errors.Is(err, entity.ErrProviderUnavailable) {
		t.Fatalf("Activate = %v", err)
	}
}

func TestSuperviseForbiddenPrincipal(t *testing.T) {
	agent := &failUntil{fix: "never"}
	runs := newRetryService(t, map[string]ports.Provider{"p": agent, "claude": &scriptedSupervisor{replies: []string{"{}"}}})
	supervision := NewSupervisionService(runs, newMemorySupervisions(), func(principal string, _ entity.Run) error {
		if principal != "owner" {
			return entity.ErrForbidden
		}
		return nil
	}, nil)
	t.Cleanup(supervision.Close)
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "a", Provider: "p", Prompt: "x"}}}
	id, _ := runs.StartWith(def, entity.RunInput{Brief: "b", Unsupervised: true})
	waitRun(t, runs, id, func(run entity.Run) bool { return run.State == entity.Failed })
	if _, _, err := supervision.Activate(context.Background(), "intruder", id); !errors.Is(err, entity.ErrForbidden) {
		t.Fatalf("Activate = %v", err)
	}
}

func TestSuperviseFailedActivationCanBeRetried(t *testing.T) {
	agent := &failUntil{fix: "FIX-42"}
	block := make(chan struct{})
	busy := providerFunc(func(ctx context.Context, _ string) (string, error) {
		select {
		case <-block:
			return "done", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})
	supervisor := &scriptedSupervisor{replies: []string{retryDecision}}
	runs, supervision, _ := newSupervision(t, map[string]ports.Provider{"p": agent, "busy": busy, "claude": supervisor})
	t.Cleanup(func() {
		select {
		case <-block:
		default:
			close(block)
		}
	})
	failing := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "a", Provider: "p", Prompt: "x"}}}
	id, _ := runs.StartWith(failing, entity.RunInput{Brief: "b", Unsupervised: true})
	waitRun(t, runs, id, func(run entity.Run) bool { return run.State == entity.Failed })
	// Another run keeps the engine busy, so activation cannot start.
	other, err := runs.StartWith(entity.Definition{Version: 1, ID: "o", Steps: []entity.Step{{ID: "b", Provider: "busy", Prompt: "x"}}},
		entity.RunInput{Brief: "b", Unsupervised: true})
	if err != nil {
		t.Fatal(err)
	}
	view, created, err := supervision.Activate(context.Background(), entity.LocalPrincipal, id)
	if err != nil || !created || view.Status != entity.SupervisionFailed || view.ErrorCode != entity.ErrorCodeEngineBusy {
		t.Fatalf("Activate = %+v %v %v", view, created, err)
	}
	if _, err := supervision.Retry(context.Background(), entity.LocalPrincipal, id, view.Revision-1); !errors.Is(err, entity.ErrStaleRevision) {
		t.Fatalf("stale retry = %v", err)
	}
	close(block)
	waitRun(t, runs, other, func(run entity.Run) bool { return run.State == entity.Succeeded })
	retried, err := supervision.Retry(context.Background(), entity.LocalPrincipal, id, view.Revision)
	if err != nil || retried.SessionID != view.SessionID || retried.Revision <= view.Revision {
		t.Fatalf("Retry = %+v %v", retried, err)
	}
	waitRun(t, runs, id, func(run entity.Run) bool { return run.State == entity.Succeeded })
	if _, err := supervision.Retry(context.Background(), entity.LocalPrincipal, id, retried.Revision); !errors.Is(err, entity.ErrRunNotEligible) &&
		!errors.Is(err, entity.ErrStaleRevision) {
		t.Fatalf("retry of a non-failed session = %v", err)
	}
}

func TestSuperviseRecoverSettlesInterruptedActivation(t *testing.T) {
	agent := &failUntil{fix: "never"}
	runs, supervision, repo := newSupervision(t, map[string]ports.Provider{"p": agent, "claude": &scriptedSupervisor{replies: []string{"{}"}}})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "a", Provider: "p", Prompt: "x"}}}
	id, _ := runs.StartWith(def, entity.RunInput{Brief: "b", Unsupervised: true})
	waitRun(t, runs, id, func(run entity.Run) bool { return run.State == entity.Failed })
	// A process stopped after committing the session but before the engine
	// adopted it.
	repo.CreateIfAbsent(context.Background(), entity.Supervision{RunID: id, SessionID: "s", Status: entity.SupervisionStarting})
	if err := supervision.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	stored, _, _ := repo.Get(context.Background(), id)
	if stored.Status != entity.SupervisionFailed || stored.ErrorCode != entity.ErrorCodeInterrupted {
		t.Fatalf("recovered = %+v", stored)
	}
}

func TestSupervisionOfConfiguredRun(t *testing.T) {
	agent := &failUntil{fix: "never"}
	runs, supervision, _ := newSupervision(t, map[string]ports.Provider{"p": agent,
		"claude": &scriptedSupervisor{replies: []string{`{"action":"fail","reason":"no"}`}}})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "a", Provider: "p", Prompt: "x"}}}
	id, _ := runs.StartWith(def, entity.RunInput{Brief: "b", Supervise: true})
	waitRun(t, runs, id, func(run entity.Run) bool { return run.State == entity.Failed })
	view, err := supervision.Status(context.Background(), entity.LocalPrincipal, id)
	if err != nil || view.Eligible || view.Reason != entity.ReasonConfigured || view.SessionID != "" {
		t.Fatalf("view = %+v %v", view, err)
	}
	view, created, err := supervision.Activate(context.Background(), entity.LocalPrincipal, id)
	if err != nil || !created || view.SessionID == "" || view.Status != entity.SupervisionWaitingForUser {
		t.Fatalf("Activate = %+v %v %v", view, created, err)
	}
}

// flakyTransitions fails the next fail transitions, like a database write
// that fails or a request canceled mid-activation.
type flakyTransitions struct {
	*memorySupervisions
	mu   sync.Mutex
	fail int
}

func (f *flakyTransitions) Transition(ctx context.Context, runID string, expected int64, status entity.SupervisionStatus, code string) (entity.Supervision, error) {
	f.mu.Lock()
	if f.fail > 0 {
		f.fail--
		f.mu.Unlock()
		return entity.Supervision{}, errors.New("connection reset")
	}
	f.mu.Unlock()
	return f.memorySupervisions.Transition(ctx, runID, expected, status, code)
}

// An activation whose final write failed does not stay starting: the next
// request settles it without a restart, and Retry can start it again.
func TestSuperviseAbandonedActivationRecoversWithoutRestart(t *testing.T) {
	agent := &failUntil{fix: "never"}
	runs := newRetryService(t, map[string]ports.Provider{"p": agent, "claude": &scriptedSupervisor{replies: []string{"{}"}}})
	repo := &flakyTransitions{memorySupervisions: newMemorySupervisions()}
	supervision := NewSupervisionService(runs, repo, nil, nil)
	t.Cleanup(supervision.Close)
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "a", Provider: "p", Prompt: "x"}}}
	id, _ := runs.StartWith(def, entity.RunInput{Brief: "b", Unsupervised: true})
	waitRun(t, runs, id, func(run entity.Run) bool { return run.State == entity.Failed })

	// The engine adopts the supervisor, but recording that fails.
	repo.mu.Lock()
	repo.fail = 1
	repo.mu.Unlock()
	if _, _, err := supervision.Activate(context.Background(), entity.LocalPrincipal, id); err == nil {
		t.Fatal("Activate succeeded although its writes failed")
	}
	stored, _, _ := repo.Get(context.Background(), id)
	if stored.Status != entity.SupervisionStarting {
		t.Fatalf("stored = %+v, want it left starting by the failed writes", stored)
	}
	// The next request settles it: the supervisor did turn on for the run,
	// so the session follows the run instead of staying starting.
	view, err := supervision.Status(context.Background(), entity.LocalPrincipal, id)
	if err != nil || view.Status == entity.SupervisionStarting {
		t.Fatalf("Status = %+v %v", view, err)
	}
}

// A session left starting before the engine adopted it fails with
// INTERRUPTED on the next request, and Retry then starts it.
func TestSuperviseInterruptedActivationCanBeRetried(t *testing.T) {
	agent := &failUntil{fix: "never"}
	runs, supervision, repo := newSupervision(t, map[string]ports.Provider{"p": agent, "claude": &scriptedSupervisor{replies: []string{"{}"}}})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "a", Provider: "p", Prompt: "x"}}}
	id, _ := runs.StartWith(def, entity.RunInput{Brief: "b", Unsupervised: true})
	waitRun(t, runs, id, func(run entity.Run) bool { return run.State == entity.Failed })
	created, _, _ := repo.CreateIfAbsent(context.Background(), entity.Supervision{RunID: id, SessionID: "s1", Status: entity.SupervisionStarting})

	// Started by another process a moment ago: it may still be working.
	view, created2, err := supervision.Activate(context.Background(), entity.LocalPrincipal, id)
	if err != nil || created2 || view.Status != entity.SupervisionStarting {
		t.Fatalf("fresh foreign activation = %+v %v %v", view, created2, err)
	}
	// After the grace period it counts as abandoned.
	supervision.now = func() time.Time { return created.UpdatedAt.Add(startingGrace + time.Second) }
	view, err = supervision.Status(context.Background(), entity.LocalPrincipal, id)
	if err != nil || view.Status != entity.SupervisionFailed || view.ErrorCode != entity.ErrorCodeInterrupted {
		t.Fatalf("abandoned = %+v %v", view, err)
	}
	retried, err := supervision.Retry(context.Background(), entity.LocalPrincipal, id, view.Revision)
	if err != nil || retried.SessionID != "s1" || retried.Status == entity.SupervisionFailed || retried.Status == entity.SupervisionStarting {
		t.Fatalf("Retry = %+v %v", retried, err)
	}
}

func TestSupervisionLocksAreReleased(t *testing.T) {
	_, supervision, _ := newSupervision(t, map[string]ports.Provider{"claude": &scriptedSupervisor{}})
	for _, id := range []string{"a", "b", "c"} {
		supervision.lock(id)()
	}
	supervision.mu.Lock()
	defer supervision.mu.Unlock()
	if len(supervision.locks) != 0 {
		t.Fatalf("locks = %d, want 0", len(supervision.locks))
	}
}

func TestSupervisionDefaultPolicyNeedsAuthenticatedPrincipal(t *testing.T) {
	agent := &failUntil{fix: "never"}
	runs, supervision, _ := newSupervision(t, map[string]ports.Provider{"p": agent, "claude": &scriptedSupervisor{replies: []string{"{}"}}})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "a", Provider: "p", Prompt: "x"}}}
	id, _ := runs.StartWith(def, entity.RunInput{Brief: "b", Unsupervised: true})
	waitRun(t, runs, id, func(run entity.Run) bool { return run.State == entity.Failed })

	if _, _, err := supervision.Activate(context.Background(), "", id); !errors.Is(err, entity.ErrUnauthenticated) {
		t.Fatalf("anonymous Activate = %v", err)
	}
	if _, err := supervision.Retry(context.Background(), "", id, 1); !errors.Is(err, entity.ErrUnauthenticated) {
		t.Fatalf("anonymous Retry = %v", err)
	}
	if _, _, err := supervision.Activate(context.Background(), "mallory", id); !errors.Is(err, entity.ErrForbidden) {
		t.Fatalf("unknown principal Activate = %v", err)
	}
	// Anyone who sees the run sees its status, without managing it.
	view, err := supervision.Status(context.Background(), "", id)
	if err != nil || view.Status != entity.SupervisionInactive || !view.Eligible {
		t.Fatalf("anonymous Status = %+v %v", view, err)
	}
	for _, principal := range []string{entity.LocalPrincipal, "token:0123abcd"} {
		if err := AuthenticatedRunManagers(principal, entity.Run{}); err != nil {
			t.Fatalf("%s refused: %v", principal, err)
		}
	}
}
