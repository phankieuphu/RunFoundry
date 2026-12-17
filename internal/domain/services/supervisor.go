package services

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// The supervisor is an AI call that reads an agent step that failed (after
// its automatic retries) or reported a warning, and picks what happens next:
// retry it with an instruction, continue it, accept its result, or leave it
// failed, with or without a question for the user. It runs in the background
// while the run's other steps go on, and every decision is logged.

const (
	defaultSupervisorProvider = "claude"
	// supervisorTimeout bounds one decision.
	supervisorTimeout = 3 * time.Minute
	// Parts of the step shown to the supervisor are cut to these sizes.
	supervisorPromptBytes = 6 << 10
	supervisorOutputBytes = 12 << 10
	maxInstructionBytes   = 4 << 10
)

// supervisorDecision is one decision about step's attempt.
type supervisorDecision struct {
	step, attempt int
	Action        string `json:"action"`
	Instruction   string `json:"instruction"`
	Reason        string `json:"reason"`
	// err is set when no valid decision could be made.
	err error
}

// supervisorJob is what a decision needs, copied while s.mu is held.
type supervisorJob struct {
	step, attempt int
	supervisor    entity.Supervisor
	prompt        string
}

// forbidden are instructions the supervisor may never give: they bypass
// the repository's protections or destroy work. Such a decision becomes a
// question for the user.
var forbidden = regexp.MustCompile(`(?i)(--admin\b|--force\b|force[- ]push|push\s+-f\b|--no-verify\b|bypass|skip (the )?(review|check|rule)|disable (the )?(rule|protection|check)|reset\s+--hard|delete (the )?(main|master|develop)\b)`)

// supervisorJobFor prepares the decision about step i's attempt. history
// holds the earlier decisions about the step. The caller holds s.mu.
func (s *RunService) supervisorJobFor(run entity.Run, supervisor entity.Supervisor, i, attempt int, history []string) supervisorJob {
	step := run.Definition.Steps[i]
	a := run.Attempts[attempt]
	var b strings.Builder
	b.WriteString("You supervise one step of an automated software workflow run by RunFoundry. ")
	b.WriteString("The step below did not finish cleanly. Decide what happens next.\n\n")
	fmt.Fprintf(&b, "Workflow: %s\nStep: %s (provider %s)\n", run.Definition.ID, step.ID, step.Provider)
	fmt.Fprintf(&b, "Attempts of this step so far: %d\n", countAttempts(run, i))
	if a.SessionID != "" {
		b.WriteString("The step kept its CLI session, so continue resumes it with everything it did.\n")
	}
	if len(history) > 0 {
		b.WriteString("\nYour earlier decisions about this step:\n")
		for _, line := range history {
			b.WriteString("- " + line + "\n")
		}
	}
	fmt.Fprintf(&b, "\nWhat the step was asked to do:\n<<<TASK\n%s\nTASK>>>\n", clip(step.Prompt, supervisorPromptBytes))
	fmt.Fprintf(&b, "\nWhy it did not succeed:\n%s\n", cmp.Or(a.Error, "(no error recorded)"))
	fmt.Fprintf(&b, "\nThe end of its reply:\n<<<REPLY\n%s\nREPLY>>>\n", lastBytes(cmp.Or(a.Output, "(empty)"), supervisorOutputBytes))
	b.WriteString(`
Choose exactly one action:
- "retry": run the step again with "instruction", a specific extra instruction for the agent that can plausibly fix the problem (the agent resumes its session when it has one). Only when the agent itself can fix it.
- "continue": resume the step where it stopped, for example after a timeout or an interrupted session. No instruction.
- "accept": the step did what it was asked and the warning or error is harmless; its reply is passed on as its result.
- "fail": leave the step failed; the steps that need it do not run.
- "ask_human": leave the step failed and ask the user one clear question in "reason", when a person must act: approvals, reviews, credentials, permissions, branch rules or rulesets, paid services, or a product decision.

Rules:
- Never tell the agent to bypass or weaken protections: no admin merges, force pushes, --no-verify, skipping reviews, checks or rules, disabling rulesets, or deleting protected branches. If only that would help, choose "ask_human".
- Do not choose "retry" with the same instruction you already gave; prefer "ask_human" or "fail" when retrying will not change the outcome.
- Do not choose "accept" when work the step asked for is missing.

Reply with one JSON object and nothing else:
{"action": "retry" | "continue" | "accept" | "fail" | "ask_human", "instruction": "<only for retry>", "reason": "<one or two sentences; for ask_human, the question>"}
`)
	return supervisorJob{step: i, attempt: attempt, supervisor: supervisor, prompt: b.String()}
}

