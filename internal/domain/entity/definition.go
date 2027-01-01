package entity

import "slices"

// ExecutionMode controls how the orchestration engine advances through steps.
type ExecutionMode string

const (
	ModeDeterministic ExecutionMode = "deterministic"
	ModeAgentic       ExecutionMode = "agentic"
)

// Definition is a versioned list of steps loaded from a workflow file. Steps
// run in list order unless they declare Needs, which lets independent steps
// run at the same time.
type Definition struct {
	Version int
	ID      string
	// Mode selects deterministic (default) or agentic execution.
	Mode ExecutionMode `yaml:"mode,omitempty"`
	// Retries is how many times a failed step is run again automatically
	// before the run fails, for steps that do not set their own retries.
	Retries int `yaml:"retries,omitempty"`
	// OnWarning is what an agent step that reports STEP_STATUS: WARNING
	// does, for steps without their own: "fail" (the default) or "pass".
	OnWarning string `yaml:"on_warning,omitempty"`
	// Supervisor, when set, lets an AI decide what to do with agent steps
	// that fail or warn. A run can also turn it on when it starts.
	Supervisor *Supervisor `yaml:"supervisor,omitempty"`
	Steps      []Step
}

// MaxRetries bounds the automatic retries of one step.
const MaxRetries = 5

// What an agent step that reports a warning does.
const (
	WarningFail = "fail"
	WarningPass = "pass"
)

// Supervisor configures the AI that reads a failed or warning agent step
// and decides what happens next (see SupervisorAction).
type Supervisor struct {
	// Provider runs the supervisor; empty is claude.
	Provider string `yaml:"provider,omitempty" json:"provider,omitempty"`
	// Profile, Model and Effort are optional, as for agent steps.
	Profile string `yaml:"profile,omitempty" json:"profile,omitempty"`
	Model   string `yaml:"model,omitempty" json:"model,omitempty"`
	Effort  string `yaml:"effort,omitempty" json:"effort,omitempty"`
	// MaxInterventions bounds the decisions it makes for one step; 0 is
	// DefaultMaxInterventions.
	MaxInterventions int `yaml:"max_interventions,omitempty" json:"maxInterventions,omitempty"`
}

// DefaultMaxInterventions is how many times the supervisor may act on one
// step unless the workflow says otherwise; MaxInterventions bounds it.
const (
	DefaultMaxInterventions = 2
	MaxInterventions        = 5
)

// Supervisor actions.
const (
	// SuperviseRetry runs the step again with an extra instruction.
	SuperviseRetry = "retry"
	// SuperviseContinue resumes the step where it stopped.
	SuperviseContinue = "continue"
	// SuperviseAccept takes the step's output as a success.
	SuperviseAccept = "accept"
	// SuperviseFail leaves the step failed.
	SuperviseFail = "fail"
	// SuperviseAskHuman leaves the step failed with a question for the user.
	SuperviseAskHuman = "ask_human"
	// SuperviseFix adds a temporary agent step to the run that repairs what
	// stopped the step (a missing branch, label or setting), then runs the
	// step again. Only the run's copy of the workflow changes; the user may
	// save the fix step into the workflow later (see RunFix).
	SuperviseFix = "fix"
)

// OnWarningOf returns what step i does with a warning.
func (d Definition) OnWarningOf(i int) string {
	if i >= 0 && i < len(d.Steps) && d.Steps[i].OnWarning != "" {
		return d.Steps[i].OnWarning
	}
	if d.OnWarning != "" {
		return d.OnWarning
	}
	return WarningFail
}

// ProviderGitHub is the provider of steps that run a GitHub action with the
// GitHub CLI instead of asking an AI. Their output feeds later prompts like
// an agent's.
const ProviderGitHub = "github"

// GitHub actions. Nothing merges or deletes.
const (
	// ActionReadPullRequest reads a pull request with its diff and comments.
	ActionReadPullRequest = "read_pull_request"
	// ActionCreateIssue opens an issue.
	ActionCreateIssue = "create_issue"
	// ActionCreatePullRequest opens a pull request from a pushed branch.
	ActionCreatePullRequest = "create_pull_request"
	// ActionCloseIssue closes an issue, optionally with a reason.
	ActionCloseIssue = "close_issue"
	// ActionClosePullRequest closes a pull request without merging it.
	ActionClosePullRequest = "close_pull_request"
)

