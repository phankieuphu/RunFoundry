package services

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"runfoundry/internal/domain/entity"
)

// The constrained executor for fix_and_retry. A correction is never a new
// kind of operation: it reruns one agent step with an instruction (the
// same mechanism as the AI supervisor's retry), inside the provider's own
// sandbox, which enforces permissions independently of the model. Before
// anything runs, PlanCorrection checks:
//
//   - the failure is one a correction may address (never merge conflicts,
//     missing approvals or permissions, or branch protection);
//   - the capability the correction needs (auto_fix for code, metadata_fix
//     for pull request or issue text) is requested by the policy and
//     granted by the deployment;
//   - the step it changes is an agent step, and for a metadata correction
//     the agent step whose output the failed GitHub step used;
//   - the instruction contains nothing that bypasses protections, and it
//     carries fixed constraints that forbid merging and weakening checks.
//
// Corrections use the step's automatic retry budget, and the decision
// stays pending until the corrected step succeeds (verified) or fails
// again (failed).

// correctionPreamble is prepended to every correction instruction.
const correctionPreamble = "Correction requested by RunFoundry's supervisor. Constraints you must follow: " +
	"do not merge anything, do not push to or force-push protected branches, do not use --no-verify, " +
	"and do not disable, skip or weaken any check, test, review, lint rule or protection.\n\n"

var stepOutputReference = regexp.MustCompile(`steps\.([A-Za-z0-9_-]+)\.output`)

// CorrectionCapability is the capability a correction of a step needs.
func CorrectionCapability(step entity.Step) string {
	if step.IsGitHub() {
		return entity.CapabilityMetadataFix
	}
	return entity.CapabilityAutoFix
}

// PlanCorrection authorizes a correction of the failed step and returns
// what to run, or an error wrapping entity.ErrActionForbidden that says
// why it may not run. fix is the diagnosis's instruction, if any.
func PlanCorrection(run entity.Run, stepID, category, evidence, fix string, granted []string) (entity.PendingCorrection, error) {
	forbid := func(format string, args ...any) (entity.PendingCorrection, error) {
		return entity.PendingCorrection{}, fmt.Errorf("%w: "+format, append([]any{entity.ErrActionForbidden}, args...)...)
	}
	if slices.Contains(protectedCategories, category) {
		return forbid("%s cannot be corrected automatically; automatic conflict resolution, approvals, permissions and branch protection need a person", category)
	}
	index := slices.IndexFunc(run.Definition.Steps, func(s entity.Step) bool { return s.ID == stepID })
	if index < 0 {
		return forbid("the run has no step %q", stepID)
	}
	step := run.Definition.Steps[index]
	capability := CorrectionCapability(step)
	if !slices.Contains(granted, capability) {
		return forbid("the %s capability is not granted for this run", capability)
	}
	correction := entity.PendingCorrection{TargetStepID: stepID, Capability: capability}
	switch {
	case step.IsGitHub():
		if category != CategoryInvalidPRMetadata || (step.Action != entity.ActionCreatePullRequest && step.Action != entity.ActionCreateIssue) {
			return forbid("only rejected pull request or issue text of a GitHub step can be corrected")
		}
		producer, ok := metadataProducer(run.Definition, index)
		if !ok {
			return forbid("no agent step produced the text step %s used, so there is nothing to correct", stepID)
		}
		correction.TargetStepID = producer
	case step.IsJira() || step.IsSignal() || step.Uses != "":
		return forbid("only agent steps can be corrected")
	default:
		if category == CategoryUnknown && fix == "" {
			return forbid("an unclassified failure is only corrected with a diagnosed fix")
		}
	}
	instruction := strings.TrimSpace(fix)
	if instruction == "" {
		instruction = correctionTemplate(category, step, evidence)
	}
	if instruction == "" {
		return forbid("there is no correction for %s", category)
	}
	if forbidden.MatchString(instruction) {
		return forbid("the correction would bypass protections")
	}
	instruction = correctionPreamble + instruction
	if len(instruction) > maxInstructionBytes {
		return forbid("the correction instruction is longer than 4 KiB")
	}
	correction.Instruction = instruction
	return correction, nil
}

// metadataProducer is the agent step whose output the GitHub step at index
// uses in its title, body or branches, and which it needs.
func metadataProducer(def entity.Definition, index int) (string, bool) {
	step := def.Steps[index]
	needs := def.Prerequisites(index)
	for _, template := range []string{step.Title, step.Body, step.Head, step.Base} {
		for _, match := range stepOutputReference.FindAllStringSubmatch(template, -1) {
			id := match[1]
			if !slices.Contains(needs, id) {
				continue
			}
			for _, candidate := range def.Steps {
				if candidate.ID == id && candidate.Uses == "" && !candidate.IsGitHub() && !candidate.IsJira() && !candidate.IsSignal() {
					return id, true
				}
			}
		}
	}
	return "", false
}

func correctionTemplate(category string, step entity.Step, evidence string) string {
	evidence = SanitizeEvidence(evidence)
	switch category {
	case CategoryCIFailed:
		return "The required checks failed:\n" + evidence +
			"\n\nFix the cause in the code so the checks pass, then report what you changed."
	case CategoryInvalidPRMetadata:
		return fmt.Sprintf("GitHub rejected the %s text that step %s built from your output:\n%s\n\n"+
			"Produce your answer again so that it yields a valid, non-empty title and body. Change only that text; do not modify files.",
			strings.ReplaceAll(strings.TrimPrefix(step.Action, "create_"), "_", " "), step.ID, evidence)
	}
	return ""
}
