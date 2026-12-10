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
	State      State
	Created    time.Time
	Attempts   []Attempt
}

type Attempt struct {
	Step   int
	State  State
	Output string
	Error  string
}

// FinishAttempt settles the latest attempt if it is still running.
func (r *Run) FinishAttempt(state State, output, detail string) {
	if len(r.Attempts) == 0 {
		return
	}
	attempt := &r.Attempts[len(r.Attempts)-1]
	if attempt.State == Running {
		attempt.State, attempt.Output, attempt.Error = state, output, detail
	}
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
		fmt.Fprintf(&document, "\n## %s\n\n%s\n", step.ID, strings.TrimSpace(outputs[step.ID]))
	}
	return document.String(), nil
}
