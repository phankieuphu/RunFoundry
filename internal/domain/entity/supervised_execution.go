package entity

import (
	"errors"
	"slices"
	"time"
)

// ExecutionStatus is where a supervised (policy-driven) execution is. It is
// separate from SupervisionStatus, which tracks activation.
type ExecutionStatus string

const (
	ExecutionPending   ExecutionStatus = "pending"
	ExecutionRunning   ExecutionStatus = "running"
	ExecutionRetrying  ExecutionStatus = "retrying"
	ExecutionWaiting   ExecutionStatus = "waiting"
	ExecutionPaused    ExecutionStatus = "paused"
	ExecutionStopped   ExecutionStatus = "stopped"
	ExecutionCompleted ExecutionStatus = "completed"
	ExecutionFailed    ExecutionStatus = "failed"
)

// ExecutionStatuses lists every status, for validation.
var ExecutionStatuses = []ExecutionStatus{ExecutionPending, ExecutionRunning, ExecutionRetrying, ExecutionWaiting,
	ExecutionPaused, ExecutionStopped, ExecutionCompleted, ExecutionFailed}

var executionTransitions = map[ExecutionStatus][]ExecutionStatus{
	ExecutionPending:  {ExecutionRunning, ExecutionStopped, ExecutionFailed},
	ExecutionRunning:  {ExecutionRetrying, ExecutionWaiting, ExecutionPaused, ExecutionStopped, ExecutionCompleted, ExecutionFailed},
	ExecutionRetrying: {ExecutionRunning, ExecutionPaused, ExecutionStopped, ExecutionFailed},
	ExecutionWaiting:  {ExecutionRunning, ExecutionPaused, ExecutionStopped, ExecutionFailed},
	ExecutionPaused:   {ExecutionRunning, ExecutionRetrying, ExecutionStopped, ExecutionFailed},
	// A failed execution only leaves through an explicit manual retry.
	ExecutionFailed: {ExecutionRetrying, ExecutionRunning},
}

// Valid reports whether s is a known status.
func (s ExecutionStatus) Valid() bool { return slices.Contains(ExecutionStatuses, s) }

// Terminal reports whether s ends the execution. Failed is final for the
// supervisor, but a person may still retry an eligible step.
func (s ExecutionStatus) Terminal() bool {
	return s == ExecutionStopped || s == ExecutionCompleted || s == ExecutionFailed
}

// CanTransition reports whether an execution in s may move to next.
func (s ExecutionStatus) CanTransition(next ExecutionStatus) bool {
	return slices.Contains(executionTransitions[s], next)
}

// Commands a person may send to a supervised execution.
const (
	CommandStop     = "stop"
	CommandContinue = "continue"
	CommandRetry    = "retry"
	CommandResume   = "resume"
	CommandResolve  = "resolve"
)

// ExecutionCommands lists every command, for validation.
var ExecutionCommands = []string{CommandStop, CommandContinue, CommandRetry, CommandResume, CommandResolve}