// GitHubActions lists the actions in the order the editor offers them.
var GitHubActions = []string{ActionReadPullRequest, ActionCreateIssue, ActionCreatePullRequest,
	ActionCloseIssue, ActionClosePullRequest}

// Reasons close_issue accepts; empty closes it as completed.
const (
	CloseCompleted  = "completed"
	CloseNotPlanned = "not planned"
)

// ProviderJira is the provider of steps that read or write Jira through its
// REST API instead of asking an AI. Their output feeds later prompts like an
// agent's.
const ProviderJira = "jira"

// Jira actions. Nothing transitions, edits or deletes.
const (
	// JiraReadIssue reads an issue with its description and comments.
	JiraReadIssue = "read_issue"
	// JiraCreateIssue creates an issue in a project.
	JiraCreateIssue = "create_issue"
	// JiraAddComment comments on an issue.
	JiraAddComment = "add_comment"
)

// JiraActions lists the Jira actions in the order the editor offers them.
var JiraActions = []string{JiraReadIssue, JiraCreateIssue, JiraAddComment}

// Step is one unit of work in a workflow.
type Step struct {
	ID                string
	Provider          string
	Prompt            string
	Timeout           string
	ResponseStructure string `yaml:"response_structure,omitempty"`
	// Needs lists the IDs of the steps that must succeed before this one
	// starts. nil (omitted) means the step before it in the list, which keeps
	// plain workflows sequential; an empty list means it starts immediately.
	Needs *[]string `yaml:"needs,omitempty,flow"`
	// Retries is how many times the step is run again automatically when it
	// fails. nil uses the workflow's retries; 0 turns retrying off.
	Retries *int `yaml:"retries,omitempty"`

	// Model and Effort choose the AI model and its reasoning effort for an
	// agent step. Empty uses the CLI's default.
	Model  string `yaml:"model,omitempty"`
	Effort string `yaml:"effort,omitempty"`
	// Skills names library skills the agent follows in this step, and
	// Scripts names library scripts it may run (see entity.Skill, Script).
	Skills  []string `yaml:"skills,omitempty,flow"`
	Scripts []string `yaml:"scripts,omitempty,flow"`
	// When is an optional declarative condition (e.g., "always", "on_success",
	// "contains:<text>") evaluated before running this step.
	When string `yaml:"when,omitempty"`
	// Approval pauses execution for human approval before running this step.
	Approval bool `yaml:"approval,omitempty"`
	// Check is a shell command, such as "make test", that decides in code
	// whether an agent step has work to do. It runs in the run's folder
	// before the agent: when it passes, the step succeeds without calling the
	// AI; when it fails, its output goes into the prompt. It runs again after
	// the agent, and the step fails while it still fails.
	Check string `yaml:"check,omitempty"`
	// Profile names the provider profile (account) an agent step runs as.
	// Empty uses the run's profile for the provider, or none.
	Profile string `yaml:"profile,omitempty"`
	// GitHubAccount is the gh account (login) the step uses, overriding the
	// run's. Agent steps get its token, so their gh and git push use it.
	GitHubAccount string `yaml:"github_account,omitempty"`
	// OnWarning overrides the workflow's on_warning for this agent step.
	OnWarning string `yaml:"on_warning,omitempty"`
	// Optional marks a step whose failure does not block the workflow:
	// supervise mode may continue past it (the steps that need it run with
	// a note that it was skipped). Steps are required by default.
	Optional bool `yaml:"optional,omitempty"`

	// The fields below are for GitHub steps (Provider "github") only.

	// Action is the GitHub action the step runs.
	Action string `yaml:"action,omitempty"`
	// Repo is the GitHub repository ("owner/name") the step uses. Empty
	// uses the repository chosen when the run starts.
	Repo string `yaml:"repo,omitempty"`
	// Number is the pull request read_pull_request reads. 0 asks for it when
	// the run starts, so one workflow works for any pull request.
	// close_issue and close_pull_request need it: the issue or pull request
	// they close.
	Number int `yaml:"number,omitempty"`
	// Title and Body of a created issue or pull request. Like a prompt, they
	// may use {{ input.brief }} and {{ steps.<id>.output }}.
	Title string `yaml:"title,omitempty"`
	Body  string `yaml:"body,omitempty"`
	// Labels to add to a created issue or pull request.
	Labels []string `yaml:"labels,omitempty,flow"`
	// Head is the pushed branch a created pull request merges from, and Base
	// the branch it targets (empty: the default branch). Both are templates.
	Head string `yaml:"head,omitempty"`
	Base string `yaml:"base,omitempty"`
	// Draft opens the pull request as a draft.
	Draft bool `yaml:"draft,omitempty"`
	// Reason is why close_issue closes the issue: "completed" (the default)
	// or "not planned".
	Reason string `yaml:"reason,omitempty"`

	// The fields below are for Jira steps (Provider "jira") only; Title,
	// Body and Labels above are also used, as an issue's summary,
	// description or comment, and labels.

	// Project is the key of the project create_issue creates in. Empty uses
	// the Jira project chosen when the run starts.
	Project string `yaml:"project,omitempty"`
	// Issue is the key ("ABC-123") of the issue read_issue reads or
	// add_comment comments on. Empty asks for it when the run starts.
	Issue string `yaml:"issue,omitempty"`
	// IssueType is the type of a created issue; empty is "Task".
	IssueType string `yaml:"issue_type,omitempty"`

	// The fields below are for Signal steps (Provider "signal") only.

	// GroupID is the base64 ID of the group a send goes to. Empty, or
	// "{{ input.group_id }}", with no Recipient asks for the group when the
	// run starts.
	GroupID string `yaml:"group_id,omitempty"`
	// Recipient is a phone number ("+15551234567") or account UUID that a
	// send goes to directly instead of a group.
	Recipient string `yaml:"recipient,omitempty"`
	// Message is the text sent. Like a prompt, it may use
	// {{ input.brief }} and {{ steps.<id>.output }}.
	Message string `yaml:"message,omitempty"`
	// Attachments are files sent with the message, named relative to the
	// folder SIGNAL_ATTACHMENTS_DIR sets ("reports/summary.pdf"). Without
	// that folder, steps with attachments are refused.
	Attachments []string `yaml:"attachments,omitempty"`

	// Uses names a saved workflow that this step runs as a whole (a "Run
	// workflow" step). Its output is that workflow's combined result.
	Uses string `yaml:"uses,omitempty"`
	// With holds the inputs of the workflow named by Uses. "brief" is the only
	// input; omitted, it is {{ input.brief }}. Like a prompt, it may use
	// {{ steps.<id>.output }} of steps this step needs.
	With map[string]string `yaml:"with,omitempty"`
	// Group is set when a run starts, on the steps of a workflow that a Uses
	// step runs: the ID of that Uses step. Their IDs are "<Group>/<id>".
	// Workflow files never set it.
	Group string `yaml:"-"`
}

