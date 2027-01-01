package handler

import (
	"encoding/json"
	"errors"
	"log"
	"mime"
	"net/http"
	"strings"
	"time"

	"runfoundry/internal/domain/entity"
)

// maxRequestBytes bounds a JSON request body: a brief plus some envelope.
const maxRequestBytes = entity.MaxPromptBytes + 64<<10

type infoResponse struct {
	Live bool `json:"live"`
	// FullAccess is true when provider CLIs run without sandbox or
	// permission checks.
	FullAccess bool `json:"fullAccess"`
	// Providers a chat can use; empty when chats are not served.
	Providers []string `json:"providers"`
	// SignedIn is true when the request has a principal (the local session
	// cookie or the auth token), which preferences and supervision need.
	SignedIn bool `json:"signedIn"`
}

type stepJSON struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Timeout  string `json:"timeout,omitempty"`
	// Retries is the step's own automatic retries; omitted uses the workflow's.
	Retries *int `json:"retries,omitempty"`
	// Model and Effort are an agent step's AI model and reasoning effort.
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	// Skills and Scripts name the library items an agent step uses.
	Skills  []string `json:"skills,omitempty"`
	Scripts []string `json:"scripts,omitempty"`
	// Check is an agent step's check command; Profile the provider profile
	// it runs as; GitHubAccount the gh login it uses.
	Check         string `json:"check,omitempty"`
	Profile       string `json:"profile,omitempty"`
	GitHubAccount string `json:"githubAccount,omitempty"`
	// OnWarning is an agent step's own on_warning ("fail" or "pass").
	OnWarning string `json:"onWarning,omitempty"`
	// Optional marks a step supervise mode may continue past when it fails.
	Optional bool `json:"optional,omitempty"`
	// The GitHub fields describe a GitHub step (provider "github") and are
	// omitted for agent steps. read_pull_request with number 0 asks for one
	// at run start.
	Action string   `json:"action,omitempty"`
	Repo   string   `json:"repo,omitempty"`
	Number int      `json:"number,omitempty"`
	Title  string   `json:"title,omitempty"`
	Body   string   `json:"body,omitempty"`
	Labels []string `json:"labels,omitempty"`
	Head   string   `json:"head,omitempty"`
	Base   string   `json:"base,omitempty"`
	Draft  bool     `json:"draft,omitempty"`
	Reason string   `json:"reason,omitempty"`
	// The Jira fields describe a Jira step (provider "jira"). An empty issue
	// for read_issue or add_comment asks for one at run start.
	Project   string `json:"project,omitempty"`
	Issue     string `json:"issue,omitempty"`
	IssueType string `json:"issueType,omitempty"`
	// The Signal fields describe a Signal step (provider "signal"). An
	// empty groupId with no recipient asks for a group at run start.
	GroupID   string `json:"groupId,omitempty"`
	Recipient string `json:"recipient,omitempty"`
	Message   string `json:"message,omitempty"`
	// Attachments are file names relative to SIGNAL_ATTACHMENTS_DIR.
	Attachments []string `json:"attachments,omitempty"`
	// Uses names the workflow a Run workflow step runs, and Brief is its
	// brief template (empty: the parent's brief). In a run, Group is the Run
	// workflow step a step belongs to.
	Uses  string `json:"uses,omitempty"`
	Brief string `json:"brief,omitempty"`
	Group string `json:"group,omitempty"`
	// Needs lists the steps this one waits for, with the implicit "previous
	// step" of a step without needs spelled out.
	Needs []string `json:"needs"`
}

type workflowJSON struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	Retries int    `json:"retries,omitempty"`
	// OnWarning and Supervisor are the workflow's; omitted when unset.
	OnWarning  string             `json:"onWarning,omitempty"`
	Supervisor *entity.Supervisor `json:"supervisor,omitempty"`
	Steps      []stepJSON         `json:"steps"`
	// RunSteps are the steps a run executes, with each Run workflow step
	// replaced by the workflow it runs; omitted when that changes nothing.
	RunSteps []stepJSON `json:"runSteps,omitempty"`
}

type runSummaryJSON struct {
	ID       string    `json:"id"`
	Title    string    `json:"title,omitempty"`
	Workflow string    `json:"workflow"`
	State    string    `json:"state"`
	Created  time.Time `json:"created"`
}

