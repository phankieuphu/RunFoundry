package entity

import (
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
)

// Run is one execution of a Definition snapshot and its step attempts.
type Run struct {
	ID         string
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
	State      State
	Created    time.Time
	Attempts   []Attempt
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
// with some output to that partial output, which Continue picks up from.
func (r Run) ContinuablePartials() map[int]string {
	partials := make(map[int]string)
	for step, i := range r.latest() {
		if i < 0 {
			continue
		}
		attempt := r.Attempts[i]
		if attempt.State != Succeeded && attempt.State != Running && attempt.Output != "" {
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
func (r Run) Outputs() map[string]string {
	outputs := make(map[string]string)
	for _, attempt := range r.Attempts {
		if attempt.State == Succeeded {
			outputs[r.Definition.Steps[attempt.Step].ID] = attempt.Output
		}
	}
	return outputs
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