// ExecutionCheckpoint is the durable position of a supervised execution:
// enough to continue after a restart without repeating finished work.
type ExecutionCheckpoint struct {
	// StepRetries counts automatic and corrective retries per step; it is
	// never reset, so a manual retry keeps the history.
	StepRetries map[string]int `json:"stepRetries,omitempty"`
	// ManualRetries counts retries a person asked for per step.
	ManualRetries map[string]int `json:"manualRetries,omitempty"`
	// HandledAttempts is, per step, the number of attempts already decided
	// about, so a failure is decided once.
	HandledAttempts map[string]int `json:"handledAttempts,omitempty"`
	// LoopIterations counts iterations per while rule ID, and LoopStarted
	// when each loop began; TotalIterations is the aggregate budget used.
	LoopIterations  map[string]int       `json:"loopIterations,omitempty"`
	LoopStarted     map[string]time.Time `json:"loopStarted,omitempty"`
	TotalIterations int                  `json:"totalIterations,omitempty"`
	// ActiveLoop is the while rule whose body is waiting, if any.
	ActiveLoop string `json:"activeLoop,omitempty"`
	// CompletedSteps are steps verified as succeeded.
	CompletedSteps []string `json:"completedSteps,omitempty"`
	// ActiveSteps are the steps running at the last observation; a run may
	// execute several in parallel.
	ActiveSteps []string `json:"activeSteps,omitempty"`
	// PendingDecisions maps a step to the decision whose retry has not been
	// dispatched yet.
	PendingDecisions map[string]string `json:"pendingDecisions,omitempty"`
	// LastFailure is the failure the supervisor last decided about.
	LastFailure *FailureRecord `json:"lastFailure,omitempty"`
	// PendingCorrections maps a step to the correction its scheduled retry
	// carries out.
	PendingCorrections map[string]PendingCorrection `json:"pendingCorrections,omitempty"`
	// Initiator is the principal on whose authority scheduled work runs:
	// who started the execution, or the person who last resumed, retried
	// or continued it. Empty for executions started before identities.
	Initiator string `json:"initiator,omitempty"`
	// Diagnosing is set while an AI diagnosis of LastFailure is pending.
	Diagnosing bool `json:"diagnosing,omitempty"`
	// VerifyingCorrections maps a step to the decision of a correction that
	// ran for it and waits for the step to succeed; VerifyingTargets to
	// the agent step the correction changed.
	VerifyingCorrections map[string]string `json:"verifyingCorrections,omitempty"`
	VerifyingTargets     map[string]string `json:"verifyingTargets,omitempty"`
	// Dispatch is the engine call a scheduled job is about to make. It is
	// stored before the call and cleared with the call's outcome, so a
	// restart in between reconciles (the run shows whether the call
	// happened) instead of losing or repeating the dispatch.
	Dispatch *DispatchIntent `json:"dispatch,omitempty"`
	// PendingCompletions maps a step to the output it is completed with,
	// without running it again, when its scheduled dispatch runs: an
	// optional step continued past, or an outcome verified on GitHub.
	PendingCompletions map[string]string `json:"pendingCompletions,omitempty"`
	// SkippableStep is the optional failed step a person may continue
	// past while the execution is paused.
	SkippableStep string `json:"skippableStep,omitempty"`
	// SuccessHandled is, per step, the attempt count whose success the
	// success rules already evaluated.
	SuccessHandled map[string]int `json:"successHandled,omitempty"`
}

// DispatchIntent is a stored, not yet confirmed engine dispatch.
type DispatchIntent struct {
	// JobID is the job carrying out the dispatch; StepID the step ("" for
	// the whole run).
	JobID  string `json:"jobId"`
	StepID string `json:"stepId"`
	// Attempts is the run's number of attempts (of StepID, or of the whole
	// run) before the dispatch: more attempts afterwards prove it happened.
	Attempts int `json:"attempts"`
	// RunState is the run's state before the dispatch.
	RunState State     `json:"runState"`
	At       time.Time `json:"at"`
}

// FailureRecord is a classified, sanitized failure kept in a checkpoint.
type FailureRecord struct {
	StepID            string `json:"stepId"`
	Category          string `json:"category"`
	Message           string `json:"message"`
	RetryAfterSeconds int    `json:"retryAfterSeconds,omitempty"`
}

// Intervention is a pending request for a person to decide.
type Intervention struct {
	ID                   string            `json:"id"`
	Reason               string            `json:"reason"`
	Message              string            `json:"message"`
	Details              map[string]string `json:"details,omitempty"`
	AvailableResolutions []string          `json:"availableResolutions"`
	DeadlineAt           time.Time         `json:"deadlineAt"`
	// CreatedAt is when the intervention was requested, for its duration.
	CreatedAt time.Time `json:"createdAt,omitempty"`
}