type logEntryJSON struct {
	Time    time.Time `json:"time"`
	Level   string    `json:"level"`
	Message string    `json:"message"`
}

type attemptJSON struct {
	Step       int            `json:"step"`
	State      string         `json:"state"`
	Output     string         `json:"output"`
	Error      string         `json:"error"`
	StartedAt  *time.Time     `json:"startedAt,omitempty"`
	FinishedAt *time.Time     `json:"finishedAt,omitempty"`
	DurationMs *int64         `json:"durationMs,omitempty"`
	Logs       []logEntryJSON `json:"logs,omitempty"`
	// Instruction is the change the user asked for when this attempt
	// revised the step's output.
	Instruction string `json:"instruction,omitempty"`
	// Profile is the provider profile the attempt ran as.
	Profile string `json:"profile,omitempty"`
	// DeliveryUnknown marks a Signal send that may have been delivered.
	DeliveryUnknown bool `json:"deliveryUnknown,omitempty"`
}

type runJSON struct {
	runSummaryJSON
	Brief string `json:"brief"`
	// Workspace is the local folder every step runs in, if one was chosen.
	Workspace string `json:"workspace,omitempty"`
	// GitHubRepo and PullRequests are what GitHub steps read in this run.
	GitHubRepo   string         `json:"githubRepo,omitempty"`
	PullRequests map[string]int `json:"pullRequests,omitempty"`
	// JiraProject and JiraIssues are what Jira steps use in this run.
	JiraProject string            `json:"jiraProject,omitempty"`
	JiraIssues  map[string]string `json:"jiraIssues,omitempty"`
	// GitHubAccount and Profiles are the accounts the run uses.
	GitHubAccount string            `json:"githubAccount,omitempty"`
	Profiles      map[string]string `json:"profiles,omitempty"`
	// Supervisor is the AI that decides about failed or warning steps;
	// omitted when the run has none.
	Supervisor *entity.Supervisor `json:"supervisor,omitempty"`
	Steps      []stepJSON         `json:"steps"`
	Attempts   []attemptJSON      `json:"attempts"`
	// Blocked lists steps that cannot start because a step they need stopped
	// without succeeding.
	Blocked []string `json:"blocked"`
	// Continuable lists steps whose partial output Continue can pick up.
	Continuable []string `json:"continuable"`
	// Stale lists steps that succeeded on work that has since run again;
	// they run again on Retry or Continue.
	Stale []string `json:"stale"`
	// SignalGroups and SignalAllowWrites are what Signal steps use.
	SignalGroups      map[string]string `json:"signalGroups,omitempty"`
	SignalAllowWrites bool              `json:"signalAllowWrites,omitempty"`
	// SelectedModelID and EffectiveModels are the model snapshot taken when
	// the run started; Supervision is the run's supervision session.
	SelectedModelID string            `json:"selectedModelId,omitempty"`
	EffectiveModels map[string]string `json:"effectiveModels,omitempty"`
	Supervision     *supervisionJSON  `json:"supervision,omitempty"`
	// Fixes are the temporary steps the supervisor added to this run.
	Fixes []runFixJSON `json:"fixes,omitempty"`
}

// runFixJSON is a fix step the supervisor added: Step runs before For.
type runFixJSON struct {
	Step     string `json:"step"`
	For      string `json:"for"`
	Reason   string `json:"reason,omitempty"`
	Promoted bool   `json:"promoted,omitempty"`
}

