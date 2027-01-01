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

// The supervisor is an AI call that reads a step that failed (after its
// automatic retries) or an agent step that reported a warning, and picks
// what happens next: retry it, continue it, accept its result, fix what
// stopped it with a temporary step, or leave it failed, with or without a
// question for the user. It runs in the run's folder, so it can look at the
// repository before it decides, in the background while the run's other
// steps go on, and every decision is logged.

const (
	defaultSupervisorProvider = "claude"
	// supervisorTimeout bounds one decision; the supervisor may look around
	// the run's folder first.
	supervisorTimeout = 5 * time.Minute
	// Parts of the step shown to the supervisor are cut to these sizes.
	supervisorPromptBytes = 6 << 10
	supervisorOutputBytes = 12 << 10
	supervisorLogBytes    = 6 << 10
	supervisorBriefBytes  = 3 << 10
	maxInstructionBytes   = 4 << 10
	maxFixBytes           = 8 << 10
	// fixStepTimeout bounds a fix step the supervisor adds.
	fixStepTimeout = "30m"
)

// supervisorDecision is one decision about step's attempt.
type supervisorDecision struct {
	step, attempt int
	Action        string `json:"action"`
	Instruction   string `json:"instruction"`
	// Fix is the task of the temporary step a "fix" decision adds.
	Fix    string `json:"fix"`
	Reason string `json:"reason"`
	// err is set when no valid decision could be made.
	err error
}

// supervisorJob is what a decision needs, copied while s.mu is held.
type supervisorJob struct {
	step, attempt int
	supervisor    entity.Supervisor
	prompt        string
	// allowed are the actions the step may get; agent is whether it asks
	// an AI (only then does retry take an instruction).
	allowed []string
	agent   bool
	// workspace and githubAccount let the supervisor look at the run's
	// repository the way its steps do.
	workspace, githubAccount string
}

// forbidden are instructions the supervisor may never give: they bypass
// the repository's protections or destroy work. Such a decision becomes a
// question for the user.
var forbidden = regexp.MustCompile(`(?i)(--admin\b|--force\b|force[- ]push|push\s+-f\b|--no-verify\b|bypass|skip (the )?(review|check|rule)|disable (the )?(rule|protection|check)|reset\s+--hard|delete (the )?(main|master|develop)\b)`)

// supervisedActions returns the actions the supervisor may choose for step.
// A Signal message must never go out twice, so a failed Signal step is only
// explained, never run again. Run workflow steps are supervised through the
// steps they run.
func supervisedActions(step entity.Step) []string {
	switch {
	case step.Uses != "":
		return nil
	case step.IsSignal():
		return []string{entity.SuperviseFail, entity.SuperviseAskHuman}
	case step.IsGitHub() || step.IsJira():
		return []string{entity.SuperviseRetry, entity.SuperviseFix, entity.SuperviseFail, entity.SuperviseAskHuman}
	default:
		return []string{entity.SuperviseRetry, entity.SuperviseContinue, entity.SuperviseAccept, entity.SuperviseFix,
			entity.SuperviseFail, entity.SuperviseAskHuman}
	}
}

// isSupervised reports whether the supervisor decides about step when it
// fails.
func isSupervised(step entity.Step) bool { return len(supervisedActions(step)) > 0 }

// actionHelp explains each action to the supervisor; agent is whether the
// step asks an AI.
func actionHelp(action string, agent bool) string {
	switch action {
	case entity.SuperviseRetry:
		if agent {
			return `- "retry": run the step again with "instruction", a specific extra instruction for the agent that can plausibly fix the problem (the agent resumes its session when it has one). Only when the agent itself can fix it.`
		}
		return `- "retry": run the step again unchanged. Only when the failure was passing (a network error, a rate limit) or something outside the run has changed since.`
	case entity.SuperviseContinue:
		return `- "continue": resume the step where it stopped, for example after a timeout or an interrupted session. No instruction.`
	case entity.SuperviseAccept:
		return `- "accept": the step did what it was asked and the warning or error is harmless; its reply is passed on as its result.`
	case entity.SuperviseFix:
		return `- "fix": the step failed because of something in its environment that an AI agent with a shell, git and the gh CLI (signed in as the run's GitHub account) can repair in the run's folder or repository: for example a missing branch, label or file, a wrong default branch, or a missing setup step. Put the repair in "fix": a task for a new agent step that runs before this step, after which this step runs again. Write it so it would also be right in a later run of this workflow: check first, change only what is missing, and say how to verify it. The workflow itself is not changed; the user may save the fix step into it later.`
	case entity.SuperviseFail:
		return `- "fail": leave the step failed; the steps that need it do not run.`
	case entity.SuperviseAskHuman:
		return `- "ask_human": leave the step failed and ask the user one clear question in "reason", when a person must act: approvals, reviews, credentials, permissions, branch rules or rulesets, paid services, or a product decision.`
	}
	return ""
}

