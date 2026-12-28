package ports

import (
	"context"
	"encoding/json"
	"time"

	"runfoundry/internal/domain/entity"
)

// ExecutionChange is one atomic change of a supervised execution: the new
// state, guarded by the revision it was based on, with the decisions,
// jobs and command that go with it.
type ExecutionChange struct {
	// Execution is the new state; its Revision is ignored (the store
	// increments it).
	Execution        entity.SupervisedExecution
	ExpectedRevision int64
	Decisions        []entity.SupervisorDecision
	// ResolveDecisions sets the outcome of earlier decisions by ID.
	ResolveDecisions map[string]string
	// CancelPendingJobs cancels the run's pending and claimed jobs before
	// Jobs are added; the execution deadline only when the new status is
	// terminal.
	CancelPendingJobs bool
	Jobs              []entity.SupervisionJob
	Operations        []entity.SupervisionOperation
	// Command, when set, is recorded with the new revision; a request ID
	// already used fails the whole change with entity.ErrIdempotencyConflict.
	Command *entity.StoredCommand
}

// DecisionCursor is a position in a run's decision history, which is
// ordered newest first by creation time and ID.
type DecisionCursor struct {
	CreatedAt time.Time
	ID        string
}

// SupervisedExecutionRepository persists supervision policies, execution
// checkpoints, scheduled work and the decision audit trail.
type SupervisedExecutionRepository interface {
	// SaveChatConfig stores the next revision of a chat's policy.
	// expectedRevision is the chat's current revision (0: none yet); a
	// mismatch returns entity.ErrStaleRevision.
	SaveChatConfig(ctx context.Context, chatID string, config entity.SupervisionConfig, createdBy string, expectedRevision int64) (entity.StoredSupervisionConfig, error)
	// CreateChatWithConfig stores a new chat and the first revision of its
	// policy in one transaction: either both exist afterwards or neither.
	CreateChatWithConfig(ctx context.Context, chat entity.Chat, config entity.SupervisionConfig, createdBy string) (entity.StoredSupervisionConfig, error)
	// ChatConfig returns a chat policy revision; revision 0 is the newest.
	ChatConfig(ctx context.Context, chatID string, revision int64) (entity.StoredSupervisionConfig, bool, error)
	// RunConfig returns the snapshot a run executes with.
	RunConfig(ctx context.Context, runID string) (entity.StoredSupervisionConfig, bool, error)
	// StartExecution stores the run's snapshot and its initial execution
	// state together. When the run already has an execution it returns that
	// one with created false.
	StartExecution(ctx context.Context, snapshot entity.StoredSupervisionConfig, sourceChatID string, sourceRevision int64,
		execution entity.SupervisedExecution, jobs []entity.SupervisionJob) (entity.SupervisedExecution, bool, error)
	GetExecution(ctx context.Context, runID string) (entity.SupervisedExecution, bool, error)
	// Apply commits change atomically, or returns entity.ErrStaleRevision.
	Apply(ctx context.Context, change ExecutionChange) (entity.SupervisedExecution, error)
	// ClaimExecutions takes over the leases of executions that are not
	// finished and whose lease expired (or is owner's), and returns them.
	ClaimExecutions(ctx context.Context, owner string, now time.Time, ttl time.Duration) ([]entity.SupervisedExecution, error)
	// ClaimDueJobs claims pending jobs due by now, and claimed jobs whose
	// lease expired, without waiting for rows other workers hold.
	ClaimDueJobs(ctx context.Context, owner string, now time.Time, ttl time.Duration, limit int) ([]entity.SupervisionJob, error)
	// FinishJob marks a job owner claimed completed or canceled.
	FinishJob(ctx context.Context, id, owner, status string) error
	// Decisions returns at most limit decisions of a run after cursor (nil:
	// from the newest).
	Decisions(ctx context.Context, runID string, limit int, after *DecisionCursor) ([]entity.SupervisorDecision, error)
	// Command returns an accepted command by request ID.
	Command(ctx context.Context, runID, requestID string) (entity.StoredCommand, bool, error)
	// Operation returns a tracked external operation by key.
	Operation(ctx context.Context, runID, key string) (entity.SupervisionOperation, bool, error)
	// PendingJobs counts jobs that are pending or claimed.
	PendingJobs(ctx context.Context) (int, error)
}

// SupervisionValidation is the result of validating a policy draft.
type SupervisionValidation struct {
	Valid    bool
	Errors   []entity.PolicyIssue
	Warnings []entity.PolicyIssue
	// Config is the draft with defaults applied.
	Config entity.SupervisionConfig
}

// SupervisionCommandResult is the answer to an execution command.
type SupervisionCommandResult struct {
	Accepted  bool
	RequestID string
	Execution entity.SupervisedExecution
}

