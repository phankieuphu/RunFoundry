package services

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"ai-workflow-runner/internal/domain/entity"
	"ai-workflow-runner/internal/domain/ports"
)

var (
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
	runner      *Runner
	log         *slog.Logger
	feed        *feed
	repository  ports.RunRepository
	maxParallel int
	// github reads pull requests for GitHub steps; nil rejects them.
	github ports.GitHub
	// jira reads and writes Jira for Jira steps; nil rejects them.
	jira ports.Jira
	// workflows finds the workflows Run workflow steps run; nil rejects them.
	workflows  entity.WorkflowLookup
	mu         sync.Mutex
	active     string
	cancel     context.CancelFunc
	done       chan struct{}
	closed     bool
	storageErr error
}

// RunOption configures a RunService.
type RunOption func(*RunService)

// WithGitHub lets workflows use GitHub steps, read through github.
func WithGitHub(github ports.GitHub) RunOption {
	return func(s *RunService) { s.github = github }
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
	for _, run := range runs {
		if run.State == entity.Running {
			run, err = repository.Get(run.ID)
			if err != nil {
				return nil, err
			}
			run.State = entity.Interrupted
			// Keep the partial output saved before the stop; Continue can use it.
			for i, attempt := range run.Attempts {
				run.FinishAttempt(i, entity.Interrupted, attempt.Output, "application stopped")
			}
			if err := repository.Save(run); err != nil {
				return nil, err
			}
			logger.Warn("run interrupted by previous shutdown", "run", run.ID, "workflow", run.Definition.ID)
		}
	}
	service := &RunService{runner: runner, log: logger, feed: newFeed(), repository: repository, maxParallel: DefaultMaxParallel}
	for _, option := range options {
		option(service)
	}
	return service, nil
}

func (s *RunService) Validate(def entity.Definition) error {
	return s.ValidateWith(def, s.workflows)
}