// WorkflowLookup finds a saved workflow by ID.
type WorkflowLookup func(id string) (Definition, bool)

// UsesWorkflows reports whether any step runs another workflow.
func (d Definition) UsesWorkflows() bool {
	for _, step := range d.Steps {
		if step.Uses != "" {
			return true
		}
	}
	return false
}

// RetriesOf returns how many times step i is retried automatically when it
// fails: its own retries, else the workflow's.
func (d Definition) RetriesOf(i int) int {
	if retries := d.Steps[i].Retries; retries != nil {
		return *retries
	}
	return d.Retries
}

// IsGitHub reports whether the step runs a GitHub action.
func (s Step) IsGitHub() bool { return s.Provider == ProviderGitHub }

// IsJira reports whether the step reads or writes Jira.
func (s Step) IsJira() bool { return s.Provider == ProviderJira }

// AsksForJiraIssue reports whether the step works on an issue whose key is
// given when the run starts.
func (s Step) AsksForJiraIssue() bool {
	return s.IsJira() && (s.Action == JiraReadIssue || s.Action == JiraAddComment) && s.Issue == ""
}

// AsksForPullRequest reports whether the step reads a pull request whose
// number is chosen when the run starts.
func (s Step) AsksForPullRequest() bool {
	return s.IsGitHub() && s.Action == ActionReadPullRequest && s.Number == 0
}

// Templates returns the step's fields that may hold placeholders.
func (s Step) Templates() []string {
	return []string{s.Prompt, s.Title, s.Body, s.Head, s.Base, s.Message, s.With["brief"]}
}

// Prerequisites returns the IDs of the steps that step i waits for.
func (d Definition) Prerequisites(i int) []string {
	if needs := d.Steps[i].Needs; needs != nil {
		return slices.Clone(*needs)
	}
	if i == 0 {
		return []string{}
	}
	return []string{d.Steps[i-1].ID}
}

// MaxPromptBytes bounds a brief and every rendered prompt.
const MaxPromptBytes = 1 << 20
