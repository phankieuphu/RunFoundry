package services

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// SupervisedExecutionOptions configures a SupervisedExecutionService. Zero
// values use the defaults.
type SupervisedExecutionOptions struct {
	Bounds SupervisionBounds
	// Capabilities are the capabilities this deployment may grant; a
	// policy's effective capabilities are its requested ones within these.
	Capabilities []string
	// Owner identifies this process in leases.
	Owner string
	// Workflow looks up a catalog workflow for validation; nil disables
	// workflow-specific checks on the validation endpoint.
	Workflow  func(id string) (entity.Definition, error)
	Authorize RunAuthorizer
	// Reauthorize checks, before scheduled work is dispatched, that the
	// execution's initiator still holds permission. A permission error
	// pauses the execution for an eligible person (authorization_revoked);
	// any other error leaves the work for later. Nil allows everything.
	Reauthorize func(ctx context.Context, initiator string, permission entity.Permission) error
	Logger      *slog.Logger
	Now         func() time.Time
	Jitter      func() float64
	// PollInterval is how often due jobs are looked for; LeaseTTL how long
	// a claimed execution or job stays owned without renewal; BusyDelay
	// how long a retry waits when the engine is busy with another run.
	PollInterval time.Duration
	LeaseTTL     time.Duration
	BusyDelay    time.Duration
	// Diagnoser runs AI-assisted diagnosis for hybrid policies; nil makes
	// every unresolved failure pause for a person.
	Diagnoser ports.FailureDiagnoser
	// PullRequests reads pull request and check state for pr.* and ci.*;
	// nil leaves them unavailable (rules reading them pause).
	PullRequests ports.PullRequestStatus
	// ExternalTimeout bounds one pull request state read.
	ExternalTimeout time.Duration
	// Metrics records telemetry; nil records nothing.
	Metrics ports.SupervisionMetrics
}