func (s *RunService) ValidateWith(def entity.Definition, lookup entity.WorkflowLookup) error {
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
	if step.Uses != "" {
		return validateUses(step, expanded)
	}
	if step.IsGitHub() {
		return s.validateGitHub(step)
	}
	if step.IsJira() {
		return s.validateJira(step)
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
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	run := entity.Run{
		ID: hex.EncodeToString(id[:]), Definition: def, Brief: brief, Workspace: workspace,
		GitHubRepo: repo, PullRequests: pulls, JiraProject: project, JiraIssues: issues, Created: time.Now().UTC(),
	}
	run.Definition.Steps = append([]entity.Step(nil), def.Steps...)
	return run.ID, s.launch(run, nil)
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
	if run.State != entity.Failed && run.State != entity.Interrupted {
		return entity.ErrState
	}
	if err := s.validateSteps(run.Definition, true); err != nil {
		return err
	}
	return s.launch(run, nil)
}

func (s *RunService) Continue(id, step string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	run, err := s.repository.Get(id)
	if err != nil {
		return err
	}
	if run.State != entity.Failed && run.State != entity.Interrupted {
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
	return s.launch(run, partials)
}

// launch starts executing run. resume maps step indexes to partial output
// that the provider is asked to continue instead of starting over.
func (s *RunService) launch(run entity.Run, resume map[int]string) error {
	if s.active != "" || s.closed {
		return entity.ErrBusy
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
	if err := s.repository.Save(run); err != nil {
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
	s.active, s.cancel, s.done = run.ID, cancel, make(chan struct{})
	go s.execute(ctx, run, resume)
	return nil
}

func (s *RunService) Cancel(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel == nil || s.active != id {
		return entity.ErrState
	}
	s.log.Info("run cancel requested", "run", id)
	s.cancel()
	return nil
}

func (s *RunService) Close() error {
	s.mu.Lock()
	s.closed = true
	done := s.done
	if s.cancel != nil {
		s.log.Info("stopping active run for shutdown", "run", s.active)
		s.cancel()
	}
	s.mu.Unlock()
	if done != nil {
		<-done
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
	stepDone    // succeeded, now or in an earlier execution
	stepStopped // failed, canceled or interrupted
)

// execute runs every step that has not succeeded yet. A step starts once all
// the steps it needs have succeeded, up to maxParallel at a time. A failure
// does not stop independent steps; steps that need the failed one are left
// waiting (blocked) and the run fails when nothing else can run. Run fields
// are only touched while holding s.mu, since step goroutines save partial
// output concurrently.
func (s *RunService) execute(ctx context.Context, run entity.Run, resume map[int]string) {
	started := time.Now()
	runLog := s.runLog(run)
	defer func() {
		s.mu.Lock()
		state := run.State
		s.mu.Unlock()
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
	}
	ready := func(i int) bool {
		if status[i] != stepWaiting {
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
	running, failed, broken := 0, false, false
	for {
		s.mu.Lock()
		for i := range steps {
			if broken || stepCtx.Err() != nil || running >= s.maxParallel {
				break
			}
			if !ready(i) {
				continue
			}
			attempt, prompt, call, err := s.startAttempt(&run, i, resume[i], outputs)
			if !s.saveAttempt(run, attempt) {
				broken = true
				stopSteps()
				break
			}
			s.feed.start(key, attempt, resume[i])
			status[i] = stepRunning
			running++
			go s.runStep(stepCtx, runLog, &run, steps[i], i, attempt, prompt, call, resume[i], run.Workspace, err, results)
		}
		s.mu.Unlock()
		if running == 0 {
			break
		}

		result := <-results
		running--
		step := steps[result.step]
		elapsed := result.elapsed.Round(time.Millisecond)
		s.mu.Lock()
		stepLog := runLog.With("step", step.ID, "index", result.step, "provider", step.Provider,
			"attempt", stepAttempts(run, result.step))
		switch {
		case stepCtx.Err() != nil:
			stopped := s.cancellationState()
			run.AppendLog(result.attempt, "warn", fmt.Sprintf("Step stopped (%s) after %s%s", stopped, elapsed, keptNote(len(result.partial))))
			run.FinishAttempt(result.attempt, stopped, result.partial, stepCtx.Err().Error())
			status[result.step] = stepStopped
			stepLog.Warn("step stopped", "state", stopped, "duration", elapsed)
		case result.err != nil:
			failed = true
			detail := result.err.Error()
			var summarized interface{ Summary() string }
			if errors.As(result.err, &summarized) {
				detail = summarized.Summary()
			}
			run.AppendLog(result.attempt, "error", fmt.Sprintf("Step failed after %s: %s%s", elapsed, detail, keptNote(len(result.partial))))
			run.FinishAttempt(result.attempt, entity.Failed, result.partial, detail)
			status[result.step] = stepStopped
			stepLog.Error("step failed", "duration", elapsed, "error", detail, "partial_bytes", len(result.partial))
		default:
			outputs[step.ID] = result.output
			run.AppendLog(result.attempt, "info", fmt.Sprintf("Step succeeded in %s (%d bytes output)", elapsed, len(result.output)))
			run.FinishAttempt(result.attempt, entity.Succeeded, result.output, "")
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
	if !broken {
		done := true
		for _, state := range status {
			done = done && state == stepDone
		}
		switch {
		case ctx.Err() != nil:
			run.State = s.cancellationState()
		case done:
			run.State = entity.Succeeded
		default:
			// A step failed; whatever needs it is blocked.
			run.State = entity.Failed
			if !failed {
				runLog.Error("run ended with steps that could not start")
			}
		}
		s.save(run)
	}
	s.finishRun()
}

// startAttempt adds a running attempt for step i and renders its prompt. A
// rendering error is reported by the step goroutine as a step failure. The
// caller holds s.mu and saves the attempt.
// stepCall is what a GitHub or Jira step calls, with its templates filled in.
type stepCall struct {
	github githubCall
	jira   jiraCall
}

func (s *RunService) startAttempt(run *entity.Run, i int, prefix string, outputs map[string]string) (int, string, stepCall, error) {
	step := run.Definition.Steps[i]
	now := time.Now().UTC()
	timeout, _ := stepTimeout(step)
	started := fmt.Sprintf("Step %q started (provider=%s, timeout=%s)", step.ID, step.Provider, timeout)
	switch {
	case step.Uses != "":
		started = fmt.Sprintf("Step %q started (workflow %s)", step.ID, step.Uses)
	case step.IsGitHub():
		started = fmt.Sprintf("Step %q started (github %s, timeout=%s)", step.ID, step.Action, timeout)
	case step.IsJira():
		started = fmt.Sprintf("Step %q started (jira %s, timeout=%s)", step.ID, step.Action, timeout)
	}
	// An earlier attempt of a GitHub write may have created the item already.
	retried := slices.ContainsFunc(run.Attempts, func(a entity.Attempt) bool { return a.Step == i })
	run.Attempts = append(run.Attempts, entity.Attempt{
		Step:      i,
		State:     entity.Running,
		Output:    prefix,
		StartedAt: now,
		Logs:      []entity.LogEntry{{Time: now, Level: "info", Message: started}},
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
		return attempt, "", stepCall{github: call}, err
	}
	if step.IsJira() {
		call, err := prepareJira(*run, step, retried, outputs)
		if err == nil {
			run.AppendLog(attempt, "info", call.describe())
		}
		return attempt, "", stepCall{jira: call}, err
	}
	if run.Workspace != "" {
		run.AppendLog(attempt, "info", "Working directory: "+run.Workspace)
	}
	if prefix != "" {
		run.AppendLog(attempt, "info", fmt.Sprintf("Continuing from %d bytes of partial output", len(prefix)))
	}
	prompt, err := renderStepPrompt(step, run.Brief, outputs)
	if err == nil && prefix != "" {
		prompt, err = continuePrompt(prompt, prefix)
	}
	if err == nil {
		run.AppendLog(attempt, "info", fmt.Sprintf("Prompt rendered (%d bytes); invoking provider %s…", len(prompt), step.Provider))
	}
	return attempt, prompt, stepCall{}, err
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
			stepCtx, cancel := context.WithTimeout(ctx, timeout)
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
	// The folder may disappear while earlier steps run.
	if err == nil && workspace != "" {
		if checkErr := checkWorkspace(workspace); checkErr != nil {
			err = fmt.Errorf("%v. Restore the folder and retry", checkErr)
		}
	}
	if err == nil {
		timeout, _ := stepTimeout(step)
		runLog.Info("step started", "step", step.ID, "index", i, "provider", step.Provider,
			"timeout", timeout, "prompt_bytes", len(prompt))
		stepCtx, cancel := context.WithTimeout(ctx, timeout)
		if workspace != "" {
			stepCtx = ports.WithWorkDir(stepCtx, workspace)
		}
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
	}
	results <- stepResult{step: i, attempt: attempt, output: output, partial: partial.String(), err: err, elapsed: time.Since(started)}
}

func (s *RunService) finishRun() {
	s.cancel()
	close(s.done)
	s.active, s.cancel, s.done = "", nil, nil
}

func (s *RunService) cancellationState() entity.State {
	if s.closed {
		return entity.Interrupted
	}
	return entity.Canceled
}

// save stores run with all its attempts and tells watchers. The caller holds s.mu.
func (s *RunService) save(run entity.Run) bool {
	return s.storeResult(run, s.repository.Save(run))
}

// saveAttempt stores run with only attempt i and tells watchers. The caller
// holds s.mu.
func (s *RunService) saveAttempt(run entity.Run, i int) bool {
	return s.storeResult(run, s.repository.SaveAttempt(run, i))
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
	if err := s.repository.SaveAttempt(*run, attempt); err != nil {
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