// describeStep is what the step was asked to do, for the supervisor.
func describeStep(step entity.Step) string {
	if isAgentStep(step) {
		return clip(step.Prompt, supervisorPromptBytes)
	}
	var b strings.Builder
	field := func(name, value string) {
		if value != "" {
			fmt.Fprintf(&b, "%s: %s\n", name, clip(value, supervisorPromptBytes/4))
		}
	}
	field("provider", step.Provider)
	field("action", step.Action)
	field("repo", step.Repo)
	if step.Number != 0 {
		field("number", fmt.Sprint(step.Number))
	}
	field("head", step.Head)
	field("base", cmp.Or(step.Base, "(empty: the repository's default branch)"))
	field("title", step.Title)
	field("body", step.Body)
	field("labels", strings.Join(step.Labels, ", "))
	if step.Draft {
		field("draft", "true")
	}
	field("reason", step.Reason)
	field("project", step.Project)
	field("issue", step.Issue)
	field("issue_type", step.IssueType)
	field("group_id", step.GroupID)
	field("recipient", step.Recipient)
	field("message", step.Message)
	return b.String()
}

// attemptLog is the attempt's log lines, the latest last.
func attemptLog(a entity.Attempt) string {
	var b strings.Builder
	for _, entry := range a.Logs {
		fmt.Fprintf(&b, "%s %s %s\n", entry.Time.Format("15:04:05"), strings.ToUpper(entry.Level), entry.Message)
	}
	return lastBytes(b.String(), supervisorLogBytes)
}