// SupervisedExecutionService runs supervise mode. The workflow engine
// (RunService) owns execution; this service follows each supervised run,
// asks the decision engine what to do about failures, has the safety
// guard check every proposal, and schedules the resulting work durably.
type SupervisedExecutionService struct {
	runs ports.RunService
	repo ports.SupervisedExecutionRepository
	opts SupervisedExecutionOptions
	log  *slog.Logger

	locks keyedLocks

	mu        sync.Mutex
	following map[string]bool
	configs   map[string]entity.StoredSupervisionConfig

	kick   chan struct{}
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

var _ ports.SupervisedExecutionService = (*SupervisedExecutionService)(nil)

// NewSupervisedExecutionService returns the service; call Start to recover
// executions and begin scheduling, and Close to stop.
func NewSupervisedExecutionService(runs ports.RunService, repo ports.SupervisedExecutionRepository, opts SupervisedExecutionOptions) *SupervisedExecutionService {
	if opts.Bounds == (SupervisionBounds{}) {
		opts.Bounds = DefaultSupervisionBounds
	}
	if opts.Owner == "" {
		id, _ := newUUID()
		opts.Owner = "worker-" + id
	}
	if opts.Authorize == nil {
		opts.Authorize = AuthenticatedRunManagers
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Jitter == nil {
		opts.Jitter = defaultJitter
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = time.Second
	}
	if opts.LeaseTTL <= 0 {
		opts.LeaseTTL = time.Minute
	}
	if opts.BusyDelay <= 0 {
		opts.BusyDelay = 5 * time.Second
	}
	if opts.ExternalTimeout <= 0 {
		opts.ExternalTimeout = 15 * time.Second
	}
	if opts.Metrics == nil {
		opts.Metrics = ports.NopSupervisionMetrics{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &SupervisedExecutionService{runs: runs, repo: repo, opts: opts, log: opts.Logger,
		locks: keyedLocks{locks: make(map[string]*runLock)}, following: make(map[string]bool),
		configs: make(map[string]entity.StoredSupervisionConfig), kick: make(chan struct{}, 1), ctx: ctx, cancel: cancel}
}

// keyedLocks serializes work per run in this process; revisions in the
// store cover other processes.
type keyedLocks struct {
	mu    sync.Mutex
	locks map[string]*runLock
}

func (k *keyedLocks) lock(key string) func() {
	k.mu.Lock()
	l, ok := k.locks[key]
	if !ok {
		l = &runLock{}
		k.locks[key] = l
	}
	l.refs++
	k.mu.Unlock()
	l.Lock()
	return func() {
		l.Unlock()
		k.mu.Lock()
		if l.refs--; l.refs == 0 {
			delete(k.locks, key)
		}
		k.mu.Unlock()
	}
}

// Start recovers executions left by a previous process and starts the
// scheduler.
func (s *SupervisedExecutionService) Start(ctx context.Context) error {
	if err := s.recover(ctx, true); err != nil {
		return err
	}
	s.wg.Add(1)
	go s.schedule()
	return nil
}

// Close stops following runs and scheduling work. Scheduled work stays
// stored for the next start.
func (s *SupervisedExecutionService) Close() {
	s.cancel()
	s.wg.Wait()
}

func (s *SupervisedExecutionService) now() time.Time { return s.opts.Now().UTC() }

func (s *SupervisedExecutionService) wake() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// recover claims executions whose lease expired (all of them after a
// restart), restores their checkpoints and follows their runs again.
// Paused executions keep their interventions; due jobs run on the next
// scheduler pass.
// At startup, a run still on hold whose execution was stored (the process
// stopped between attaching supervision and releasing the run) is released
// now: its supervision is in place, and no step ran before it.
func (s *SupervisedExecutionService) recover(ctx context.Context, startup bool) error {
	claimed, err := s.repo.ClaimExecutions(ctx, s.opts.Owner, s.now(), s.opts.LeaseTTL)
	if err != nil {
		return err
	}
	for _, execution := range claimed {
		run, err := s.runs.Get(execution.RunID)
		if err != nil {
			if !errors.Is(err, entity.ErrNotFound) {
				return err
			}
			continue
		}
		if startup && execution.Status == entity.ExecutionPending && onHold(run) {
			if err := s.runs.Resume(run.ID); err != nil && !errors.Is(err, entity.ErrState) {
				s.log.Warn("could not release a supervised run on hold", "run", run.ID, "error", err)
			}
		}
		s.mu.Lock()
		known := s.following[execution.RunID]
		s.mu.Unlock()
		if !known {
			s.log.Info("supervised execution recovered", "run", execution.RunID, "status", execution.Status, "revision", execution.Revision)
			s.opts.Metrics.Recovered(string(execution.Status))
		}
		s.follow(execution.RunID)
	}
	return nil
}

func (s *SupervisedExecutionService) schedule() {
	defer s.wg.Done()
	ticker := time.NewTicker(s.opts.PollInterval)
	defer ticker.Stop()
	lastClaim := s.now()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
		case <-s.kick:
		}
		if s.now().Sub(lastClaim) >= s.opts.LeaseTTL/3 {
			lastClaim = s.now()
			if err := s.recover(s.ctx, false); err != nil && s.ctx.Err() == nil {
				s.log.Warn("could not renew supervised execution leases", "error", err)
			}
			if pending, err := s.repo.PendingJobs(s.ctx); err == nil {
				s.opts.Metrics.JobsPending(pending)
			}
		}
		s.runDueJobs()
	}
}

// runDueJobs claims due jobs and runs them. A job another worker holds is
// skipped; one whose lease expired is claimed again.
func (s *SupervisedExecutionService) runDueJobs() {
	for {
		jobs, err := s.repo.ClaimDueJobs(s.ctx, s.opts.Owner, s.now(), s.opts.LeaseTTL, 10)
		if err != nil {
			if s.ctx.Err() == nil {
				s.log.Warn("could not claim supervision jobs", "error", err)
			}
			return
		}
		for _, job := range jobs {
			if s.ctx.Err() != nil {
				return
			}
			if err := s.runJob(s.ctx, job); err != nil && s.ctx.Err() == nil {
				s.log.Warn("supervision job failed", "run", job.RunID, "job", job.ID, "kind", job.Kind, "error", err)
			}
		}
		if len(jobs) < 10 {
			return
		}
	}
}

// config returns an execution's immutable policy snapshot.
func (s *SupervisedExecutionService) config(ctx context.Context, runID string) (entity.StoredSupervisionConfig, error) {
	s.mu.Lock()
	cached, ok := s.configs[runID]
	s.mu.Unlock()
	if ok {
		return cached, nil
	}
	stored, found, err := s.repo.RunConfig(ctx, runID)
	if err != nil {
		return entity.StoredSupervisionConfig{}, err
	}
	if !found {
		return entity.StoredSupervisionConfig{}, entity.ErrExecutionNotFound
	}
	s.mu.Lock()
	s.configs[runID] = stored
	s.mu.Unlock()
	return stored, nil
}

// effectiveCapabilities are the requested capabilities this deployment
// may grant.
func (s *SupervisedExecutionService) effectiveCapabilities(config entity.SupervisionConfig) []string {
	var granted []string
	for _, capability := range config.RequestedCapabilities {
		if slices.Contains(s.opts.Capabilities, capability) {
			granted = append(granted, capability)
		}
	}
	return granted
}

// ---- Configuration ----

// Validate implements ports.SupervisedExecutionService.
func (s *SupervisedExecutionService) Validate(_ context.Context, workflowID string, draft json.RawMessage) (ports.SupervisionValidation, error) {
	config, issues := DecodeSupervisionConfig(draft)
	result := ports.SupervisionValidation{Config: config, Errors: []entity.PolicyIssue{}, Warnings: []entity.PolicyIssue{}}
	if len(issues) > 0 {
		result.Errors = issues
		return result, nil
	}
	var steps []string
	if workflowID != "" {
		if s.opts.Workflow == nil {
			result.Errors = append(result.Errors, entity.PolicyIssue{Path: "workflowId", Code: entity.IssueInvalidValue, Message: "Workflows are unavailable."})
			return result, nil
		}
		def, err := s.opts.Workflow(workflowID)
		if err != nil {
			if errors.Is(err, entity.ErrWorkflowNotFound) {
				result.Errors = append(result.Errors, entity.PolicyIssue{Path: "workflowId", Code: entity.IssueInvalidValue, Message: "The workflow does not exist."})
				return result, nil
			}
			return result, err
		}
		if expanded, err := s.runs.Expand(def); err == nil {
			def = expanded
		}
		steps = definitionStepIDs(def)
	}
	errs, warnings := ValidateSupervisionConfig(config, s.opts.Bounds, steps)
	result.Errors = append(result.Errors, errs...)
	result.Warnings = append(result.Warnings, warnings...)
	if config.DecisionMode == entity.DecisionModeHybrid && s.opts.Diagnoser == nil {
		result.Warnings = append(result.Warnings, entity.PolicyIssue{Path: "decisionMode", Code: entity.IssueInvalidValue,
			Message: "AI-assisted diagnosis is not configured on this server; unresolved failures pause for a person."})
	}
	result.Valid = len(result.Errors) == 0
	return result, nil
}

// normalize decodes and validates a complete policy for storage.
func (s *SupervisedExecutionService) normalize(draft json.RawMessage, steps []string) (entity.SupervisionConfig, error) {
	config, issues := DecodeSupervisionConfig(draft)
	if len(issues) > 0 {
		return config, &entity.PolicyError{Issues: issues}
	}
	return config, s.check(config, steps)
}

func (s *SupervisedExecutionService) check(config entity.SupervisionConfig, steps []string) error {
	if errs, _ := ValidateSupervisionConfig(config, s.opts.Bounds, steps); len(errs) > 0 {
		return &entity.PolicyError{Issues: errs}
	}
	return nil
}

// PrepareChatConfig implements ports.SupervisedExecutionService.
func (s *SupervisedExecutionService) PrepareChatConfig(_ context.Context, principal string, draft json.RawMessage) (entity.SupervisionConfig, error) {
	config, err := s.normalize(draft, nil)
	if err != nil {
		return config, err
	}
	if config.Enabled {
		if err := checkPrincipal(principal); err != nil {
			return config, err
		}
	}
	return config, nil
}

// SaveChatConfig implements ports.SupervisedExecutionService. Changing a
// chat's policy never changes runs that already started: they keep their
// snapshots.
// An enabled policy needs a principal; a disabled one is stored as
// created by "anonymous" when there is none.
func (s *SupervisedExecutionService) SaveChatConfig(ctx context.Context, principal, chatID string, config entity.SupervisionConfig, expectedRevision int64) (entity.StoredSupervisionConfig, error) {
	createdBy := principal
	if config.Enabled || principal != "" {
		if err := checkPrincipal(principal); err != nil {
			return entity.StoredSupervisionConfig{}, err
		}
	} else {
		createdBy = "anonymous"
	}
	if strings.TrimSpace(chatID) == "" {
		return entity.StoredSupervisionConfig{}, fmt.Errorf("%w: chat ID is required", entity.ErrInvalid)
	}
	if expectedRevision < 0 {
		return entity.StoredSupervisionConfig{}, fmt.Errorf("%w: expectedRevision must not be negative", entity.ErrInvalid)
	}
	if err := s.check(config, nil); err != nil {
		return entity.StoredSupervisionConfig{}, err
	}
	stored, err := s.repo.SaveChatConfig(ctx, chatID, config, createdBy, expectedRevision)
	if err == nil {
		s.log.Info("supervision policy saved", "chat", chatID, "revision", stored.Revision, "enabled", config.Enabled, "principal", principal)
	}
	return stored, err
}

// CreateChatConfig implements ports.SupervisedExecutionService.
func (s *SupervisedExecutionService) CreateChatConfig(ctx context.Context, principal string, chat entity.Chat, config entity.SupervisionConfig) (entity.StoredSupervisionConfig, error) {
	createdBy := principal
	if config.Enabled || principal != "" {
		if err := checkPrincipal(principal); err != nil {
			return entity.StoredSupervisionConfig{}, err
		}
	} else {
		createdBy = "anonymous"
	}
	if strings.TrimSpace(chat.ID) == "" {
		return entity.StoredSupervisionConfig{}, fmt.Errorf("%w: chat ID is required", entity.ErrInvalid)
	}
	if err := s.check(config, nil); err != nil {
		return entity.StoredSupervisionConfig{}, err
	}
	stored, err := s.repo.CreateChatWithConfig(ctx, chat, config, createdBy)
	if err == nil {
		s.log.Info("supervised chat created", "chat", chat.ID, "revision", stored.Revision, "enabled", config.Enabled, "principal", principal)
	}
	return stored, err
}

// ChatConfig implements ports.SupervisedExecutionService.
func (s *SupervisedExecutionService) ChatConfig(ctx context.Context, chatID string) (entity.StoredSupervisionConfig, error) {
	stored, found, err := s.repo.ChatConfig(ctx, chatID, 0)
	if err != nil {
		return stored, err
	}
	if !found {
		return stored, entity.ErrSupervisionConfigNotFound
	}
	return stored, nil
}

// ResolveRunConfig implements ports.SupervisedExecutionService.
func (s *SupervisedExecutionService) ResolveRunConfig(ctx context.Context, principal, chatID string, revision int64, def entity.Definition) (entity.StoredSupervisionConfig, error) {
	if err := checkPrincipal(principal); err != nil {
		return entity.StoredSupervisionConfig{}, err
	}
	if revision < 0 {
		return entity.StoredSupervisionConfig{}, fmt.Errorf("%w: supervisionConfigRevision must be positive", entity.ErrInvalid)
	}
	latest, err := s.ChatConfig(ctx, chatID)
	if err != nil {
		return latest, err
	}
	if revision != 0 && revision != latest.Revision {
		// Older revisions exist but are stale: runs start with the policy
		// the chat has now.
		return entity.StoredSupervisionConfig{}, entity.ErrStaleRevision
	}
	if !latest.Config.Enabled {
		return entity.StoredSupervisionConfig{}, fmt.Errorf("%w: supervision is disabled for this chat", entity.ErrInvalid)
	}
	if expanded, err := s.runs.Expand(def); err == nil {
		def = expanded
	}
	if err := s.check(latest.Config, definitionStepIDs(def)); err != nil {
		return entity.StoredSupervisionConfig{}, err
	}
	return latest, nil
}

// ---- Execution lifecycle ----

// Attach implements ports.SupervisedExecutionService.
func (s *SupervisedExecutionService) Attach(ctx context.Context, principal, runID string, config entity.StoredSupervisionConfig) (entity.SupervisedExecution, bool, error) {
	run, err := s.manageable(principal, runID)
	if err != nil {
		return entity.SupervisedExecution{}, false, err
	}
	if !config.Config.Enabled {
		return entity.SupervisedExecution{}, false, fmt.Errorf("%w: the policy has supervision disabled", entity.ErrInvalid)
	}
	if err := s.check(config.Config, definitionStepIDs(run.Definition)); err != nil {
		return entity.SupervisedExecution{}, false, err
	}
	unlock := s.locks.lock(runID)
	defer unlock()
	if existing, found, err := s.repo.GetExecution(ctx, runID); err != nil {
		return existing, false, err
	} else if found {
		return existing, false, nil
	}
	if run.State == entity.Succeeded || run.State == entity.Canceled {
		return entity.SupervisedExecution{}, false, fmt.Errorf("%w: %s", entity.ErrRunNotEligible, entity.ReasonRunFinished)
	}
	snapshotID, err := newUUID()
	if err != nil {
		return entity.SupervisedExecution{}, false, err
	}
	now := s.now()
	snapshot := entity.StoredSupervisionConfig{ID: snapshotID, RunID: runID, Revision: 1, Config: config.Config, CreatedBy: principal, CreatedAt: now}
	deadline := now.Add(time.Duration(config.Config.Limits.ExecutionTimeoutSeconds) * time.Second)
	execution := entity.SupervisedExecution{RunID: runID, ConfigID: snapshotID, Status: entity.ExecutionPending,
		ExecutionDeadline: deadline, LeaseOwner: s.opts.Owner, LeaseExpiresAt: now.Add(s.opts.LeaseTTL)}
	execution.Checkpoint.Initiator = principal
	jobID, err := newUUID()
	if err != nil {
		return entity.SupervisedExecution{}, false, err
	}
	jobs := []entity.SupervisionJob{{ID: jobID, RunID: runID, Kind: entity.JobExecutionDeadline, DueAt: deadline, Status: entity.JobPending}}
	created, isNew, err := s.repo.StartExecution(ctx, snapshot, config.ChatID, config.Revision, execution, jobs)
	if err != nil {
		return created, false, err
	}
	if isNew {
		s.log.Info("supervised execution started", "run", runID, "config", snapshotID, "chat", config.ChatID, "revision", config.Revision, "principal", principal)
		s.follow(runID)
		s.runs.Notify(runID)
	}
	return created, isNew, nil
}

// manageable returns the run after checking principal may manage it.
func (s *SupervisedExecutionService) manageable(principal, runID string) (entity.Run, error) {
	if err := checkPrincipal(principal); err != nil {
		return entity.Run{}, err
	}
	run, err := s.runs.Get(runID)
	if err != nil {
		return entity.Run{}, err
	}
	if err := s.opts.Authorize(principal, run); err != nil {
		return entity.Run{}, err
	}
	return run, nil
}

// Execution implements ports.SupervisedExecutionService.
func (s *SupervisedExecutionService) Execution(ctx context.Context, runID string) (entity.SupervisedExecution, error) {
	if _, err := s.runs.Get(runID); err != nil {
		return entity.SupervisedExecution{}, err
	}
	execution, found, err := s.repo.GetExecution(ctx, runID)
	if err != nil {
		return execution, err
	}
	if !found {
		return execution, entity.ErrExecutionNotFound
	}
	return execution, nil
}

// decisionCursor is the opaque pagination cursor.
type decisionCursor struct {
	CreatedAt time.Time `json:"t"`
	ID        string    `json:"id"`
}

// Decisions implements ports.SupervisedExecutionService.
func (s *SupervisedExecutionService) Decisions(ctx context.Context, runID string, limit int, cursor string) ([]entity.SupervisorDecision, string, error) {
	if _, err := s.runs.Get(runID); err != nil {
		return nil, "", err
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		return nil, "", fmt.Errorf("%w: limit must be at most 200", entity.ErrInvalid)
	}
	var after *ports.DecisionCursor
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		var c decisionCursor
		if err != nil || json.Unmarshal(raw, &c) != nil || c.ID == "" {
			return nil, "", fmt.Errorf("%w: invalid cursor", entity.ErrInvalid)
		}
		after = &ports.DecisionCursor{CreatedAt: c.CreatedAt, ID: c.ID}
	}
	items, err := s.repo.Decisions(ctx, runID, limit+1, after)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(items) > limit {
		items = items[:limit]
		last := items[len(items)-1]
		raw, _ := json.Marshal(decisionCursor{CreatedAt: last.CreatedAt, ID: last.ID})
		next = base64.RawURLEncoding.EncodeToString(raw)
	}
	return items, next, nil
}

// ---- Following runs ----

// follow observes the run's changes until its execution finishes or the
// service stops.
func (s *SupervisedExecutionService) follow(runID string) {
	s.mu.Lock()
	if s.following[runID] || s.ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	s.following[runID] = true
	s.mu.Unlock()
	ctx, cancel := context.WithCancel(s.ctx)
	updates, err := s.runs.Watch(ctx, runID)
	if err != nil {
		cancel()
		s.mu.Lock()
		delete(s.following, runID)
		s.mu.Unlock()
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		defer func() {
			s.mu.Lock()
			delete(s.following, runID)
			s.mu.Unlock()
		}()
		for update := range updates {
			if update.Snapshot == nil {
				continue
			}
			done, err := s.observe(ctx, *update.Snapshot)
			if err != nil && ctx.Err() == nil {
				s.log.Warn("could not update supervised execution", "run", runID, "error", err)
			}
			if done {
				return
			}
		}
	}()
}

// observe brings the execution in line with a new snapshot of its run and
// decides about new failures. done reports that the execution finished.
func (s *SupervisedExecutionService) observe(ctx context.Context, snapshot entity.Run) (bool, error) {
	// Pull request and check state is read without holding the run's
	// lock, so a slow GitHub call never delays a stop.
	var external EvalContext
	fetched := false
	fetch := func(run entity.Run) {
		fetched = true
		if stored, err := s.config(ctx, run.ID); err == nil {
			external = s.externalContext(ctx, run, stored.Config, failureNeedsVerification(run))
		}
	}
	if snapshot.State == entity.Failed || snapshot.State == entity.Interrupted {
		fetch(snapshot)
	} else if snapshot.State == entity.Running {
		// Success rules that read pr.* or ci.* need them only when a step
		// newly succeeded.
		if stored, err := s.config(ctx, snapshot.ID); err == nil && len(successRules(stored.Config)) > 0 && policyReadsExternal(stored.Config) {
			if current, found, err := s.repo.GetExecution(ctx, snapshot.ID); err == nil && found && pendingSuccess(snapshot, current.Checkpoint) {
				fetch(snapshot)
			}
		}
	}
	unlock := s.locks.lock(snapshot.ID)
	defer func() { unlock() }()
	for try := 0; try < 4; try++ {
		// The snapshot may predate a dispatch that happened while this
		// waited for the lock: decide on the run as it is now.
		run, err := s.runs.Get(snapshot.ID)
		if err != nil {
			return false, err
		}
		if (run.State == entity.Failed || run.State == entity.Interrupted) && !fetched {
			unlock()
			fetch(run)
			unlock = s.locks.lock(snapshot.ID)
			continue
		}
		execution, found, err := s.repo.GetExecution(ctx, run.ID)
		if err != nil {
			return false, err
		}
		if !found || execution.Status.Terminal() {
			return true, nil
		}
		stored, err := s.config(ctx, run.ID)
		if err != nil {
			return false, err
		}
		plan, err := s.plan(run, execution, stored, external)
		if err != nil {
			return false, err
		}
		if plan == nil {
			return false, nil
		}
		updated, err := s.repo.Apply(ctx, plan.change)
		if errors.Is(err, entity.ErrStaleRevision) {
			continue
		}
		if err != nil {
			return false, err
		}
		s.afterCommit(run, execution, updated, plan)
		return updated.Status.Terminal(), nil
	}
	return false, nil
}

// executionPlan is a change to commit and what to do once it is stored.
type executionPlan struct {
	change ports.ExecutionChange
	// cancelRun and pauseRun ask the engine to stop or pause the run
	// after the state is stored, so no dispatch races the decision.
	cancelRun bool
	pauseRun  bool
	// mode and evaluation describe how the plan's automatic decision was
	// made, for metrics.
	mode       string
	evaluation time.Duration
	// retries labels the retries the plan schedules: automatic, manual,
	// corrective or busy.
	retries []string
}

func (p *executionPlan) resolve(decisionID, outcome string) {
	if p.change.ResolveDecisions == nil {
		p.change.ResolveDecisions = make(map[string]string)
	}
	p.change.ResolveDecisions[decisionID] = outcome
}

// plan computes the execution's next state for run; nil when nothing
// changes.
func (s *SupervisedExecutionService) plan(run entity.Run, execution entity.SupervisedExecution, stored entity.StoredSupervisionConfig, external EvalContext) (*executionPlan, error) {
	now := s.now()
	next := cloneExecution(execution)
	if execution.Status == entity.ExecutionPending && onHold(run) {
		// Created on hold: the run is released once its supervision is
		// stored, so there is nothing to follow yet.
		return nil, nil
	}
	plan := &executionPlan{change: ports.ExecutionChange{ExpectedRevision: execution.Revision}}
	syncCheckpoint(&next, run)
	// A correction is verified once the step it was for succeeds again.
	for stepID, decisionID := range next.Checkpoint.VerifyingCorrections {
		if slices.Contains(next.Checkpoint.CompletedSteps, stepID) {
			plan.resolve(decisionID, entity.DecisionSucceeded)
			delete(next.Checkpoint.VerifyingCorrections, stepID)
		}
	}
	if next.Status == entity.ExecutionPending && (run.State == entity.Running || run.State == entity.Failed ||
		run.State == entity.Interrupted || run.State == entity.Paused) {
		next.Status = entity.ExecutionRunning
	}
	switch run.State {
	case entity.Succeeded:
		// The last steps' successes are still evaluated, for the record:
		// the workflow already finished, so there is nothing to stop.
		s.decideSuccess(plan, &next, run, stored, external, now)
		moveTo(&next, entity.ExecutionCompleted)
		next.Intervention, next.NextActionAt = nil, time.Time{}
		plan.change.CancelPendingJobs = true
		plan.change.Operations = append(plan.change.Operations, completedOperations(run, now)...)
	case entity.Canceled:
		moveTo(&next, entity.ExecutionStopped)
		next.Intervention, next.NextActionAt = nil, time.Time{}
		plan.change.CancelPendingJobs = true
		plan.change.Decisions = append(plan.change.Decisions, s.newDecision(run.ID, next.CurrentStepID, stored.ID, Recommendation{
			Action: entity.ActionStop, Source: entity.DecisionSourceHuman,
			Explanation: "The run was canceled through the run controls.",
		}, "run-controls", entity.DecisionSucceeded, now))
	case entity.Running:
		switch next.Status {
		case entity.ExecutionPaused, entity.ExecutionFailed:
			// Resumed through the run controls, which GuardRunControl
			// allowed: the intervention is over.
			if next.Intervention != nil {
				plan.change.Decisions = append(plan.change.Decisions, s.newDecision(run.ID, next.CurrentStepID, stored.ID, Recommendation{
					Action: entity.ActionRetry, Source: entity.DecisionSourceHuman,
					Explanation: "The run was resumed through the run controls.",
				}, "run-controls", entity.DecisionSucceeded, now))
			}
			next.Status, next.Intervention = entity.ExecutionRunning, nil
			plan.change.CancelPendingJobs = true
		}
		if next.Status == entity.ExecutionRunning && !next.ExecutionDeadline.IsZero() && !now.Before(next.ExecutionDeadline) {
			s.pauseFor(plan, &next, run, stored, Recommendation{Action: entity.ActionPause, Source: entity.DecisionSourceSafety,
				Category: "execution_timeout", Explanation: "The execution reached its time limit; a person must decide how to continue."}, now)
			plan.pauseRun = true
		}
		if next.Status == entity.ExecutionRunning {
			s.decideSuccess(plan, &next, run, stored, external, now)
		}
	case entity.Paused:
		if next.Status != entity.ExecutionPaused && next.Status != entity.ExecutionRetrying {
			s.pauseFor(plan, &next, run, stored, Recommendation{Action: entity.ActionPause, Source: entity.DecisionSourceHuman,
				Category: "run_paused", Explanation: "The run was paused through the run controls."}, now)
		}
	case entity.Failed, entity.Interrupted:
		// Steps that succeeded before the failure are evaluated first: a
		// success rule that stops or pauses decides.
		if next.Status == entity.ExecutionRunning && !s.decideSuccess(plan, &next, run, stored, external, now) {
			s.decideFailure(plan, &next, run, stored, external, now)
		}
	}
	plan.change.Execution = next
	if len(plan.change.Decisions) == 0 && len(plan.change.Jobs) == 0 && !plan.change.CancelPendingJobs && len(plan.change.ResolveDecisions) == 0 &&
		len(plan.change.Operations) == 0 && sameExecution(execution, next) {
		return nil, nil
	}
	return plan, nil
}

// syncCheckpoint records which steps completed and which run now.
func syncCheckpoint(next *entity.SupervisedExecution, run entity.Run) {
	outputs := run.Outputs()
	var completed, active []string
	latest := latestAttempts(run)
	for i, step := range run.Definition.Steps {
		if _, ok := outputs[step.ID]; ok {
			completed = append(completed, step.ID)
		}
		if a := latest[i]; a >= 0 && run.Attempts[a].State == entity.Running {
			active = append(active, step.ID)
		}
	}
	next.Checkpoint.CompletedSteps, next.Checkpoint.ActiveSteps = completed, active
	if len(active) > 0 {
		next.CurrentStepID = active[0]
	}
}

// latestAttempts returns, per step index, the index of its newest attempt
// or -1.
func latestAttempts(run entity.Run) []int {
	latest := make([]int, len(run.Definition.Steps))
	for i := range latest {
		latest[i] = -1
	}
	for i, attempt := range run.Attempts {
		if attempt.Step >= 0 && attempt.Step < len(latest) {
			latest[attempt.Step] = i
		}
	}
	return latest
}

func attemptCount(run entity.Run, step int) int {
	n := 0
	for _, attempt := range run.Attempts {
		if attempt.Step == step {
			n++
		}
	}
	return n
}

// decideFailure decides about the first failed step the execution has not
// decided about yet.
func (s *SupervisedExecutionService) decideFailure(plan *executionPlan, next *entity.SupervisedExecution, run entity.Run, stored entity.StoredSupervisionConfig, external EvalContext, now time.Time) {
	latest := latestAttempts(run)
	cp := &next.Checkpoint
	for i, step := range run.Definition.Steps {
		a := latest[i]
		if a < 0 {
			continue
		}
		attempt := run.Attempts[a]
		if attempt.State != entity.Failed && attempt.State != entity.Interrupted && attempt.State != entity.Canceled {
			continue
		}
		count := attemptCount(run, i)
		if cp.HandledAttempts[step.ID] >= count {
			continue
		}
		cp.HandledAttempts = setCount(cp.HandledAttempts, step.ID, count)
		next.CurrentStepID = step.ID
		// A correction whose step failed again did not work.
		for corrected, decisionID := range cp.VerifyingCorrections {
			if corrected == step.ID || correctedTarget(cp, corrected) == step.ID {
				plan.resolve(decisionID, entity.DecisionFailed)
				delete(cp.VerifyingCorrections, corrected)
			}
		}
		if attempt.State == entity.Interrupted || (attempt.State == entity.Canceled && run.State == entity.Interrupted) {
			// Interrupted by a restart, not a failure of the step: resume
			// from the checkpoint without using the retry budget.
			rec := Recommendation{Action: entity.ActionRetry, Source: entity.DecisionSourceDefault, Category: "interrupted",
				Explanation: "The run was interrupted (for example by a restart); resuming it from its checkpoint."}
			s.retryFor(plan, next, run.ID, step.ID, stored, rec, 0, false, now)
			return
		}
		failure := ClassifyFailure(attempt.Error)
		cp.LastFailure = &entity.FailureRecord{StepID: step.ID, Category: failure.Category, Message: failure.Message,
			RetryAfterSeconds: int(failure.RetryAfter / time.Second)}
		started := time.Now()
		rec := Decide(DecisionInput{
			Config: stored.Config, StepID: step.ID, Failure: failure, RetryCount: cp.StepRetries[step.ID],
			Context: withExternal(evalContext(run, i, attempt, failure, cp.StepRetries[step.ID], stored.Config, *cp), external), Checkpoint: *cp,
			Now: now, Deadline: next.ExecutionDeadline, Capabilities: s.effectiveCapabilities(stored.Config), Jitter: s.opts.Jitter,
			StepOptional: step.Optional,
		})
		plan.mode, plan.evaluation = "deterministic", time.Since(started)
		if s.needsDiagnosis(stored.Config, rec) {
			s.startDiagnosis(plan, next, run.ID, step.ID, stored, rec, now)
			return
		}
		s.apply(plan, next, run, step.ID, stored, rec, now)
		return
	}
	// Stopped without a failure the supervisor has not seen, for example
	// because steps are blocked: a person decides.
	s.pauseFor(plan, next, run, stored, Recommendation{Action: entity.ActionPause, Source: entity.DecisionSourceDefault,
		Category: CategoryUnknown, Explanation: "The run stopped without a new failure to recover from; a person must decide."}, now)
}

// successRules are the policy's rules evaluated after a step succeeds.
func successRules(config entity.SupervisionConfig) []entity.SupervisionRule {
	var rules []entity.SupervisionRule
	for _, rule := range config.Rules {
		if rule.Trigger() == entity.TriggerSuccess {
			rules = append(rules, rule)
		}
	}
	return rules
}

// pendingSuccess reports whether a step succeeded that the success rules
// have not evaluated yet.
func pendingSuccess(run entity.Run, cp entity.ExecutionCheckpoint) bool {
	for i, a := range latestAttempts(run) {
		if a >= 0 && run.Attempts[a].State == entity.Succeeded && cp.SuccessHandled[run.Definition.Steps[i].ID] < attemptCount(run, i) {
			return true
		}
	}
	return false
}

// decideSuccess evaluates the success rules, in order, for every step that
// succeeded since the last observation: the conditional control flow of a
// workflow that is going well. The first rule that matches decides for
// the step: continue lets the workflow go on, stop ends it before any
// later step starts, and pause asks a person. It reports whether the
// execution stopped or paused.
func (s *SupervisedExecutionService) decideSuccess(plan *executionPlan, next *entity.SupervisedExecution, run entity.Run, stored entity.StoredSupervisionConfig, external EvalContext, now time.Time) bool {
	rules := successRules(stored.Config)
	if len(rules) == 0 {
		return false
	}
	latest := latestAttempts(run)
	cp := &next.Checkpoint
	for i, step := range run.Definition.Steps {
		a := latest[i]
		if a < 0 || run.Attempts[a].State != entity.Succeeded {
			continue
		}
		count := attemptCount(run, i)
		if cp.SuccessHandled[step.ID] >= count {
			continue
		}
		cp.SuccessHandled = setCount(cp.SuccessHandled, step.ID, count)
		values := withExternal(evalContext(run, i, run.Attempts[a], Failure{}, cp.StepRetries[step.ID], stored.Config, *cp), external)
		for _, rule := range rules {
			rec, matched := applyRule(rule, DecisionInput{Config: stored.Config, StepID: step.ID, Context: values, Checkpoint: *cp, Now: now})
			if !matched {
				continue
			}
			rec.Category = "rule_" + rec.Action
			rec.Explanation = fmt.Sprintf("After step %s succeeded: %s", step.ID, rec.Explanation)
			next.CurrentStepID = step.ID
			if run.State == entity.Succeeded && rec.Action != entity.ActionContinue {
				rec.Explanation += " The workflow had already finished, so nothing was left to " + rec.Action + "."
				plan.change.Decisions = append(plan.change.Decisions,
					s.newDecision(run.ID, step.ID, stored.ID, rec, "supervisor", entity.DecisionBlocked, now))
				break
			}
			switch rec.Action {
			case entity.ActionStop:
				s.apply(plan, next, run, step.ID, stored, rec, now)
				return true
			case entity.ActionPause:
				s.pauseFor(plan, next, run, stored, rec, now)
				plan.pauseRun = run.State == entity.Running
				return true
			default: // continue: the workflow goes on as planned
				plan.change.Decisions = append(plan.change.Decisions,
					s.newDecision(run.ID, step.ID, stored.ID, rec, "supervisor", entity.DecisionSucceeded, now))
			}
			break
		}
	}
	return false
}

func setCount(m map[string]int, key string, value int) map[string]int {
	if m == nil {
		m = make(map[string]int)
	}
	m[key] = value
	return m
}

// evalContext is what conditions may read about a failure.
func evalContext(run entity.Run, stepIndex int, attempt entity.Attempt, failure Failure, retries int, config entity.SupervisionConfig, cp entity.ExecutionCheckpoint) EvalContext {
	step := run.Definition.Steps[stepIndex]
	values := EvalContext{
		"step.id":        step.ID,
		"step.status":    string(attempt.State),
		"step.output":    truncateRunes(attempt.Output, 4096),
		"step.required":  !step.Optional,
		"error.category": failure.Category,
		"error.message":  failure.Message,
		"retry.count":    float64(retries),
		"retry.max":      float64(config.RetryPolicy.MaxRetries),
		"loop.iteration": float64(cp.LoopIterations[cp.ActiveLoop]),
	}
	latest := latestAttempts(run)
	for i, other := range run.Definition.Steps {
		status := "pending"
		if a := latest[i]; a >= 0 {
			status = string(run.Attempts[a].State)
			values["steps."+other.ID+".output"] = truncateRunes(run.Attempts[a].Output, 4096)
		}
		values["steps."+other.ID+".status"] = status
	}
	// pr.* and ci.* stay absent: no adapter reports them yet, and a rule
	// that reads them pauses rather than guessing.
	return values
}

func truncateRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// apply turns an approved recommendation into the execution's next state.
func (s *SupervisedExecutionService) apply(plan *executionPlan, next *entity.SupervisedExecution, run entity.Run, stepID string, stored entity.StoredSupervisionConfig, rec Recommendation, now time.Time) {
	if rec.Blocked != nil {
		blocked := s.newDecision(run.ID, stepID, stored.ID, *rec.Blocked, "supervisor", entity.DecisionBlocked, now.Add(-time.Millisecond))
		plan.change.Decisions = append(plan.change.Decisions, blocked)
	}
	cp := &next.Checkpoint
	switch rec.Action {
	case entity.ActionFixAndRetry:
		cp.ActiveLoop = ""
		evidence := ""
		if cp.LastFailure != nil {
			evidence = cp.LastFailure.Message
		}
		correction, err := PlanCorrection(run, stepID, rec.Category, evidence, rec.Fix, s.effectiveCapabilities(stored.Config))
		if err != nil {
			original := rec
			original.Blocked = nil
			s.apply(plan, next, run, stepID, stored, Recommendation{Action: entity.ActionPause, Source: entity.DecisionSourceSafety,
				Category: rec.Category, RuleID: rec.RuleID, Blocked: &original,
				Explanation: "The correction was not authorized: " + strings.TrimPrefix(err.Error(), entity.ErrActionForbidden.Error()+": ") + ". A person must make the fix."}, now)
			return
		}
		rec.Explanation += fmt.Sprintf(" The correction (%s) goes to step %s and is verified when step %s succeeds.", correction.Capability, correction.TargetStepID, stepID)
		s.retryFor(plan, next, run.ID, stepID, stored, rec, rec.Wait, true, now)
		if cp.PendingCorrections == nil {
			cp.PendingCorrections = make(map[string]entity.PendingCorrection)
		}
		cp.PendingCorrections[stepID] = correction
		plan.retries[len(plan.retries)-1] = "corrective"
	case entity.ActionRetry:
		cp.ActiveLoop = ""
		s.retryFor(plan, next, run.ID, stepID, stored, rec, rec.Wait, true, now)
		if op, ok := operationFor(run, stepID, rec.Category, now); ok {
			plan.change.Operations = append(plan.change.Operations, op)
		}
	case entity.ActionContinue, entity.ActionWait:
		if rec.Action == entity.ActionContinue && rec.LoopID == "" && cp.ActiveLoop == "" {
			// Outside a loop, continue completes the step without running
			// it: a verified outcome, or an optional step's failure.
			s.completeFor(plan, next, run, stepID, stored, rec, now)
			return
		}
		if rec.LoopID != "" {
			if cp.LoopStarted == nil {
				cp.LoopStarted = make(map[string]time.Time)
			}
			if _, ok := cp.LoopStarted[rec.LoopID]; !ok {
				cp.LoopStarted[rec.LoopID] = now
			}
			cp.LoopIterations = setCount(cp.LoopIterations, rec.LoopID, cp.LoopIterations[rec.LoopID]+1)
			cp.TotalIterations++
			cp.ActiveLoop = rec.LoopID
			next.LoopIteration = cp.LoopIterations[rec.LoopID]
		}
		moveTo(next, entity.ExecutionWaiting)
		next.NextActionAt = now.Add(rec.Wait)
		plan.change.CancelPendingJobs = true
		plan.change.Jobs = append(plan.change.Jobs, s.newJob(run.ID, stepID, entity.JobCheck, 0, next.NextActionAt))
		plan.change.Decisions = append(plan.change.Decisions, s.newDecision(run.ID, stepID, stored.ID, rec, "supervisor", entity.DecisionSucceeded, now))
	case entity.ActionStop:
		// A configured stop (a rule, or the stop fallback once retries run
		// out) ends the execution exactly like the Stop command: terminal,
		// with its scheduled work canceled and no automatic retry after it.
		moveTo(next, entity.ExecutionStopped)
		next.Intervention, next.NextActionAt = nil, time.Time{}
		cp.ActiveLoop = ""
		plan.change.CancelPendingJobs = true
		plan.cancelRun = run.State == entity.Running || run.State == entity.Paused
		plan.change.Decisions = append(plan.change.Decisions, s.newDecision(run.ID, stepID, stored.ID, rec, "supervisor", entity.DecisionSucceeded, now))
	default: // pause, and anything the guard turned into one
		cp.ActiveLoop = ""
		s.pauseFor(plan, next, run, stored, rec, now)
	}
}

// retryFor schedules a retry of stepID ("" retries the whole run) after
// wait. counted retries use the step's automatic retry budget.
func (s *SupervisedExecutionService) retryFor(plan *executionPlan, next *entity.SupervisedExecution, runID, stepID string, stored entity.StoredSupervisionConfig, rec Recommendation, wait time.Duration, counted bool, now time.Time) {
	cp := &next.Checkpoint
	attempt := cp.StepRetries[stepID]
	if counted {
		attempt++
		cp.StepRetries = setCount(cp.StepRetries, stepID, attempt)
	}
	next.RetryCount = cp.StepRetries[stepID]
	moveTo(next, entity.ExecutionRetrying)
	next.Intervention = nil
	cp.SkippableStep = ""
	next.NextActionAt = now.Add(wait)
	next.CurrentStepID = stepID
	decision := s.newDecision(runID, stepID, stored.ID, rec, "supervisor", entity.DecisionPending, now)
	if rec.Source == entity.DecisionSourceHuman {
		decision.Actor = rec.actor
	}
	if cp.PendingDecisions == nil {
		cp.PendingDecisions = make(map[string]string)
	}
	cp.PendingDecisions[stepID] = decision.ID
	plan.change.CancelPendingJobs = true
	job := s.newJob(runID, stepID, entity.JobRetry, attempt+cp.ManualRetries[stepID], next.NextActionAt)
	plan.change.Jobs = append(plan.change.Jobs, job)
	plan.change.Decisions = append(plan.change.Decisions, decision)
	kind := "automatic"
	if rec.Source == entity.DecisionSourceHuman {
		kind = "manual"
	}
	plan.retries = append(plan.retries, kind)
}

// completeFor schedules completing stepID without running it: the
// engine records rec.Output (a verified outcome) or a skip note (an
// optional step) as its result, then runs the steps that need it. It uses
// the same durable dispatch as a retry, without the retry budget.
func (s *SupervisedExecutionService) completeFor(plan *executionPlan, next *entity.SupervisedExecution, run entity.Run, stepID string, stored entity.StoredSupervisionConfig, rec Recommendation, now time.Time) {
	output := rec.Output
	if !rec.Verified {
		if !stepOptional(run, stepID) {
			// The guard and the command checks prevent this; never skip a
			// required step.
			s.pauseFor(plan, next, run, stored, Recommendation{Action: entity.ActionPause, Source: entity.DecisionSourceSafety,
				Category: rec.Category, Explanation: "Continuing would skip a required step, which would leave its dependents without their prerequisite."}, now)
			return
		}
		category := CategoryUnknown
		if failure := next.Checkpoint.LastFailure; failure != nil && failure.StepID == stepID {
			category = failure.Category
		}
		output = fmt.Sprintf("Skipped by supervise mode: the optional step %s failed (%s) and does not block the workflow, so it was not run again.", stepID, category)
	}
	s.retryFor(plan, next, run.ID, stepID, stored, rec, 0, false, now)
	plan.retries = plan.retries[:len(plan.retries)-1] // not a retry
	if next.Checkpoint.PendingCompletions == nil {
		next.Checkpoint.PendingCompletions = make(map[string]string)
	}
	next.Checkpoint.PendingCompletions[stepID] = output
}

// stepOptional reports whether the run's step is optional.
func stepOptional(run entity.Run, stepID string) bool {
	for _, step := range run.Definition.Steps {
		if step.ID == stepID {
			return step.Optional
		}
	}
	return false
}

// pauseFor asks a person to intervene.
func (s *SupervisedExecutionService) pauseFor(plan *executionPlan, next *entity.SupervisedExecution, run entity.Run, stored entity.StoredSupervisionConfig, rec Recommendation, now time.Time) {
	id, _ := newUUID()
	deadline := now.Add(time.Duration(stored.Config.Limits.InterventionTimeoutSeconds) * time.Second)
	reason := rec.Category
	if reason == "" {
		reason = CategoryUnknown
	}
	intervention := &entity.Intervention{ID: id, Reason: reason, Message: rec.Explanation,
		AvailableResolutions: resolutionsFor(reason), DeadlineAt: deadline, CreatedAt: now}
	next.Checkpoint.SkippableStep = ""
	if failure := next.Checkpoint.LastFailure; failure != nil && failure.StepID == next.CurrentStepID {
		intervention.Details = map[string]string{"stepId": failure.StepID, "errorCategory": failure.Category, "error": failure.Message}
		if stepOptional(run, failure.StepID) && !slices.Contains(next.Checkpoint.CompletedSteps, failure.StepID) {
			// An optional step's failure does not block: a person may
			// continue past it.
			next.Checkpoint.SkippableStep = failure.StepID
		}
	}
	if rec.Blocked != nil && rec.Blocked.Action == entity.ActionFixAndRetry {
		// A refused correction needs supervision.remediation.authorize
		// to proceed.
		if intervention.Details == nil {
			intervention.Details = map[string]string{}
		}
		intervention.Details["blockedAction"] = entity.ActionFixAndRetry
	}
	moveTo(next, entity.ExecutionPaused)
	next.Intervention = intervention
	next.NextActionAt = time.Time{}
	plan.change.CancelPendingJobs = true
	job := s.newJob(run.ID, next.CurrentStepID, entity.JobInterventionDeadline, 0, deadline)
	job.OperationKey = id
	plan.change.Jobs = append(plan.change.Jobs, job)
	actor := "supervisor"
	if rec.Source == entity.DecisionSourceHuman {
		actor = "run-controls"
	}
	plan.change.Decisions = append(plan.change.Decisions, s.newDecision(run.ID, next.CurrentStepID, stored.ID, rec, actor, entity.DecisionSucceeded, now))
}

func resolutionsFor(reason string) []string {
	switch reason {
	case entity.CategoryAuthorizationRevoked:
		return []string{entity.ResolutionRetry, entity.ResolutionStop}
	case CategoryApprovalRequired:
		return []string{entity.ResolutionRecheckApprove, entity.ResolutionStop}
	case CategoryMergeConflict, CategoryPermissionDenied, CategoryBranchProtection, CategoryCIFailed, CategoryInvalidPRMetadata,
		CategoryNoChanges, CategoryRetryExhausted, CategoryUnknown:
		return []string{entity.ResolutionRetry, entity.ResolutionStop}
	}
	return []string{entity.ResolutionRecheck, entity.ResolutionRetry, entity.ResolutionStop}
}

func (s *SupervisedExecutionService) newDecision(runID, stepID, configID string, rec Recommendation, actor, outcome string, at time.Time) entity.SupervisorDecision {
	id, _ := newUUID()
	decision := entity.SupervisorDecision{ID: id, RunID: runID, StepID: stepID, ConfigID: configID, RuleID: rec.RuleID,
		Source: rec.Source, Action: rec.Action, ErrorCategory: rec.Category, Explanation: SanitizeEvidence(rec.Explanation),
		Outcome: outcome, Actor: actor, CreatedAt: at}
	if outcome != entity.DecisionPending {
		decision.ResolvedAt = at
	}
	if slices.Contains(FailureCategories, rec.Category) && rec.Category != "" {
		decision.ErrorDetails = map[string]string{"category": rec.Category}
	}
	return decision
}

func (s *SupervisedExecutionService) newJob(runID, stepID, kind string, attempt int, due time.Time) entity.SupervisionJob {
	id, _ := newUUID()
	return entity.SupervisionJob{ID: id, RunID: runID, StepID: stepID, OperationKey: operationKey(runID, stepID, kind),
		Kind: kind, AttemptNumber: attempt, DueAt: due, Status: entity.JobPending}
}

// operationKey is the stable identity of a logical operation:
// run, step, iteration path and operation type.
func operationKey(runID, stepID, operation string) string {
	return runID + "/" + stepID + "/" + operation
}

// operationFor records a GitHub write about to be retried, so the audit
// trail shows that the retry reconciles (the adapter finds the pull
// request or issue an earlier attempt opened) instead of writing again.
func operationFor(run entity.Run, stepID, category string, now time.Time) (entity.SupervisionOperation, bool) {
	for _, step := range run.Definition.Steps {
		if step.ID != stepID || !step.IsGitHub() || !isGitHubWrite(step.Action) {
			continue
		}
		status := entity.OperationFailed
		if category == CategoryNetworkTimeout || category == CategoryServerError || category == "interrupted" {
			// The write may have happened: the retry must reconcile.
			status = entity.OperationUncertain
		}
		id, _ := newUUID()
		return entity.SupervisionOperation{ID: id, RunID: run.ID, StepID: stepID,
			OperationKey: operationKey(run.ID, stepID, step.Action), OperationType: step.Action, Status: status,
			ExpectedState: map[string]string{"repo": firstNonEmpty(step.Repo, run.GitHubRepo), "head": step.Head, "base": step.Base},
			ObservedState: map[string]string{"errorCategory": category}, UpdatedAt: now}, true
	}
	return entity.SupervisionOperation{}, false
}

// completedOperations records the observed result of GitHub writes of a
// finished run.
func completedOperations(run entity.Run, now time.Time) []entity.SupervisionOperation {
	outputs := run.Outputs()
	var ops []entity.SupervisionOperation
	for _, step := range run.Definition.Steps {
		output, ok := outputs[step.ID]
		if !ok || !step.IsGitHub() || !isGitHubWrite(step.Action) {
			continue
		}
		id, _ := newUUID()
		ops = append(ops, entity.SupervisionOperation{ID: id, RunID: run.ID, StepID: step.ID,
			OperationKey: operationKey(run.ID, step.ID, step.Action), OperationType: step.Action, Status: entity.OperationSucceeded,
			ExternalReference: externalReference(output), ExpectedState: map[string]string{"repo": firstNonEmpty(step.Repo, run.GitHubRepo)},
			ObservedState: map[string]string{"result": observedResult(output)}, UpdatedAt: now})
	}
	return ops
}

func isGitHubWrite(action string) bool {
	return strings.HasPrefix(action, "create_") || strings.HasPrefix(action, "close_") || strings.HasPrefix(action, "merge")
}

// githubItemURL matches the issue or pull request URL GitHub steps print.
var githubItemURL = regexp.MustCompile(`https://github\.com/([^/\s]+/[^/\s]+)/(pull|issues)/(\d+)`)

func externalReference(output string) string {
	return githubItemURL.FindString(output)
}

// observedResult tells a write that happened from one the GitHub step
// reconciled with an item an earlier attempt (or someone) already opened.
func observedResult(output string) string {
	if strings.Contains(output, "so it was not created again") {
		return "reused"
	}
	return "succeeded"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// moveTo changes status, through running when the direct transition is
// not allowed but the one through running is (the supervisor acts for a
// moment as running when a wait or retry leads to a new decision).
func moveTo(next *entity.SupervisedExecution, status entity.ExecutionStatus) {
	if next.Status == status || next.Status.CanTransition(status) {
		next.Status = status
		return
	}
	if next.Status.CanTransition(entity.ExecutionRunning) && entity.ExecutionRunning.CanTransition(status) {
		next.Status = status
	}
}

func cloneExecution(e entity.SupervisedExecution) entity.SupervisedExecution {
	c := e
	cp := &c.Checkpoint
	cp.StepRetries = maps.Clone(e.Checkpoint.StepRetries)
	cp.ManualRetries = maps.Clone(e.Checkpoint.ManualRetries)
	cp.HandledAttempts = maps.Clone(e.Checkpoint.HandledAttempts)
	cp.LoopIterations = maps.Clone(e.Checkpoint.LoopIterations)
	cp.LoopStarted = maps.Clone(e.Checkpoint.LoopStarted)
	cp.PendingDecisions = maps.Clone(e.Checkpoint.PendingDecisions)
	cp.PendingCorrections = maps.Clone(e.Checkpoint.PendingCorrections)
	cp.VerifyingCorrections = maps.Clone(e.Checkpoint.VerifyingCorrections)
	cp.VerifyingTargets = maps.Clone(e.Checkpoint.VerifyingTargets)
	cp.PendingCompletions = maps.Clone(e.Checkpoint.PendingCompletions)
	cp.SuccessHandled = maps.Clone(e.Checkpoint.SuccessHandled)
	if e.Checkpoint.Dispatch != nil {
		intent := *e.Checkpoint.Dispatch
		cp.Dispatch = &intent
	}
	cp.CompletedSteps = slices.Clone(e.Checkpoint.CompletedSteps)
	cp.ActiveSteps = slices.Clone(e.Checkpoint.ActiveSteps)
	if e.Checkpoint.LastFailure != nil {
		failure := *e.Checkpoint.LastFailure
		cp.LastFailure = &failure
	}
	if e.Intervention != nil {
		intervention := *e.Intervention
		c.Intervention = &intervention
	}
	return c
}

func sameExecution(a, b entity.SupervisedExecution) bool {
	a.UpdatedAt, b.UpdatedAt = time.Time{}, time.Time{}
	normalize := func(cp *entity.ExecutionCheckpoint) {
		if len(cp.CompletedSteps) == 0 {
			cp.CompletedSteps = nil
		}
		if len(cp.ActiveSteps) == 0 {
			cp.ActiveSteps = nil
		}
	}
	normalize(&a.Checkpoint)
	normalize(&b.Checkpoint)
	return reflect.DeepEqual(a, b)
}

// afterCommit carries out what a stored change asked the engine to do and
// tells watchers.
func (s *SupervisedExecutionService) afterCommit(run entity.Run, before, updated entity.SupervisedExecution, plan *executionPlan) {
	if plan.cancelRun {
		if err := s.runs.Cancel(run.ID); err != nil && !errors.Is(err, entity.ErrState) {
			s.log.Warn("could not cancel supervised run", "run", run.ID, "error", err)
		}
	}
	if plan.pauseRun {
		if err := s.runs.Pause(run.ID); err != nil && !errors.Is(err, entity.ErrState) {
			s.log.Warn("could not pause supervised run", "run", run.ID, "error", err)
		}
	}
	for _, decision := range plan.change.Decisions {
		s.log.Info("supervisor decision", "run", run.ID, "step", decision.StepID, "action", decision.Action,
			"source", decision.Source, "category", decision.ErrorCategory, "outcome", decision.Outcome, "revision", updated.Revision)
		s.recordDecisionMetrics(decision, plan)
	}
	for _, kind := range plan.retries {
		s.opts.Metrics.RetryScheduled(kind)
	}
	for _, op := range plan.change.Operations {
		if op.ObservedState["result"] == "reused" {
			s.opts.Metrics.DuplicateOperationPrevented(op.OperationType)
		}
	}
	s.recordInterventionMetrics(before, updated)
	if len(plan.change.Jobs) > 0 {
		s.wake()
	}
	s.runs.Notify(run.ID)
}

// ---- Scheduled work ----

// runJob carries out one claimed job, after checking it still applies.
func (s *SupervisedExecutionService) runJob(ctx context.Context, job entity.SupervisionJob) error {
	if job.Kind == entity.JobDiagnose {
		return s.runDiagnosis(ctx, job)
	}
	var external EvalContext
	if job.Kind == entity.JobCheck {
		// Read pull request and check state before taking the lock; a
		// wait for checks always rereads them.
		if run, err := s.runs.Get(job.RunID); err == nil {
			if stored, err := s.config(ctx, job.RunID); err == nil {
				current, _, _ := s.repo.GetExecution(ctx, job.RunID)
				external = s.externalContext(ctx, run, stored.Config, executionNeedsVerification(current))
			}
		}
	}
	unlock := s.locks.lock(job.RunID)
	execution, found, err := s.repo.GetExecution(ctx, job.RunID)
	if err != nil {
		unlock()
		return err
	}
	if !found || execution.Status.Terminal() && execution.Status != entity.ExecutionFailed {
		unlock()
		return s.repo.FinishJob(ctx, job.ID, s.opts.Owner, entity.JobCanceled)
	}
	run, err := s.runs.Get(job.RunID)
	if err != nil {
		unlock()
		if errors.Is(err, entity.ErrNotFound) {
			return s.repo.FinishJob(ctx, job.ID, s.opts.Owner, entity.JobCanceled)
		}
		return err
	}
	stored, err := s.config(ctx, job.RunID)
	if err != nil {
		unlock()
		return err
	}
	var plan *executionPlan
	dispatchStep, dispatch := "", false
	switch job.Kind {
	case entity.JobRetry:
		if execution.Status != entity.ExecutionRetrying {
			break
		}
		dispatchStep, dispatch = job.StepID, true
	case entity.JobCheck:
		if execution.Status != entity.ExecutionWaiting {
			break
		}
		plan, dispatch = s.planCheck(run, execution, stored, job, external)
		dispatchStep = job.StepID
	case entity.JobInterventionDeadline:
		if execution.Status != entity.ExecutionPaused || execution.Intervention == nil || execution.Intervention.ID != job.OperationKey {
			break
		}
		next := cloneExecution(execution)
		plan = &executionPlan{change: ports.ExecutionChange{ExpectedRevision: execution.Revision, CancelPendingJobs: true}}
		moveTo(&next, entity.ExecutionStopped)
		next.Intervention = nil
		plan.change.Execution = next
		plan.change.Decisions = append(plan.change.Decisions, s.newDecision(run.ID, next.CurrentStepID, stored.ID, Recommendation{
			Action: entity.ActionStop, Source: entity.DecisionSourceDefault, Category: "intervention_timeout",
			Explanation: "No one resolved the intervention before its deadline, so the workflow stopped.",
		}, "supervisor", entity.DecisionSucceeded, s.now()))
		plan.cancelRun = run.State == entity.Running || run.State == entity.Paused
	case entity.JobExecutionDeadline:
		if s.now().Before(execution.ExecutionDeadline) {
			break // the deadline was extended after this job was scheduled
		}
		switch execution.Status {
		case entity.ExecutionPending, entity.ExecutionRunning, entity.ExecutionRetrying, entity.ExecutionWaiting:
			next := cloneExecution(execution)
			plan = &executionPlan{change: ports.ExecutionChange{ExpectedRevision: execution.Revision}}
			s.pauseFor(plan, &next, run, stored, Recommendation{Action: entity.ActionPause, Source: entity.DecisionSourceSafety,
				Category: "execution_timeout", Explanation: "The execution reached its time limit; a person must decide how to continue."}, s.now())
			plan.change.Execution = next
			plan.pauseRun = run.State == entity.Running
		}
	}
	if dispatch && s.opts.Reauthorize != nil {
		initiator := cmpOr(execution.Checkpoint.Initiator, stored.CreatedBy)
		if err := s.opts.Reauthorize(ctx, initiator, entity.PermSupervisionRetry); err != nil {
			if !errors.Is(err, entity.ErrActionForbidden) {
				// Authority cannot be established now: the job stays
				// claimed and is retried when its lease expires.
				unlock()
				return err
			}
			next := cloneExecution(execution)
			plan = &executionPlan{change: ports.ExecutionChange{ExpectedRevision: execution.Revision}}
			s.pauseFor(plan, &next, run, stored, Recommendation{Action: entity.ActionPause, Source: entity.DecisionSourceSafety,
				Category: entity.CategoryAuthorizationRevoked, Explanation: "The scheduled operation was not dispatched: " +
					strings.TrimPrefix(err.Error(), entity.ErrPermissionDenied.Error()+": ") +
					". A supervisor or administrator must review it and take responsibility to continue."}, s.now())
			plan.change.Execution = next
			plan.pauseRun = run.State == entity.Running
			dispatch = false
			s.log.Warn("supervised execution paused: initiator lacks authority", "run", job.RunID, "initiator", initiator)
		}
	}
	if dispatch {
		// Dispatch and record its outcome under the run's lock, so no
		// observation or command decides on the run in between.
		defer unlock()
		return s.dispatchJob(ctx, job, run, execution, dispatchStep)
	}
	if plan == nil {
		unlock()
		return s.repo.FinishJob(ctx, job.ID, s.opts.Owner, entity.JobCanceled)
	}
	// The job itself is finished by the change (CancelPendingJobs) or
	// explicitly below.
	updated, err := s.repo.Apply(ctx, plan.change)
	if err != nil {
		unlock()
		if errors.Is(err, entity.ErrStaleRevision) {
			// Something changed first; the job is reconsidered when its
			// lease expires, unless that change canceled it.
			return nil
		}
		return err
	}
	if !plan.change.CancelPendingJobs {
		if err := s.repo.FinishJob(ctx, job.ID, s.opts.Owner, entity.JobCompleted); err != nil {
			s.log.Warn("could not finish supervision job", "job", job.ID, "error", err)
		}
	}
	s.afterCommit(run, execution, updated, plan)
	unlock()
	return nil
}

// dispatchJob carries out a job's engine dispatch crash-safely; the caller
// holds the run's lock. The intent (with the run's attempt count) is
// stored before the engine is called and the job stays claimed until the
// outcome is stored, so a restart at any point either finds that the
// dispatch never happened (no new attempt: it dispatches) or that it did
// (a new attempt: it only records it), and never loses the retry.
func (s *SupervisedExecutionService) dispatchJob(ctx context.Context, job entity.SupervisionJob, run entity.Run, execution entity.SupervisedExecution, stepID string) error {
	if intent := execution.Checkpoint.Dispatch; intent != nil && intent.StepID == stepID {
		if dispatched(run, *intent) {
			s.log.Info("supervised dispatch reconciled after an interruption", "run", run.ID, "step", stepID)
			return s.recordDispatch(ctx, job, stepID, nil)
		}
		// Stored but never carried out: dispatch it now.
	} else {
		next := cloneExecution(execution)
		next.Checkpoint.Dispatch = &entity.DispatchIntent{JobID: job.ID, StepID: stepID, Attempts: dispatchAttempts(run, stepID),
			RunState: run.State, At: s.now()}
		if _, err := s.repo.Apply(ctx, ports.ExecutionChange{ExpectedRevision: execution.Revision, Execution: next}); err != nil {
			if errors.Is(err, entity.ErrStaleRevision) {
				return nil // changed first (a stop wins); reconsidered after the lease
			}
			return err
		}
	}
	return s.recordDispatch(ctx, job, stepID, s.callEngine(run.ID, stepID))
}

// dispatchAttempts counts the attempts a dispatch of stepID adds to: the
// step's, or the whole run's for "".
func dispatchAttempts(run entity.Run, stepID string) int {
	if stepID == "" {
		return len(run.Attempts)
	}
	for i, step := range run.Definition.Steps {
		if step.ID == stepID {
			return attemptCount(run, i)
		}
	}
	return 0
}

// dispatched reports whether the engine carried out intent: the run is
// running again or has attempts it did not have before. A run whose call
// was accepted but had not started a step yet when the process stopped
// shows neither, and dispatching it again is harmless.
func dispatched(run entity.Run, intent entity.DispatchIntent) bool {
	return run.State == entity.Running || dispatchAttempts(run, intent.StepID) > intent.Attempts
}

// callEngine asks the engine to run the step ("" resumes the whole run
// from its checkpoint), complete it without running it, or correct it.
func (s *SupervisedExecutionService) callEngine(runID, stepID string) error {
	run, err := s.runs.Get(runID)
	if err != nil {
		return err
	}
	switch {
	case stepID == "" && run.State == entity.Paused:
		err = s.runs.Resume(runID)
	case stepID == "":
		err = s.runs.Retry(runID)
	default:
		execution, _, gerr := s.repo.GetExecution(s.ctx, runID)
		if gerr != nil {
			return gerr
		}
		if output, ok := execution.Checkpoint.PendingCompletions[stepID]; ok {
			err = s.runs.CompleteStep(runID, stepID, output)
		} else if correction, ok := execution.Checkpoint.PendingCorrections[stepID]; ok {
			// The constrained executor: the authorized instruction goes
			// to the authorized agent step, nothing else.
			err = s.runs.CorrectStep(runID, correction.TargetStepID, correction.Instruction)
		} else {
			err = s.runs.RetryStep(runID, stepID, false)
		}
	}
	if err != nil && errors.Is(err, entity.ErrState) {
		if current, gerr := s.runs.Get(runID); gerr == nil && current.State == entity.Running {
			err = nil // already running again, for example resumed elsewhere
		}
	}
	return err
}

// recordDispatch stores a dispatch's outcome and finishes its job; the
// caller holds the run's lock.
func (s *SupervisedExecutionService) recordDispatch(ctx context.Context, job entity.SupervisionJob, stepID string, dispatchErr error) error {
	execution, found, err := s.repo.GetExecution(ctx, job.RunID)
	if err != nil || !found {
		return err
	}
	runID := job.RunID
	stored, err := s.config(ctx, runID)
	if err != nil {
		return err
	}
	run, err := s.runs.Get(runID)
	if err != nil {
		return err
	}
	now := s.now()
	next := cloneExecution(execution)
	next.Checkpoint.Dispatch = nil
	plan := &executionPlan{change: ports.ExecutionChange{ExpectedRevision: execution.Revision}}
	decisionID := next.Checkpoint.PendingDecisions[stepID]
	if decisionID != "" {
		delete(next.Checkpoint.PendingDecisions, stepID)
	}
	busy := errors.Is(dispatchErr, entity.ErrBusy)
	correction, corrective := next.Checkpoint.PendingCorrections[stepID]
	if corrective && !busy {
		delete(next.Checkpoint.PendingCorrections, stepID)
	}
	if _, completing := next.Checkpoint.PendingCompletions[stepID]; completing && !busy {
		delete(next.Checkpoint.PendingCompletions, stepID)
	}
	switch {
	case dispatchErr == nil:
		moveTo(&next, entity.ExecutionRunning)
		next.NextActionAt = time.Time{}
		if corrective && decisionID != "" {
			// The correction ran; it is verified when the step succeeds.
			if next.Checkpoint.VerifyingCorrections == nil {
				next.Checkpoint.VerifyingCorrections = make(map[string]string)
				next.Checkpoint.VerifyingTargets = make(map[string]string)
			}
			next.Checkpoint.VerifyingCorrections[stepID] = decisionID
			next.Checkpoint.VerifyingTargets[stepID] = correction.TargetStepID
		} else if decisionID != "" {
			plan.change.ResolveDecisions = map[string]string{decisionID: entity.DecisionSucceeded}
		}
	case busy:
		// The engine has no capacity for this run now: wait without using
		// the retry budget, keeping the pending decision.
		if decisionID != "" {
			next.Checkpoint.PendingDecisions[stepID] = decisionID
		}
		moveTo(&next, entity.ExecutionRetrying)
		next.NextActionAt = now.Add(s.opts.BusyDelay)
		plan.change.CancelPendingJobs = true
		retry := s.newJob(runID, stepID, entity.JobRetry, next.Checkpoint.StepRetries[stepID]+next.Checkpoint.ManualRetries[stepID], next.NextActionAt)
		plan.change.Jobs = append(plan.change.Jobs, retry)
		s.log.Info("supervised retry waits for engine capacity", "run", runID, "step", stepID, "code", entity.ErrorCodeEngineBusy)
	default:
		if decisionID != "" {
			plan.change.ResolveDecisions = map[string]string{decisionID: entity.DecisionFailed}
		}
		s.pauseFor(plan, &next, run, stored, Recommendation{Action: entity.ActionPause, Source: entity.DecisionSourceSafety,
			Category: "retry_rejected", Explanation: "The engine refused the retry: " + SanitizeEvidence(dispatchErr.Error())}, now)
	}
	plan.change.Execution = next
	updated, err := s.repo.Apply(ctx, plan.change)
	if err != nil {
		return err // the job stays claimed and is reconciled after its lease
	}
	if !plan.change.CancelPendingJobs {
		if err := s.repo.FinishJob(ctx, job.ID, s.opts.Owner, entity.JobCompleted); err != nil {
			s.log.Warn("could not finish supervision job", "job", job.ID, "error", err)
		}
	}
	s.afterCommit(run, execution, updated, plan)
	if dispatchErr == nil {
		// Follow again in case the execution had finished following (a
		// manual retry of a failed execution).
		s.follow(runID)
	}
	return nil
}

// planCheck handles a recheck. Inside a loop the rules are evaluated
// again. Waiting for checks (ci_pending) rereads them, independently of
// any rule: still pending waits again (within the loop budget), passed
// runs the step that waited for them, failed decides about a CI failure,
// and unreadable pauses. Other waits run the step again, which does not
// use the retry budget. dispatch asks the caller to run job.StepID.
func (s *SupervisedExecutionService) planCheck(run entity.Run, execution entity.SupervisedExecution, stored entity.StoredSupervisionConfig, job entity.SupervisionJob, external EvalContext) (*executionPlan, bool) {
	now := s.now()
	next := cloneExecution(execution)
	cp := &next.Checkpoint
	if cp.ActiveLoop == "" && cp.LastFailure != nil && cp.LastFailure.Category == CategoryCIPending {
		return s.planCIRecheck(run, execution, stored, external, now)
	}
	if cp.ActiveLoop == "" || cp.LastFailure == nil {
		return nil, true
	}
	plan := &executionPlan{change: ports.ExecutionChange{ExpectedRevision: execution.Revision}}
	failure := Failure{Category: cp.LastFailure.Category, Message: cp.LastFailure.Message,
		RetryAfter: time.Duration(cp.LastFailure.RetryAfterSeconds) * time.Second}
	stepIndex := -1
	for i, step := range run.Definition.Steps {
		if step.ID == cp.LastFailure.StepID {
			stepIndex = i
		}
	}
	if stepIndex < 0 {
		s.pauseFor(plan, &next, run, stored, Recommendation{Action: entity.ActionPause, Source: entity.DecisionSourceSafety,
			Category: CategoryUnknown, Explanation: "The step the loop watched no longer exists."}, now)
		plan.change.Execution = next
		return plan, false
	}
	latest := latestAttempts(run)
	attempt := entity.Attempt{State: entity.Failed}
	if a := latest[stepIndex]; a >= 0 {
		attempt = run.Attempts[a]
	}
	next.Status = entity.ExecutionRunning
	rec := Decide(DecisionInput{
		Config: stored.Config, StepID: cp.LastFailure.StepID, Failure: failure, RetryCount: cp.StepRetries[cp.LastFailure.StepID],
		Context:    withExternal(evalContext(run, stepIndex, attempt, failure, cp.StepRetries[cp.LastFailure.StepID], stored.Config, *cp), external),
		Checkpoint: *cp, Now: now, Deadline: next.ExecutionDeadline, Capabilities: s.effectiveCapabilities(stored.Config), Jitter: s.opts.Jitter,
		StepOptional: run.Definition.Steps[stepIndex].Optional,
	})
	if rec.LoopID == "" {
		cp.ActiveLoop = ""
	}
	s.apply(plan, &next, run, cp.LastFailure.StepID, stored, rec, now)
	plan.change.Execution = next
	return plan, false
}

// planCIRecheck rereads the checks a step waited for.
func (s *SupervisedExecutionService) planCIRecheck(run entity.Run, execution entity.SupervisedExecution, stored entity.StoredSupervisionConfig, external EvalContext, now time.Time) (*executionPlan, bool) {
	next := cloneExecution(execution)
	cp := &next.Checkpoint
	stepID := cp.LastFailure.StepID
	plan := &executionPlan{change: ports.ExecutionChange{ExpectedRevision: execution.Revision}}
	finish := func() (*executionPlan, bool) {
		plan.change.Execution = next
		return plan, false
	}
	status, readable := external["ci.status"].(string)
	switch {
	case !readable:
		s.pauseFor(plan, &next, run, stored, Recommendation{Action: entity.ActionPause, Source: entity.DecisionSourceSafety,
			Category: CategoryCIPending, Explanation: "The checks could not be read from GitHub, so the supervisor paused instead of running the step again."}, now)
		return finish()
	case status == entity.CIPending:
		next.Status = entity.ExecutionRunning
		if cp.TotalIterations >= stored.Config.Limits.MaxLoopIterations {
			s.pauseFor(plan, &next, run, stored, Recommendation{Action: entity.ActionPause, Source: entity.DecisionSourceSafety,
				Category: "loop_limit", Explanation: fmt.Sprintf("The checks were still pending after %d rechecks, the execution's loop budget; a person must decide.", cp.TotalIterations)}, now)
			return finish()
		}
		cp.TotalIterations++
		s.apply(plan, &next, run, stepID, stored, Recommendation{Action: entity.ActionWait, Source: entity.DecisionSourceDefault,
			Category: CategoryCIPending, Wait: defaultCIWait, Explanation: "GitHub reports the checks are still running; the supervisor checks again later."}, now)
		return finish()
	case status == entity.CIFailure:
		next.Status = entity.ExecutionRunning
		failure := Failure{Category: CategoryCIFailed, Message: "GitHub reports failed checks."}
		if failed, ok := external["ci.failedChecks"].([]string); ok && len(failed) > 0 {
			failure.Message = "GitHub reports failed checks: " + strings.Join(failed, ", ")
		}
		cp.LastFailure = &entity.FailureRecord{StepID: stepID, Category: failure.Category, Message: failure.Message}
		index := slices.IndexFunc(run.Definition.Steps, func(step entity.Step) bool { return step.ID == stepID })
		if index < 0 {
			s.pauseFor(plan, &next, run, stored, Recommendation{Action: entity.ActionPause, Source: entity.DecisionSourceSafety,
				Category: CategoryUnknown, Explanation: "The step that waited for the checks no longer exists."}, now)
			return finish()
		}
		attempt := entity.Attempt{State: entity.Failed}
		if a := latestAttempts(run)[index]; a >= 0 {
			attempt = run.Attempts[a]
		}
		rec := Decide(DecisionInput{
			Config: stored.Config, StepID: stepID, Failure: failure, RetryCount: cp.StepRetries[stepID],
			Context:    withExternal(evalContext(run, index, attempt, failure, cp.StepRetries[stepID], stored.Config, *cp), external),
			Checkpoint: *cp, Now: now, Deadline: next.ExecutionDeadline, Capabilities: s.effectiveCapabilities(stored.Config), Jitter: s.opts.Jitter,
			StepOptional: run.Definition.Steps[index].Optional,
		})
		s.apply(plan, &next, run, stepID, stored, rec, now)
		return finish()
	}
	// The checks passed (or there are none): run the step that waited.
	return nil, true
}

// ---- Commands ----

const (
	maxRequestIDBytes = 128
	maxReasonRunes    = 1000
)

func commandFingerprint(r entity.ExecutionCommandRequest) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{r.Command, r.StepID, fmt.Sprint(r.ExpectedRevision), r.Reason,
		r.InterventionID, r.Resolution}, "\x00")))
	return hex.EncodeToString(sum[:])
}

