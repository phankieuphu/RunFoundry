package handler

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// fixRuns serves one run and records which fix steps were marked saved.
type fixRuns struct {
	ports.RunService
	run    entity.Run
	marked []string
}

func (f *fixRuns) Get(string) (entity.Run, error) { return f.run, nil }

func (f *fixRuns) MarkFixesPromoted(_ string, steps []string) error {
	f.marked = append(f.marked, steps...)
	return nil
}

// fixWorkflows records the run whose fixes were saved.
type fixWorkflows struct {
	ports.WorkflowService
	saved []string
}

func (f *fixWorkflows) SaveRunFixes(run entity.Run) (entity.FixPromotion, error) {
	f.saved = append(f.saved, run.ID)
	return entity.FixPromotion{Workflow: run.Definition.ID, Promoted: []string{"fix-create-pr"},
		Skipped: []entity.FixSkip{{Step: "fix-inner", Reason: "nested"}}}, nil
}

func TestPromoteRunFixesSavesThemIntoTheWorkflow(t *testing.T) {
	runs := &fixRuns{run: entity.Run{ID: "r1", State: entity.Succeeded, Definition: entity.Definition{ID: "deliver"},
		Fixes: []entity.RunFix{{Step: "fix-create-pr", For: "create-pr"}}}}
	workflows := &fixWorkflows{}
	h := New("127.0.0.1:7340", Options{Runs: runs, Workflows: workflows})
	recorder, _ := doJSON(t, h, http.MethodPost, "/api/runs/r1/fixes/promote", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body)
	}
	var out fixPromotionJSON
	if err := json.Unmarshal(recorder.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Workflow != "deliver" || !slices.Equal(out.Promoted, []string{"fix-create-pr"}) || len(out.Skipped) != 1 {
		t.Fatalf("response %+v", out)
	}
	if !slices.Equal(workflows.saved, []string{"r1"}) || !slices.Equal(runs.marked, []string{"fix-create-pr"}) {
		t.Fatalf("saved %v, marked %v", workflows.saved, runs.marked)
	}
}

func TestPromoteRunFixesWaitsForTheRunToStop(t *testing.T) {
	runs := &fixRuns{run: entity.Run{ID: "r1", State: entity.Running, Definition: entity.Definition{ID: "deliver"}}}
	workflows := &fixWorkflows{}
	h := New("127.0.0.1:7340", Options{Runs: runs, Workflows: workflows})
	recorder, _ := doJSON(t, h, http.MethodPost, "/api/runs/r1/fixes/promote", "")
	if recorder.Code != http.StatusConflict || len(workflows.saved) != 0 {
		t.Fatalf("status %d, saved %v", recorder.Code, workflows.saved)
	}
}