type startRequest struct {
	Workflow string            `json:"workflow"`
	Inputs   map[string]string `json:"inputs"`
	// Workspace is an optional local folder path for every step of the run.
	Workspace string `json:"workspace"`
	// GitHubRepo is an optional "owner/name" for GitHub steps.
	GitHubRepo string `json:"githubRepo"`
	// PullRequests maps GitHub step IDs to pull request numbers, for steps
	// whose workflow leaves the number to the run.
	PullRequests map[string]int `json:"pullRequests"`
	// JiraProject is an optional project key for Jira steps that create
	// issues, and JiraIssues maps Jira step IDs to issue keys, for steps
	// whose workflow leaves the issue to the run.
	JiraProject string            `json:"jiraProject"`
	JiraIssues  map[string]string `json:"jiraIssues"`
	// GitHubAccount is the gh login the run uses; empty uses gh's active
	// account. Profiles maps providers to the profile the run uses.
	GitHubAccount string            `json:"githubAccount"`
	Profiles      map[string]string `json:"profiles"`
	// SignalGroups maps Signal step IDs to base64 group IDs, for steps whose
	// workflow leaves the group to the run. SignalAllowWrites confirms live
	// sends; it is ignored in demo mode.
	SignalGroups      map[string]string `json:"signalGroups"`
	SignalAllowWrites bool              `json:"signalAllowWrites"`
	// Supervise turns the supervisor on (true) or off (false) for the run;
	// absent uses the default, which is on.
	Supervise *bool `json:"supervise"`
	// ModelID is an optional public model ID from /api/models; absent uses
	// the caller's saved preference.
	ModelID string `json:"modelId"`
	// ChatID with Supervise true runs the chat's supervision policy: the
	// backend snapshots it (SupervisionConfigRevision, when set, must be
	// the chat's current revision) and supervises the run with it.
	ChatID                    string `json:"chatId"`
	SupervisionConfigRevision *int64 `json:"supervisionConfigRevision"`
	// Supervision with Supervise true is an inline supervision policy
	// (without a chat): it is validated against the workflow before the
	// run starts and snapshotted for the run. It cannot be combined with
	// chatId.
	Supervision json.RawMessage `json:"supervision"`
}

// startResponse keeps the original {"id"} envelope and adds the run's
// model snapshot and supervision.
type startResponse struct {
	ID              string            `json:"id"`
	Status          string            `json:"status,omitempty"`
	SelectedModelID string            `json:"selectedModelId,omitempty"`
	EffectiveModels map[string]string `json:"effectiveModels,omitempty"`
	Supervision     *supervisionJSON  `json:"supervision,omitempty"`
	// Execution is the supervised execution of a run started with a chat's
	// supervision policy.
	Execution *executionJSON `json:"execution,omitempty"`
}

func (h *handler) info(w http.ResponseWriter, r *http.Request) {
	info := infoResponse{Live: h.live, FullAccess: h.fullAccess, Providers: []string{}, SignedIn: principalOf(r) != ""}
	if h.chats != nil {
		info.Providers = h.chats.Providers()
	}
	writeJSON(w, http.StatusOK, info)
}

func (h *handler) listRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := h.service.List()
	if err != nil {
		actionError(w, err)
		return
	}
	summaries := make([]runSummaryJSON, 0, len(runs))
	for _, run := range runs {
		summaries = append(summaries, toRunSummaryJSON(run))
	}
	writeJSON(w, http.StatusOK, summaries)
}

