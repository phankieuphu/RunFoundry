package services

import (
	"cmp"
	"fmt"
	"slices"

	"runfoundry/internal/domain/entity"
)

// Supervisable implements ports.RunService.
func (s *RunService) Supervisable(run entity.Run) error {
	switch run.State {
	case entity.Succeeded, entity.Canceled:
		return fmt.Errorf("%w: this run has already %s", entity.ErrRunNotEligible, finishedVerb(run.State))
	case entity.Running, entity.Failed, entity.Interrupted, entity.Paused:
	default:
		return fmt.Errorf("%w: the run is %s", entity.ErrRunNotEligible, run.State)
	}
	provider := defaultSupervisorProvider
	if run.Definition.Supervisor != nil {
		provider = cmp.Or(run.Definition.Supervisor.Provider, defaultSupervisorProvider)
	}
	if s.runner.providers[provider] == nil {
		return fmt.Errorf("%w: the supervisor's provider %q is not configured", entity.ErrProviderUnavailable, provider)
	}
	outputs := run.Outputs()
	for _, step := range run.Definition.Steps {
		if _, done := outputs[step.ID]; !done && isSupervised(step) {
			return nil
		}
	}
	return fmt.Errorf("%w: the run has no unfinished steps to supervise", entity.ErrRunNotEligible)
}

func finishedVerb(state entity.State) string {
	if state == entity.Canceled {
		return "been canceled"
	}
	return "completed"
}

// EnableSupervision implements ports.RunService.
func (s *RunService) EnableSupervision(id string) error {
	s.mu.Lock()
	run, err := s.repository.Get(id)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if err := s.Supervisable(run); err != nil {
		s.mu.Unlock()
		return err
	}
	if run.State == entity.Running {
		entry, ok := s.active[id]
		if !ok {
			s.mu.Unlock()
			return fmt.Errorf("%w: the run is not executing in this process", entity.ErrState)
		}
		// Never send to the execute loop while holding s.mu.
		superviseNow, done := entry.superviseNow, entry.done
		s.mu.Unlock()
		reply := make(chan error, 1)
		select {
		case superviseNow <- reply:
			return <-reply
		case <-done:
			return fmt.Errorf("%w: the run finished while supervision was starting; try again", entity.ErrState)
		}
	}
	defer s.mu.Unlock()
	run.Supervise, run.Unsupervised = true, false
	if err := s.validateSupervisor(*run.EffectiveSupervisor()); err != nil {
		return fmt.Errorf("%w: %v", entity.ErrInvalid, err)
	}
	seeds := supervisionSeeds(run)
	if run.State == entity.Paused || len(seeds) == 0 {
		// Nothing to decide now: the supervisor watches the run once it
		// resumes or is retried.
		if s.storageErr != nil {
			return s.storageErr
		}
		if err := s.repository.Save(s.withTitle(run)); err != nil {
			return err
		}
		s.feed.changed(runKey(id))
		s.runLog(run).Info("supervision enabled for the next execution")
		return nil
	}
	if err := s.validateSteps(run.Definition, true); err != nil {
		return err
	}
	// Only the stopped agent steps and the steps that need them may run
	// again, and only once the supervisor decides so.
	only := make(map[int]bool)
	for _, i := range seeds {
		for j := range downstream(run.Definition, i) {
			only[j] = true
		}
	}
	if err := uncertainError(signalUncertain(run, only, -1)); err != nil {
		return err
	}
	s.runLog(run).Info("supervision enabled for a stopped run", "steps", len(seeds))
	return s.launchWith(run, nil, only, nil, sentSignals(run, -1), seeds)
}