// Command implements ports.SupervisedExecutionService.
func (s *SupervisedExecutionService) Command(ctx context.Context, principal, runID string, request entity.ExecutionCommandRequest) (ports.SupervisionCommandResult, error) {
	if err := validateCommand(request); err != nil {
		return ports.SupervisionCommandResult{}, err
	}
	run, err := s.manageable(principal, runID)
	if err != nil {
		return ports.SupervisionCommandResult{}, err
	}
	// Resuming after an intervention about checks, approvals, conflicts
	// or a merge needs that state verified on GitHub; it is read before
	// taking the lock, so a slow call never delays a stop.
	var external EvalContext
	if request.Command != entity.CommandStop {
		if current, found, err := s.repo.GetExecution(ctx, runID); err == nil && found && executionNeedsVerification(current) {
			if stored, err := s.config(ctx, runID); err == nil {
				external = s.externalContext(ctx, run, stored.Config, true)
			}
		}
	}
	unlock := s.locks.lock(runID)
	defer unlock()
	fingerprint := commandFingerprint(request)
	if result, done, err := s.repeated(ctx, principal, runID, request.RequestID, fingerprint); done || err != nil {
		return result, err
	}
	execution, found, err := s.repo.GetExecution(ctx, runID)
	if err != nil {
		return ports.SupervisionCommandResult{}, err
	}
	if !found {
		return ports.SupervisionCommandResult{}, entity.ErrExecutionNotFound
	}
	// The caller's permission is checked against the current state, on
	// every command (never cached from the page that offered it).
	caller, identified := entity.PrincipalFrom(ctx)
	if identified && !caller.Can(entity.CommandPermission(request.Command, request.Resolution, execution)) {
		return ports.SupervisionCommandResult{}, entity.ErrPermissionDenied
	}
	if execution.Revision != request.ExpectedRevision {
		return ports.SupervisionCommandResult{}, entity.ErrStaleRevision
	}
	stored, err := s.config(ctx, runID)
	if err != nil {
		return ports.SupervisionCommandResult{}, err
	}
	plan, err := s.planCommand(run, execution, stored, principal, request, external)
	if err != nil {
		return ports.SupervisionCommandResult{}, err
	}
	if identified {
		snapshot := entity.ActorOf(caller)
		for i := range plan.change.Decisions {
			if plan.change.Decisions[i].Actor == principal {
				plan.change.Decisions[i].ActorSnapshot = &snapshot
			}
		}
	}
	if plan.change.Execution.Status != entity.ExecutionStopped {
		// The person who lets the execution continue takes responsibility
		// for the scheduled work that follows.
		plan.change.Execution.Checkpoint.Initiator = principal
	}
	predicted := plan.change.Execution
	predicted.Revision, predicted.UpdatedAt = execution.Revision+1, s.now()
	result := ports.SupervisionCommandResult{Accepted: true, RequestID: request.RequestID, Execution: predicted}
	encoded, err := json.Marshal(storedResult(result))
	if err != nil {
		return ports.SupervisionCommandResult{}, err
	}
	plan.change.Command = &entity.StoredCommand{RunID: runID, RequestID: request.RequestID, Fingerprint: fingerprint,
		Actor: principal, Command: request.Command, AcceptedRevision: predicted.Revision, Result: encoded}
	updated, err := s.repo.Apply(ctx, plan.change)
	if errors.Is(err, entity.ErrIdempotencyConflict) {
		// The same request arrived concurrently from elsewhere.
		if result, done, rerr := s.repeated(ctx, principal, runID, request.RequestID, fingerprint); done || rerr != nil {
			return result, rerr
		}
	}
	if err != nil {
		return ports.SupervisionCommandResult{}, err
	}
	s.log.Info("supervision command accepted", "run", runID, "command", request.Command, "principal", principal, "revision", updated.Revision)
	s.afterCommit(run, execution, updated, plan)
	result.Execution = updated
	return result, nil
}

