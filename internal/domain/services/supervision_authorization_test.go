package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

func asRole(id string, role entity.UserRole) context.Context {
	return entity.WithPrincipal(context.Background(), entity.Principal{ID: id, Kind: entity.PrincipalUser, Role: role,
		DisplayName: strings.ToUpper(id), Permissions: role.Permissions()})
}

func TestCommandsCheckTheCallersPermissionAgainstCurrentState(t *testing.T) {
	builder := &failing{failures: 100, message: "odd failure"}
	_, executions, _, id := startSupervised(t, map[string]ports.Provider{
		"planner": providerFunc(func(context.Context, string) (string, error) { return "p", nil }), "builder": builder,
	}, testPolicy(nil))
	execution := waitExecution(t, executions, id, status(entity.ExecutionPaused))
	stop := entity.ExecutionCommandRequest{Command: entity.CommandStop, ExpectedRevision: execution.Revision, RequestID: "r1"}
	// The principal ID is the legacy one so the run authorizer accepts it;
	// the typed principal in the context carries the role.
	if _, err := executions.Command(asRole(entity.LocalPrincipal, entity.RoleViewer), entity.LocalPrincipal, id, stop); !errors.Is(err, entity.ErrPermissionDenied) {
		t.Fatalf("viewer stop: %v", err)
	}
	if current, _ := executions.Execution(context.Background(), id); current.Revision != execution.Revision {
		t.Fatal("a refused command changed the execution")
	}
	result, err := executions.Command(asRole(entity.LocalPrincipal, entity.RoleOperator), entity.LocalPrincipal, id, stop)
	if err != nil || result.Execution.Status != entity.ExecutionStopped {
		t.Fatalf("operator stop: %+v %v", result.Execution.Status, err)
	}
	// The human decision carries the actor as they were.
	var found bool
	for _, d := range allDecisions(t, executions, id) {
		if d.Source == entity.DecisionSourceHuman && d.ActorSnapshot != nil && d.ActorSnapshot.Role == entity.RoleOperator {
			found = true
		}
	}
	if !found {
		t.Fatal("no attributed human decision")
	}
}

func TestCommandReplayIsBoundToItsActor(t *testing.T) {
	builder := &failing{failures: 100, message: "odd failure"}
	_, executions, _, id := startSupervised(t, map[string]ports.Provider{
		"planner": providerFunc(func(context.Context, string) (string, error) { return "p", nil }), "builder": builder,
	}, testPolicy(nil))
	execution := waitExecution(t, executions, id, status(entity.ExecutionPaused))
	stop := entity.ExecutionCommandRequest{Command: entity.CommandStop, ExpectedRevision: execution.Revision, RequestID: "shared-id"}
	first, err := executions.Command(context.Background(), entity.LocalPrincipal, id, stop)
	if err != nil {
		t.Fatal(err)
	}
	// The same actor gets the stored result again.
	again, err := executions.Command(context.Background(), entity.LocalPrincipal, id, stop)
	if err != nil || again.Execution.Revision != first.Execution.Revision {
		t.Fatalf("replay: %+v %v", again, err)
	}
	// Another actor reusing the request ID never sees it.
	if _, err := executions.Command(context.Background(), "token:other", id, stop); !errors.Is(err, entity.ErrIdempotencyConflict) {
		t.Fatalf("cross-actor replay: %v", err)
	}
}

