package services

import (
	"cmp"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"

	"runfoundry/internal/domain/entity"
)

// A "fix" decision adds a temporary agent step to the run's own copy of its
// workflow: it runs before the failed step, which then runs again. The
// workflow the run came from stays as it was until the user saves the fix
// steps into it (PromoteFixes).

// notIdentifier matches the characters a step ID may not contain.
var notIdentifier = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// maxFixesPerStep bounds the fix steps added before one step.
const maxFixesPerStep = 2

// pendingFix is a fix the supervisor asked for before step target.
type pendingFix struct {
	target   string
	decision supervisorDecision
}

// insertFixStep adds the fix step decision asks for right before step
// target of run, makes target need it, and returns its index. The attempts
// of the steps after it move up by one, so every attempt keeps its step.
// Only call it when no step of run is running. The caller holds s.mu.
func (s *RunService) insertFixStep(run *entity.Run, target string, decision supervisorDecision) (int, error) {
	if len(run.Fixes) >= entity.MaxRunFixes {
		return -1, fmt.Errorf("the run already has %d fix steps", entity.MaxRunFixes)
	}
	supervisor := run.EffectiveSupervisor()
	if supervisor == nil {
		return -1, fmt.Errorf("the run has no supervisor")
	}
	i := slices.IndexFunc(run.Definition.Steps, func(step entity.Step) bool { return step.ID == target })
	if i < 0 {
		return -1, fmt.Errorf("step %q is not in the run", target)
	}
	step := run.Definition.Steps[i]
	failure := ""
	if decision.attempt >= 0 && decision.attempt < len(run.Attempts) {
		failure = run.Attempts[decision.attempt].Error
	}
	prerequisites := run.Definition.Prerequisites(i)
	fix := entity.Step{
		ID:       fixStepID(run.Definition, target),
		Provider: cmp.Or(supervisor.Provider, defaultSupervisorProvider),
		Model:    supervisor.Model,
		Effort:   supervisor.Effort,
		Profile:  supervisor.Profile,
		Timeout:  fixStepTimeout,
		Prompt:   fixPrompt(step, failure, decision),
		Needs:    &prerequisites,
		Retries:  new(int),
	}
	if isAgentStep(step) || step.IsGitHub() {
		fix.GitHubAccount = step.GitHubAccount
	}
	def := run.Definition
	def.Steps = slices.Insert(slices.Clone(def.Steps), i, fix)
	needs := append(slices.Clone(prerequisites), fix.ID)
	def.Steps[i+1].Needs = &needs
	if err := s.validateSteps(def, true); err != nil {
		return -1, err
	}
	run.Definition = def
	for k := range run.Attempts {
		if run.Attempts[k].Step >= i {
			run.Attempts[k].Step++
		}
	}
	run.Fixes = append(run.Fixes, entity.RunFix{Step: fix.ID, For: target, Reason: decision.Reason})
	return i, nil
}

// relaunchWithFixes adds the pending fix steps to run, which no longer
// executes, and starts it again from them: each fix step, then the step it
// repairs and what needs it. An agent step resumes its session. It returns
// false when the run should end as it is; the fix steps that could not be
// added are logged on their step. The caller holds s.mu and is the end of
// the execute loop.
func (s *RunService) relaunchWithFixes(run *entity.Run, entry *activeRun, fixes []pendingFix, runLog *slog.Logger) bool {
	only := make(map[int]bool)
	resume := make(map[int]string)
	var added []string
	for _, pending := range fixes {
		i, err := s.insertFixStep(run, pending.target, pending.decision)
		if err != nil {
			if last := lastAttemptIndex(*run, slices.IndexFunc(run.Definition.Steps, func(step entity.Step) bool {
				return step.ID == pending.target
			})); last >= 0 {
				run.AppendLog(last, "warn", "Could not add the fix step: "+err.Error())
			}
			runLog.Warn("could not add a fix step", "step", pending.target, "error", err)
			continue
		}
		added = append(added, run.Definition.Steps[i].ID)
		if isAgentStep(run.Definition.Steps[i+1]) && lastAttemptIndex(*run, i+1) >= 0 {
			resume[i+1] = ""
		}
	}
	if len(added) == 0 {
		return false
	}
	for _, id := range added {
		i := slices.IndexFunc(run.Definition.Steps, func(step entity.Step) bool { return step.ID == id })
		for j := range downstream(run.Definition, i) {
			only[j] = true
		}
		if last := lastAttemptIndex(*run, i+1); last >= 0 {
			run.AppendLog(last, "info", fmt.Sprintf("Added fix step %q to this run; this step runs again after it", id))
		}
	}
	// Resume only the steps that run again.
	for i := range resume {
		if !only[i] {
			delete(resume, i)
		}
	}
	runLog.Info("supervisor added fix steps; the run goes on", "fixes", added)
	s.finishRun(run.ID, entry)
	if err := s.launchWith(*run, resume, only, nil, sentSignals(*run, -1), nil); err != nil {
		runLog.Error("could not go on with the fix steps", "error", err)
		run.State = entity.Failed
		s.save(*run)
		return true
	}
	return true
}