// superviseWhileRunning turns the supervisor on for the executing run and
// hands it the agent steps that already failed. The caller holds s.mu and
// is the execute loop.
func (s *RunService) superviseWhileRunning(run *entity.Run, status []int, ask func(i, attempt int) bool,
	broken *bool, stopSteps func()) error {
	if *broken {
		return s.storageErr
	}
	previous, previousOff := run.Supervise, run.Unsupervised
	run.Supervise, run.Unsupervised = true, false
	if err := s.validateSupervisor(*run.EffectiveSupervisor()); err != nil {
		run.Supervise, run.Unsupervised = previous, previousOff
		return fmt.Errorf("%w: %v", entity.ErrInvalid, err)
	}
	asked := 0
	for i := range run.Definition.Steps {
		if status[i] != stepStopped {
			continue
		}
		if last := lastAttemptIndex(*run, i); last >= 0 && run.Attempts[last].State == entity.Failed && ask(i, last) {
			asked++
		}
	}
	s.runLog(*run).Info("supervision enabled while running", "failed_steps", asked)
	if !s.save(*run) {
		*broken = true
		stopSteps()
		return s.storageErr
	}
	return nil
}

// supervisionSeeds returns the supervised steps of a stopped run whose latest
// attempt failed or was interrupted and that are not blocked: the steps the
// supervisor decides about when it is turned on.
func supervisionSeeds(run entity.Run) []int {
	outputs := run.Outputs()
	blocked := run.Blocked()
	var seeds []int
	for i, step := range run.Definition.Steps {
		if _, done := outputs[step.ID]; done || blocked[i] || !isSupervised(step) {
			continue
		}
		if last := lastAttemptIndex(run, i); last >= 0 {
			if state := run.Attempts[last].State; state == entity.Failed || state == entity.Interrupted {
				seeds = append(seeds, i)
			}
		}
	}
	return seeds
}

// lastAttemptIndex returns the index of step's latest attempt, or -1.
func lastAttemptIndex(run entity.Run, step int) int {
	for j := len(run.Attempts) - 1; j >= 0; j-- {
		if run.Attempts[j].Step == step {
			return j
		}
	}
	return -1
}

// Notify implements ports.RunService.
func (s *RunService) Notify(id string) { s.feed.changed(runKey(id)) }

// applyModel applies selection to def's agent steps and returns the public
// model ID each agent step runs with. A step's own model wins; the selected
// model applies to steps of its provider; other steps keep their provider's
// default. An explicitly requested model that applies to no step is
// refused; a saved preference that applies to none is simply not used.
func applyModel(def *entity.Definition, selection *entity.ModelSelection) (map[string]string, error) {
	if selection != nil && selection.ProviderModel != "" && !modelName.MatchString(selection.ProviderModel) {
		return nil, fmt.Errorf("%w: %q", entity.ErrInvalidModel, selection.ID)
	}
	effective := make(map[string]string)
	applied := false
	steps := append([]entity.Step(nil), def.Steps...)
	for i := range steps {
		step := &steps[i]
		if !isAgentStep(*step) {
			continue
		}
		switch {
		case step.Model != "":
			effective[step.ID] = step.Provider + ":" + step.Model
		case selection != nil && step.Provider == selection.Provider:
			step.Model = selection.ProviderModel
			effective[step.ID] = selection.ID
			applied = true
		default:
			effective[step.ID] = step.Provider + ":default"
		}
	}
	if selection != nil && !applied && selection.Explicit {
		return nil, fmt.Errorf("%w: %q is a %s model, and every %s step of workflow %q sets its own model or there is none",
			entity.ErrModelIncompatible, selection.ID, selection.Provider, selection.Provider, def.ID)
	}
	def.Steps = steps
	if len(effective) == 0 {
		return nil, nil
	}
	return effective, nil
}

// MarkFixesPromoted implements ports.RunService.
func (s *RunService) MarkFixesPromoted(id string, steps []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, running := s.active[id]; running {
		return fmt.Errorf("%w: the run is still running; save its fix steps once it stops", entity.ErrState)
	}
	run, err := s.repository.Get(id)
	if err != nil {
		return err
	}
	changed := false
	for i := range run.Fixes {
		if !run.Fixes[i].Promoted && slices.Contains(steps, run.Fixes[i].Step) {
			run.Fixes[i].Promoted = true
			changed = true
		}
	}
	if !changed {
		return nil
	}
	if s.storageErr != nil {
		return s.storageErr
	}
	if err := s.repository.Save(s.withTitle(run)); err != nil {
		return err
	}
	s.feed.changed(runKey(id))
	return nil
}
