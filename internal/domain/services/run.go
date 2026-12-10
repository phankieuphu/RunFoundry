package services

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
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

type RunService struct {
	runner     *Runner
	repository ports.RunRepository
	mu         sync.Mutex
	active     string
	cancel     context.CancelFunc
	done       chan struct{}
	closed     bool
	storageErr error
}

// NewRunService marks runs left running by a previous process as interrupted.
func NewRunService(runner *Runner, repository ports.RunRepository) (ports.RunService, error) {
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
			run.FinishAttempt(entity.Interrupted, "", "application stopped")
			if err := repository.Save(run); err != nil {
				return nil, err
			}
		}
	}
	return &RunService{runner: runner, repository: repository}, nil
}

func (s *RunService) Validate(def entity.Definition) error {
	if def.Version != 1 || !identifier.MatchString(def.ID) || len(def.Steps) == 0 || len(def.Steps) > 100 {
		return errors.New("workflow requires version 1, a valid ID, and 1 to 100 steps")
	}
	seen := make(map[string]bool)
	for _, step := range def.Steps {
		if !identifier.MatchString(step.ID) || seen[step.ID] || strings.TrimSpace(step.Prompt) == "" {
			return fmt.Errorf("invalid or duplicate step %q", step.ID)
		}
		if s.runner.providers[step.Provider] == nil {
			return fmt.Errorf("step %q uses unknown provider %q", step.ID, step.Provider)
		}
		if _, err := stepTimeout(step); err != nil {
			return err
		}
		for _, match := range placeholder.FindAllStringSubmatch(step.Prompt, -1) {
			if match[1] == "input.brief" {
				continue
			}
			parts := strings.Split(match[1], ".")
			if len(parts) != 3 || parts[0] != "steps" || parts[2] != "output" || !seen[parts[1]] {
				return fmt.Errorf("step %q has invalid reference %q", step.ID, match[1])
			}
		}
		remainder := placeholder.ReplaceAllString(step.Prompt, "")
		if strings.Contains(remainder, "{{") || strings.Contains(remainder, "}}") {
			return fmt.Errorf("step %q has a malformed placeholder", step.ID)
		}
		seen[step.ID] = true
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

func (s *RunService) Start(def entity.Definition, brief string) (string, error) {
	if err := s.Validate(def); err != nil {
		return "", err
	}
	if len(brief) > entity.MaxPromptBytes || strings.TrimSpace(brief) == "" {
		return "", errors.New("brief must be non-empty and at most 1 MiB")
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	run := entity.Run{ID: hex.EncodeToString(id[:]), Definition: def, Brief: brief, Created: time.Now().UTC()}
	run.Definition.Steps = append([]entity.Step(nil), def.Steps...)
	return run.ID, s.launch(run)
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
	if err := s.Validate(run.Definition); err != nil {
		return err
	}
	return s.launch(run)
}

func (s *RunService) launch(run entity.Run) error {
	if s.active != "" || s.closed {
		return entity.ErrBusy
	}
	if s.storageErr != nil {
		return s.storageErr
	}
	run.State = entity.Running
	if err := s.repository.Save(run); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.active, s.cancel, s.done = run.ID, cancel, make(chan struct{})
	go s.execute(ctx, run)
	return nil
}

func (s *RunService) Cancel(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel == nil || s.active != id {
		return entity.ErrState
	}
	s.cancel()
	return nil
}

func (s *RunService) Close() error {
	s.mu.Lock()
	s.closed = true
	done := s.done
	if s.cancel != nil {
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

func (s *RunService) Get(id string) (entity.Run, error) { return s.repository.Get(id) }
func (s *RunService) List() ([]entity.Run, error)       { return s.repository.List() }

func (s *RunService) execute(ctx context.Context, run entity.Run) {
	outputs := run.Outputs()
	for i, step := range run.Definition.Steps {
		if _, ok := outputs[step.ID]; ok {
			continue
		}
		s.mu.Lock()
		if ctx.Err() != nil {
			run.State = s.cancellationState()
			s.save(run)
			s.finishRun()
			s.mu.Unlock()
			return
		}
		run.Attempts = append(run.Attempts, entity.Attempt{Step: i, State: entity.Running})
		saved := s.save(run)
		if !saved {
			s.finishRun()
		}
		s.mu.Unlock()
		if !saved {
			return
		}

		prompt, err := renderStepPrompt(step, run.Brief, outputs)
		var output string
		if err == nil {
			timeout, _ := stepTimeout(step)
			stepCtx, cancel := context.WithTimeout(ctx, timeout)
			output, err = s.runner.RunStep(stepCtx, step.Provider, prompt)
			if err == nil {
				err = stepCtx.Err()
			}
			cancel()
		}
		s.mu.Lock()
		switch {
		case ctx.Err() != nil:
			run.State = s.cancellationState()
			run.FinishAttempt(run.State, "", ctx.Err().Error())
		case err != nil:
			run.State = entity.Failed
			detail := err.Error()
			var summarized interface{ Summary() string }
			if errors.As(err, &summarized) {
				detail = summarized.Summary()
			}
			run.FinishAttempt(entity.Failed, "", detail)
		default:
			outputs[step.ID] = output
			run.FinishAttempt(entity.Succeeded, output, "")
			if i == len(run.Definition.Steps)-1 {
				run.State = entity.Succeeded
			}
		}
		saved = s.save(run)
		terminal := !saved || run.State != entity.Running
		if terminal {
			s.finishRun()
		}
		s.mu.Unlock()
		if terminal {
			return
		}
	}
	s.mu.Lock()
	run.State = entity.Succeeded
	if ctx.Err() != nil {
		run.State = s.cancellationState()
	}
	s.save(run)
	s.finishRun()
	s.mu.Unlock()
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

func (s *RunService) save(run entity.Run) bool {
	if err := s.repository.Save(run); err != nil {
		s.storageErr = fmt.Errorf("save workflow state: %w", err)
		return false
	}
	return true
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
