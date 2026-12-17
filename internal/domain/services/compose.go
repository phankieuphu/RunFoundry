package services

import (
	"fmt"
	"slices"
	"strings"

	"runfoundry/internal/domain/entity"
)

const (
	// maxExpandedSteps bounds the steps of a run once Run workflow steps are
	// replaced by the steps of the workflows they run.
	maxExpandedSteps = 1000
	// maxWorkflowDepth bounds how deeply workflows may run other workflows.
	maxWorkflowDepth = 8
	// inputBrief is the placeholder for the brief of the workflow a step is in.
	inputBrief = "{{ input.brief }}"
)

// WithWorkflows lets workflows run other saved workflows, found with lookup.
func WithWorkflows(lookup entity.WorkflowLookup) RunOption {
	return func(s *RunService) { s.workflows = lookup }
}

func (s *RunService) Expand(def entity.Definition) (entity.Definition, error) {
	if !def.UsesWorkflows() {
		return def, nil
	}
	return expand(def, s.workflows)
}

// expand replaces each Run workflow step of def with the steps of the
// workflow it runs, then a step with the Run workflow step's own ID that
// combines their outputs. Child steps get IDs "<step>/<id>", the brief the
// step gives them, and wait for what the step waited for; the steps after
// it wait for its combined result as before. def itself is found under its
// own ID, so a workflow cannot run itself.
func expand(def entity.Definition, lookup entity.WorkflowLookup) (entity.Definition, error) {
	if lookup == nil {
		return entity.Definition{}, fmt.Errorf("workflow %q runs other workflows, but Run workflow steps are not available", def.ID)
	}
	find := func(id string) (entity.Definition, bool) {
		if id == def.ID {
			return def, true
		}
		return lookup(id)
	}
	out := entity.Definition{Version: def.Version, ID: def.ID, Mode: def.Mode, Retries: def.Retries,
		OnWarning: def.OnWarning, Supervisor: def.Supervisor}
	if err := expandInto(&out.Steps, def, "", inputBrief, nil, []string{def.ID}, find, def.Retries); err != nil {
		return entity.Definition{}, err
	}
	return out, nil
}

// expandInto appends the steps of def to steps. group is the ID of the Run
// workflow step running def ("" at the top), brief replaces {{ input.brief }}
// in def's templates, rootNeeds is what steps of def that wait for nothing
// wait for instead, and path lists the workflows being expanded, outermost
// first.
//
// retries is the automatic retries for steps of def that set none: the Run
// workflow step's own retries, else def's, else what applied to its parent.
func expandInto(steps *[]entity.Step, def entity.Definition, group, brief string, rootNeeds, path []string, lookup entity.WorkflowLookup, retries int) error {
	prefix := ""
	if group != "" {
		prefix = group + "/"
	}
	where := strings.Join(path, " → ")
	for i, step := range def.Steps {
		needs := []string{}
		for _, need := range def.Prerequisites(i) {
			needs = append(needs, prefix+need)
		}
		if len(needs) == 0 {
			needs = append(needs, rootNeeds...)
		}
		original := step.ID
		step.ID = prefix + step.ID
		step.Group = group
		step.Prompt = rewriteTemplate(step.Prompt, prefix, brief)
		step.Title = rewriteTemplate(step.Title, prefix, brief)
		step.Body = rewriteTemplate(step.Body, prefix, brief)
		step.Head = rewriteTemplate(step.Head, prefix, brief)
		step.Base = rewriteTemplate(step.Base, prefix, brief)
		step.Message = rewriteTemplate(step.Message, prefix, brief)
		step.Labels = slices.Clone(step.Labels)
		step.Attachments = slices.Clone(step.Attachments)
		if step.Uses == "" {
			step.Needs = &needs
			if step.Retries == nil && retries != 0 {
				inherited := retries
				step.Retries = &inherited
			}
			// A nested workflow's on_warning stays with its agent steps.
			if step.OnWarning == "" && def.OnWarning != "" && prefix != "" && !step.IsGitHub() && !step.IsJira() && !step.IsSignal() {
				step.OnWarning = def.OnWarning
			}
			*steps = append(*steps, step)
			continue
		}

		child, ok := lookup(step.Uses)
		switch {
		case !ok:
			return fmt.Errorf("in %s, step %q runs workflow %q, which does not exist", where, original, step.Uses)
		case slices.Contains(path, step.Uses):
			return fmt.Errorf("workflows run each other in a loop: %s → %s (step %q in %s)",
				where, step.Uses, original, path[len(path)-1])
		case len(path) >= maxWorkflowDepth:
			return fmt.Errorf("in %s, step %q nests workflows more than %d deep", where, original, maxWorkflowDepth)
		}
		childBrief := brief
		if given, ok := step.With["brief"]; ok {
			childBrief = rewriteTemplate(given, prefix, brief)
		}
		start := len(*steps)
		childPath := append(slices.Clip(path), step.Uses)
		childRetries := retries
		switch {
		case step.Retries != nil:
			childRetries = *step.Retries
		case child.Retries != 0:
			childRetries = child.Retries
		}
		if err := expandInto(steps, child, step.ID, childBrief, needs, childPath, lookup, childRetries); err != nil {
			return err
		}
		if len(*steps) > maxExpandedSteps {
			return fmt.Errorf("%s runs more than %d steps in all", path[0], maxExpandedSteps)
		}
		var members []string
		for _, added := range (*steps)[start:] {
			if added.Group == step.ID {
				members = append(members, added.ID)
			}
		}
		*steps = append(*steps, entity.Step{ID: step.ID, Uses: step.Uses, Group: group, Needs: &members})
	}
	return nil
}