func (h *handler) startRun(w http.ResponseWriter, r *http.Request) {
	var request startRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	if h.workflows == nil {
		writeError(w, http.StatusBadRequest, "choose a workflow")
		return
	}
	definition, err := h.workflows.Get(request.Workflow)
	if err != nil {
		writeError(w, http.StatusBadRequest, "choose a workflow")
		return
	}
	brief := request.Inputs["brief"]
	if strings.TrimSpace(brief) == "" || len(brief) > entity.MaxPromptBytes {
		writeError(w, http.StatusBadRequest, "brief must be non-empty and at most 1 MiB")
		return
	}
	var model *entity.ModelSelection
	if h.preferences != nil {
		model, err = h.preferences.Resolve(r.Context(), principalOf(r), request.ModelID)
		if err != nil {
			apiError(w, err)
			return
		}
	} else if request.ModelID != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, codeInvalidModel, "model selection is not available")
		return
	}
	// A chat's supervision policy is resolved and checked against the
	// workflow before the run starts, and replaces the AI supervisor.
	var policy *entity.StoredSupervisionConfig
	supervise := request.Supervise != nil && *request.Supervise
	if present(request.Supervision) && !h.permit(w, r, entity.PermPolicyWrite, "run", "") {
		return // an inline policy is new policy, not an approved one
	}
	if supervise && !h.permit(w, r, entity.PermSupervisionActivate, "run", "") {
		return
	}
	if present(request.Supervision) {
		switch {
		case h.executions == nil:
			writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "supervise mode is not available")
			return
		case request.ChatID != "" || request.SupervisionConfigRevision != nil:
			writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "send either chatId or supervision, not both")
			return
		case !supervise:
			writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "supervision needs supervise: true")
			return
		}
		config, err := h.executions.PrepareChatConfig(r.Context(), principalOf(r), request.Supervision)
		if err != nil {
			apiError(w, err)
			return
		}
		if !config.Enabled {
			writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "the supervision policy is disabled")
			return
		}
		// Check workflow step references before anything runs.
		validation, err := h.executions.Validate(r.Context(), request.Workflow, request.Supervision)
		if err != nil {
			apiError(w, err)
			return
		}
		if !validation.Valid {
			apiError(w, &entity.PolicyError{Issues: validation.Errors})
			return
		}
		policy = &entity.StoredSupervisionConfig{Config: config}
	}
	if request.ChatID != "" || request.SupervisionConfigRevision != nil {
		switch {
		case h.executions == nil || h.chats == nil:
			writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "supervise mode is not available")
			return
		case request.ChatID == "":
			writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "supervisionConfigRevision needs chatId")
			return
		case !supervise && request.SupervisionConfigRevision != nil:
			writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "supervisionConfigRevision needs supervise: true")
			return
		}
		if supervise {
			if _, err := h.chats.Get(request.ChatID); err != nil {
				apiError(w, err)
				return
			}
			revision := int64(0)
			if request.SupervisionConfigRevision != nil {
				revision = *request.SupervisionConfigRevision
			}
			stored, err := h.executions.ResolveRunConfig(r.Context(), principalOf(r), request.ChatID, revision, definition)
			if err != nil {
				apiError(w, err)
				return
			}
			policy = &stored
		}
	}
	id, err := h.service.StartWith(definition, entity.RunInput{
		Model: model,
		Brief: brief, Workspace: request.Workspace,
		GitHubRepo: request.GitHubRepo, PullRequests: request.PullRequests,
		JiraProject: request.JiraProject, JiraIssues: request.JiraIssues,
		GitHubAccount: request.GitHubAccount, Profiles: request.Profiles,
		SignalGroups: request.SignalGroups, SignalAllowWrites: request.SignalAllowWrites,
		Supervise:    supervise && policy == nil,
		Unsupervised: (request.Supervise != nil && !*request.Supervise) || policy != nil,
		// A supervised run is stored on hold: no step may start before its
		// policy snapshot and checkpoint are stored.
		Hold: policy != nil,
	})
	if err != nil {
		if isModelError(err) {
			apiError(w, err)
		} else {
			actionError(w, err)
		}
		return
	}
	response := startResponse{ID: id}
	if policy != nil {
		execution, _, err := h.executions.Attach(r.Context(), principalOf(r), id, *policy)
		if err != nil {
			// The run is still on hold, so no step ran: discard it rather
			// than run it without the supervision it was started with.
			if cerr := h.service.Cancel(id); cerr != nil && !errors.Is(cerr, entity.ErrState) {
				log.Printf("cancel run %s after its supervision failed to start: %v", id, cerr)
			}
			apiError(w, err)
			return
		}
		// Supervision is stored: release the run.
		if err := h.service.Resume(id); err != nil {
			if run, gerr := h.service.Get(id); gerr != nil || run.State != entity.Running {
				// Released already counts (startup recovery may have done
				// it); otherwise stop it so it never runs half set up.
				if cerr := h.service.Cancel(id); cerr != nil && !errors.Is(cerr, entity.ErrState) {
					log.Printf("cancel run %s after it could not be released: %v", id, cerr)
				}
				actionError(w, err)
				return
			}
		}
		result := h.executionView(r, execution)
		response.Execution = &result
		if request.ChatID != "" && h.chats != nil {
			if err := h.chats.LinkRun(request.ChatID, id); err != nil {
				log.Printf("link chat %s to supervised run %s: %v", request.ChatID, id, err)
			}
		}
	}
	if h.preferences == nil && h.supervision == nil && policy == nil {
		writeJSON(w, http.StatusCreated, response)
		return
	}
	if run, err := h.service.Get(id); err == nil {
		response.Status = string(run.State)
		response.SelectedModelID, response.EffectiveModels = run.SelectedModelID, run.EffectiveModels
		response.Supervision = h.supervisionOf(r, id)
	}
	writeJSON(w, http.StatusCreated, response)
}