func validateCommand(r entity.ExecutionCommandRequest) error {
	switch {
	case !slices.Contains(entity.ExecutionCommands, r.Command):
		return fmt.Errorf("%w: command must be one of %s", entity.ErrInvalid, strings.Join(entity.ExecutionCommands, ", "))
	case strings.TrimSpace(r.RequestID) == "" || len(r.RequestID) > maxRequestIDBytes:
		return fmt.Errorf("%w: requestId is required (at most %d bytes)", entity.ErrInvalid, maxRequestIDBytes)
	case r.ExpectedRevision < 1:
		return fmt.Errorf("%w: expectedRevision must be a positive revision", entity.ErrInvalid)
	case len([]rune(r.Reason)) > maxReasonRunes:
		return fmt.Errorf("%w: reason must be at most %d characters", entity.ErrInvalid, maxReasonRunes)
	case r.StepID != "" && !validStepRef(r.StepID):
		return fmt.Errorf("%w: invalid stepId", entity.ErrInvalid)
	case r.Command == entity.CommandResolve && (r.InterventionID == "" || r.Resolution == ""):
		return fmt.Errorf("%w: resolve needs interventionId and resolution", entity.ErrInvalid)
	}
	return nil
}

// commandResultJSON is how an accepted command's result is stored.
type commandResultJSON struct {
	Accepted  bool                  `json:"accepted"`
	RequestID string                `json:"requestId"`
	Execution storedExecutionResult `json:"execution"`
}

