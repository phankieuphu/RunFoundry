package entity

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type State string

const (
	Running     State = "running"
	Succeeded   State = "succeeded"
	Failed      State = "failed"
	Canceled    State = "canceled"
	Interrupted State = "interrupted"
	// Paused runs were stopped on purpose to be resumed later: their
	// running steps stopped with their files and CLI sessions kept.
	Paused State = "paused"
)

// Run is one execution of a Definition snapshot and its step attempts.
// Estimate is how long a step usually takes: the median of its newest
// succeeded attempts in earlier runs of the same workflow.
type Estimate struct {
	Duration time.Duration
	// Samples is how many attempts the median is taken from.
	Samples int
}

type Run struct {
	ID string
	// Title names the run in the history: first the start of its brief,
	// later a short title written by an AI.
	Title      string
	Definition Definition
	Brief      string
	// Workspace is the absolute path of the local folder every step runs in;
	// empty runs each step in a temporary folder of its own.
	Workspace string
	// GitHubRepo is the repository ("owner/name") chosen for the run. GitHub
	// steps without a repository of their own read from it.
	GitHubRepo string
	// PullRequests maps GitHub step IDs to the pull request number given
	// when the run started, for steps without a number of their own.
	PullRequests map[string]int
	// JiraProject is the project key chosen for the run. Jira steps that
	// create issues without a project of their own create there.
	JiraProject string
	// JiraIssues maps Jira step IDs to the issue key given when the run
	// started, for steps without an issue of their own.
	JiraIssues map[string]string
	// GitHubAccount is the gh login the run's GitHub steps and agents use;
	// empty uses gh's active account.
	GitHubAccount string
	// Profiles maps a provider to the profile its steps run as, for steps
	// without a profile of their own.
	Profiles map[string]string
	// SignalGroups maps Signal step IDs to the base64 group ID chosen when
	// the run started, for steps without a group or recipient of their own.
	SignalGroups map[string]string
	// SignalAllowWrites is true when the user confirmed that Signal steps
	// may really send. It only counts while the app runs live.
	SignalAllowWrites bool
	// Fixes are the temporary steps the supervisor added to this run's copy
	// of the workflow, in the order it added them.
	Fixes []RunFix
	// Supervise turns the supervisor on for this run even when its
	// workflow has none; Unsupervised turns it off even when the workflow
	// has one (see EffectiveSupervisor).
	Supervise    bool
	Unsupervised bool
	// SelectedModelID is the public ID of the model chosen for the run
	// (explicitly or from the user's preference); empty when none was.
	SelectedModelID string
	// EffectiveModels maps each agent step ID to the public ID of the
	// model it runs with, as resolved when the run started: the step's own
	// model, the selected model, or "<provider>:default".
	EffectiveModels map[string]string
	State           State
	Created         time.Time
	Attempts        []Attempt
}

type LogEntry struct {
	Time    time.Time
	Level   string
	Message string
}

type Attempt struct {
	Step       int
	State      State
	Output     string
	Error      string
	StartedAt  time.Time
	FinishedAt time.Time
	Logs       []LogEntry
	// SessionID is the CLI session the attempt ran in, when the provider
	// keeps sessions (Claude). Continue resumes it.
	SessionID string
	// Instruction is the change the user asked for when this attempt revised
	// the step's previous output; empty for an ordinary attempt.
	Instruction string
	// Profile is the provider profile the attempt ran as; Continue and
	// Revise resume its session under the same profile.
	Profile string
	// DeliveryUnknown is true for a Signal send that failed in a way that
	// may have delivered the message, so it is not repeated without the
	// user retrying that step on purpose.
	DeliveryUnknown bool
}

// AppendLog adds a timestamped log line to attempt i.
func (r *Run) AppendLog(i int, level, message string) {
	if i < 0 || i >= len(r.Attempts) {
		return
	}
	attempt := &r.Attempts[i]
	attempt.Logs = append(attempt.Logs, LogEntry{
		Time:    time.Now().UTC(),
		Level:   level,
		Message: message,
	})
}

