package services

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

var (
	// modelName is a model ID a CLI accepts, such as claude-opus-5-5 or
	// gemini-4-neon-medium. It may not start with "-", so it is never a flag.
	modelName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/\[\]-]{0,99}$`)
	identifier  = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
	placeholder = regexp.MustCompile(`\{\{\s*([^{}]*?)\s*\}\}`)
)

// partialSaveInterval is how often a running attempt's text is saved, so a
// crash or timeout keeps most of it without a database write per word.
const partialSaveInterval = time.Second

// DefaultMaxParallel is how many steps of a run may call providers at once
// unless WithMaxParallel says otherwise.
const DefaultMaxParallel = 4

type RunService struct {
	runner *Runner
	// diagnosisRunner runs supervise mode's AI-assisted diagnosis; see
	// WithDiagnosisRunner.
	diagnosisRunner *Runner
	log             *slog.Logger
	feed            *feed
	repository      ports.RunRepository
	maxParallel     int
	// retryDelay is how long to wait before automatic retry n (1-based) of
	// a failed step.
	retryDelay func(n int) time.Duration
	// runFolders, when set, is where runs without a workspace get a folder of
	// their own that every step shares and that is kept afterwards, so work
	// survives a failure and Retry or Continue pick it up. Empty keeps the
	// temporary folder per step.
	runFolders string
	// titler writes run titles from briefs; nil keeps the brief's start.
	titler TitleFunc
	// titles holds AI titles of runs that are executing, so the executing
	// copy of the run saves with its new title.
	titles map[string]string
	// github reads pull requests for GitHub steps; nil rejects them.
	github ports.GitHub
	// jira reads and writes Jira for Jira steps; nil rejects them.
	jira ports.Jira
	// signal sends messages for Signal steps; nil rejects them. signalLive
	// is true when this process may really send (live mode); runs must
	// also confirm it.
	signal     ports.Signal
	signalLive bool
	// signalAttachments is the only folder Signal steps attach files from;
	// empty refuses attachments.
	signalAttachments string
	// workflows finds the workflows Run workflow steps run; nil rejects them.
	workflows entity.WorkflowLookup
	// commands runs step checks; nil skips them and always calls the agent.
	commands ports.Commands
	// profiles holds the provider profiles steps run as; nil rejects them.
	profiles ports.Profiles
	// stepStatus asks every agent to end its reply with a STEP_STATUS line.
	stepStatus bool
	// defaultSupervisor supervises runs that do not opt out.
	defaultSupervisor bool
	mu                sync.Mutex
	active            map[string]*activeRun
	// library holds the skills and scripts steps may use; toolsDir is where
	// they are written for the CLIs.
	library    ports.Library
	toolsDir   string
	closed     bool
	storageErr error
}

// activeRun holds the runtime controls of one executing run.
type activeRun struct {
	cancel context.CancelFunc
	done   chan struct{}
	// retryNow asks the run to retry one of its failed steps while its
	// other steps keep running.
	retryNow chan retryRequest
	// superviseNow asks the run to turn its supervisor on.
	superviseNow chan chan error
	// pausing makes the run stop as paused instead of canceled.
	pausing bool
}

// RunOption configures a RunService.
type RunOption func(*RunService)

// WithGitHub lets workflows use GitHub steps, read through github.
func WithGitHub(github ports.GitHub) RunOption {
	return func(s *RunService) { s.github = github }
}

// WithCommands lets agent steps run their check command before and after
// the agent.
func WithCommands(commands ports.Commands) RunOption {
	return func(s *RunService) { s.commands = commands }
}

// WithStepStatus asks every agent step to end its reply with
// "STEP_STATUS: DONE | WARNING | FAILED", so unfinished work fails the step
// instead of passing as a success.
func WithStepStatus() RunOption {
	return func(s *RunService) { s.stepStatus = true }
}

// WithDefaultSupervisor turns the supervisor on for every run that does not
// turn it off, when its provider (claude) is available.
func WithDefaultSupervisor() RunOption {
	return func(s *RunService) { s.defaultSupervisor = true }
}

// WithProfiles lets steps and runs choose provider profiles (accounts).
func WithProfiles(profiles ports.Profiles) RunOption {
	return func(s *RunService) { s.profiles = profiles }
}

// WithRunFolders gives every run started without a workspace a kept folder
// under dir, cloned from the run's GitHub repository when it has one.
func WithRunFolders(dir string) RunOption {
	return func(s *RunService) { s.runFolders = dir }
}

// WithTitler names new runs with short AI-written titles.
func WithTitler(titler TitleFunc) RunOption {
	return func(s *RunService) { s.titler = titler }
}

// WithDiagnosisRunner makes supervise mode's AI-assisted diagnosis use
// runner instead of the steps' runner. The diagnosis reads untrusted
// failure evidence, so it must run on providers that are constrained
// independently of the run (sandboxed, read-only, tools off without a
// workspace): never on full-access providers. Without this option the
// diagnosis refuses to run (it is inconclusive and the failure pauses).
func WithDiagnosisRunner(runner *Runner) RunOption {
	return func(s *RunService) { s.diagnosisRunner = runner }
}

// WithMaxParallel limits how many steps of a run call providers at the same
// time. Values below 1 keep the default.
func WithMaxParallel(n int) RunOption {
	return func(s *RunService) {
		if n >= 1 {
			s.maxParallel = n
		}
	}
}

// NewRunService marks runs left running by a previous process as interrupted.
// A nil logger uses slog.Default().
func NewRunService(runner *Runner, repository ports.RunRepository, logger *slog.Logger, options ...RunOption) (ports.RunService, error) {
	if logger == nil {
		logger = slog.Default()
	}
	runs, err := repository.List()
	if err != nil {
		return nil, err
	}
	service := &RunService{runner: runner, log: logger, feed: newFeed(), repository: repository, maxParallel: DefaultMaxParallel, retryDelay: defaultRetryDelay,
		titles: make(map[string]string), active: make(map[string]*activeRun)}
	for _, option := range options {
		option(service)
	}
	for _, run := range runs {
		if run.State == entity.Running {
			run, err = repository.Get(run.ID)
			if err != nil {
				return nil, err
			}
			run.State = entity.Interrupted
			// Keep the partial output saved before the stop; Continue can use it.
			for i, attempt := range run.Attempts {
				if attempt.State != entity.Running {
					continue
				}
				run.FinishAttempt(i, entity.Interrupted, attempt.Output, "application stopped")
				// A live Signal send cut off by the stop may have been
				// delivered. A preview sent nothing, so it may run again.
				if step := attempt.Step; step >= 0 && step < len(run.Definition.Steps) &&
					run.Definition.Steps[step].IsSignal() && entity.SignalWritesAllowed(service.signalLive, run.SignalAllowWrites) {
					run.Attempts[i].DeliveryUnknown = true
				}
			}
			if err := repository.Save(run); err != nil {
				return nil, err
			}
			logger.Warn("run interrupted by previous shutdown", "run", run.ID, "workflow", run.Definition.ID)
		}
	}
	return service, nil
}

func (s *RunService) Validate(def entity.Definition) error {
	return s.ValidateWith(def, s.workflows)
}

func (s *RunService) ValidateWith(def entity.Definition, lookup entity.WorkflowLookup) error {
	if err := s.validateSupervision(def); err != nil {
		return err
	}
	if err := s.validateSteps(def, false); err != nil {
		return err
	}
	if !def.UsesWorkflows() {
		return nil
	}
	expanded, err := expand(def, lookup)
	if err != nil {
		return err
	}
	return s.validateSteps(expanded, true)
}

// validateSteps checks one definition. expanded is true for the definition a
// run executes, where Run workflow steps have been replaced by the steps of
// the workflows they run.
func (s *RunService) validateSteps(def entity.Definition, expanded bool) error {
	limit := 100
	if expanded {
		limit = maxExpandedSteps
	}
	if def.Version != 1 || !identifier.MatchString(def.ID) || len(def.Steps) == 0 || len(def.Steps) > limit {
		return errors.New("workflow requires version 1, a valid ID, and 1 to 100 steps")
	}
	if def.Retries < 0 || def.Retries > entity.MaxRetries {
		return fmt.Errorf("workflow retries must be between 0 and %d", entity.MaxRetries)
	}
	listed := make(map[string]bool, len(def.Steps))
	for _, step := range def.Steps {
		listed[step.ID] = true
	}
	index := make(map[string]int, len(def.Steps))
	// ancestors[i] holds every step that step i waits for, directly or not:
	// the steps whose outputs are certain to exist when it starts.
	ancestors := make([]map[string]bool, len(def.Steps))
	for i, step := range def.Steps {
		if _, duplicate := index[step.ID]; duplicate || !validStepID(step, expanded) {
			return fmt.Errorf("invalid or duplicate step %q", step.ID)
		}
		if err := s.validateKind(step, expanded); err != nil {
			return err
		}
		if _, err := stepTimeout(step); err != nil {
			return err
		}
		if err := validateModel(step); err != nil {
			return err
		}
		if err := s.validateLibrary(step); err != nil {
			return err
		}
		if step.Retries != nil && (*step.Retries < 0 || *step.Retries > entity.MaxRetries) {
			return fmt.Errorf("step %q: retries must be between 0 and %d", step.ID, entity.MaxRetries)
		}
		ancestors[i] = make(map[string]bool)
		needed := make(map[string]bool)
		for _, need := range def.Prerequisites(i) {
			j, ok := index[need]
			switch {
			case need == step.ID:
				return fmt.Errorf("step %q cannot need itself", step.ID)
			case !ok && listed[need]:
				return fmt.Errorf("step %q needs %q, which must be listed before it", step.ID, need)
			case !ok:
				return fmt.Errorf("step %q needs unknown step %q", step.ID, need)
			case needed[need]:
				return fmt.Errorf("step %q lists %q in needs more than once", step.ID, need)
			}
			needed[need] = true
			ancestors[i][need] = true
			for id := range ancestors[j] {
				ancestors[i][id] = true
			}
		}
		for _, template := range step.Templates() {
			if err := checkPlaceholders(step.ID, template, ancestors[i]); err != nil {
				return err
			}
		}
		index[step.ID] = i
	}
	return nil
}

// checkPlaceholders checks the placeholders of one template field of step id:
// each must name the brief or the output of a step it waits for.
func checkPlaceholders(id, template string, ancestors map[string]bool) error {
	for _, match := range placeholder.FindAllStringSubmatch(template, -1) {
		if match[1] == "input.brief" {
			continue
		}
		step, isStep := strings.CutPrefix(match[1], "steps.")
		step, isOutput := strings.CutSuffix(step, ".output")
		if !isStep || !isOutput || step == "" {
			return fmt.Errorf("step %q has invalid reference %q", id, match[1])
		}
		if !ancestors[step] {
			return fmt.Errorf("step %q has invalid reference %q: it can only use outputs of steps it needs, directly or indirectly", id, match[1])
		}
	}
	remainder := placeholder.ReplaceAllString(template, "")
	if strings.Contains(remainder, "{{") || strings.Contains(remainder, "}}") {
		return fmt.Errorf("step %q has a malformed placeholder", id)
	}
	return nil
}

// validateKind checks the fields that depend on what the step does.
func (s *RunService) validateKind(step entity.Step, expanded bool) error {
	if err := validateStepExtras(step); err != nil {
		return err
	}
	if step.Uses != "" {
		return validateUses(step, expanded)
	}
	if step.IsGitHub() {
		return s.validateGitHub(step)
	}
	if !step.IsSignal() && (step.GroupID != "" || step.Recipient != "" || step.Message != "" || len(step.Attachments) != 0) {
		return fmt.Errorf("step %q: group_id, recipient and message are only for provider %q", step.ID, entity.ProviderSignal)
	}
	if step.IsJira() {
		return s.validateJira(step)
	}
	if step.IsSignal() {
		return s.validateSignal(step)
	}
	if strings.TrimSpace(step.Prompt) == "" {
		return fmt.Errorf("invalid or duplicate step %q", step.ID)
	}
	if s.runner.providers[step.Provider] == nil {
		return fmt.Errorf("step %q uses unknown provider %q", step.ID, step.Provider)
	}
	if step.Action != "" || step.Repo != "" || step.Number != 0 || step.Title != "" || step.Body != "" ||
		len(step.Labels) != 0 || step.Head != "" || step.Base != "" || step.Draft || step.Reason != "" {
		return fmt.Errorf("step %q: action, repo, number, title, body, labels, head, base, draft and reason are only for providers %q and %q",
			step.ID, entity.ProviderGitHub, entity.ProviderJira)
	}
	if step.Project != "" || step.Issue != "" || step.IssueType != "" {
		return fmt.Errorf("step %q: project, issue and issue_type are only for provider %q", step.ID, entity.ProviderJira)
	}
	return nil
}

// validateSupervision checks on_warning and the supervisor of def.
func (s *RunService) validateSupervision(def entity.Definition) error {
	valid := func(value string) bool {
		return value == "" || value == entity.WarningFail || value == entity.WarningPass
	}
	if !valid(def.OnWarning) {
		return fmt.Errorf("on_warning must be %q or %q", entity.WarningFail, entity.WarningPass)
	}
	for _, step := range def.Steps {
		if step.OnWarning == "" {
			continue
		}
		if !valid(step.OnWarning) {
			return fmt.Errorf("step %q: on_warning must be %q or %q", step.ID, entity.WarningFail, entity.WarningPass)
		}
		if step.Uses != "" || step.IsGitHub() || step.IsJira() || step.IsSignal() {
			return fmt.Errorf("step %q: on_warning is only for agent steps", step.ID)
		}
	}
	if def.Supervisor == nil {
		return nil
	}
	return s.validateSupervisor(*def.Supervisor)
}

func (s *RunService) validateSupervisor(supervisor entity.Supervisor) error {
	provider := cmp.Or(supervisor.Provider, defaultSupervisorProvider)
	if s.runner.providers[provider] == nil {
		return fmt.Errorf("supervisor uses unknown provider %q", provider)
	}
	if supervisor.Profile != "" && !entity.ValidProfileName(supervisor.Profile) {
		return fmt.Errorf("supervisor has an invalid profile name %q", supervisor.Profile)
	}
	if supervisor.Model != "" && !modelName.MatchString(supervisor.Model) {
		return fmt.Errorf("supervisor has an invalid model %q", supervisor.Model)
	}
	if supervisor.Effort != "" && !slices.Contains(efforts, supervisor.Effort) {
		return fmt.Errorf("supervisor effort must be one of %s", strings.Join(efforts, ", "))
	}
	if supervisor.MaxInterventions < 0 || supervisor.MaxInterventions > entity.MaxInterventions {
		return fmt.Errorf("supervisor max_interventions must be between 0 and %d", entity.MaxInterventions)
	}
	return nil
}

// maxCheckBytes bounds a step's check command.
const maxCheckBytes = 4 << 10

// validateStepExtras checks check, profile and github_account: check and
// profile are only for agent steps, github_account for agent and GitHub steps.
func validateStepExtras(step entity.Step) error {
	agent := step.Uses == "" && !step.IsGitHub() && !step.IsJira() && !step.IsSignal()
	if step.Check != "" {
		if !agent {
			return fmt.Errorf("step %q: check is only for agent steps", step.ID)
		}
		if strings.TrimSpace(step.Check) == "" || len(step.Check) > maxCheckBytes || strings.ContainsRune(step.Check, 0) {
			return fmt.Errorf("step %q: check must be a shell command of at most 4 KiB", step.ID)
		}
	}
	if step.Profile != "" {
		if !agent {
			return fmt.Errorf("step %q: profile is only for agent steps", step.ID)
		}
		if !entity.ValidProfileName(step.Profile) {
			return fmt.Errorf("step %q has an invalid profile name %q", step.ID, step.Profile)
		}
	}
	if step.GitHubAccount != "" {
		if !agent && !step.IsGitHub() {
			return fmt.Errorf("step %q: github_account is only for agent and GitHub steps", step.ID)
		}
		if !entity.ValidGitHubOwner(step.GitHubAccount) {
			return fmt.Errorf("step %q has an invalid github_account %q", step.ID, step.GitHubAccount)
		}
	}
	return nil
}

// efforts are the reasoning effort levels the provider CLIs accept.
var efforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

// validateModel checks a step's model and effort, which only agent steps take.
func validateModel(step entity.Step) error {
	if step.Model == "" && step.Effort == "" {
		return nil
	}
	if step.Uses != "" || step.IsGitHub() || step.IsJira() || step.IsSignal() {
		return fmt.Errorf("step %q: model and effort are only for agent steps", step.ID)
	}
	if step.Model != "" && !modelName.MatchString(step.Model) {
		return fmt.Errorf("step %q has an invalid model %q", step.ID, step.Model)
	}
	if step.Effort != "" && !slices.Contains(efforts, step.Effort) {
		return fmt.Errorf("step %q: effort must be one of %s", step.ID, strings.Join(efforts, ", "))
	}
	return nil
}

// defaultRetryDelay waits 10 s, 30 s, then 60 s between automatic retries,
// so a rate limit or a brief outage has time to clear.
func defaultRetryDelay(n int) time.Duration {
	switch n {
	case 1:
		return 10 * time.Second
	case 2:
		return 30 * time.Second
	default:
		return time.Minute
	}
}

func stepTimeout(step entity.Step) (time.Duration, error) {
	if step.Timeout == "" {
		return 2 * time.Minute, nil
	}
	duration, err := time.ParseDuration(step.Timeout)
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("step %q has an invalid timeout", step.ID)
	}
	return duration, nil
}

func (s *RunService) Start(def entity.Definition, brief, workspace string) (string, error) {
	return s.StartWith(def, entity.RunInput{Brief: brief, Workspace: workspace})
}

func (s *RunService) StartWith(def entity.Definition, input entity.RunInput) (string, error) {
	if err := s.Validate(def); err != nil {
		return "", err
	}
	// The run keeps the workflows it runs as they are now, so later edits
	// affect only new runs, not retries.
	def, err := s.Expand(def)
	if err != nil {
		return "", err
	}
	effectiveModels, err := applyModel(&def, input.Model)
	if err != nil {
		return "", err
	}
	brief := input.Brief
	if len(brief) > entity.MaxPromptBytes || strings.TrimSpace(brief) == "" {
		return "", errors.New("brief must be non-empty and at most 1 MiB")
	}
	workspace, err := ResolveWorkspace(input.Workspace)
	if err != nil {
		return "", err
	}
	repo := strings.TrimSpace(input.GitHubRepo)
	if repo != "" && !entity.ValidGitHubRepo(repo) {
		return "", fmt.Errorf("%w: GitHub repository must look like owner/name, got %q", entity.ErrInvalid, repo)
	}
	pulls, err := pullRequestInputs(def, repo, input.PullRequests)
	if err != nil {
		return "", err
	}
	project := entity.NormalizeJiraKey(input.JiraProject)
	if project != "" && !entity.ValidJiraProject(project) {
		return "", fmt.Errorf("%w: Jira project must be a project key such as ABC, got %q", entity.ErrInvalid, input.JiraProject)
	}
	issues, err := s.jiraInputs(def, project, input.JiraIssues)
	if err != nil {
		return "", err
	}
	account := strings.TrimSpace(input.GitHubAccount)
	if account != "" && !entity.ValidGitHubOwner(account) {
		return "", fmt.Errorf("%w: %q is not a GitHub login", entity.ErrInvalid, account)
	}
	profiles, err := s.profileInputs(def, input.Profiles)
	if err != nil {
		return "", err
	}
	signalGroups, err := s.signalInputs(def, input.SignalGroups)
	if err != nil {
		return "", err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	if workspace == "" && s.runFolders != "" && hasAgentSteps(def) {
		if workspace, err = s.makeRunFolder(hex.EncodeToString(id[:]), repo, account); err != nil {
			return "", err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	run := entity.Run{
		ID: hex.EncodeToString(id[:]), Title: entity.ChatTitle(brief), Definition: def, Brief: brief, Workspace: workspace,
		GitHubRepo: repo, PullRequests: pulls, JiraProject: project, JiraIssues: issues, Created: time.Now().UTC(),
		GitHubAccount: account, Profiles: profiles,
		SignalGroups: signalGroups, SignalAllowWrites: input.SignalAllowWrites,
		Supervise: input.Supervise, Unsupervised: input.Unsupervised,
		EffectiveModels: effectiveModels,
	}
	// The selection is recorded only when it applies to some step.
	for _, model := range effectiveModels {
		if input.Model != nil && model == input.Model.ID {
			run.SelectedModelID = input.Model.ID
		}
	}
	// The default supervisor never blocks a run: without its provider it is off.
	if !run.Supervise && !run.Unsupervised && s.defaultSupervisor && s.runner.providers[defaultSupervisorProvider] != nil {
		run.Supervise = true
	}
	if supervisor := run.EffectiveSupervisor(); supervisor != nil {
		if err := s.validateSupervisor(*supervisor); err != nil {
			return "", fmt.Errorf("%w: %v", entity.ErrInvalid, err)
		}
	}
	run.Definition.Steps = append([]entity.Step(nil), def.Steps...)
	if input.Hold {
		// Stored paused with no attempt: nothing runs until Resume.
		run.State = entity.Paused
		if err := s.repository.Save(s.withTitle(run)); err != nil {
			return "", err
		}
		s.feed.changed(runKey(run.ID))
		s.runLog(run).Info("run created on hold", "steps", len(run.Definition.Steps))
	} else if err := s.launch(run, nil, nil, nil, nil); err != nil {
		return "", err
	}
	if s.titler != nil {
		go s.nameRun(run.ID, brief)
	}
	return run.ID, nil
}

// profileInputs checks the run's profile for each provider and the profiles
// steps name: each must exist for the step's provider.
func (s *RunService) profileInputs(def entity.Definition, chosen map[string]string) (map[string]string, error) {
	profiles := make(map[string]string)
	for provider, name := range chosen {
		if name = strings.TrimSpace(name); name != "" {
			profiles[provider] = name
		}
	}
	type want struct{ provider, name, step string }
	var wanted []want
	for provider, name := range profiles {
		if s.runner.providers[provider] == nil {
			return nil, fmt.Errorf("%w: unknown provider %q for a profile", entity.ErrInvalid, provider)
		}
		wanted = append(wanted, want{provider, name, ""})
	}
	for _, step := range def.Steps {
		if step.Profile != "" {
			wanted = append(wanted, want{step.Provider, step.Profile, step.ID})
		}
	}
	for _, w := range wanted {
		if s.profiles == nil {
			return nil, fmt.Errorf("%w: provider profiles are not available", entity.ErrInvalid)
		}
		if _, err := s.profiles.Get(w.provider, w.name); err != nil {
			where := "the run"
			if w.step != "" {
				where = fmt.Sprintf("step %q", w.step)
			}
			return nil, fmt.Errorf("%w: %s uses %s profile %q, which does not exist. Add it under Providers",
				entity.ErrInvalid, where, w.provider, w.name)
		}
	}
	if len(profiles) == 0 {
		return nil, nil
	}
	return profiles, nil
}

// hasAgentSteps reports whether def calls an AI, which is what needs a folder.
func hasAgentSteps(def entity.Definition) bool {
	return slices.ContainsFunc(def.Steps, func(step entity.Step) bool {
		return step.Uses == "" && !step.IsGitHub() && !step.IsJira() && !step.IsSignal()
	})
}

// makeRunFolder creates the kept folder of run id: a clone of repo when the
// run has one, so agents can commit and push, otherwise an empty folder.
func (s *RunService) makeRunFolder(id, repo, account string) (string, error) {
	dir := filepath.Join(s.runFolders, id)
	if err := os.MkdirAll(s.runFolders, 0o755); err != nil {
		return "", fmt.Errorf("create run folder: %w", err)
	}
	if repo != "" && s.github != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := s.github.Clone(ports.WithGitHubAccount(ctx, account), repo, dir); err != nil {
			os.RemoveAll(dir)
			return "", fmt.Errorf("clone %s into a run folder: %w; choose a workspace folder instead", repo, err)
		}
	} else if err := os.Mkdir(dir, 0o755); err != nil {
		return "", fmt.Errorf("create run folder: %w", err)
	}
	s.log.Info("created run folder", "run", id, "folder", dir, "cloned", repo)
	return ResolveWorkspace(dir)
}

// nameRun asks the titler for a title and stores it. A failure keeps the
// brief's start as the title.
func (s *RunService) nameRun(id, brief string) {
	title, err := s.titler(context.Background(), brief)
	if err != nil {
		s.log.Debug("could not write run title", "run", id, "error", err)
		return
	}
	if err := s.SetTitle(id, title); err != nil {
		s.log.Debug("could not save run title", "run", id, "error", err)
	}
}

// SetTitle renames a run. A run that is executing keeps the title in every
// later save.
func (s *RunService) SetTitle(id, title string) error {
	title = entity.ChatTitle(title)
	if title == "" {
		return fmt.Errorf("%w: title must not be empty", entity.ErrInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("run service is shutting down")
	}
	run, err := s.repository.Get(id)
	if err != nil {
		return err
	}
	if _, ok := s.active[id]; ok {
		s.titles[id] = title
	}
	run.Title = title
	if err := s.repository.Save(run); err != nil {
		return err
	}
	s.feed.changed(runKey(id))
	return nil
}

// withTitle gives run the title set while it executes. The caller holds s.mu.
func (s *RunService) withTitle(run entity.Run) entity.Run {
	if title, ok := s.titles[run.ID]; ok {
		run.Title = title
	}
	return run
}

// pullRequestInputs checks that every GitHub step has a repository and a pull
// request number, from the step itself or from the run's input, and returns
// the numbers the run needs to keep.
func pullRequestInputs(def entity.Definition, repo string, given map[string]int) (map[string]int, error) {
	asks := make(map[string]bool)
	var kept map[string]int
	for _, step := range def.Steps {
		if !step.IsGitHub() {
			continue
		}
		if step.Repo == "" && repo == "" {
			return nil, fmt.Errorf("%w: step %q uses GitHub; choose a GitHub repository for the run", entity.ErrInvalid, step.ID)
		}
		if !step.AsksForPullRequest() {
			continue
		}
		asks[step.ID] = true
		number := given[step.ID]
		if number <= 0 {
			return nil, fmt.Errorf("%w: enter the pull request number for step %q", entity.ErrInvalid, step.ID)
		}
		if kept == nil {
			kept = make(map[string]int)
		}
		kept[step.ID] = number
	}
	for id := range given {
		if !asks[id] {
			return nil, fmt.Errorf("%w: %q is not a GitHub step that asks for a pull request number", entity.ErrInvalid, id)
		}
	}
	return kept, nil
}

func (s *RunService) Retry(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	run, err := s.repository.Get(id)
	if err != nil {
		return err
	}
	if !resumable(run.State) {
		return entity.ErrState
	}
	if err := s.validateSteps(run.Definition, true); err != nil {
		return err
	}
	if err := uncertainError(signalUncertain(run, nil, -1)); err != nil {
		return err
	}
	return s.launch(run, nil, nil, nil, sentSignals(run, -1))
}

func (s *RunService) RetryStep(id, step string, resendSignal bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	run, err := s.repository.Get(id)
	if err != nil {
		return err
	}
	index := slices.IndexFunc(run.Definition.Steps, func(candidate entity.Step) bool { return candidate.ID == step })
	if entry, ok := s.active[id]; run.State == entity.Running && ok && index >= 0 {
		// Parallel steps are still running: the failed step joins them.
		request := retryRequest{index: index, resendSignal: resendSignal, reply: make(chan error, 1)}
		retryNow, done := entry.retryNow, entry.done
		s.mu.Unlock()
		defer s.mu.Lock()
		select {
		case retryNow <- request:
			return <-request.reply
		case <-done:
			return fmt.Errorf("%w: the run finished; retry the step again", entity.ErrState)
		}
	}
	if !resumable(run.State) {
		return entity.ErrState
	}
	if index < 0 {
		return fmt.Errorf("%w: run has no step %q", entity.ErrInvalid, step)
	}
	// A step that succeeded runs again too, with every step after it: its
	// output may have been wrong, or its files lost.
	outputs := run.Outputs()
	for _, need := range run.Definition.Prerequisites(index) {
		if _, done := outputs[need]; !done {
			return fmt.Errorf("%w: step %q needs %q, which has not succeeded; retry that step first", entity.ErrState, step, need)
		}
	}
	if err := s.validateSteps(run.Definition, true); err != nil {
		return err
	}
	// Retrying a Signal step that sent, or may have sent, its message sends
	// it again only when the user confirms that on purpose. Signal steps
	// after it that already sent are kept, not repeated; ones that may have
	// sent stop the retry.
	if err := s.confirmResend(run, index, resendSignal); err != nil {
		return err
	}
	only := downstream(run.Definition, index)
	if err := uncertainError(signalUncertain(run, only, index)); err != nil {
		return err
	}
	return s.launch(run, nil, only, nil, sentSignals(run, index))
}

// CompleteStep implements ports.RunService.
func (s *RunService) CompleteStep(id, step, output string) error {
	if strings.TrimSpace(output) == "" || len(output) > entity.MaxPromptBytes {
		return fmt.Errorf("%w: a completed step needs a non-empty output", entity.ErrInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	run, err := s.repository.Get(id)
	if err != nil {
		return err
	}
	if !resumable(run.State) {
		return entity.ErrState
	}
	index := slices.IndexFunc(run.Definition.Steps, func(candidate entity.Step) bool { return candidate.ID == step })
	if index < 0 {
		return fmt.Errorf("%w: run has no step %q", entity.ErrInvalid, step)
	}
	outputs := run.Outputs()
	if _, done := outputs[step]; done {
		return fmt.Errorf("%w: step %q already succeeded", entity.ErrState, step)
	}
	for _, need := range run.Definition.Prerequisites(index) {
		if _, done := outputs[need]; !done {
			return fmt.Errorf("%w: step %q needs %q, which has not succeeded", entity.ErrState, step, need)
		}
	}
	if err := s.validateSteps(run.Definition, true); err != nil {
		return err
	}
	now := time.Now().UTC()
	run.Attempts = append(run.Attempts, entity.Attempt{Step: index, State: entity.Succeeded, Output: output,
		StartedAt: now, FinishedAt: now, Logs: []entity.LogEntry{{Time: now, Level: "info",
			Message: "Completed by supervise mode without running the step."}}})
	// Only the steps that need it run; the step itself stays done.
	only := downstream(run.Definition, index)
	delete(only, index)
	if err := uncertainError(signalUncertain(run, only, -1)); err != nil {
		return err
	}
	s.runLog(run).Info("step completed without running", "step", step)
	return s.launch(run, nil, only, nil, sentSignals(run, -1))
}

// CorrectStep implements ports.RunService: it runs an agent step of a
// stopped run again with a correction instruction, the same way the AI
// supervisor's retry does, then every step that needs it.
func (s *RunService) CorrectStep(id, step, instruction string) error {
	instruction = strings.TrimSpace(instruction)
	if instruction == "" || len(instruction) > maxInstructionBytes {
		return fmt.Errorf("%w: a correction needs an instruction of at most 4 KiB", entity.ErrInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	run, err := s.repository.Get(id)
	if err != nil {
		return err
	}
	if !resumable(run.State) {
		return fmt.Errorf("%w: only a stopped run can be corrected", entity.ErrState)
	}
	index := slices.IndexFunc(run.Definition.Steps, func(candidate entity.Step) bool { return candidate.ID == step })
	if index < 0 {
		return fmt.Errorf("%w: run has no step %q", entity.ErrInvalid, step)
	}
	target := run.Definition.Steps[index]
	if target.Uses != "" || target.IsGitHub() || target.IsJira() || target.IsSignal() {
		return fmt.Errorf("%w: only agent steps can be corrected", entity.ErrInvalid)
	}
	outputs := run.Outputs()
	for _, need := range run.Definition.Prerequisites(index) {
		if _, done := outputs[need]; !done {
			return fmt.Errorf("%w: step %q needs %q, which has not succeeded", entity.ErrState, step, need)
		}
	}
	if err := s.validateSteps(run.Definition, true); err != nil {
		return err
	}
	only := downstream(run.Definition, index)
	if err := uncertainError(signalUncertain(run, only, index)); err != nil {
		return err
	}
	previous := ""
	if last := lastAttemptIndex(run, index); last >= 0 {
		previous = run.Attempts[last].Output
	}
	return s.launch(run, nil, only, map[int]revision{index: {instruction: instruction, output: previous}}, sentSignals(run, index))
}

// Revise runs succeeded agent step again with the user's message, so the
// step changes its output instead of starting over, then reruns every step
// that needs it.
func (s *RunService) Revise(id, step, message string) error {
	message = strings.TrimSpace(message)
	if message == "" || len(message) > entity.MaxPromptBytes {
		return fmt.Errorf("%w: write what to change, at most 1 MiB", entity.ErrInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	run, err := s.repository.Get(id)
	if err != nil {
		return err
	}
	if run.State != entity.Succeeded && !resumable(run.State) {
		return fmt.Errorf("%w: wait for the run to finish, or pause it, before revising a step", entity.ErrState)
	}
	index := slices.IndexFunc(run.Definition.Steps, func(candidate entity.Step) bool { return candidate.ID == step })
	if index < 0 {
		return fmt.Errorf("%w: run has no step %q", entity.ErrInvalid, step)
	}
	target := run.Definition.Steps[index]
	if target.Uses != "" || target.IsGitHub() || target.IsJira() || target.IsSignal() {
		return fmt.Errorf("%w: only agent steps can be revised", entity.ErrInvalid)
	}
	output, done := run.Outputs()[step]
	if !done {
		return fmt.Errorf("%w: step %q has no up-to-date result to revise; retry it instead", entity.ErrState, step)
	}
	if err := s.validateSteps(run.Definition, true); err != nil {
		return err
	}
	// Signal steps after it that already sent keep their result; ones that
	// may have sent stop the revision, as for Retry step.
	only := downstream(run.Definition, index)
	if err := uncertainError(signalUncertain(run, only, index)); err != nil {
		return err
	}
	return s.launch(run, nil, only, map[int]revision{index: {instruction: message, output: output}}, sentSignals(run, index))
}

// downstream returns step index and every step that needs it, directly or
// through other steps.
func downstream(def entity.Definition, index int) map[int]bool {
	included := map[int]bool{index: true}
	// Steps only need steps listed before them, so one pass in order finds
	// every step that waits on an included one.
	for i := index + 1; i < len(def.Steps); i++ {
		for _, need := range def.Prerequisites(i) {
			j := slices.IndexFunc(def.Steps[:i], func(candidate entity.Step) bool { return candidate.ID == need })
			if j >= 0 && included[j] {
				included[i] = true
				break
			}
		}
	}
	return included
}

func (s *RunService) Continue(id, step string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	run, err := s.repository.Get(id)
	if err != nil {
		return err
	}
	if !resumable(run.State) {
		return entity.ErrState
	}
	partials := run.ContinuablePartials()
	if step != "" {
		index := -1
		for i, candidate := range run.Definition.Steps {
			if candidate.ID == step {
				index = i
			}
		}
		if index < 0 {
			return fmt.Errorf("%w: run has no step %q", entity.ErrInvalid, step)
		}
		partial, ok := partials[index]
		if !ok {
			return fmt.Errorf("%w: step %q has no partial output to continue", entity.ErrState, step)
		}
		partials = map[int]string{index: partial}
	}
	if len(partials) == 0 {
		return fmt.Errorf("%w: the failed step has no partial output to continue", entity.ErrState)
	}
	if err := s.validateSteps(run.Definition, true); err != nil {
		return err
	}
	if err := uncertainError(signalUncertain(run, nil, -1)); err != nil {
		return err
	}
	return s.launch(run, partials, nil, nil, sentSignals(run, -1))
}

// launch starts executing run. resume maps step indexes to partial output
// that the provider is asked to continue instead of starting over.
// launch executes run's unfinished steps. only, when not nil, limits which
// steps may start. revise maps step indexes to the change the user asked
// for in their succeeded output. sent holds the Signal steps that already
// sent their message: they keep their result instead of sending again.
func (s *RunService) launch(run entity.Run, resume map[int]string, only map[int]bool, revise map[int]revision,
	sent map[int]bool) error {
	return s.launchWith(run, resume, only, revise, sent, nil)
}

// launchWith is launch where the supervisor first decides about the latest
// attempts of the steps in supervise, which have stopped.
func (s *RunService) launchWith(run entity.Run, resume map[int]string, only map[int]bool, revise map[int]revision,
	sent map[int]bool, supervise []int) error {
	if s.closed {
		return entity.ErrBusy
	}
	if _, running := s.active[run.ID]; running {
		return entity.ErrBusy
	}
	// A run from before run folders, or started without one, gets its kept
	// folder when it is retried or continued.
	if run.Workspace == "" && s.runFolders != "" && len(run.Attempts) > 0 && hasAgentSteps(run.Definition) {
		folder, err := s.makeRunFolder(run.ID, run.GitHubRepo, run.GitHubAccount)
		if err != nil {
			return err
		}
		run.Workspace = folder
	}
	// A retry must not run in some other folder when the saved one is gone.
	if run.Workspace != "" {
		if err := checkWorkspace(run.Workspace); err != nil {
			return workspaceError{err}
		}
	}
	if s.storageErr != nil {
		return s.storageErr
	}
	previous := run.State
	run.State = entity.Running
	if err := s.repository.Save(s.withTitle(run)); err != nil {
		return err
	}
	s.feed.changed(runKey(run.ID))
	if len(run.Attempts) == 0 {
		s.runLog(run).Info("run started", "steps", len(run.Definition.Steps), "max_parallel", s.maxParallel,
			"workspace", run.Workspace)
	} else {
		continued := 0
		for _, partial := range resume {
			continued += len(partial)
		}
		s.runLog(run).Info("run resumed", "previous_state", previous,
			"completed_steps", len(run.Outputs()), "steps", len(run.Definition.Steps),
			"continued_steps", len(resume), "continue_bytes", continued)
	}
	ctx, cancel := context.WithCancel(context.Background())
	entry := &activeRun{
		cancel:       cancel,
		done:         make(chan struct{}),
		retryNow:     make(chan retryRequest),
		superviseNow: make(chan chan error),
	}
	s.active[run.ID] = entry
	go s.execute(ctx, run, resume, only, revise, sent, supervise, entry)
	return nil
}

func (s *RunService) Cancel(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.active[id]
	if !ok {
		// A run on hold (StartWith with Hold) never started: canceling it
		// just records that it will not run.
		run, err := s.repository.Get(id)
		if err != nil || !onHold(run) {
			return entity.ErrState
		}
		run.State = entity.Canceled
		if err := s.repository.Save(s.withTitle(run)); err != nil {
			return err
		}
		s.feed.changed(runKey(run.ID))
		s.runLog(run).Info("run on hold canceled")
		return nil
	}
	s.log.Info("run cancel requested", "run", id)
	entry.cancel()
	return nil
}

// resumable reports whether Retry, Retry step and Continue may pick up a run
// in state.
// onHold reports whether run was created on hold and has not started.
func onHold(run entity.Run) bool {
	return run.State == entity.Paused && len(run.Attempts) == 0
}

func resumable(state entity.State) bool {
	return state == entity.Failed || state == entity.Interrupted || state == entity.Paused
}

func (s *RunService) Pause(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.active[id]
	if !ok {
		return entity.ErrState
	}
	s.log.Info("run pause requested", "run", id)
	entry.pausing = true
	entry.cancel()
	return nil
}

func (s *RunService) Resume(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	run, err := s.repository.Get(id)
	if err != nil {
		return err
	}
	if run.State != entity.Paused {
		return fmt.Errorf("%w: only a paused run can be resumed", entity.ErrState)
	}
	if err := s.validateSteps(run.Definition, true); err != nil {
		return err
	}
	// A Signal send stopped by the pause may have been delivered.
	if err := uncertainError(signalUncertain(run, nil, -1)); err != nil {
		return err
	}
	// Steps stopped with a session or partial output pick up from there;
	// the rest of the unfinished steps start as usual.
	return s.launch(run, run.ContinuablePartials(), nil, nil, sentSignals(run, -1))
}

func (s *RunService) Close() error {
	s.mu.Lock()
	s.closed = true
	done := make([]chan struct{}, 0, len(s.active))
	for id, entry := range s.active {
		s.log.Info("stopping active run for shutdown", "run", id)
		entry.cancel()
		done = append(done, entry.done)
	}
	s.mu.Unlock()
	for _, ch := range done {
		<-ch
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.storageErr
}

func (s *RunService) Get(id string) (entity.Run, error) {
	run, _, err := s.snapshot(id)
	return run, err
}

func (s *RunService) List() ([]entity.Run, error) { return s.repository.List() }

// estimateSamples is how many recent succeeded attempts of a step an
// estimate looks at, so it follows changes such as a new model.
const estimateSamples = 10

func (s *RunService) Estimates(workflow string) (map[string]entity.Estimate, error) {
	durations, err := s.repository.StepDurations(workflow, estimateSamples)
	if err != nil {
		return nil, err
	}
	estimates := make(map[string]entity.Estimate, len(durations))
	for step, list := range durations {
		if len(list) == 0 {
			continue
		}
		estimates[step] = entity.Estimate{Duration: median(list), Samples: len(list)}
	}
	return estimates, nil
}

// median returns the middle duration, or the mean of the two middle ones.
// Unlike a mean, one unusually slow attempt barely moves it.
func median(list []time.Duration) time.Duration {
	sorted := slices.Clone(list)
	slices.Sort(sorted)
	middle := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[middle]
	}
	return (sorted[middle-1] + sorted[middle]) / 2
}

func (s *RunService) Watch(ctx context.Context, id string) (<-chan entity.Update[entity.Run], error) {
	return watch(ctx, s.feed, runKey(id), func() (entity.Run, uint64, error) { return s.snapshot(id) })
}

// snapshot loads a run with the live text of its running attempts laid over
// their last saved partial output. The feed is read first: an attempt is saved
// before the feed changes, so the loaded run is never older than the text.
func (s *RunService) snapshot(id string) (entity.Run, uint64, error) {
	parts, seq := s.feed.current(runKey(id))
	run, err := s.repository.Get(id)
	if err != nil {
		return entity.Run{}, 0, err
	}
	for i, text := range parts {
		if i >= 0 && i < len(run.Attempts) && run.Attempts[i].State == entity.Running {
			run.Attempts[i].Output = text
		}
	}
	return run, seq, nil
}

func runKey(id string) string { return "run:" + id }

// stepResult is what a step's goroutine reports when its provider returns.
type stepResult struct {
	step, attempt int
	output        string // the complete answer, when err is nil
	partial       string // the text streamed so far
	err           error
	elapsed       time.Duration
}

// Scheduling state of a step within one execution.
const (
	stepWaiting = iota
	stepRunning
	stepDone       // succeeded, now or in an earlier execution
	stepStopped    // failed, canceled or interrupted
	stepRetrying   // failed, waiting to be retried automatically
	stepSupervised // failed or warned, waiting for the supervisor's decision
)

// retryWhileRunning puts failed step i back in line, with the steps that
// need it, while the run's other steps keep running. Like Retry step, it
// starts the step over.
func (s *RunService) retryWhileRunning(run entity.Run, i int, resendSignal bool, status []int, prerequisites [][]int, only map[int]bool, resume map[int]string) error {
	step := run.Definition.Steps[i]
	switch {
	case step.Uses != "":
		return fmt.Errorf("%w: retry the steps inside workflow step %q", entity.ErrState, step.ID)
	case status[i] == stepRetrying:
		return fmt.Errorf("%w: step %q is already waiting for its automatic retry", entity.ErrState, step.ID)
	case status[i] != stepStopped:
		return fmt.Errorf("%w: step %q has not failed", entity.ErrState, step.ID)
	}
	for _, j := range prerequisites[i] {
		if status[j] != stepDone {
			return fmt.Errorf("%w: step %q needs %q, which has not succeeded", entity.ErrState, step.ID, run.Definition.Steps[j].ID)
		}
	}
	if err := s.validateSteps(run.Definition, true); err != nil {
		return err
	}
	if err := s.confirmResend(run, i, resendSignal); err != nil {
		return err
	}
	delete(resume, i)
	status[i] = stepWaiting
	if only != nil {
		for j := range downstream(run.Definition, i) {
			only[j] = true
		}
	}
	s.runLog(run).Info("step retried while the run is running", "step", step.ID)
	return nil
}

// execute runs every step that has not succeeded yet. A step starts once all
// the steps it needs have succeeded, up to maxParallel at a time. A failure
// does not stop independent steps; steps that need the failed one are left
// waiting (blocked) and the run fails when nothing else can run. Run fields
// are only touched while holding s.mu, since step goroutines save partial
// output concurrently.
// retryRequest asks a running execution to retry its failed step index.
type retryRequest struct {
	index int
	// resendSignal confirms sending a Signal message again that may
	// already have been delivered.
	resendSignal bool
	reply        chan error
}

func (s *RunService) execute(ctx context.Context, run entity.Run, resume map[int]string, only map[int]bool, revise map[int]revision,
	sent map[int]bool, supervise []int, entry *activeRun) {
	started := time.Now()
	runLog := s.runLog(run)
	// relaunched is set when the run goes on in a new execution, with the
	// supervisor's fix steps.
	relaunched := false
	defer func() {
		s.mu.Lock()
		state := run.State
		s.mu.Unlock()
		if relaunched {
			return
		}
		attrs := []any{"state", state, "duration", time.Since(started).Round(time.Millisecond)}
		if state == entity.Running {
			// Only a storage failure leaves the run unfinished; save logged it.
			runLog.Error("run stopped without saving its final state", attrs...)
			return
		}
		level := slog.LevelInfo
		if state != entity.Succeeded {
			level = slog.LevelWarn
		}
		runLog.Log(context.Background(), level, "run finished", attrs...)
	}()

	steps := run.Definition.Steps
	index := make(map[string]int, len(steps))
	for i, step := range steps {
		index[step.ID] = i
	}
	prerequisites := make([][]int, len(steps))
	for i := range steps {
		for _, id := range run.Definition.Prerequisites(i) {
			prerequisites[i] = append(prerequisites[i], index[id])
		}
	}
	outputs := run.Outputs()
	status := make([]int, len(steps))
	for i, step := range steps {
		if _, ok := outputs[step.ID]; ok {
			status[i] = stepDone
		}
		// Retry step runs its steps again even when they succeeded before.
		if only[i] {
			status[i] = stepWaiting
			delete(outputs, step.ID)
		}
	}
	ready := func(i int) bool {
		if status[i] != stepWaiting || (only != nil && !only[i]) {
			return false
		}
		for _, j := range prerequisites[i] {
			if status[j] != stepDone {
				return false
			}
		}
		return true
	}

	// stepCtx ends every step: on cancel, shutdown or a storage failure.
	stepCtx, stopSteps := context.WithCancel(ctx)
	defer stopSteps()
	key := runKey(run.ID)
	results := make(chan stepResult)
	// wake receives a step index when its automatic retry is due.
	wake := make(chan int)
	retried := make([]int, len(steps))
	running, retrying, failed, broken := 0, 0, false, false
	// decisions receives the supervisor's decisions; interventions and
	// history count and describe them per step.
	decisions := make(chan supervisorDecision)
	supervising := 0
	// pendingFixes are fix steps the supervisor asked for. They are added
	// to the run once no step runs, and the run goes on from them.
	var pendingFixes []pendingFix
	interventions := make([]int, len(steps))
	history := make([][]string, len(steps))
	// askSupervisor hands step i's stopped attempt to the supervisor when
	// the run has one and the step has interventions left. The caller holds
	// s.mu.
	askSupervisor := func(i, attempt int) bool {
		supervisor := run.EffectiveSupervisor()
		if supervisor == nil || broken || stepCtx.Err() != nil || !isSupervised(steps[i]) ||
			interventions[i] >= maxInterventionsOf(*supervisor) {
			return false
		}
		interventions[i]++
		job := s.supervisorJobFor(run, *supervisor, i, attempt, history[i])
		run.AppendLog(attempt, "info", fmt.Sprintf("Asking the supervisor (%s) what to do (%d of %d)",
			cmp.Or(supervisor.Provider, defaultSupervisorProvider), interventions[i], maxInterventionsOf(*supervisor)))
		runLog.Info("asking the supervisor", "step", steps[i].ID, "intervention", interventions[i])
		status[i] = stepSupervised
		supervising++
		go func() { decisions <- s.decide(stepCtx, job) }()
		return true
	}
	// Supervision turned on for a stopped run: the supervisor decides about
	// its stopped steps before anything runs again.
	s.mu.Lock()
	for _, i := range supervise {
		if last := lastAttemptIndex(run, i); last >= 0 && askSupervisor(i, last) && !s.saveAttempt(run, last) {
			broken = true
			stopSteps()
		}
	}
	s.mu.Unlock()
	for {
		s.mu.Lock()
		for i := range steps {
			if broken || stepCtx.Err() != nil || running >= s.maxParallel {
				break
			}
			if !ready(i) {
				continue
			}
			if sent[i] {
				// The message went out before: keep that result. Steps
				// after it may start now, in this same pass.
				if last := lastAttemptOf(run, i); last != nil {
					outputs[steps[i].ID] = last.Output
				}
				status[i] = stepDone
				runLog.Info("Signal step already sent its message; keeping its result", "step", steps[i].ID)
				continue
			}
			prefix, continuing := resume[i]
			// An automatic retry of a revision resumes its session when it
			// kept one, or asks for the revision again.
			attempt, prompt, call, err := s.startAttempt(&run, i, prefix, continuing, revise[i], outputs)
			if call.session != "" {
				// A resumed session writes a fresh final answer.
				prefix = ""
			}
			if !s.saveAttempt(run, attempt) {
				broken = true
				stopSteps()
				break
			}
			s.feed.start(key, attempt, prefix)
			status[i] = stepRunning
			running++
			go s.runStep(stepCtx, runLog, &run, steps[i], i, attempt, prompt, call, prefix, run.Workspace, err, results)
		}
		s.mu.Unlock()
		if running == 0 && retrying == 0 && supervising == 0 {
			break
		}

		var result stepResult
		select {
		case result = <-results:
		case i := <-wake:
			s.mu.Lock()
			retrying--
			status[i] = stepWaiting
			s.mu.Unlock()
			continue
		case request := <-entry.retryNow:
			s.mu.Lock()
			request.reply <- s.retryWhileRunning(run, request.index, request.resendSignal, status, prerequisites, only, resume)
			s.mu.Unlock()
			continue
		case reply := <-entry.superviseNow:
			s.mu.Lock()
			reply <- s.superviseWhileRunning(&run, status, askSupervisor, &broken, stopSteps)
			s.mu.Unlock()
			continue
		case decision := <-decisions:
			s.mu.Lock()
			supervising--
			stopping := stepCtx.Err() != nil || broken
			if decision.err == nil && decision.Action == entity.SuperviseFix && !stopping {
				// Check the fix step now; it is added once no step runs.
				trial := run
				trial.Attempts, trial.Fixes = slices.Clone(run.Attempts), slices.Clone(run.Fixes)
				if _, err := s.insertFixStep(&trial, steps[decision.step].ID, decision); err != nil {
					decision.err = fmt.Errorf("could not add the fix step: %w", err)
				} else {
					pendingFixes = append(pendingFixes, pendingFix{target: steps[decision.step].ID, decision: decision})
				}
			}
			if s.applyDecision(&run, decision, status, outputs, &resume, &revise, stopping) {
				failed = true
			}
			history[decision.step] = append(history[decision.step], decision.describe())
			if !broken && !s.saveAttempt(run, decision.attempt) {
				broken = true
				stopSteps()
			}
			s.mu.Unlock()
			continue
		}
		running--
		step := steps[result.step]
		elapsed := result.elapsed.Round(time.Millisecond)
		s.mu.Lock()
		stepLog := runLog.With("step", step.ID, "index", result.step, "provider", step.Provider,
			"attempt", stepAttempts(run, result.step))
		// A Signal message the daemon accepted counts as sent even when the
		// run was stopped right after, so it is not sent again.
		sentSignal := step.IsSignal() && result.err == nil && result.output != ""
		switch {
		case stepCtx.Err() != nil && !sentSignal:
			stopped := s.cancellationState(entry)
			run.AppendLog(result.attempt, "warn", fmt.Sprintf("Step stopped (%s) after %s%s", stopped, elapsed, keptNote(len(result.partial))))
			run.FinishAttempt(result.attempt, stopped, result.partial, stepCtx.Err().Error())
			if deliveryUnknown(step, result.err) {
				run.Attempts[result.attempt].DeliveryUnknown = true
				run.AppendLog(result.attempt, "warn", entity.ErrSignalDeliveryUnknown.Error())
			}
			status[result.step] = stepStopped
			stepLog.Warn("step stopped", "state", stopped, "duration", elapsed)
		case result.err != nil:
			detail := result.err.Error()
			var summarized interface{ Summary() string }
			if errors.As(result.err, &summarized) {
				detail = summarized.Summary()
			}
			run.AppendLog(result.attempt, "error", fmt.Sprintf("Step failed after %s: %s%s", elapsed, detail, keptNote(len(result.partial))))
			run.FinishAttempt(result.attempt, entity.Failed, result.partial, detail)
			stepLog.Error("step failed", "duration", elapsed, "error", detail, "partial_bytes", len(result.partial))
			allowed := run.Definition.RetriesOf(result.step)
			if deliveryUnknown(step, result.err) {
				run.Attempts[result.attempt].DeliveryUnknown = true
			}
			if step.IsSignal() && allowed > 0 {
				// A repeated send could deliver the message twice.
				run.AppendLog(result.attempt, "warn", "Signal steps are not retried automatically; retry the step yourself if the message should be sent")
				allowed = 0
			}
			if errors.As(result.err, new(warningError)) && allowed > 0 {
				// Rerunning rarely clears a warning: it needs a decision.
				run.AppendLog(result.attempt, "warn", "Warnings are not retried automatically")
				allowed = 0
			}
			if retried[result.step] < allowed && !broken {
				retried[result.step]++
				delay := s.retryDelay(retried[result.step])
				run.AppendLog(result.attempt, "warn", fmt.Sprintf("Retrying automatically in %s (retry %d of %d)", delay, retried[result.step], allowed))
				stepLog.Warn("step will be retried", "retry", retried[result.step], "of", allowed, "delay", delay)
				// A retry resumes the step's CLI session when it kept one
				// (Claude), so finished work is not redone; otherwise it
				// starts over rather than continuing partial output.
				if resume == nil {
					resume = make(map[int]string)
				}
				resume[result.step] = ""
				status[result.step] = stepRetrying
				retrying++
				go func(i int) {
					timer := time.NewTimer(delay)
					defer timer.Stop()
					select {
					case <-timer.C:
					case <-stepCtx.Done():
					}
					wake <- i
				}(result.step)
				break
			}
			status[result.step] = stepStopped
			if supervisor := run.EffectiveSupervisor(); supervisor != nil && !broken && stepCtx.Err() == nil &&
				isSupervised(step) && interventions[result.step] < maxInterventionsOf(*supervisor) {
				interventions[result.step]++
				job := s.supervisorJobFor(run, *supervisor, result.step, result.attempt, history[result.step])
				run.AppendLog(result.attempt, "info", fmt.Sprintf("Asking the supervisor (%s) what to do (%d of %d)",
					cmp.Or(supervisor.Provider, defaultSupervisorProvider), interventions[result.step], maxInterventionsOf(*supervisor)))
				stepLog.Info("asking the supervisor", "intervention", interventions[result.step])
				status[result.step] = stepSupervised
				supervising++
				go func() { decisions <- s.decide(stepCtx, job) }()
				break
			}
			failed = true
		default:
			outputs[step.ID] = result.output
			run.AppendLog(result.attempt, "info", fmt.Sprintf("Step succeeded in %s (%d bytes output)", elapsed, len(result.output)))
			run.FinishAttempt(result.attempt, entity.Succeeded, result.output, "")
			if note := partialDeliveryNote(step, result.output); note != "" {
				run.AppendLog(result.attempt, "warn", note)
				stepLog.Warn("Signal message reached only some recipients")
			}
			status[result.step] = stepDone
			stepLog.Info("step succeeded", "duration", elapsed, "output_bytes", len(result.output))
		}
		if !broken && !s.saveAttempt(run, result.attempt) {
			broken = true
			stopSteps()
		}
		s.feed.stop(key, result.attempt)
		s.mu.Unlock()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if !broken && ctx.Err() == nil && len(pendingFixes) > 0 {
		if s.relaunchWithFixes(&run, entry, pendingFixes, runLog) {
			relaunched = true
			return
		}
		// No fix step could be added: the steps that asked for one failed.
		failed = true
	}
	if !broken {
		done := true
		for _, state := range status {
			done = done && state == stepDone
		}
		switch {
		case ctx.Err() != nil:
			run.State = s.cancellationState(entry)
		case done:
			run.State = entity.Succeeded
		default:
			// A step failed; whatever needs it is blocked.
			run.State = entity.Failed
			// Retrying one step leaves the run's other unfinished steps alone.
			if !failed && only == nil {
				runLog.Error("run ended with steps that could not start")
			}
		}
		s.save(run)
	}
	s.finishRun(run.ID, entry)
}

// isAgentStep reports whether step asks an AI.
func isAgentStep(step entity.Step) bool {
	return step.Uses == "" && !step.IsGitHub() && !step.IsJira() && !step.IsSignal()
}

func maxInterventionsOf(supervisor entity.Supervisor) int {
	if supervisor.MaxInterventions > 0 {
		return supervisor.MaxInterventions
	}
	return entity.DefaultMaxInterventions
}

// applyDecision carries out the supervisor's decision about a failed step and
// logs it on the step's attempt. It returns true when the step stays failed.
// stopping is true when the run is being stopped: then nothing restarts. The
// caller holds s.mu.
func (s *RunService) applyDecision(run *entity.Run, decision supervisorDecision, status []int, outputs map[string]string,
	resume *map[int]string, revise *map[int]revision, stopping bool) bool {
	i, attempt := decision.step, decision.attempt
	step := run.Definition.Steps[i]
	level := "info"
	if decision.err != nil || decision.Action == entity.SuperviseFail || decision.Action == entity.SuperviseAskHuman {
		level = "warn"
	}
	run.AppendLog(attempt, level, decision.describe())
	s.runLog(*run).Info("supervisor decided", "step", step.ID, "action", decision.Action, "error", decision.err)
	if stopping || decision.err != nil {
		status[i] = stepStopped
		return true
	}
	switch decision.Action {
	case entity.SuperviseFix:
		// The execute loop adds the fix step once no step runs; until
		// then the step and what needs it wait.
		run.AppendLog(attempt, "info", "A fix step will be added before this step once the steps running now finish; then this step runs again")
		status[i] = stepStopped
	case entity.SuperviseRetry:
		if !isAgentStep(step) {
			// A GitHub or Jira step runs again as it is.
			delete(*revise, i)
			delete(*resume, i)
			status[i] = stepWaiting
			break
		}
		if *revise == nil {
			*revise = make(map[int]revision)
		}
		(*revise)[i] = revision{instruction: decision.Instruction, output: run.Attempts[attempt].Output}
		delete(*resume, i)
		status[i] = stepWaiting
	case entity.SuperviseContinue:
		delete(*revise, i)
		if *resume == nil {
			*resume = make(map[int]string)
		}
		(*resume)[i] = ""
		status[i] = stepWaiting
	case entity.SuperviseAccept:
		accepted := &run.Attempts[attempt]
		accepted.State = entity.Succeeded
		run.AppendLog(attempt, "info", "Accepted by the supervisor: "+cmp.Or(accepted.Error, "no error"))
		accepted.Error = ""
		outputs[step.ID] = accepted.Output
		status[i] = stepDone
	default:
		status[i] = stepStopped
		return true
	}
	return false
}

// startAttempt adds a running attempt for step i and renders its prompt. A
// rendering error is reported by the step goroutine as a step failure. The
// caller holds s.mu and saves the attempt.
// stepCall is what a GitHub or Jira step calls, with its templates filled in.
type stepCall struct {
	github githubCall
	jira   jiraCall
	signal signalCall
	// session is the CLI session an agent step resumes on Continue.
	session string
	// precheck runs the step's check before the agent: only for a fresh
	// attempt, not when it continues, resumes or revises.
	precheck bool
	// profile is the provider profile an agent step runs as, and
	// githubAccount the gh login a GitHub or agent step uses; "" for none.
	profile       string
	githubAccount string
}

// revision is a change the user asked for in a step's succeeded output.
type revision struct {
	instruction string
	// output is the result being revised.
	output string
}

// continuing is true when Continue picks the step up: it resumes the step's
// CLI session when the last attempt kept one, otherwise it continues from
// prefix, the partial output. change, when set, asks the step to revise its
// output: in its session when it kept one, otherwise with the prompt, the
// output and the instruction.
func (s *RunService) startAttempt(run *entity.Run, i int, prefix string, continuing bool, change revision,
	outputs map[string]string) (int, string, stepCall, error) {
	step := run.Definition.Steps[i]
	now := time.Now().UTC()
	timeout, _ := stepTimeout(step)
	started := fmt.Sprintf("Step %q started (provider=%s%s, timeout=%s)", step.ID, step.Provider, modelNote(step), timeout)
	switch {
	case step.Uses != "":
		started = fmt.Sprintf("Step %q started (workflow %s)", step.ID, step.Uses)
	case step.IsGitHub():
		started = fmt.Sprintf("Step %q started (github %s, timeout=%s)", step.ID, step.Action, timeout)
	case step.IsJira():
		started = fmt.Sprintf("Step %q started (jira %s, timeout=%s)", step.ID, step.Action, timeout)
	case step.IsSignal():
		started = fmt.Sprintf("Step %q started (signal %s, timeout=%s)", step.ID, step.Action, timeout)
	}
	// An earlier attempt of a GitHub write may have created the item already.
	retried := slices.ContainsFunc(run.Attempts, func(a entity.Attempt) bool { return a.Step == i })
	var previous *entity.Attempt
	for j := len(run.Attempts) - 1; j >= 0; j-- {
		if run.Attempts[j].Step == i {
			previous = &run.Attempts[j]
			break
		}
	}
	agent := step.Uses == "" && !step.IsGitHub() && !step.IsJira() && !step.IsSignal()
	instruction := ""
	if agent {
		instruction = change.instruction
	}
	session := ""
	if (continuing || instruction != "") && previous != nil && previous.SessionID != "" && agent {
		session = previous.SessionID
		prefix = ""
	}
	// Resuming a revision that stopped finishes it; it is not asked again.
	revising := instruction != "" && !(continuing && session != "")
	if continuing && instruction != "" && session == "" {
		// Without a session the revision starts over from the first output.
		prefix = ""
	}
	previousError := ""
	if previous != nil {
		previousError = previous.Error
	}
	run.Attempts = append(run.Attempts, entity.Attempt{
		Step:        i,
		State:       entity.Running,
		Output:      prefix,
		StartedAt:   now,
		Logs:        []entity.LogEntry{{Time: now, Level: "info", Message: started}},
		Instruction: instruction,
	})
	attempt := len(run.Attempts) - 1
	if step.Uses != "" {
		// Every step of the workflow has succeeded; its result is their outputs.
		output, count := combinedOutput(run.Definition, i, outputs)
		run.AppendLog(attempt, "info", fmt.Sprintf("Workflow %s finished; combined the outputs of its %d steps", step.Uses, count))
		return attempt, output, stepCall{}, nil
	}
	if step.IsGitHub() {
		call, err := prepareGitHub(*run, step, retried, outputs)
		if err == nil {
			run.AppendLog(attempt, "info", call.describe())
		}
		account := cmp.Or(step.GitHubAccount, run.GitHubAccount)
		if err == nil && account != "" {
			run.AppendLog(attempt, "info", "GitHub account: "+account)
		}
		return attempt, "", stepCall{github: call, githubAccount: account}, err
	}
	if step.IsJira() {
		call, err := prepareJira(*run, step, retried, outputs)
		if err == nil {
			run.AppendLog(attempt, "info", call.describe())
		}
		return attempt, "", stepCall{jira: call}, err
	}
	if step.IsSignal() {
		call, err := s.prepareSignal(*run, step, outputs)
		if err == nil {
			run.AppendLog(attempt, "info", call.describe())
		}
		return attempt, "", stepCall{signal: call}, err
	}
	if run.Workspace != "" {
		run.AppendLog(attempt, "info", "Working directory: "+run.Workspace)
	}
	// A session lives in the config folder of the profile it ran as, so a
	// resumed session keeps that profile.
	profile := cmp.Or(step.Profile, run.Profiles[step.Provider])
	if session != "" && previous != nil {
		profile = previous.Profile
	}
	run.Attempts[attempt].Profile = profile
	identity := stepCall{profile: profile, githubAccount: cmp.Or(step.GitHubAccount, run.GitHubAccount)}
	if profile != "" {
		run.AppendLog(attempt, "info", fmt.Sprintf("Profile: %s/%s", step.Provider, profile))
	}
	if identity.githubAccount != "" {
		run.AppendLog(attempt, "info", "GitHub account: "+identity.githubAccount)
	}
	if session != "" && revising {
		run.Attempts[attempt].SessionID = session
		run.AppendLog(attempt, "info", fmt.Sprintf("Revising in session %s as asked", session))
		identity.session = session
		return attempt, revisePrompt(instruction), identity, nil
	}
	if session != "" {
		run.Attempts[attempt].SessionID = session
		run.AppendLog(attempt, "info", fmt.Sprintf("Resuming session %s with everything the step did so far", session))
		identity.session = session
		return attempt, resumePrompt(previousError), identity, nil
	}
	if prefix != "" {
		run.AppendLog(attempt, "info", fmt.Sprintf("Continuing from %d bytes of partial output", len(prefix)))
	}
	prompt, err := renderStepPrompt(step, run.Brief, outputs)
	if err == nil && prefix != "" {
		prompt, err = continuePrompt(prompt, prefix)
	}
	if err == nil && revising {
		run.AppendLog(attempt, "info", fmt.Sprintf("Revising %d bytes of previous output as asked", len(change.output)))
		prompt, err = reviseWithOutput(prompt, change.output, instruction)
	}
	if err == nil {
		run.AppendLog(attempt, "info", fmt.Sprintf("Prompt rendered (%d bytes); invoking provider %s…", len(prompt), step.Provider))
	}
	identity.precheck = step.Check != "" && prefix == "" && !revising
	return attempt, prompt, identity, err
}

// runStep calls the provider for one attempt and reports to results. It
// touches run only through savePartial, which holds s.mu.
func (s *RunService) runStep(ctx context.Context, runLog *slog.Logger, run *entity.Run, step entity.Step, i, attempt int,
	prompt string, call stepCall, prefix, workspace string, err error, results chan<- stepResult) {
	started := time.Now()
	key := runKey(run.ID)
	var partial strings.Builder
	partial.WriteString(prefix)
	var output string
	if step.Uses != "" {
		// startAttempt combined the outputs; prompt carries the result.
		results <- stepResult{step: i, attempt: attempt, output: prompt, err: err, elapsed: time.Since(started)}
		return
	}
	if step.IsGitHub() {
		if err == nil {
			timeout, _ := stepTimeout(step)
			runLog.Info("step started", "step", step.ID, "index", i, "provider", step.Provider, "action", step.Action,
				"repo", call.github.repo, "pull_request", call.github.number)
			stepCtx, cancel := context.WithTimeout(ports.WithGitHubAccount(ctx, call.githubAccount), timeout)
			output, err = s.runGitHub(stepCtx, call.github)
			if err == nil {
				err = stepCtx.Err()
			}
			cancel()
		}
		results <- stepResult{step: i, attempt: attempt, output: output, err: err, elapsed: time.Since(started)}
		return
	}
	if step.IsJira() {
		if err == nil {
			timeout, _ := stepTimeout(step)
			runLog.Info("step started", "step", step.ID, "index", i, "provider", step.Provider, "action", step.Action,
				"project", call.jira.project, "issue", call.jira.issue)
			stepCtx, cancel := context.WithTimeout(ctx, timeout)
			output, err = s.runJira(stepCtx, call.jira)
			if err == nil {
				err = stepCtx.Err()
			}
			cancel()
		}
		results <- stepResult{step: i, attempt: attempt, output: output, err: err, elapsed: time.Since(started)}
		return
	}
	if step.IsSignal() {
		if err == nil {
			timeout, _ := stepTimeout(step)
			// The destination and message are never logged.
			runLog.Info("step started", "step", step.ID, "index", i, "provider", step.Provider, "action", step.Action,
				"target", call.signal.target(), "live", call.signal.live)
			stepCtx, cancel := context.WithTimeout(ctx, timeout)
			output, err = s.runSignal(stepCtx, call.signal)
			cancel()
		}
		results <- stepResult{step: i, attempt: attempt, output: output, err: err, elapsed: time.Since(started)}
		return
	}
	// The folder may disappear while earlier steps run.
	if err == nil && workspace != "" {
		if checkErr := checkWorkspace(workspace); checkErr != nil {
			err = fmt.Errorf("%v. Restore the folder and retry", checkErr)
		}
	}
	var tools ports.Tools
	if err == nil {
		var note string
		tools, note, err = s.prepareTools(run.ID, step)
		// A resumed session already has the note from its first prompt.
		if err == nil && note != "" && call.session == "" {
			prompt += note
		}
		if err == nil && note != "" {
			s.logAttempt(run, attempt, toolsNote(step, tools))
		}
	}
	// envCtx carries the step's identity: its profile's config folder and
	// the GitHub account's token, for the agent and its check.
	envCtx := ctx
	if err == nil {
		envCtx, err = s.stepIdentity(ctx, step, call)
	}
	checking := err == nil && step.Check != "" && s.commands != nil
	if checking && workspace == "" {
		checking = false
		s.logAttempt(run, attempt, "Check skipped: the run has no folder to run it in")
	}
	if checking && call.precheck {
		passed, report, checkErr := s.runCheck(envCtx, run, step, attempt, workspace)
		switch {
		case checkErr != nil:
			err = checkErr
		case passed:
			s.logAttempt(run, attempt, "Check passed; agent not called")
			output = fmt.Sprintf("RETRY_STATUS: NOT_NEEDED\n\nCheck `%s` passed, so the agent was not called.\n\n%s", step.Check, report)
			results <- stepResult{step: i, attempt: attempt, output: output, err: nil, elapsed: time.Since(started)}
			return
		default:
			prompt += fmt.Sprintf("\n\n---\nThe check `%s` fails now. Make it pass. Its output:\n\n%s", step.Check, report)
		}
	}
	if err == nil && s.stepStatus {
		prompt += statusContract
	}
	if err == nil {
		timeout, _ := stepTimeout(step)
		runLog.Info("step started", "step", step.ID, "index", i, "provider", step.Provider,
			"timeout", timeout, "prompt_bytes", len(prompt))
		stepCtx, cancel := context.WithTimeout(envCtx, timeout)
		if tools != (ports.Tools{}) {
			stepCtx = ports.WithTools(stepCtx, tools)
		}
		if workspace != "" {
			stepCtx = ports.WithWorkDir(stepCtx, workspace)
		}
		if step.Model != "" || step.Effort != "" {
			stepCtx = ports.WithModel(stepCtx, ports.Model{Name: step.Model, Effort: step.Effort})
		}
		if call.session != "" {
			stepCtx = ports.WithResumeSession(stepCtx, call.session)
		}
		stepCtx = ports.WithSessionRecorder(stepCtx, func(id string) { s.saveSession(run, attempt, id) })
		lastSave := time.Now()
		output, err = s.runner.StreamStep(stepCtx, step.Provider, prompt, func(text string) {
			partial.WriteString(text)
			s.feed.append(key, attempt, text)
			if time.Since(lastSave) >= partialSaveInterval {
				lastSave = time.Now()
				s.savePartial(run, attempt, partial.String())
			}
		})
		if err == nil {
			err = stepCtx.Err()
		}
		cancel()
		output = prefix + output
		if err == nil {
			// Keep the reply of a step that reports a problem, so the run
			// page shows why and Continue or the supervisor can pick it up.
			switch outcome := readOutcome(output); {
			case outcome.kind == "failed":
				err = fmt.Errorf("the agent reported %s; see its output", outcome.line)
			case outcome.kind == "warning" && run.Definition.OnWarningOf(i) != entity.WarningPass:
				err = warningError{line: outcome.line}
			case outcome.kind == "warning":
				s.logAttempt(run, attempt, "Step finished with a warning, which this step lets pass: "+outcome.line)
			}
			if err != nil {
				partial.Reset()
				partial.WriteString(output)
			}
		}
		if err == nil && checking {
			passed, report, checkErr := s.runCheck(envCtx, run, step, attempt, workspace)
			switch {
			case checkErr != nil:
				err = checkErr
			case !passed:
				partial.Reset()
				partial.WriteString(output)
				err = fmt.Errorf("the check `%s` still fails after the agent:\n%s", step.Check, lastBytes(report, 2048))
			default:
				s.logAttempt(run, attempt, "Check passed after the agent")
			}
		}
	}
	results <- stepResult{step: i, attempt: attempt, output: output, partial: partial.String(), err: err, elapsed: time.Since(started)}
}

// stepIdentity returns ctx with the environment an agent step runs in: its
// profile's variables and, with a GitHub account, that account's token for
// the agent's gh and git push over HTTPS.
func (s *RunService) stepIdentity(ctx context.Context, step entity.Step, call stepCall) (context.Context, error) {
	env := make(map[string]string)
	if call.profile != "" {
		if s.profiles == nil {
			return ctx, errors.New("provider profiles are not available")
		}
		profile, err := s.profiles.Get(step.Provider, call.profile)
		if err != nil {
			return ctx, fmt.Errorf("profile %s/%s: %w", step.Provider, call.profile, err)
		}
		maps.Copy(env, profile.Environment())
		ctx = ports.WithProfileName(ctx, call.profile)
	}
	if call.githubAccount != "" {
		if s.github == nil {
			return ctx, errors.New("GitHub is not available, so the step cannot use a GitHub account")
		}
		token, err := s.github.Token(ctx, call.githubAccount)
		if err != nil {
			return ctx, err
		}
		env["GH_TOKEN"], env["GITHUB_TOKEN"] = token, token
	}
	return ports.WithEnv(ctx, env), nil
}

// maxCheckTimeout bounds one run of a step's check.
const maxCheckTimeout = 15 * time.Minute

// runCheck runs step's check in workspace. passed is true when it exits 0;
// report holds its exit code and the end of its output.
func (s *RunService) runCheck(ctx context.Context, run *entity.Run, step entity.Step, attempt int,
	workspace string) (passed bool, report string, err error) {
	timeout, _ := stepTimeout(step)
	timeout = min(timeout, maxCheckTimeout)
	checkCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	s.logAttempt(run, attempt, fmt.Sprintf("Running check `%s` (timeout=%s)", step.Check, timeout))
	started := time.Now()
	code, output, err := s.commands.Run(checkCtx, workspace, step.Check)
	if err != nil {
		if ctx.Err() == nil && checkCtx.Err() != nil {
			return false, "", fmt.Errorf("the check `%s` did not finish within %s", step.Check, timeout)
		}
		return false, "", fmt.Errorf("the check `%s` could not run: %w", step.Check, err)
	}
	elapsed := time.Since(started).Round(time.Millisecond)
	s.logAttempt(run, attempt, fmt.Sprintf("Check exited %d after %s", code, elapsed))
	output = strings.TrimSpace(output)
	if output == "" {
		output = "(no output)"
	}
	return code == 0, fmt.Sprintf("Exit code %d. Output:\n```\n%s\n```", code, output), nil
}

// lastBytes returns the end of text, at most n bytes.
func lastBytes(text string, n int) string {
	if len(text) <= n {
		return text
	}
	return "…" + text[len(text)-n:]
}

// modelNote describes the model and effort a step asks for, for its log.
func modelNote(step entity.Step) string {
	note := ""
	if step.Model != "" {
		note += ", model=" + step.Model
	}
	if step.Effort != "" {
		note += ", effort=" + step.Effort
	}
	return note
}

func (s *RunService) finishRun(id string, entry *activeRun) {
	delete(s.titles, id)
	entry.cancel()
	close(entry.done)
	delete(s.active, id)
}

func (s *RunService) cancellationState(entry *activeRun) entity.State {
	switch {
	case s.closed:
		return entity.Interrupted
	case entry.pausing:
		return entity.Paused
	}
	return entity.Canceled
}

// save stores run with all its attempts and tells watchers. The caller holds s.mu.
func (s *RunService) save(run entity.Run) bool {
	return s.storeResult(run, s.repository.Save(s.withTitle(run)))
}

// saveAttempt stores run with only attempt i and tells watchers. The caller
// holds s.mu.
func (s *RunService) saveAttempt(run entity.Run, i int) bool {
	return s.storeResult(run, s.repository.SaveAttempt(s.withTitle(run), i))
}

func (s *RunService) storeResult(run entity.Run, err error) bool {
	if err != nil {
		s.storageErr = fmt.Errorf("save workflow state: %w", err)
		s.runLog(run).Error("could not save run state; new runs are blocked", "state", run.State, "error", err)
		return false
	}
	s.feed.changed(runKey(run.ID))
	return true
}

// savePartial stores a running attempt's text so far. Watchers already have
// it from the feed, so they are not told. A failure is only logged: the final
// save reports storage problems.
func (s *RunService) savePartial(run *entity.Run, attempt int, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if attempt >= len(run.Attempts) || run.Attempts[attempt].State != entity.Running {
		return
	}
	run.Attempts[attempt].Output = text
	if err := s.repository.SaveAttempt(s.withTitle(*run), attempt); err != nil {
		s.runLog(*run).Warn("could not save partial output", "error", err)
	}
}

func keptNote(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(" (kept %d bytes of partial output)", n)
}

const continueInstruction = "\n\n---\nYou already started answering the request above, but were cut off. " +
	"Your partial answer is between the markers below. Continue exactly where it stops: " +
	"do not repeat any of it, do not add an introduction, and write only the rest.\n\n" +
	"<<<PARTIAL ANSWER\n"

const continueEnd = "\nPARTIAL ANSWER>>>\n"

// continuePrompt asks the provider to finish partial instead of starting over.
// resumePrompt asks a resumed session to finish its step. The session already
// holds the step's instructions and everything it did.
func resumePrompt(failure string) string {
	prompt := "You were stopped before you finished this task"
	if failure != "" {
		prompt += " (" + failure + ")"
	}
	return prompt + ". Continue the same task from where you stopped. The files you already created or changed " +
		"are still in the working directory: check them instead of starting over. When you are done, reply with " +
		"the final answer the task asked for."
}

// saveSession records the CLI session attempt runs in, so Continue can resume
// it even after a crash.
// logAttempt adds an info line to a running attempt's log.
func (s *RunService) logAttempt(run *entity.Run, attempt int, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if attempt < len(run.Attempts) {
		run.AppendLog(attempt, "info", message)
	}
}

// toolsNote describes the skills and scripts a step got, for its log.
func toolsNote(step entity.Step, tools ports.Tools) string {
	var parts []string
	if len(step.Skills) > 0 {
		how := "in the prompt"
		if tools.PluginDir != "" {
			how = "as Claude skills"
		}
		parts = append(parts, fmt.Sprintf("skills %s (%s)", strings.Join(step.Skills, ", "), how))
	}
	if len(step.Scripts) > 0 {
		parts = append(parts, fmt.Sprintf("scripts %s in %s", strings.Join(step.Scripts, ", "), tools.ScriptsDir))
	}
	return "Library: " + strings.Join(parts, "; ")
}

func (s *RunService) saveSession(run *entity.Run, attempt int, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if attempt >= len(run.Attempts) || run.Attempts[attempt].SessionID == id {
		return
	}
	run.Attempts[attempt].SessionID = id
	run.AppendLog(attempt, "info", "Session "+id+" (Continue resumes it if the step stops)")
	if err := s.repository.SaveAttempt(s.withTitle(*run), attempt); err != nil {
		s.runLog(*run).Warn("could not save session", "error", err)
	}
}

// revisePrompt asks a resumed session to change the answer it gave.
func revisePrompt(instruction string) string {
	return "The user reviewed your final answer and asks for this change:\n\n" + instruction +
		"\n\nMake the change. Reply with the complete revised final answer, not only the changed parts: " +
		"it replaces your previous answer and the next steps read it."
}

const reviseOutput = "\n\n---\nYou already answered the request above. Your answer was:\n<<<PREVIOUS ANSWER\n"

const reviseRequest = "\nPREVIOUS ANSWER>>>\n\nThe user reviewed it and asks for this change:\n\n"

const reviseEnd = "\n\nReply with the complete revised answer, not only the changed parts: it replaces the previous one."

// reviseWithOutput asks for a revision without a session: the step's prompt,
// its previous answer and the change asked for.
func reviseWithOutput(prompt, output, instruction string) (string, error) {
	if len(prompt)+len(reviseOutput)+len(output)+len(reviseRequest)+len(instruction)+len(reviseEnd) > entity.MaxPromptBytes {
		return "", errors.New("prompt with the previous output and the change exceeds 1 MiB; retry the step instead")
	}
	return prompt + reviseOutput + output + reviseRequest + instruction + reviseEnd, nil
}

func continuePrompt(prompt, partial string) (string, error) {
	if len(prompt)+len(continueInstruction)+len(partial)+len(continueEnd) > entity.MaxPromptBytes {
		return "", errors.New("prompt with the partial output exceeds 1 MiB; use Retry to start the step over")
	}
	return prompt + continueInstruction + partial + continueEnd, nil
}

func (s *RunService) runLog(run entity.Run) *slog.Logger {
	return s.log.With("run", run.ID, "workflow", run.Definition.ID)
}

// stepAttempts counts attempts of step index, including the current one.
func stepAttempts(run entity.Run, index int) int {
	n := 0
	for _, attempt := range run.Attempts {
		if attempt.Step == index {
			n++
		}
	}
	return n
}

func renderStepPrompt(step entity.Step, brief string, outputs map[string]string) (string, error) {
	prompt, err := renderPrompt(step.Prompt, brief, outputs)
	structure := strings.TrimSpace(step.ResponseStructure)
	if err != nil || structure == "" {
		return prompt, err
	}
	const instruction = "\n\nReturn your response using this structure:\n"
	if len(prompt)+len(instruction)+len(structure) > entity.MaxPromptBytes {
		return "", fmt.Errorf("rendered prompt with response structure exceeds 1 MiB")
	}
	return prompt + instruction + structure, nil
}

func renderPrompt(template, brief string, outputs map[string]string) (string, error) {
	var result strings.Builder
	cursor := 0
	for _, match := range placeholder.FindAllStringSubmatchIndex(template, -1) {
		key := template[match[2]:match[3]]
		value := brief
		if key != "input.brief" {
			value = outputs[strings.TrimSuffix(strings.TrimPrefix(key, "steps."), ".output")]
		}
		if result.Len()+match[0]-cursor+len(value) > entity.MaxPromptBytes {
			return "", errors.New("rendered prompt exceeds 1 MiB")
		}
		result.WriteString(template[cursor:match[0]])
		result.WriteString(value)
		cursor = match[1]
	}
	if result.Len()+len(template)-cursor > entity.MaxPromptBytes {
		return "", errors.New("rendered prompt exceeds 1 MiB")
	}
	result.WriteString(template[cursor:])
	return result.String(), nil
}
