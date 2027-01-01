package models

import "time"

// The JSON field names are the stored format. Keep them stable so existing
// databases stay readable when domain entities change.

type Run struct {
	ID         string
	Title      string `json:",omitempty"`
	Definition Definition
	Brief      string
	Workspace  string `json:",omitempty"`
	GitHubRepo string `json:",omitempty"`
	// PullRequests maps GitHub step IDs to pull request numbers.
	PullRequests map[string]int `json:",omitempty"`
	// JiraProject and JiraIssues are the Jira project key and issue keys
	// (by Jira step ID) given when the run started.
	JiraProject string            `json:",omitempty"`
	JiraIssues  map[string]string `json:",omitempty"`
	// GitHubAccount is the gh login the run uses; Profiles maps providers to
	// the profile the run uses for them. Both are omitted when unset.
	GitHubAccount string            `json:",omitempty"`
	Profiles      map[string]string `json:",omitempty"`
	// SignalGroups maps Signal step IDs to the base64 group IDs chosen when
	// the run started, and SignalAllowWrites is whether the user confirmed
	// live sends. The confirmation alone never sends: the app must run live.
	SignalGroups      map[string]string `json:",omitempty"`
	SignalAllowWrites bool              `json:",omitempty"`
	// Supervise is true when the run was started with the supervisor on,
	// Unsupervised when it was turned off.
	Supervise    bool `json:",omitempty"`
	Unsupervised bool `json:",omitempty"`
	// Fixes are the temporary steps the supervisor added; absent for runs
	// without any.
	Fixes []RunFix `json:",omitempty"`
	// SelectedModelID and EffectiveModels are the model snapshot taken
	// when the run started; absent for older runs.
	SelectedModelID string            `json:",omitempty"`
	EffectiveModels map[string]string `json:",omitempty"`
	State           string
	Created         time.Time
}

type RunFix struct {
	Step     string
	For      string
	Reason   string `json:",omitempty"`
	Promoted bool   `json:",omitempty"`
}

type Definition struct {
	Version int
	ID      string
	Mode    string `json:",omitempty"`
	Retries int    `json:",omitempty"`
	// OnWarning and Supervisor are omitted when unset.
	OnWarning  string      `json:",omitempty"`
	Supervisor *Supervisor `json:",omitempty"`
	Steps      []Step
}

type Supervisor struct {
	Provider         string `json:",omitempty"`
	Profile          string `json:",omitempty"`
	Model            string `json:",omitempty"`
	Effort           string `json:",omitempty"`
	MaxInterventions int    `json:",omitempty"`
}

type Step struct {
	ID                string
	Provider          string
	Prompt            string
	Timeout           string
	ResponseStructure string `json:",omitempty"`
	// Needs is omitted for steps that follow the previous step.
	Needs *[]string `json:",omitempty"`
	// Retries, Model and Effort are omitted when unset.
	Retries  *int     `json:",omitempty"`
	Model    string   `json:",omitempty"`
	Effort   string   `json:",omitempty"`
	Skills   []string `json:",omitempty"`
	Scripts  []string `json:",omitempty"`
	When     string   `json:",omitempty"`
	Approval bool     `json:",omitempty"`
	// Check, Profile and GitHubAccount are omitted when unset.
	Check         string `json:",omitempty"`
	Profile       string `json:",omitempty"`
	GitHubAccount string `json:",omitempty"`
	OnWarning     string `json:",omitempty"`
	Optional      bool   `json:",omitempty"`
	// The GitHub fields are omitted for agent steps. They must stay in the
	// order of entity.Step, which the repository converts directly.
	Action string   `json:",omitempty"`
	Repo   string   `json:",omitempty"`
	Number int      `json:",omitempty"`
	Title  string   `json:",omitempty"`
	Body   string   `json:",omitempty"`
	Labels []string `json:",omitempty"`
	Head   string   `json:",omitempty"`
	Base   string   `json:",omitempty"`
	Draft  bool     `json:",omitempty"`
	Reason string   `json:",omitempty"`
	// The Jira fields are omitted for other steps.
	Project   string `json:",omitempty"`
	Issue     string `json:",omitempty"`
	IssueType string `json:",omitempty"`
	// The Signal fields are omitted for other steps.
	GroupID   string `json:",omitempty"`
	Recipient string `json:",omitempty"`
	Message   string `json:",omitempty"`
	// Attachments are file names relative to the attachments folder.
	Attachments []string `json:",omitempty"`
	// Uses, With and Group are set for Run workflow steps and the steps they
	// ran; With is empty once a run has started.
	Uses  string            `json:",omitempty"`
	With  map[string]string `json:",omitempty"`
	Group string            `json:",omitempty"`
}

type LogEntry struct {
	Time    time.Time
	Level   string
	Message string
}

type Attempt struct {
	Step       int
	State      string
	Output     string
	Error      string
	StartedAt  time.Time  `json:",omitempty"`
	FinishedAt time.Time  `json:",omitempty"`
	Logs       []LogEntry `json:",omitempty"`
	SessionID  string     `json:",omitempty"`
	// Instruction is the user's revision request for this attempt.
	Instruction string `json:",omitempty"`
	// Profile is the provider profile the attempt ran as.
	Profile string `json:",omitempty"`
	// DeliveryUnknown marks a Signal send that may have been delivered.
	DeliveryUnknown bool `json:",omitempty"`
}