// decide asks the supervisor's provider for a decision, repairing an invalid
// answer once. It does not hold s.mu.
func (s *RunService) decide(ctx context.Context, job supervisorJob) supervisorDecision {
	ctx, cancel := context.WithTimeout(ctx, supervisorTimeout)
	defer cancel()
	supervisor := job.supervisor
	provider := cmp.Or(supervisor.Provider, defaultSupervisorProvider)
	if supervisor.Model != "" || supervisor.Effort != "" {
		ctx = ports.WithModel(ctx, ports.Model{Name: supervisor.Model, Effort: supervisor.Effort})
	}
	if supervisor.Profile != "" {
		if s.profiles == nil {
			return supervisorDecision{step: job.step, attempt: job.attempt, err: errors.New("provider profiles are not available")}
		}
		profile, err := s.profiles.Get(provider, supervisor.Profile)
		if err != nil {
			return supervisorDecision{step: job.step, attempt: job.attempt, err: err}
		}
		ctx = ports.WithProfileName(ports.WithEnv(ctx, profile.Environment()), supervisor.Profile)
	}
	prompt := job.prompt
	var decision supervisorDecision
	var err error
	for try := 0; try < 2; try++ {
		var reply string
		reply, err = s.runner.RunStep(ctx, provider, prompt)
		if err != nil {
			break
		}
		decision, err = parseDecision(reply)
		if err == nil {
			break
		}
		prompt = job.prompt + fmt.Sprintf("\n\nYour previous answer was not valid (%v). Reply with only the JSON object.", err)
	}
	decision.step, decision.attempt, decision.err = job.step, job.attempt, err
	return decision
}

// parseDecision reads the JSON decision in reply and applies the guardrails.
func parseDecision(reply string) (supervisorDecision, error) {
	start, end := strings.Index(reply, "{"), strings.LastIndex(reply, "}")
	if start < 0 || end < start {
		return supervisorDecision{}, errors.New("no JSON object")
	}
	var decision supervisorDecision
	if err := json.Unmarshal([]byte(reply[start:end+1]), &decision); err != nil {
		return supervisorDecision{}, fmt.Errorf("invalid JSON: %v", err)
	}
	decision.Action = strings.ToLower(strings.TrimSpace(decision.Action))
	decision.Instruction = strings.TrimSpace(decision.Instruction)
	decision.Reason = clip(strings.TrimSpace(decision.Reason), 1000)
	actions := []string{entity.SuperviseRetry, entity.SuperviseContinue, entity.SuperviseAccept, entity.SuperviseFail, entity.SuperviseAskHuman}
	if !slices.Contains(actions, decision.Action) {
		return supervisorDecision{}, fmt.Errorf("unknown action %q", decision.Action)
	}
	if decision.Action == entity.SuperviseRetry {
		if decision.Instruction == "" || len(decision.Instruction) > maxInstructionBytes {
			return supervisorDecision{}, errors.New("retry needs an instruction of at most 4 KiB")
		}
	} else {
		decision.Instruction = ""
	}
	if forbidden.MatchString(decision.Instruction) {
		return supervisorDecision{Action: entity.SuperviseAskHuman,
			Reason: "The supervisor proposed an instruction that would bypass protections, so it was not given: " +
				clip(decision.Instruction, 300) + ". How do you want to proceed?"}, nil
	}
	return decision, nil
}

// describe is the decision as a log line.
func (d supervisorDecision) describe() string {
	switch {
	case d.err != nil:
		return "Supervisor could not decide: " + d.err.Error()
	case d.Action == entity.SuperviseRetry:
		return fmt.Sprintf("Supervisor: retry — %s Instruction: %s", d.Reason, d.Instruction)
	case d.Action == entity.SuperviseAskHuman:
		return "Supervisor asks you: " + d.Reason
	default:
		return fmt.Sprintf("Supervisor: %s — %s", d.Action, d.Reason)
	}
}

func countAttempts(run entity.Run, i int) int {
	n := 0
	for _, a := range run.Attempts {
		if a.Step == i {
			n++
		}
	}
	return n
}

// clip returns the start of text, at most n bytes.
func clip(text string, n int) string {
	if len(text) <= n {
		return text
	}
	return text[:n] + "…"
}