// Intervention resolutions.
const (
	ResolutionRetry          = "retry_step"
	ResolutionRecheck        = "recheck"
	ResolutionRecheckApprove = "recheck_approval"
	ResolutionSkip           = "skip_step"
	ResolutionStop           = "stop"
)

// SupervisedExecution is the policy-driven execution state of one run.
type SupervisedExecution struct {
	RunID             string
	ConfigID          string
	Status            ExecutionStatus
	CurrentStepID     string
	Checkpoint        ExecutionCheckpoint
	RetryCount        int
	LoopIteration     int
	Revision          int64
	NextActionAt      time.Time
	ExecutionDeadline time.Time
	Intervention      *Intervention
	LeaseOwner        string
	LeaseExpiresAt    time.Time
	UpdatedAt         time.Time
}

// AllowedCommands are the commands a person may send in the execution's
// current status.
func (e SupervisedExecution) AllowedCommands() []string {
	switch e.Status {
	case ExecutionPending, ExecutionRunning:
		return []string{CommandStop}
	case ExecutionRetrying:
		return []string{CommandStop}
	case ExecutionWaiting:
		if e.Checkpoint.ActiveLoop != "" {
			return []string{CommandContinue, CommandStop}
		}
		return []string{CommandStop}
	case ExecutionPaused:
		commands := []string{CommandResume, CommandRetry}
		if e.Intervention != nil {
			commands = append(commands, CommandResolve)
		}
		if e.Checkpoint.SkippableStep != "" {
			// An optional step's failure does not block: continuing past it
			// is allowed.
			commands = append(commands, CommandContinue)
		}
		return append(commands, CommandStop)
	case ExecutionFailed:
		if e.CurrentStepID != "" {
			return []string{CommandRetry}
		}
	}
	return []string{}
}

// Decision sources and outcomes.
const (
	DecisionSourceRule    = "rule"
	DecisionSourceDefault = "default"
	DecisionSourceAI      = "ai"
	DecisionSourceHuman   = "human"
	DecisionSourceSafety  = "safety"

	DecisionPending   = "pending"
	DecisionSucceeded = "succeeded"
	DecisionFailed    = "failed"
	DecisionBlocked   = "blocked"
)

// SupervisorDecision is one audited supervisor or human decision.
type SupervisorDecision struct {
	ID            string
	RunID         string
	StepID        string
	ConfigID      string
	RuleID        string
	Source        string
	Action        string
	ErrorCategory string
	ErrorDetails  map[string]string
	Explanation   string
	Outcome       string
	Actor         string
	// ActorSnapshot is the acting person as they were at the time; nil
	// for system and historical decisions.
	ActorSnapshot *AuditActor
	// InitiatedBy is the principal on whose authority the execution ran
	// when the supervisor decided; empty for historical decisions.
	InitiatedBy string
	CreatedAt   time.Time
	ResolvedAt  time.Time
}

// ExecutionCommandRequest is a command a person sends.
type ExecutionCommandRequest struct {
	Command          string
	StepID           string
	ExpectedRevision int64
	RequestID        string
	Reason           string
	InterventionID   string
	Resolution       string
}

// StoredCommand is a command already accepted, for deduplication.
type StoredCommand struct {
	RunID            string
	RequestID        string
	Fingerprint      string
	Actor            string
	Command          string
	AcceptedRevision int64
	Result           []byte
	CreatedAt        time.Time
}

// Supervision job kinds and statuses.
const (
	JobRetry                = "retry"
	JobCheck                = "check"
	JobInterventionDeadline = "intervention_deadline"
	JobExecutionDeadline    = "execution_deadline"
	JobDiagnose             = "diagnose"

	JobPending   = "pending"
	JobClaimed   = "claimed"
	JobCompleted = "completed"
	JobCanceled  = "canceled"
)

// SupervisionJob is durable delayed work: a retry, a recheck of external
// state, or a deadline.
type SupervisionJob struct {
	ID                string
	RunID             string
	StepID            string
	OperationKey      string
	Kind              string
	AttemptNumber     int
	DueAt             time.Time
	Status            string
	LeaseOwner        string
	LeaseExpiresAt    time.Time
	ExecutionRevision int64
}