// FinishAttempt settles attempt i if it is still running.
func (r *Run) FinishAttempt(i int, state State, output, detail string) {
	if i < 0 || i >= len(r.Attempts) {
		return
	}
	attempt := &r.Attempts[i]
	if attempt.State == Running {
		attempt.State, attempt.Output, attempt.Error = state, output, detail
		attempt.FinishedAt = time.Now().UTC()
	}
}

// latest returns, for each step index, the index of its most recent attempt,
// or -1 when the step has not started.
func (r Run) latest() []int {
	latest := make([]int, len(r.Definition.Steps))
	for i := range latest {
		latest[i] = -1
	}
	for i, attempt := range r.Attempts {
		if attempt.Step >= 0 && attempt.Step < len(latest) {
			latest[attempt.Step] = i
		}
	}
	return latest
}

// ContinuablePartials maps each unfinished step whose latest attempt stopped
// with some output, or in a CLI session that can be resumed, to that partial
// output (which may be empty for a resumable session). Continue picks up from
// there.
func (r Run) ContinuablePartials() map[int]string {
	partials := make(map[int]string)
	for step, i := range r.latest() {
		if i < 0 {
			continue
		}
		attempt := r.Attempts[i]
		if attempt.State != Succeeded && attempt.State != Running && (attempt.Output != "" || attempt.SessionID != "") {
			partials[step] = attempt.Output
		}
	}
	return partials
}

// Blocked reports which steps cannot start because a step they need, directly
// or indirectly, stopped without succeeding.
func (r Run) Blocked() []bool {
	latest := r.latest()
	index := make(map[string]int, len(r.Definition.Steps))
	for i, step := range r.Definition.Steps {
		index[step.ID] = i
	}
	// stopped marks a step that will not produce output without a retry.
	stopped := make([]bool, len(r.Definition.Steps))
	blocked := make([]bool, len(r.Definition.Steps))
	// Prerequisites are listed earlier, so one pass in order is enough.
	for i := range r.Definition.Steps {
		if a := latest[i]; a >= 0 {
			state := r.Attempts[a].State
			stopped[i] = state != Succeeded && state != Running
			continue
		}
		for _, id := range r.Definition.Prerequisites(i) {
			if j, ok := index[id]; ok && j < i && (stopped[j] || blocked[j]) {
				blocked[i] = true
				break
			}
		}
	}
	return blocked
}

// Outputs maps step IDs to the output of their successful attempt.
// Outputs returns the result of every step that is done. A step is done when
// its latest attempt succeeded after every step it needs was done: a result
// built on work that was later rerun or continued is stale, so Retry and
// Continue run it again instead of reusing it.
func (r Run) Outputs() map[string]string {
	outputs := make(map[string]string)
	latest := r.latest()
	index := make(map[string]int, len(r.Definition.Steps))
	finished := make([]time.Time, len(r.Definition.Steps))
	done := make([]bool, len(r.Definition.Steps))
	// Prerequisites are listed earlier, so one pass in order is enough.
	for i, step := range r.Definition.Steps {
		index[step.ID] = i
		if latest[i] < 0 {
			continue
		}
		attempt := r.Attempts[latest[i]]
		if attempt.State != Succeeded {
			continue
		}
		// A Signal message that was really sent cannot be unsent, so it
		// stays done when a step it needs runs again: it is never repeated
		// without the user asking. It still waits for those steps, and
		// counts as finished after them, so steps after it wait too.
		sent := r.SignalSent(i)
		fresh := true
		last := attempt.FinishedAt
		for _, need := range r.Definition.Prerequisites(i) {
			j, ok := index[need]
			if !ok || !done[j] ||
				(!sent && !attempt.StartedAt.IsZero() && !finished[j].IsZero() && attempt.StartedAt.Before(finished[j])) {
				fresh = false
				break
			}
			if sent && finished[j].After(last) {
				last = finished[j]
			}
		}
		if fresh {
			done[i] = true
			finished[i] = last
			outputs[step.ID] = attempt.Output
		}
	}
	return outputs
}