// rewriteTemplate moves a template into a Run workflow step: step references
// get prefix, and {{ input.brief }} becomes brief, the brief the step gives.
func rewriteTemplate(template, prefix, brief string) string {
	if template == "" {
		return ""
	}
	return placeholder.ReplaceAllStringFunc(template, func(match string) string {
		key := strings.TrimSpace(match[2 : len(match)-2])
		if key == "input.brief" {
			return brief
		}
		if id, ok := strings.CutPrefix(key, "steps."); ok {
			if id, ok := strings.CutSuffix(id, ".output"); ok {
				return "{{ steps." + prefix + id + ".output }}"
			}
		}
		return match
	})
}

// validStepID accepts identifiers, and "<group>/<identifier>" for the steps
// a Run workflow step runs.
func validStepID(step entity.Step, expanded bool) bool {
	if !expanded || step.Group == "" {
		return identifier.MatchString(step.ID)
	}
	name, ok := strings.CutPrefix(step.ID, step.Group+"/")
	return ok && identifier.MatchString(name)
}

// validateUses checks a Run workflow step. In an expanded definition it is
// the step that combines the results.
func validateUses(step entity.Step, expanded bool) error {
	if !identifier.MatchString(step.Uses) {
		return fmt.Errorf("step %q: uses must be a workflow ID, got %q", step.ID, step.Uses)
	}
	if step.Provider != "" || step.Prompt != "" || step.ResponseStructure != "" || step.Action != "" || step.Repo != "" ||
		step.Number != 0 || step.Title != "" || step.Body != "" || len(step.Labels) != 0 || step.Head != "" || step.Base != "" || step.Draft || step.Reason != "" ||
		step.Project != "" || step.Issue != "" || step.IssueType != "" {
		return fmt.Errorf("step %q runs workflow %q; remove its provider, prompt and other step fields", step.ID, step.Uses)
	}
	for key := range step.With {
		if key != "brief" || expanded {
			return fmt.Errorf("step %q: with only takes brief, got %q", step.ID, key)
		}
	}
	return nil
}

// combinedOutput is the result of Run workflow step i: the outputs of the
// steps it ran, in the Markdown of a run's download.
func combinedOutput(def entity.Definition, i int, outputs map[string]string) (string, int) {
	step := def.Steps[i]
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n", step.Uses)
	count := 0
	for _, member := range def.Steps {
		if member.Group != step.ID {
			continue
		}
		count++
		fmt.Fprintf(&b, "\n## %s\n\n%s\n", strings.TrimPrefix(member.ID, step.ID+"/"), strings.TrimSpace(outputs[member.ID]))
	}
	return b.String(), count
}