type storedExecutionResult struct {
	RunID         string                     `json:"runId"`
	Status        string                     `json:"status"`
	Revision      int64                      `json:"revision"`
	CurrentStepID string                     `json:"currentStepId"`
	RetryCount    int                        `json:"retryCount"`
	LoopIteration int                        `json:"loopIteration"`
	NextActionAt  time.Time                  `json:"nextAttemptAt"`
	Intervention  *entity.Intervention       `json:"intervention"`
	Checkpoint    entity.ExecutionCheckpoint `json:"checkpoint"`
	UpdatedAt     time.Time                  `json:"updatedAt"`
}

func storedResult(r ports.SupervisionCommandResult) commandResultJSON {
	e := r.Execution
	return commandResultJSON{Accepted: r.Accepted, RequestID: r.RequestID, Execution: storedExecutionResult{
		RunID: e.RunID, Status: string(e.Status), Revision: e.Revision, CurrentStepID: e.CurrentStepID, RetryCount: e.RetryCount,
		LoopIteration: e.LoopIteration, NextActionAt: e.NextActionAt, Intervention: e.Intervention, Checkpoint: e.Checkpoint, UpdatedAt: e.UpdatedAt}}
}

// repeated returns the stored result of a request ID the same principal
// already sent. Another principal reusing the request ID gets a conflict,
// never the original result.
func (s *SupervisedExecutionService) repeated(ctx context.Context, principal, runID, requestID, fingerprint string) (ports.SupervisionCommandResult, bool, error) {
	stored, found, err := s.repo.Command(ctx, runID, requestID)
	if err != nil || !found {
		return ports.SupervisionCommandResult{}, false, err
	}
	if stored.Fingerprint != fingerprint || stored.Actor != principal {
		return ports.SupervisionCommandResult{}, true, entity.ErrIdempotencyConflict
	}
	var saved commandResultJSON
	if err := json.Unmarshal(stored.Result, &saved); err != nil {
		return ports.SupervisionCommandResult{}, true, err
	}
	e := saved.Execution
	return ports.SupervisionCommandResult{Accepted: saved.Accepted, RequestID: saved.RequestID, Execution: entity.SupervisedExecution{
		RunID: e.RunID, Status: entity.ExecutionStatus(e.Status), Revision: e.Revision, CurrentStepID: e.CurrentStepID,
		RetryCount: e.RetryCount, LoopIteration: e.LoopIteration, NextActionAt: e.NextActionAt, Intervention: e.Intervention,
		Checkpoint: e.Checkpoint, UpdatedAt: e.UpdatedAt,
	}}, true, nil
}