// SignalSent reports whether step i is a Signal step whose latest attempt
// really sent its message (not a preview). Such a step is never sent again
// unless the user retries it on purpose.
func (r Run) SignalSent(i int) bool {
	if i < 0 || i >= len(r.Definition.Steps) || !r.Definition.Steps[i].IsSignal() {
		return false
	}
	latest := r.latest()[i]
	if latest < 0 || r.Attempts[latest].State != Succeeded {
		return false
	}
	var out struct {
		DryRun *bool `json:"dryRun"`
	}
	return json.Unmarshal([]byte(r.Attempts[latest].Output), &out) == nil && out.DryRun != nil && !*out.DryRun
}

// SignalResendRisk reports whether running step i again could deliver a
// Signal message a second time: its latest attempt sent it, or may have.
func (r Run) SignalResendRisk(i int) bool {
	if r.SignalSent(i) {
		return true
	}
	if i < 0 || i >= len(r.Definition.Steps) || !r.Definition.Steps[i].IsSignal() {
		return false
	}
	latest := r.latest()[i]
	return latest >= 0 && r.Attempts[latest].DeliveryUnknown
}

// Stale reports the steps whose latest attempt succeeded but whose result is
// out of date, because a step they need ran again since.
func (r Run) Stale() []bool {
	outputs := r.Outputs()
	latest := r.latest()
	stale := make([]bool, len(r.Definition.Steps))
	for i, step := range r.Definition.Steps {
		if latest[i] >= 0 && r.Attempts[latest[i]].State == Succeeded {
			_, ok := outputs[step.ID]
			stale[i] = !ok
		}
	}
	return stale
}

// Markdown renders the outputs of a succeeded run as one document.
func (r Run) Markdown() (string, error) {
	if r.State != Succeeded {
		return "", ErrState
	}
	outputs := r.Outputs()
	var document strings.Builder
	fmt.Fprintf(&document, "# %s\n", r.Definition.ID)
	for _, step := range r.Definition.Steps {
		// A Run workflow step's output already combines the steps it ran.
		if step.Group != "" {
			continue
		}
		fmt.Fprintf(&document, "\n## %s\n\n%s\n", step.ID, strings.TrimSpace(outputs[step.ID]))
	}
	return document.String(), nil
}

// RunFix is a temporary step the supervisor added to a run: Step runs
// before For, the step it repairs. The workflow the run came from is not
// changed until the user saves the fix into it, which sets Promoted.
type RunFix struct {
	Step   string
	For    string
	Reason string
	// Promoted is true once the step was saved into the workflow.
	Promoted bool
}

// FixPromotion is what saving a run's fix steps into its workflow did:
// Promoted are the fix steps now in the workflow, Skipped the ones that
// could not be saved, with why.
type FixPromotion struct {
	Workflow string
	Promoted []string
	Skipped  []FixSkip
}

// FixSkip is a fix step that was not saved into the workflow.
type FixSkip struct {
	Step   string
	Reason string
}

// MaxRunFixes bounds the fix steps the supervisor may add to one run.
const MaxRunFixes = 10

// EffectiveSupervisor returns the supervisor of the run: its workflow's, or
// the default (claude) when the run was started with Supervise. nil means
// failed steps are left to the user.
func (r Run) EffectiveSupervisor() *Supervisor {
	if r.Unsupervised {
		return nil
	}
	if r.Definition.Supervisor != nil {
		supervisor := *r.Definition.Supervisor
		return &supervisor
	}
	if r.Supervise {
		return &Supervisor{}
	}
	return nil
}