// SupervisedExecutionService runs the supervise mode: chat policies,
// immutable run snapshots and the policy-driven execution of runs.
type SupervisedExecutionService interface {
	// Validate checks a policy draft (partial drafts get the defaults),
	// against workflowID's steps when it is not empty.
	Validate(ctx context.Context, workflowID string, draft json.RawMessage) (SupervisionValidation, error)
	// PrepareChatConfig validates a policy for a new chat and returns it
	// normalized, without storing it. An enabled policy needs a principal.
	PrepareChatConfig(ctx context.Context, principal string, draft json.RawMessage) (entity.SupervisionConfig, error)
	// SaveChatConfig stores the next revision of a chat's policy.
	SaveChatConfig(ctx context.Context, principal, chatID string, config entity.SupervisionConfig, expectedRevision int64) (entity.StoredSupervisionConfig, error)
	// CreateChatConfig stores a new chat together with its first policy
	// revision, atomically.
	CreateChatConfig(ctx context.Context, principal string, chat entity.Chat, config entity.SupervisionConfig) (entity.StoredSupervisionConfig, error)
	// ChatConfig returns the chat's newest policy, or
	// entity.ErrSupervisionConfigNotFound.
	ChatConfig(ctx context.Context, chatID string) (entity.StoredSupervisionConfig, error)
	// ResolveRunConfig returns the chat policy revision a new run of def
	// would execute with, after checking it against def's steps.
	ResolveRunConfig(ctx context.Context, principal, chatID string, revision int64, def entity.Definition) (entity.StoredSupervisionConfig, error)
	// Attach starts the supervised execution of an existing run with
	// config, snapshotting it. created is false when the run already had one.
	Attach(ctx context.Context, principal, runID string, config entity.StoredSupervisionConfig) (entity.SupervisedExecution, bool, error)
	// Execution returns the run's supervised execution, or
	// entity.ErrExecutionNotFound.
	Execution(ctx context.Context, runID string) (entity.SupervisedExecution, error)
	// Decisions returns a page of the run's decision history and the
	// cursor of the next page ("" at the end).
	Decisions(ctx context.Context, runID string, limit int, cursor string) ([]entity.SupervisorDecision, string, error)
	// Command applies a person's command.
	Command(ctx context.Context, principal, runID string, request entity.ExecutionCommandRequest) (SupervisionCommandResult, error)
	// GuardRunControl lets the legacy run endpoints (cancel, retry,
	// continue, resume, pause) act on a run with an active supervised
	// execution only through the same authorization and state checks.
	// handled reports that the action was carried out as a command.
	GuardRunControl(ctx context.Context, principal, runID, action string) (handled bool, err error)
}

// PullRequestStatus reads a pull request's state and its checks. It is
// read-only: nothing behind it merges, approves or changes anything.
type PullRequestStatus interface {
	// PullRequestState returns the state of pull request number in repo.
	PullRequestState(ctx context.Context, repo string, number int) (entity.PullRequestState, error)
}

// FailureDiagnoser asks an AI to diagnose a failure the deterministic
// rules could not resolve. The result is only a proposal, constrained to
// request.AllowedActions; an error means the diagnosis is inconclusive.
type FailureDiagnoser interface {
	Diagnose(ctx context.Context, request entity.DiagnosisRequest) (entity.Diagnosis, error)
}

// SupervisionMetrics records supervise-mode telemetry. Implementations
// must be safe for concurrent use and must not block.
type SupervisionMetrics interface {
	// Decision counts a decision; evaluation is how long choosing it took,
	// and mode is "deterministic" or "ai".
	Decision(source, action, outcome, mode string, evaluation time.Duration)
	RetryScheduled(kind string)
	RetryExhausted()
	InterventionRequested(reason string)
	InterventionResolved(reason string, waited time.Duration)
	Recovered(status string)
	DuplicateOperationPrevented(operation string)
	SafetyBlocked(action string)
	JobsPending(count int)
	EventDelivered(event string, latency time.Duration)
}

// NopSupervisionMetrics records nothing.
type NopSupervisionMetrics struct{}

func (NopSupervisionMetrics) Decision(string, string, string, string, time.Duration) {}
func (NopSupervisionMetrics) RetryScheduled(string)                                  {}
func (NopSupervisionMetrics) RetryExhausted()                                        {}
func (NopSupervisionMetrics) InterventionRequested(string)                           {}
func (NopSupervisionMetrics) InterventionResolved(string, time.Duration)             {}
func (NopSupervisionMetrics) Recovered(string)                                       {}
func (NopSupervisionMetrics) DuplicateOperationPrevented(string)                     {}
func (NopSupervisionMetrics) SafetyBlocked(string)                                   {}
func (NopSupervisionMetrics) JobsPending(int)                                        {}
func (NopSupervisionMetrics) EventDelivered(string, time.Duration)                   {}
