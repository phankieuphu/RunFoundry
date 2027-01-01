package ports

import (
	"context"

	"runfoundry/internal/domain/entity"
)

// RunService executes workflow definitions, allowing multiple runs at the
// same time. Within each run, steps whose prerequisites have succeeded run
// concurrently.
type RunService interface {
	// Validate checks def, including the workflows its Run workflow steps
	// run, as saved in the catalog.
	Validate(def entity.Definition) error
	// ValidateWith is Validate with lookup in place of the catalog; def itself
	// is found under its own ID.
	ValidateWith(def entity.Definition, lookup entity.WorkflowLookup) error
	// Expand returns def with each Run workflow step replaced by the steps of
	// the workflow it runs, followed by a step that combines their results:
	// the definition a run of def executes.
	Expand(def entity.Definition) (entity.Definition, error)
	// Start runs def with brief. workspace is an optional local folder that
	// every step runs in; it must be an existing, readable directory.
	Start(def entity.Definition, brief, workspace string) (string, error)
	// StartWith is Start with every run input, including the GitHub
	// repository and pull request numbers that GitHub steps read.
	StartWith(def entity.Definition, input entity.RunInput) (string, error)
	// Retry runs every unfinished step again from scratch, reusing the
	// outputs of steps that already succeeded.
	Retry(id string) error
	// Continue asks the provider to finish a stopped step's partial output
	// instead of starting over; other unfinished steps start over. step names
	// the step to continue; empty continues every step that has partial
	// output. It returns entity.ErrState when there is nothing to continue.
	Continue(id, step string) error
	// RetryStep runs one step of a failed or interrupted run again from
	// scratch, then every step after it that needs it, even steps that
	// succeeded before. Other unfinished steps stay as they are. The step's
	// own prerequisites must have succeeded. A Signal step that sent, or
	// may have sent, its message is only sent again with resendSignal;
	// otherwise it returns entity.ErrSignalResendUnconfirmed.
	RetryStep(id, step string, resendSignal bool) error
	// CorrectStep runs agent step of a stopped run again with a correction
	// instruction (in its CLI session when it kept one), then every step
	// that needs it, as the AI supervisor's retry does. Only agent steps
	// can be corrected; the step's prerequisites must have succeeded.
	CorrectStep(id, step, instruction string) error
	// CompleteStep records a stopped step of a failed or interrupted run
	// as done without running it, with output as its result, then runs
	// every step that needs it. Supervise mode uses it to skip an optional
	// step's non-blocking failure and to reuse an outcome it verified
	// itself (a pull request already merged). The step's prerequisites must
	// have succeeded, and the step must not have succeeded already.
	CompleteStep(id, step, output string) error
	// Revise asks an agent step that already succeeded to change its output
	// as message says, then runs every step after it that needs it again.
	// The step resumes its CLI session when it kept one; otherwise it gets
	// its prompt, its previous output and message. The run must not be
	// running.
	Revise(id, step, message string) error
	// Cancel stops every running step of the run.
	Cancel(id string) error
	// Pause stops every running step of the run like Cancel, but leaves the
	// run paused so Resume picks it up again.
	Pause(id string) error
	// Resume continues a paused run: stopped steps resume their CLI sessions
	// (or partial output) and every unfinished step runs.
	Resume(id string) error
	// Get includes the text generated so far by a running attempt.
	Get(id string) (entity.Run, error)
	// Estimates returns, by step ID, how long each step of workflow usually
	// takes, from earlier succeeded attempts. Steps that never succeeded are
	// absent.
	Estimates(workflow string) (map[string]entity.Estimate, error)
	List() ([]entity.Run, error)
	// Watch sends a snapshot of the run, then live text and a new snapshot
	// after each change, until ctx ends. It returns entity.ErrNotFound
	// for an unknown run.
	Watch(ctx context.Context, id string) (<-chan entity.Update[entity.Run], error)
	// Close interrupts the active run and waits for it to stop.
	Close() error
	// Supervisable reports whether the supervisor can be turned on for
	// run: nil, entity.ErrRunNotEligible or entity.ErrProviderUnavailable,
	// wrapped with the reason.
	Supervisable(run entity.Run) error
	// EnableSupervision turns the supervisor on for an existing run. A
	// running run adopts it at once and the supervisor decides about steps
	// that already failed; a failed or interrupted run executes again with
	// the supervisor deciding first about its stopped agent steps; a
	// paused run keeps it for when it resumes.
	EnableSupervision(id string) error
	// MarkFixesPromoted records that the named fix steps of a stopped run
	// were saved into its workflow.
	MarkFixesPromoted(id string, steps []string) error
	// Notify tells the run's watchers that something about it changed.
	Notify(id string)
}

// ChatService runs free-form chats with one provider each. Each chat has at
// most one reply in progress; different chats reply in parallel.
type ChatService interface {
	// Providers lists the provider IDs a chat can use.
	Providers() []string
	// Create starts a chat with its first message and returns its ID.
	Create(provider, content string) (string, error)
	// CreateWith is Create where store saves the new chat instead of the
	// chat repository, so data that belongs to the chat (its supervision
	// policy) is stored in the same transaction. When store fails nothing
	// is created and no reply starts.
	CreateWith(provider, content string, store func(chat entity.Chat) error) (string, error)
	// RecordExchange saves an already generated workflow assistant reply.
	RecordExchange(id, provider, content, reply string) (string, error)
	// Send adds a user message and starts generating the reply.
	Send(id, content string) error
	// Cancel stops the reply in progress.
	Cancel(id string) error
	// LinkRun links the chat to runID, or unlinks it when runID is empty.
	// The caller checks that the run exists.
	LinkRun(id, runID string) error
	// Get includes the text generated so far by a pending reply.
	Get(id string) (entity.Chat, error)
	List() ([]entity.Chat, error)
	// Watch sends a snapshot of the chat, then live reply text and a new
	// snapshot after each change, until ctx ends.
	Watch(ctx context.Context, id string) (<-chan entity.Update[entity.Chat], error)
	// Close cancels replies in progress and waits for them to stop.
	Close() error
}

// WorkflowService manages the catalog of workflow definitions. Running a
// workflow is RunService's job.
type WorkflowService interface {
	// List returns every definition, sorted by ID.
	List() []entity.Definition
	// Get returns entity.ErrWorkflowNotFound when the workflow does not exist.
	Get(id string) (entity.Definition, error)
	// Create returns entity.ErrWorkflowExists when the ID is taken.
	Create(def entity.Definition) error
	// Update replaces a workflow; the definition must keep the same ID.
	Update(id string, def entity.Definition) error
	// Delete returns entity.ErrWorkflowReadOnly for a bundled workflow.
	Delete(id string) error
	// SaveRunFixes adds the fix steps the supervisor added to run, and not
	// saved yet, to the workflow the run came from, each before the step it
	// repaired.
	SaveRunFixes(run entity.Run) (entity.FixPromotion, error)
}
