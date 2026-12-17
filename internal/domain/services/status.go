package services

import (
	"fmt"
	"regexp"
	"strings"
)

// statusContract is added to every agent prompt when WithStepStatus is on,
// so each reply ends by saying whether the step's task is really done.
const statusContract = "\n\n---\nWhen you are finished, end your reply with exactly one line:\n" +
	"STEP_STATUS: DONE | WARNING | FAILED - <one sentence why>\n" +
	"- DONE: everything this step asked for is complete.\n" +
	"- WARNING: you finished, but something it asked for was not done or needs a person " +
	"(for example a pull request that could not be merged because of branch rules or a missing approval).\n" +
	"- FAILED: you could not do the task."

// stepStatusLine matches the contract line, e.g. "STEP_STATUS: WARNING - not merged".
var stepStatusLine = regexp.MustCompile(`^STEP[_ ]STATUS:\s*(DONE|WARNING|FAILED)\b\s*[-–—:]?\s*(.*)$`)

// otherStatusLine matches any other status line an agent writes, such as
// "RETRY_STATUS: FAILED", "MERGE STATUS: NOT MERGED" or "STATUS: BLOCKED".
var otherStatusLine = regexp.MustCompile(`^((?:[A-Z][A-Z0-9]*[_ ])*)STATUS:\s*(.+)$`)

// positiveNot lists "NOT_…" values that mean nothing was left to do.
var positiveNot = []string{"NOT_NEEDED", "NOT_REQUIRED", "NOT_APPLICABLE", "NOT_APPLICABLE_"}

// negativeValue reports whether a status value says the work is not done.
func negativeValue(value string) bool {
	value = strings.Join(strings.Fields(strings.ToUpper(value)), "_")
	for _, ok := range positiveNot {
		if strings.HasPrefix(value, ok) {
			return false
		}
	}
	for _, bad := range []string{"BLOCKED", "FAILED", "FAILURE", "ERROR", "INCOMPLETE", "NOT_"} {
		if strings.HasPrefix(value, bad) {
			return true
		}
	}
	return false
}

// stepOutcome is what an agent's reply says about its own step.
type stepOutcome struct {
	// kind is "", "done", "warning" or "failed".
	kind string
	// line is the status line that decided it, for the error message.
	line string
}

// readOutcome reads the status lines of an agent's reply. The last
// STEP_STATUS line decides when there is one. Otherwise every other status
// line counts by its last value per name, so "RETRY_STATUS: FAILED" followed
// later by "RETRY_STATUS: SUCCEEDED" is fine, while a final "MERGE STATUS:
// NOT MERGED" fails the step. Lines that list choices ("A | B") are
// templates, not answers, and are skipped.
func readOutcome(output string) stepOutcome {
	var contract stepOutcome
	type seen struct{ line, value string }
	var order []string
	last := make(map[string]seen)
	for _, raw := range strings.Split(output, "\n") {
		line := strings.Trim(strings.TrimSpace(raw), "*`#>- ")
		if line == "" {
			continue
		}
		if m := stepStatusLine.FindStringSubmatch(line); m != nil {
			if strings.Contains(m[2], "|") {
				continue
			}
			contract = stepOutcome{kind: strings.ToLower(m[1]), line: strings.TrimSpace(line)}
			continue
		}
		m := otherStatusLine.FindStringSubmatch(line)
		if m == nil || strings.Contains(m[2], "|") {
			continue
		}
		name := strings.TrimSpace(m[1])
		if _, ok := last[name]; !ok {
			order = append(order, name)
		}
		last[name] = seen{line: line, value: m[2]}
	}
	if contract.kind != "" {
		return contract
	}
	for _, name := range order {
		if negativeValue(last[name].value) {
			return stepOutcome{kind: "failed", line: last[name].line}
		}
	}
	return stepOutcome{}
}

// warningError is a step that finished but reported unfinished work. It is
// not retried automatically: the cause usually needs a decision, not a rerun.
type warningError struct{ line string }

func (e warningError) Error() string {
	return fmt.Sprintf("the agent reported a warning (%s); see its output", e.line)
}