func (h *handler) getRun(w http.ResponseWriter, r *http.Request) {
	run, err := h.service.Get(r.PathValue("id"))
	if err != nil {
		actionError(w, err)
		return
	}
	result := toRunJSON(run)
	result.Supervision = h.supervisionOf(r, run.ID)
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) cancelRun(w http.ResponseWriter, r *http.Request) {
	if h.guardRunControl(w, r, "cancel") {
		return
	}
	if err := h.service.Cancel(r.PathValue("id")); err != nil {
		actionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) pauseRun(w http.ResponseWriter, r *http.Request) {
	if h.guardRunControl(w, r, "pause") {
		return
	}
	if err := h.service.Pause(r.PathValue("id")); err != nil {
		actionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) resumeRun(w http.ResponseWriter, r *http.Request) {
	if h.guardRunControl(w, r, "resume") {
		return
	}
	if err := h.service.Resume(r.PathValue("id")); err != nil {
		actionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) retryRun(w http.ResponseWriter, r *http.Request) {
	if h.guardRunControl(w, r, "retry") {
		return
	}
	// ?step= retries that one step and the steps that need it; without it,
	// every unfinished step. ?resendSignal=true confirms sending a Signal
	// message again that was, or may have been, delivered already.
	// The confirmation is strict: anything but "true" or "false" is
	// refused rather than read as no, and it only applies to one step.
	query := r.URL.Query()
	resend := false
	if values, ok := query["resendSignal"]; ok {
		if len(values) != 1 || (values[0] != "true" && values[0] != "false") {
			writeError(w, http.StatusBadRequest, "resendSignal must be true or false")
			return
		}
		resend = values[0] == "true"
	}
	retry := h.service.Retry
	if step := query.Get("step"); step != "" {
		retry = func(id string) error { return h.service.RetryStep(id, step, resend) }
	} else if resend {
		writeError(w, http.StatusBadRequest, "resendSignal confirms one Signal step; retry it with ?step=")
		return
	}
	if err := retry(r.PathValue("id")); err != nil {
		actionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type reviseRequest struct {
	Step    string `json:"step"`
	Message string `json:"message"`
}

// reviseStep asks a succeeded agent step to change its output as the message
// says; the steps that need it run again after it.
func (h *handler) reviseStep(w http.ResponseWriter, r *http.Request) {
	if h.guardRunControl(w, r, "revise") {
		return
	}
	var request reviseRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	if err := h.service.Revise(r.PathValue("id"), request.Step, request.Message); err != nil {
		actionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) exportRun(w http.ResponseWriter, r *http.Request) {
	run, err := h.service.Get(r.PathValue("id"))
	if err != nil {
		actionError(w, err)
		return
	}
	markdown, err := run.Markdown()
	if err != nil {
		actionError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": run.Definition.ID + ".md"}))
	if _, err := w.Write([]byte(markdown)); err != nil {
		log.Print(err)
	}
}

func (h *handler) toWorkflowJSON(definition entity.Definition) workflowJSON {
	result := workflowJSON{ID: definition.ID, Version: definition.Version, Retries: definition.Retries,
		OnWarning: definition.OnWarning, Supervisor: definition.Supervisor, Steps: toStepsJSON(definition)}
	if definition.UsesWorkflows() {
		// A workflow that cannot expand still lists; starting it reports why.
		if expanded, err := h.service.Expand(definition); err == nil {
			result.RunSteps = toStepsJSON(expanded)
		}
	}
	return result
}

func toStepsJSON(definition entity.Definition) []stepJSON {
	result := make([]stepJSON, len(definition.Steps))
	for i, step := range definition.Steps {
		result[i] = stepJSON{
			ID: step.ID, Provider: step.Provider, Timeout: step.Timeout, Needs: definition.Prerequisites(i),
			Retries: step.Retries, Model: step.Model, Effort: step.Effort, Skills: step.Skills, Scripts: step.Scripts,
			Check: step.Check, Profile: step.Profile, GitHubAccount: step.GitHubAccount, OnWarning: step.OnWarning, Optional: step.Optional,
			Action: step.Action, Repo: step.Repo, Number: step.Number, Title: step.Title, Body: step.Body,
			Labels: step.Labels, Head: step.Head, Base: step.Base, Draft: step.Draft, Reason: step.Reason,
			Project: step.Project, Issue: step.Issue, IssueType: step.IssueType,
			GroupID: step.GroupID, Recipient: step.Recipient, Message: step.Message, Attachments: step.Attachments,
			Uses: step.Uses, Brief: step.With["brief"], Group: step.Group,
		}
	}
	return result
}

func toRunSummaryJSON(run entity.Run) runSummaryJSON {
	return runSummaryJSON{ID: run.ID, Title: run.Title, Workflow: run.Definition.ID, State: string(run.State), Created: run.Created}
}

func toRunJSON(run entity.Run) runJSON {
	attempts := make([]attemptJSON, len(run.Attempts))
	for i, attempt := range run.Attempts {
		item := attemptJSON{
			Step:        attempt.Step,
			State:       string(attempt.State),
			Output:      attempt.Output,
			Error:       attempt.Error,
			Instruction: attempt.Instruction,
			Profile:     attempt.Profile,

			DeliveryUnknown: attempt.DeliveryUnknown,
		}
		if !attempt.StartedAt.IsZero() {
			t := attempt.StartedAt
			item.StartedAt = &t
		}
		if !attempt.FinishedAt.IsZero() {
			t := attempt.FinishedAt
			item.FinishedAt = &t
		}
		if !attempt.StartedAt.IsZero() && !attempt.FinishedAt.IsZero() {
			ms := attempt.FinishedAt.Sub(attempt.StartedAt).Milliseconds()
			if ms < 0 {
				ms = 0
			}
			item.DurationMs = &ms
		}
		if len(attempt.Logs) > 0 {
			logs := make([]logEntryJSON, len(attempt.Logs))
			for j, entry := range attempt.Logs {
				logs[j] = logEntryJSON{Time: entry.Time, Level: entry.Level, Message: entry.Message}
			}
			item.Logs = logs
		}
		attempts[i] = item
	}
	blocked := []string{}
	for i, isBlocked := range run.Blocked() {
		if isBlocked {
			blocked = append(blocked, run.Definition.Steps[i].ID)
		}
	}
	stale := []string{}
	for i, isStale := range run.Stale() {
		if isStale {
			stale = append(stale, run.Definition.Steps[i].ID)
		}
	}
	continuable := []string{}
	if run.State == entity.Failed || run.State == entity.Interrupted || run.State == entity.Paused {
		partials := run.ContinuablePartials()
		for i, step := range run.Definition.Steps {
			if _, ok := partials[i]; ok {
				continuable = append(continuable, step.ID)
			}
		}
	}
	return runJSON{
		runSummaryJSON: toRunSummaryJSON(run),
		Brief:          run.Brief,
		Workspace:      run.Workspace,
		GitHubRepo:     run.GitHubRepo,
		GitHubAccount:  run.GitHubAccount,
		Supervisor:     run.EffectiveSupervisor(),
		Profiles:       run.Profiles,
		PullRequests:   run.PullRequests,
		JiraProject:    run.JiraProject,
		JiraIssues:     run.JiraIssues,
		Steps:          toStepsJSON(run.Definition),
		Attempts:       attempts,
		Blocked:        blocked,
		Continuable:    continuable,
		Stale:          stale,

		SignalGroups:      run.SignalGroups,
		SignalAllowWrites: run.SignalAllowWrites,
		SelectedModelID:   run.SelectedModelID,
		EffectiveModels:   run.EffectiveModels,
		Fixes:             toRunFixesJSON(run.Fixes),
	}
}

// decodeJSON reads a JSON request body into value. On failure it writes the
// error response and returns false.
func decodeJSON(w http.ResponseWriter, r *http.Request, value any) bool {
	// Requiring JSON also keeps plain cross-site HTML forms from changing state.
	if mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mediaType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "send the request as application/json")
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "request body is too large")
		} else {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
		}
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Print(err)
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func actionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, entity.ErrNotFound), errors.Is(err, entity.ErrChatNotFound), errors.Is(err, entity.ErrWorkflowNotFound),
		errors.Is(err, entity.ErrLibraryNotFound), errors.Is(err, entity.ErrProfileNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, entity.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, entity.ErrBusy), errors.Is(err, entity.ErrChatBusy), errors.Is(err, entity.ErrState),
		errors.Is(err, entity.ErrWorkflowExists), errors.Is(err, entity.ErrWorkflowReadOnly):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, entity.ErrGitHubUnavailable), errors.Is(err, entity.ErrJiraUnavailable), errors.Is(err, entity.ErrSignalUnavailable):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	default:
		log.Print(err)
		writeError(w, http.StatusInternalServerError, "workflow operation failed")
	}
}

func toRunFixesJSON(fixes []entity.RunFix) []runFixJSON {
	out := make([]runFixJSON, len(fixes))
	for i, fix := range fixes {
		out[i] = runFixJSON(fix)
	}
	return out
}