// startReauthorized is startSupervised with an initiator check.
func startReauthorized(t *testing.T, providers map[string]ports.Provider, policy entity.StoredSupervisionConfig, initiator string,
	reauthorize func(context.Context, string, entity.Permission) error) (*SupervisedExecutionService, string) {
	t.Helper()
	runs := newRetryService(t, providers)
	repo := newMemoryExecutions()
	executions := NewSupervisedExecutionService(runs, repo, SupervisedExecutionOptions{
		PollInterval: 2 * time.Millisecond, LeaseTTL: 50 * time.Millisecond, BusyDelay: 5 * time.Millisecond,
		Jitter: func() float64 { return 0.5 }, Reauthorize: reauthorize,
		Authorize: func(string, entity.Run) error { return nil },
	})
	if err := executions.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(executions.Close)
	id, err := runs.StartWith(twoSteps(), entity.RunInput{Brief: "x", Unsupervised: true, Hold: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := executions.Attach(context.Background(), initiator, id, policy); err != nil {
		t.Fatal(err)
	}
	if err := runs.Resume(id); err != nil {
		t.Fatal(err)
	}
	return executions, id
}

func TestScheduledRetryPausesWhenTheInitiatorLostAuthority(t *testing.T) {
	builder := &failing{failures: 100, message: "i/o timeout"}
	var checked atomic.Value
	revoked := func(_ context.Context, initiator string, permission entity.Permission) error {
		checked.Store(initiator + " " + string(permission))
		return fmt.Errorf("%w: Alex's viewer role no longer grants %s", entity.ErrPermissionDenied, permission)
	}
	executions, id := startReauthorized(t, map[string]ports.Provider{
		"planner": providerFunc(func(context.Context, string) (string, error) { return "p", nil }), "builder": builder,
	}, testPolicy(nil), "user:alex", revoked)
	execution := waitExecution(t, executions, id, func(e entity.SupervisedExecution) bool {
		return e.Status == entity.ExecutionPaused && e.Intervention != nil
	})
	if execution.Intervention.Reason != entity.CategoryAuthorizationRevoked {
		t.Fatalf("intervention = %+v", execution.Intervention)
	}
	if got := checked.Load(); got != "user:alex supervision.retry" {
		t.Fatalf("checked %v", got)
	}
	if calls := builder.calls.Load(); calls != 1 {
		t.Fatalf("the retry was dispatched %d times after the authority was gone", calls-1)
	}
	// An operator may stop but not take responsibility; a supervisor may.
	retry := entity.ExecutionCommandRequest{Command: entity.CommandRetry, StepID: "build", ExpectedRevision: execution.Revision, RequestID: "take-over"}
	if _, err := executions.Command(asRole("user:op", entity.RoleOperator), "user:op", id, retry); !errors.Is(err, entity.ErrPermissionDenied) {
		t.Fatalf("operator taking over: %v", err)
	}
	result, err := executions.Command(asRole("user:sam", entity.RoleSupervisor), "user:sam", id, retry)
	if err != nil {
		t.Fatalf("supervisor taking over: %v", err)
	}
	if result.Execution.Checkpoint.Initiator != "user:sam" {
		t.Fatalf("initiator after take-over = %q", result.Execution.Checkpoint.Initiator)
	}
}

func TestScheduledRetryWaitsWhenAuthorityCannotBeChecked(t *testing.T) {
	builder := &failing{failures: 1, message: "i/o timeout"}
	var outage atomic.Bool
	outage.Store(true)
	check := func(context.Context, string, entity.Permission) error {
		if outage.Load() {
			return entity.ErrAuthUnavailable
		}
		return nil
	}
	executions, id := startReauthorized(t, map[string]ports.Provider{
		"planner": providerFunc(func(context.Context, string) (string, error) { return "p", nil }), "builder": builder,
	}, testPolicy(nil), "user:alex", check)
	waitExecution(t, executions, id, status(entity.ExecutionRetrying))
	time.Sleep(100 * time.Millisecond)
	if calls := builder.calls.Load(); calls != 1 {
		t.Fatalf("dispatched %d retries while authority was unknown", calls-1)
	}
	if e, _ := executions.Execution(context.Background(), id); e.Status != entity.ExecutionRetrying {
		t.Fatalf("an outage must not pause or fail the execution: %s", e.Status)
	}
	outage.Store(false)
	waitExecution(t, executions, id, status(entity.ExecutionCompleted))
}
