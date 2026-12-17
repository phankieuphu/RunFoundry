package services

import (
	"context"
	"strings"
	"sync"
	"testing"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

func TestReadOutcome(t *testing.T) {
	cases := []struct{ output, kind, line string }{
		// The cases of the first status detector still hold.
		{"```text\nPUBLISH_STATUS: BLOCKED. Nothing was committed\n```", "failed", "PUBLISH_STATUS: BLOCKED. Nothing was committed"},
		{"```text\nRETRY_STATUS: FAILED\n\nSUMMARY ...", "failed", "RETRY_STATUS: FAILED"},
		{"**STATUS: BLOCKED**\nno repo", "failed", "STATUS: BLOCKED"},
		{"RETRY_STATUS: NOT_NEEDED\nall good", "", ""},
		{"## Goal summary\nBuild it. Report STATUS: BLOCKED if stuck.", "", ""},
		{"Done.\n\nstatus: blocked is lowercase prose", "", ""},
		// The merge step that passed: a space in the name, a negative value, far down.
		{strings.Repeat("fixed\n", 60) + "MERGE STATUS: NOT MERGED\n- Why: the ruleset needs a review", "failed", "MERGE STATUS: NOT MERGED"},
		// The last value of a name decides.
		{"RETRY_STATUS: FAILED\nfixed it\nRETRY_STATUS: SUCCEEDED", "", ""},
		// Templates echoed from the prompt are not answers.
		{"Report:\n- `RETRY_STATUS: NOT_NEEDED | SUCCEEDED | FAILED`\nRETRY_STATUS: SUCCEEDED", "", ""},
		{"PUSH_STATUS: ERROR - remote rejected", "failed", "PUSH_STATUS: ERROR - remote rejected"},
		// The contract line decides over the others.
		{"MERGE STATUS: NOT MERGED\nSTEP_STATUS: WARNING - PR #12 needs an approving review", "warning", "STEP_STATUS: WARNING - PR #12 needs an approving review"},
		{"RETRY_STATUS: FAILED\nSTEP_STATUS: DONE - fixed on the second try", "done", "STEP_STATUS: DONE - fixed on the second try"},
		{"all good\n**STEP_STATUS: FAILED - no repository**", "failed", "STEP_STATUS: FAILED - no repository"},
		{"STEP_STATUS: DONE | WARNING | FAILED - <why>", "", ""},
	}
	for _, c := range cases {
		got := readOutcome(c.output)
		if got.kind != c.kind || got.line != c.line {
			t.Errorf("readOutcome(%q) = %+v, want %s %q", c.output, got, c.kind, c.line)
		}
	}
}

func TestWarningFailsTheStepWithoutRetriesUnlessItMayPass(t *testing.T) {
	var mu sync.Mutex
	var prompts []string
	service := newRetryService(t, map[string]ports.Provider{"p": providerFunc(func(_ context.Context, prompt string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		prompts = append(prompts, prompt)
		return "Fixed everything.\nSTEP_STATUS: WARNING - PR #12 needs an approving review", nil
	})})
	service.stepStatus = true
	retries := 3
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "merge", Provider: "p", Prompt: "merge it", Retries: &retries}}}
	id, err := service.Start(def, "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, finished)
	if run.State != entity.Failed || len(run.Attempts) != 1 || !strings.Contains(run.Attempts[0].Error, "needs an approving review") {
		t.Fatalf("state %s, attempts %+v", run.State, run.Attempts)
	}
	mu.Lock()
	if !strings.HasSuffix(prompts[0], statusContract) {
		t.Fatalf("prompt lacks the status contract: %q", prompts[0])
	}
	mu.Unlock()

	def.Steps[0].OnWarning = entity.WarningPass
	id, err = service.Start(def, "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	if run := waitRun(t, service, id, finished); run.State != entity.Succeeded {
		t.Fatalf("on_warning: pass: state %s", run.State)
	}
}

func TestOnWarningIsValidated(t *testing.T) {
	service := newRetryService(t, map[string]ports.Provider{"p": providerFunc(func(context.Context, string) (string, error) { return "", nil })})
	def := entity.Definition{Version: 1, ID: "w", OnWarning: "ignore", Steps: []entity.Step{{ID: "a", Provider: "p", Prompt: "x"}}}
	if err := service.Validate(def); err == nil {
		t.Fatal("on_warning: ignore was accepted")
	}
	def.OnWarning = ""
	def.Supervisor = &entity.Supervisor{Provider: "nope"}
	if err := service.Validate(def); err == nil || !strings.Contains(err.Error(), "supervisor uses unknown provider") {
		t.Fatalf("unknown supervisor provider: %v", err)
	}
}