// planCommand validates a command against the execution's state and the
// run, and computes its change.
func (s *SupervisedExecutionService) planCommand(run entity.Run, execution entity.SupervisedExecution, stored entity.StoredSupervisionConfig, principal string, request entity.ExecutionCommandRequest, external EvalContext) (*executionPlan, error) {
	now := s.now()
	command := request.Command
	if command == entity.CommandResolve {
		if execution.Intervention == nil || execution.Intervention.ID != request.InterventionID {
			return nil, fmt.Errorf("%w: the intervention is no longer pending", entity.ErrInvalidTransition)
		}
		if !slices.Contains(execution.Intervention.AvailableResolutions, request.Resolution) {
			return nil, fmt.Errorf("%w: resolution %q is not available for this intervention", entity.ErrActionForbidden, request.Resolution)
		}
	}
	if command == entity.CommandContinue && execution.Checkpoint.ActiveLoop == "" && !execution.Status.Terminal() &&
		!(execution.Status == entity.ExecutionPaused && execution.Checkpoint.SkippableStep != "") {
		return nil, fmt.Errorf("%w: the step is required, so continuing past it would skip a prerequisite of later steps", entity.ErrActionForbidden)
	}
	if !slices.Contains(execution.AllowedCommands(), command) {
		return nil, fmt.Errorf("%w: %s is not available while the execution is %s", entity.ErrInvalidTransition, command, execution.Status)
	}
	explanation := func(fallback string) string {
		if strings.TrimSpace(request.Reason) != "" {
			return request.Reason
		}
		return fallback
	}
	if command == entity.CommandResolve {
		switch request.Resolution {
		case entity.ResolutionStop:
			command = entity.CommandStop
		case entity.ResolutionRetry:
			command = entity.CommandRetry
		case entity.ResolutionRecheck, entity.ResolutionRecheckApprove:
			command = entity.CommandResume
		default:
			return nil, fmt.Errorf("%w: resolution %q is not supported", entity.ErrActionForbidden, request.Resolution)
		}
	}
	if (command == entity.CommandRetry || command == entity.CommandResume) && execution.Intervention != nil {
		reason := execution.Intervention.Reason
		// A retry after failed checks runs the step again to fix them;
		// everything else resumes only once GitHub confirms the blocking
		// condition is gone. Approvals and protections are never bypassed.
		if !(command == entity.CommandRetry && reason == CategoryCIFailed) {
			if why := blockingCondition(reason, external); why != "" {
				return nil, fmt.Errorf("%w: the workflow cannot resume yet: %s", entity.ErrActionForbidden, why)
			}
		}
	}
	next := cloneExecution(execution)
	plan := &executionPlan{change: ports.ExecutionChange{ExpectedRevision: execution.Revision}}
	human := func(action, text string) Recommendation {
		return Recommendation{Action: action, Source: entity.DecisionSourceHuman, Explanation: text, actor: principal}
	}
	switch command {
	case entity.CommandStop:
		moveTo(&next, entity.ExecutionStopped)
		next.Intervention, next.NextActionAt = nil, time.Time{}
		next.Checkpoint.ActiveLoop = ""
		plan.change.CancelPendingJobs = true
		plan.cancelRun = run.State == entity.Running || run.State == entity.Paused
		d := s.newDecision(run.ID, next.CurrentStepID, stored.ID, human(entity.ActionStop, explanation("Stopped by a person.")), principal, entity.DecisionSucceeded, now)
		plan.change.Decisions = append(plan.change.Decisions, d)
	case entity.CommandContinue:
		if execution.Status == entity.ExecutionPaused {
			// Continue past the optional step's failure: the step is
			// completed with a skip note and the steps after it run.
			step := execution.Checkpoint.SkippableStep
			if step == "" || !stepOptional(run, step) {
				return nil, fmt.Errorf("%w: the step is required, so continuing past it would skip a prerequisite of later steps", entity.ErrActionForbidden)
			}
			s.completeFor(plan, &next, run, step, stored, human(entity.ActionContinue, explanation("Continued past the optional step's failure by a person.")), now)
			break
		}
		// Skip the rest of the loop iteration and evaluate the loop again.
		next.Status = entity.ExecutionWaiting
		next.NextActionAt = now
		plan.change.CancelPendingJobs = true
		plan.change.Jobs = append(plan.change.Jobs, s.newJob(run.ID, next.CurrentStepID, entity.JobCheck, 0, now))
		plan.change.Decisions = append(plan.change.Decisions, s.newDecision(run.ID, next.CurrentStepID, stored.ID,
			human(entity.ActionContinue, explanation("Continued to the next loop iteration by a person.")), principal, entity.DecisionSucceeded, now))
	case entity.CommandRetry:
		stepID := request.StepID
		if stepID == "" {
			stepID = execution.CurrentStepID
		}
		if err := retryableStep(run, stepID); err != nil {
			return nil, err
		}
		next.Checkpoint.ManualRetries = setCount(next.Checkpoint.ManualRetries, stepID, next.Checkpoint.ManualRetries[stepID]+1)
		// Manual retries keep the history and do not use the automatic
		// retry budget.
		s.retryFor(plan, &next, run.ID, stepID, stored, human(entity.ActionRetry, explanation("Retried by a person.")), 0, false, now)
	case entity.CommandResume:
		// Resume from the checkpoint: completed steps are reused, so no
		// finished work runs again.
		s.retryFor(plan, &next, run.ID, "", stored, human(entity.ActionRetry, explanation("Resumed by a person after resolving the blocking condition.")), 0, false, now)
		next.CurrentStepID = execution.CurrentStepID
	}
	if command == entity.CommandRetry || command == entity.CommandResume {
		// A person who continues past the time limit grants another
		// period; otherwise the execution would pause again at once.
		if !next.ExecutionDeadline.IsZero() && !now.Before(next.ExecutionDeadline) {
			next.ExecutionDeadline = now.Add(time.Duration(stored.Config.Limits.ExecutionTimeoutSeconds) * time.Second)
			plan.change.Jobs = append(plan.change.Jobs, s.newJob(run.ID, "", entity.JobExecutionDeadline, 0, next.ExecutionDeadline))
		}
	}
	plan.change.Execution = next
	return plan, nil
}