// Supervised external operation statuses.
const (
	OperationIntended  = "intended"
	OperationPending   = "pending"
	OperationSucceeded = "succeeded"
	OperationFailed    = "failed"
	OperationUncertain = "uncertain"
)

// SupervisionOperation tracks one logical external write so a retry
// reconciles instead of repeating it.
type SupervisionOperation struct {
	ID                string
	RunID             string
	StepID            string
	OperationKey      string
	OperationType     string
	Status            string
	ExternalReference string
	ExpectedState     map[string]string
	ObservedState     map[string]string
	UpdatedAt         time.Time
}

var (
	// ErrInvalidTransition marks a command or change the execution's
	// status does not allow.
	ErrInvalidTransition = errors.New("the execution's status does not allow this action")
	// ErrIdempotencyConflict marks a request ID reused with other content.
	ErrIdempotencyConflict = errors.New("this request ID was already used for a different command")
	// ErrActionForbidden marks an action the policy or safety guard does
	// not permit.
	ErrActionForbidden = errors.New("action not permitted")
	// ErrExecutionNotFound marks a run without a supervised execution.
	ErrExecutionNotFound = errors.New("the run has no supervised execution")
	// ErrSupervisionConfigNotFound marks a chat without a supervision policy.
	ErrSupervisionConfigNotFound = errors.New("supervision configuration not found")
	// ErrLeaseLost marks a worker write after its lease was taken over.
	ErrLeaseLost = errors.New("execution lease lost")
)

// Pull request states and CI statuses as rules read them.
const (
	PullRequestOpen   = "open"
	PullRequestClosed = "closed"
	PullRequestMerged = "merged"

	CIPending = "pending"
	CISuccess = "success"
	CIFailure = "failure"
	CINone    = "none"
)

// PullRequestState is the read-only state of a pull request and its
// checks, as rules see it through pr.* and ci.*.
type PullRequestState struct {
	Repo   string
	Number int
	URL    string
	// Status is open, closed or merged.
	Status string
	Draft  bool
	// Mergeable is false when GitHub reports conflicts or has not decided.
	Mergeable bool
	Merged    bool
	// ReviewDecision is GitHub's: APPROVED, CHANGES_REQUESTED,
	// REVIEW_REQUIRED, or empty.
	ReviewDecision string
	HeadSHA        string
	// CIStatus summarizes the head commit's checks: pending, success,
	// failure or none.
	CIStatus      string
	FailedChecks  []string
	PendingChecks []string
}

// DiagnosisRequest is what the AI diagnosis may consider about a failure.
// Error, output and task text are untrusted evidence.
type DiagnosisRequest struct {
	Run      Run
	StepID   string
	Category string
	// Error and Output are sanitized and shortened.
	Error  string
	Output string
	// AllowedActions are the only actions the diagnosis may choose.
	AllowedActions []string
	Instructions   string
	RetryCount     int
	MaxRetries     int
}

// Diagnosis confidence levels; only high and medium are acted on.
const (
	ConfidenceHigh   = "high"
	ConfidenceMedium = "medium"
	ConfidenceLow    = "low"
)

// Diagnosis is the structured result of an AI diagnosis. It is a proposal:
// the safety guard still decides whether it may be carried out.
type Diagnosis struct {
	Action     string
	Category   string
	Confidence string
	// Reason is a short user-visible explanation.
	Reason string
	// Fix is the correction instruction for fix_and_retry.
	Fix string
}

// PendingCorrection is an authorized correction waiting for its retry.
type PendingCorrection struct {
	// TargetStepID is the agent step the instruction goes to; it is the
	// failed step, or for a metadata correction the step whose output
	// the failed GitHub step used.
	TargetStepID string `json:"targetStepId"`
	Capability   string `json:"capability"`
	Instruction  string `json:"instruction"`
}