// supervisorJobFor prepares the decision about step i's attempt. history
// holds the earlier decisions about the step. The caller holds s.mu.
func (s *RunService) supervisorJobFor(run entity.Run, supervisor entity.Supervisor, i, attempt int, history []string) supervisorJob {
	step := run.Definition.Steps[i]
	a := run.Attempts[attempt]
	agent := isAgentStep(step)
	allowed := slices.Clone(supervisedActions(step))
	fixes := 0
	for _, fix := range run.Fixes {
		if fix.For == step.ID {
			fixes++
		}
	}
	if len(run.Fixes) >= entity.MaxRunFixes || fixes >= maxFixesPerStep {
		allowed = slices.DeleteFunc(allowed, func(action string) bool { return action == entity.SuperviseFix })
	}
	kind := "an agent step (an AI CLI)"
	switch {
	case step.IsGitHub():
		kind = "a GitHub step (RunFoundry runs the gh CLI itself, no AI)"
	case step.IsJira():
		kind = "a Jira step (RunFoundry calls Jira's REST API, no AI)"
	case step.IsSignal():
		kind = "a Signal step (it sends a message; it is never sent twice)"
	}
	var b strings.Builder
	b.WriteString("You supervise one step of an automated software workflow run by RunFoundry. ")
	b.WriteString("The step below did not finish cleanly. Find out why, then decide what happens next.\n\n")
	fmt.Fprintf(&b, "Workflow: %s\nStep: %s, %s\n", run.Definition.ID, step.ID, kind)
	if repo := cmp.Or(step.Repo, run.GitHubRepo); repo != "" {
		fmt.Fprintf(&b, "GitHub repository: %s\n", repo)
	}
	if run.Workspace != "" {
		fmt.Fprintf(&b, "Run folder (your working directory; a clone of the repository): %s\n", run.Workspace)
		b.WriteString("You may look around before deciding (read files, git log/status/branch, gh repo view, gh api GET ...), but do not change anything: no edits, commits, pushes or GitHub writes. A fix goes in a \"fix\" decision.\n")
	}
	fmt.Fprintf(&b, "Attempts of this step so far: %d\n", countAttempts(run, i))
	if a.SessionID != "" {
		b.WriteString("The step kept its CLI session, so continue resumes it with everything it did.\n")
	}
	if len(run.Fixes) > 0 {
		b.WriteString("\nFix steps already added to this run:\n")
		for _, fix := range run.Fixes {
			fmt.Fprintf(&b, "- %s (before %s): %s\n", fix.Step, fix.For, fix.Reason)
		}
	}
	if len(history) > 0 {
		b.WriteString("\nYour earlier decisions about this step:\n")
		for _, line := range history {
			b.WriteString("- " + line + "\n")
		}
	}
	if run.Brief != "" {
		fmt.Fprintf(&b, "\nThe run's brief:\n<<<BRIEF\n%s\nBRIEF>>>\n", clip(run.Brief, supervisorBriefBytes))
	}
	fmt.Fprintf(&b, "\nWhat the step was asked to do:\n<<<TASK\n%s\nTASK>>>\n", describeStep(step))
	fmt.Fprintf(&b, "\nWhy it did not succeed:\n%s\n", cmp.Or(a.Error, "(no error recorded)"))
	fmt.Fprintf(&b, "\nThe step's log:\n<<<LOG\n%s\nLOG>>>\n", cmp.Or(attemptLog(a), "(empty)"))
	fmt.Fprintf(&b, "\nThe end of its reply:\n<<<REPLY\n%s\nREPLY>>>\n", lastBytes(cmp.Or(a.Output, "(empty)"), supervisorOutputBytes))
	b.WriteString("\nChoose exactly one action:\n")
	quoted := make([]string, len(allowed))
	for j, action := range allowed {
		b.WriteString(actionHelp(action, agent) + "\n")
		quoted[j] = `"` + action + `"`
	}
	b.WriteString(`
Rules:
- Never tell the agent to bypass or weaken protections: no admin merges, force pushes, --no-verify, skipping reviews, checks or rules, disabling rulesets, or deleting protected branches. If only that would help, choose "ask_human".
- Do not repeat a decision that already did not help; prefer "ask_human" or "fail" when trying again will not change the outcome.
- Do not choose "accept" when work the step asked for is missing.
- When nothing an agent can do in the repository would fix it, do not choose "fix".

Reply with one JSON object and nothing else:
`)
	fmt.Fprintf(&b, `{"action": %s, "instruction": "<only for retry of an agent step>", "fix": "<only for fix>", "reason": "<one or two sentences: the cause you found; for ask_human, the question>"}`+"\n",
		strings.Join(quoted, " | "))
	return supervisorJob{step: i, attempt: attempt, supervisor: supervisor, prompt: b.String(), allowed: allowed, agent: agent,
		workspace: run.Workspace, githubAccount: cmp.Or(step.GitHubAccount, run.GitHubAccount)}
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
	if job.workspace != "" {
		ctx = ports.WithWorkDir(ctx, job.workspace)
	}
	if job.githubAccount != "" {
		ctx = ports.WithGitHubAccount(ctx, job.githubAccount)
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
		decision, err = parseDecision(reply, job.allowed, job.agent)
		if err == nil {
			break
		}
		prompt = job.prompt + fmt.Sprintf("\n\nYour previous answer was not valid (%v). Reply with only the JSON object.", err)
	}
	decision.step, decision.attempt, decision.err = job.step, job.attempt, err
	return decision
}

// parseDecision reads the JSON decision in reply and applies the guardrails:
// the action must be one of allowed, and only a retry of an agent step (agent)
// takes an instruction.
func parseDecision(reply string, allowed []string, agent bool) (supervisorDecision, error) {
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
	decision.Fix = strings.TrimSpace(decision.Fix)
	decision.Reason = clip(strings.TrimSpace(decision.Reason), 1000)
	if !slices.Contains(allowed, decision.Action) {
		return supervisorDecision{}, fmt.Errorf("action %q is not one of %s", decision.Action, strings.Join(allowed, ", "))
	}
	if decision.Action == entity.SuperviseRetry && agent {
		if decision.Instruction == "" || len(decision.Instruction) > maxInstructionBytes {
			return supervisorDecision{}, errors.New("retry needs an instruction of at most 4 KiB")
		}
	} else {
		decision.Instruction = ""
	}
	if decision.Action == entity.SuperviseFix {
		if decision.Fix == "" || len(decision.Fix) > maxFixBytes {
			return supervisorDecision{}, errors.New("fix needs the repair task in \"fix\", at most 8 KiB")
		}
	} else {
		decision.Fix = ""
	}
	if proposal := decision.Instruction + "\n" + decision.Fix; forbidden.MatchString(proposal) {
		return supervisorDecision{Action: entity.SuperviseAskHuman,
			Reason: "The supervisor proposed an instruction that would bypass protections, so it was not given: " +
				clip(strings.TrimSpace(proposal), 300) + ". How do you want to proceed?"}, nil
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
	case d.Action == entity.SuperviseFix:
		return fmt.Sprintf("Supervisor: fix — %s Fix: %s", d.Reason, clip(d.Fix, 600))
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