// retryableStep checks that stepID exists and that its prerequisites
// succeeded: a retry must never run a step whose dependencies are unmet.
func retryableStep(run entity.Run, stepID string) error {
	if stepID == "" {
		return fmt.Errorf("%w: choose the step to retry", entity.ErrInvalid)
	}
	index := -1
	for i, step := range run.Definition.Steps {
		if step.ID == stepID {
			index = i
		}
	}
	if index < 0 {
		return fmt.Errorf("%w: the run has no step %q", entity.ErrInvalid, stepID)
	}
	outputs := run.Outputs()
	for _, need := range run.Definition.Prerequisites(index) {
		if _, ok := outputs[need]; !ok {
			return fmt.Errorf("%w: step %s needs %s, which has not succeeded", entity.ErrActionForbidden, stepID, need)
		}
	}
	if latest := latestAttempts(run)[index]; latest >= 0 && run.Attempts[latest].State == entity.Succeeded {
		if _, fresh := run.Outputs()[stepID]; fresh {
			return fmt.Errorf("%w: step %s already succeeded", entity.ErrActionForbidden, stepID)
		}
	}
	return nil
}

// GuardRunControl implements ports.SupervisedExecutionService.
func (s *SupervisedExecutionService) GuardRunControl(ctx context.Context, principal, runID, action string) (bool, error) {
	execution, found, err := s.repo.GetExecution(ctx, runID)
	if err != nil {
		return false, err
	}
	if !found || execution.Status == entity.ExecutionStopped || execution.Status == entity.ExecutionCompleted ||
		(execution.Status == entity.ExecutionFailed && action == "cancel") {
		return false, nil
	}
	if _, err := s.manageable(principal, runID); err != nil {
		return false, err
	}
	request := entity.ExecutionCommandRequest{ExpectedRevision: execution.Revision,
		RequestID: fmt.Sprintf("run-controls-%s-%d-%s", action, execution.Revision, principal), Reason: "Requested through the run controls."}
	switch action {
	case "cancel":
		request.Command = entity.CommandStop
	case "pause":
		if execution.Status == entity.ExecutionRetrying || execution.Status == entity.ExecutionWaiting {
			return false, fmt.Errorf("%w: a supervised action is scheduled; stop the workflow instead", entity.ErrInvalidTransition)
		}
		return false, nil
	case "retry", "continue", "resume", "revise":
		switch execution.Status {
		case entity.ExecutionRetrying, entity.ExecutionWaiting:
			return false, fmt.Errorf("%w: a supervised action is already scheduled", entity.ErrInvalidTransition)
		case entity.ExecutionFailed:
			// The supervisor gave up: route through a manual retry so the
			// execution follows the run again.
			request.Command = entity.CommandRetry
		case entity.ExecutionPaused:
			if !executionNeedsVerification(execution) {
				return false, nil
			}
			// Paused for checks, an approval, a conflict or a merge: the run
			// controls go through the same verification as the supervision
			// commands, so they cannot skip it.
			switch action {
			case "retry":
				request.Command = entity.CommandRetry
			case "revise":
				return false, fmt.Errorf("%w: resolve the supervision intervention first", entity.ErrInvalidTransition)
			default:
				request.Command = entity.CommandResume
			}
		default:
			return false, nil
		}
	default:
		return false, nil
	}
	_, err = s.Command(ctx, principal, runID, request)
	if errors.Is(err, entity.ErrInvalid) && request.Command == entity.CommandRetry && execution.Status == entity.ExecutionFailed {
		return false, nil
	}
	return err == nil, err
}