// fixStepID returns "fix-<target>", or "fix-<target>-<n>" when that is
// taken.
func fixStepID(def entity.Definition, target string) string {
	base := "fix-" + strings.Trim(notIdentifier.ReplaceAllString(target, "-"), "-")
	taken := func(id string) bool {
		return slices.ContainsFunc(def.Steps, func(step entity.Step) bool { return step.ID == id })
	}
	id := base
	for n := 2; taken(id); n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	return id
}

// noPlaceholders keeps text from being read as a {{ }} placeholder.
func noPlaceholders(text string) string {
	return strings.NewReplacer("{{", "{ {", "}}", "} }").Replace(text)
}

// fixPrompt is the task of the fix step the supervisor asked for. It holds
// no placeholders, so it can be saved into the workflow as it is.
func fixPrompt(target entity.Step, failure string, decision supervisorDecision) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are a repair step that RunFoundry's supervisor added before step %q, which failed", target.ID)
	if failure != "" {
		fmt.Fprintf(&b, " with:\n%s\n", noPlaceholders(clip(failure, 2<<10)))
	} else {
		b.WriteString(".\n")
	}
	if decision.Reason != "" {
		fmt.Fprintf(&b, "\nThe supervisor found: %s\n", noPlaceholders(decision.Reason))
	}
	fmt.Fprintf(&b, "\nYour task:\n<<<FIX\n%s\nFIX>>>\n", noPlaceholders(decision.Fix))
	fmt.Fprintf(&b, `
Rules:
- Check first. When what the task asks for is already in place, change nothing and say so.
- Do only this repair. Do not do step %q's own work: it runs again after you.
- Never bypass or weaken protections: no force pushes, --no-verify, admin merges, disabled rules or deleted protected branches. If the repair needs that, stop and report it.

End your reply with one line: "STEP_STATUS: DONE - <what you changed or found>" or "STEP_STATUS: FAILED - <why it cannot be repaired>".
`, target.ID)
	return b.String()
}

// SaveRunFixes implements ports.WorkflowService.
func (s *WorkflowService) SaveRunFixes(run entity.Run) (entity.FixPromotion, error) {
	def, err := s.Get(run.Definition.ID)
	if err != nil {
		return entity.FixPromotion{}, err
	}
	merged, result := mergeFixes(def, run)
	if len(merged.Steps) != len(def.Steps) {
		if err := s.Update(def.ID, merged); err != nil {
			return entity.FixPromotion{}, err
		}
	}
	return result, nil
}

// mergeFixes adds run's unsaved fix steps to def, each right before the step
// it repaired, which then needs it. A fix step def already has counts as
// saved. A fix for a step def does not have at the top level (a step of a
// Run workflow step, or one removed since) is skipped.
func mergeFixes(def entity.Definition, run entity.Run) (entity.Definition, entity.FixPromotion) {
	result := entity.FixPromotion{Workflow: def.ID}
	def.Steps = slices.Clone(def.Steps)
	position := func(id string) int {
		return slices.IndexFunc(def.Steps, func(step entity.Step) bool { return step.ID == id })
	}
	for _, fix := range run.Fixes {
		if fix.Promoted {
			continue
		}
		if position(fix.Step) >= 0 {
			result.Promoted = append(result.Promoted, fix.Step)
			continue
		}
		source := slices.IndexFunc(run.Definition.Steps, func(step entity.Step) bool { return step.ID == fix.Step })
		target := position(fix.For)
		if source < 0 || target < 0 {
			result.Skipped = append(result.Skipped, entity.FixSkip{Step: fix.Step,
				Reason: fmt.Sprintf("step %q is not a step of workflow %q (it may run inside a Run workflow step)", fix.For, def.ID)})
			continue
		}
		step := run.Definition.Steps[source]
		prerequisites := def.Prerequisites(target)
		step.Needs = &prerequisites
		needs := append(slices.Clone(prerequisites), step.ID)
		def.Steps[target].Needs = &needs
		def.Steps = slices.Insert(def.Steps, target, step)
		result.Promoted = append(result.Promoted, fix.Step)
	}
	return def, result
}
