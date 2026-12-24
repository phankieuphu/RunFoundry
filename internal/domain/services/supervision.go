package services

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// RunAuthorizer decides whether principal may manage run. The default lets
// every authenticated principal manage every run: a RunFoundry installation
// has one user (or one shared token), so runs have no owner yet.
type RunAuthorizer func(principal string, run entity.Run) error

// SupervisionService turns the supervisor on for existing runs. A run has
// at most one session (enforced by the repository); its status follows the
// run: active while it executes, waiting_for_user once it stops without
// succeeding, completed once it succeeds or is canceled.
type SupervisionService struct {
	runs      ports.RunService
	repo      ports.SupervisionRepository
	log       *slog.Logger
	authorize RunAuthorizer

	// locks serializes activation and retry per run in this process; the
	// repository's uniqueness covers other processes.
	mu    sync.Mutex
	locks map[string]*sync.Mutex

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

var _ ports.SupervisionService = (*SupervisionService)(nil)

// NewSupervisionService returns the service. A nil authorize allows every
// authenticated principal; a nil logger uses slog.Default().
func NewSupervisionService(runs ports.RunService, repo ports.SupervisionRepository, authorize RunAuthorizer, logger *slog.Logger) *SupervisionService {
	if logger == nil {
		logger = slog.Default()
	}
	if authorize == nil {
		authorize = func(string, entity.Run) error { return nil }
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &SupervisionService{runs: runs, repo: repo, log: logger, authorize: authorize,
		locks: make(map[string]*sync.Mutex), ctx: ctx, cancel: cancel}
}

// Close stops following runs.
func (s *SupervisionService) Close() {
	s.cancel()
	s.wg.Wait()
}

func (s *SupervisionService) lock(runID string) func() {
	s.mu.Lock()
	l, ok := s.locks[runID]
	if !ok {
		l = &sync.Mutex{}
		s.locks[runID] = l
	}
	s.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// load returns the run after checking the principal may manage it.
func (s *SupervisionService) load(principal, runID string) (entity.Run, error) {
	if err := checkPrincipal(principal); err != nil {
		return entity.Run{}, err
	}
	run, err := s.runs.Get(runID)
	if err != nil {
		return entity.Run{}, err
	}
	if err := s.authorize(principal, run); err != nil {
		return entity.Run{}, err
	}
	return run, nil
}

// Status implements ports.SupervisionService.
func (s *SupervisionService) Status(ctx context.Context, principal, runID string) (entity.SupervisionView, error) {
	run, err := s.load(principal, runID)
	if err != nil {
		return entity.SupervisionView{}, err
	}
	supervision, found, err := s.repo.Get(ctx, runID)
	if err != nil {
		return entity.SupervisionView{}, err
	}
	if found {
		supervision, err = s.reconcile(ctx, run, supervision)
		if err != nil {
			return entity.SupervisionView{}, err
		}
		return viewOf(supervision), nil
	}
	return s.inactiveView(run), nil
}

// inactiveView describes a run without a session.
func (s *SupervisionService) inactiveView(run entity.Run) entity.SupervisionView {
	view := entity.SupervisionView{RunID: run.ID, Status: entity.SupervisionInactive}
	if run.EffectiveSupervisor() != nil {
		// Supervised since it started, by its workflow or run options.
		view.Status = followStatus(run.State)
		view.Reason = entity.ReasonConfigured
		return view
	}
	switch err := s.runs.Supervisable(run); {
	case err == nil:
		view.Eligible = true
	case errors.Is(err, entity.ErrProviderUnavailable):
		view.Reason = entity.ReasonProviderUnavailable
	case run.State == entity.Succeeded || run.State == entity.Canceled:
		view.Reason = entity.ReasonRunFinished
	default:
		view.Reason = entity.ReasonNoSupervisableSteps
	}
	return view
}

// Activate implements ports.SupervisionService.
func (s *SupervisionService) Activate(ctx context.Context, principal, runID string) (entity.SupervisionView, bool, error) {
	run, err := s.load(principal, runID)
	if err != nil {
		return entity.SupervisionView{}, false, err
	}
	unlock := s.lock(runID)
	defer unlock()
	if existing, found, err := s.repo.Get(ctx, runID); err != nil {
		return entity.SupervisionView{}, false, err
	} else if found {
		existing, err = s.reconcile(ctx, run, existing)
		return viewOf(existing), false, err
	}
	configured := run.EffectiveSupervisor() != nil
	if !configured {
		if err := s.runs.Supervisable(run); err != nil {
			return entity.SupervisionView{}, false, err
		}
	}
	sessionID, err := newUUID()
	if err != nil {
		return entity.SupervisionView{}, false, err
	}
	supervision, created, err := s.repo.CreateIfAbsent(ctx, entity.Supervision{
		RunID: runID, SessionID: sessionID, RequestedBy: principal, Status: entity.SupervisionStarting, Revision: 1,
	})
	if err != nil {
		return entity.SupervisionView{}, false, err
	}
	if !created {
		// Another process won the race: report its session.
		supervision, err = s.reconcile(ctx, run, supervision)
		return viewOf(supervision), false, err
	}
	s.log.Info("supervision requested", "run", runID, "session", sessionID, "principal", principal, "configured", configured)
	supervision, err = s.start(ctx, supervision, configured)
	return viewOf(supervision), true, err
}

// Retry implements ports.SupervisionService.
func (s *SupervisionService) Retry(ctx context.Context, principal, runID string, expectedRevision int64) (entity.SupervisionView, error) {
	run, err := s.load(principal, runID)
	if err != nil {
		return entity.SupervisionView{}, err
	}
	unlock := s.lock(runID)
	defer unlock()
	supervision, found, err := s.repo.Get(ctx, runID)
	if err != nil {
		return entity.SupervisionView{}, err
	}
	if !found {
		return entity.SupervisionView{}, fmt.Errorf("%w: supervision was never requested for this run", entity.ErrRunNotEligible)
	}
	if supervision.Revision != expectedRevision {
		return entity.SupervisionView{}, entity.ErrStaleRevision
	}
	if supervision.Status != entity.SupervisionFailed {
		return entity.SupervisionView{}, fmt.Errorf("%w: only a failed activation can be retried (status %s)", entity.ErrRunNotEligible, supervision.Status)
	}
	configured := run.EffectiveSupervisor() != nil
	if !configured {
		if err := s.runs.Supervisable(run); err != nil {
			return entity.SupervisionView{}, err
		}
	}
	supervision, err = s.repo.Transition(ctx, runID, expectedRevision, entity.SupervisionStarting, "")
	if err != nil {
		return entity.SupervisionView{}, err
	}
	s.log.Info("supervision retried", "run", runID, "session", supervision.SessionID, "principal", principal)
	supervision, err = s.start(ctx, supervision, configured)
	return viewOf(supervision), err
}

// start notifies the execution engine about a starting session and records
// the outcome. The caller holds the run's lock.
func (s *SupervisionService) start(ctx context.Context, supervision entity.Supervision, configured bool) (entity.Supervision, error) {
	defer s.runs.Notify(supervision.RunID)
	if !configured {
		if err := s.runs.EnableSupervision(supervision.RunID); err != nil {
			code := engineErrorCode(err)
			s.log.Warn("supervision could not start", "run", supervision.RunID, "session", supervision.SessionID, "code", code, "error", err)
			failed, terr := s.repo.Transition(ctx, supervision.RunID, supervision.Revision, entity.SupervisionFailed, code)
			if terr != nil {
				return supervision, terr
			}
			return failed, nil
		}
	}
	run, err := s.runs.Get(supervision.RunID)
	if err != nil {
		return supervision, err
	}
	started, err := s.repo.Transition(ctx, supervision.RunID, supervision.Revision, followStatus(run.State), "")
	if err != nil {
		return supervision, err
	}
	s.follow(started.RunID)
	return started, nil
}

func engineErrorCode(err error) string {
	switch {
	case errors.Is(err, entity.ErrBusy):
		return entity.ErrorCodeEngineBusy
	case errors.Is(err, entity.ErrProviderUnavailable):
		return entity.ErrorCodeProviderUnavailable
	case errors.Is(err, entity.ErrNotFound), errors.Is(err, entity.ErrRunNotEligible), errors.Is(err, entity.ErrState),
		errors.Is(err, entity.ErrInvalid):
		return entity.ErrorCodeEngineRejected
	default:
		return entity.ErrorCodeStorage
	}
}

// followStatus is the status of an open session of a run in state.
func followStatus(state entity.State) entity.SupervisionStatus {
	switch state {
	case entity.Running:
		return entity.SupervisionActive
	case entity.Succeeded, entity.Canceled:
		return entity.SupervisionCompleted
	default:
		return entity.SupervisionWaitingForUser
	}
}

// reconcile moves an open session to the status its run's state implies.
// A session still starting is left to Activate or Recover.
func (s *SupervisionService) reconcile(ctx context.Context, run entity.Run, supervision entity.Supervision) (entity.Supervision, error) {
	for try := 0; try < 3; try++ {
		if supervision.Status == entity.SupervisionStarting || !supervision.Status.Open() {
			return supervision, nil
		}
		want := followStatus(run.State)
		if want == supervision.Status {
			return supervision, nil
		}
		updated, err := s.repo.Transition(ctx, run.ID, supervision.Revision, want, "")
		if err == nil {
			s.runs.Notify(run.ID)
			return updated, nil
		}
		if !errors.Is(err, entity.ErrStaleRevision) {
			return supervision, err
		}
		// Someone else moved it: read it again and decide again.
		current, found, err := s.repo.Get(ctx, run.ID)
		if err != nil || !found {
			return supervision, err
		}
		supervision = current
	}
	return supervision, nil
}

// follow reconciles the run's session whenever the run changes, until its
// session closes or the service stops.
func (s *SupervisionService) follow(runID string) {
	ctx, cancel := context.WithCancel(s.ctx)
	updates, err := s.runs.Watch(ctx, runID)
	if err != nil {
		cancel()
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		for update := range updates {
			if update.Snapshot == nil {
				continue
			}
			unlock := s.lock(runID)
			supervision, found, err := s.repo.Get(ctx, runID)
			if err == nil && found {
				supervision, err = s.reconcile(ctx, *update.Snapshot, supervision)
			}
			unlock()
			if err != nil {
				if ctx.Err() == nil {
					s.log.Warn("could not update supervision status", "run", runID, "error", err)
				}
				return
			}
			if !found || !supervision.Status.Open() || update.Snapshot.State != entity.Running {
				return
			}
		}
	}()
}

// Recover settles sessions left open by a previous process: a session
// still starting failed with INTERRUPTED unless its run already has the
// supervisor on; open sessions follow their run's current state.
func (s *SupervisionService) Recover(ctx context.Context) error {
	open, err := s.repo.ListOpen(ctx)
	if err != nil {
		return err
	}
	for _, supervision := range open {
		run, err := s.runs.Get(supervision.RunID)
		if errors.Is(err, entity.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if supervision.Status == entity.SupervisionStarting {
			status, code := entity.SupervisionFailed, entity.ErrorCodeInterrupted
			if run.EffectiveSupervisor() != nil {
				status, code = followStatus(run.State), ""
			}
			if _, err := s.repo.Transition(ctx, run.ID, supervision.Revision, status, code); err != nil && !errors.Is(err, entity.ErrStaleRevision) {
				return err
			}
			s.log.Warn("recovered supervision interrupted while starting", "run", run.ID, "status", status)
			continue
		}
		if _, err := s.reconcile(ctx, run, supervision); err != nil {
			return err
		}
	}
	return nil
}

// viewOf describes a stored session.
func viewOf(supervision entity.Supervision) entity.SupervisionView {
	view := entity.SupervisionView{RunID: supervision.RunID, SessionID: supervision.SessionID, Status: supervision.Status,
		Revision: supervision.Revision, UpdatedAt: supervision.UpdatedAt, ErrorCode: supervision.ErrorCode}
	switch supervision.Status {
	case entity.SupervisionStarting:
		view.Reason = entity.ReasonAlreadyRequested
	case entity.SupervisionActive:
		view.Reason = entity.ReasonAlreadyActive
	case entity.SupervisionWaitingForUser:
		view.Reason = entity.ReasonWaitingForUser
	case entity.SupervisionCompleted:
		view.Reason = entity.ReasonCompleted
	case entity.SupervisionFailed:
		view.Reason = entity.ReasonActivationFailed
	}
	return view
}

// newUUID returns a random (version 4) UUID.
func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
