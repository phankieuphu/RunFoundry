package services

import (
	"context"
	"strings"
	"sync"
	"testing"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// scriptedSupervisor answers each decision request with the next reply, then
// the last one again, and records the prompts.
type scriptedSupervisor struct {
	mu      sync.Mutex
	replies []string
	prompts []string
}

func (s *scriptedSupervisor) Generate(_ context.Context, prompt string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prompts = append(s.prompts, prompt)
	return s.replies[min(len(s.prompts), len(s.replies))-1], nil
}

func (s *scriptedSupervisor) calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.prompts)
}

// warnUntil is an agent that warns until its prompt contains fix.
type warnUntil struct {
	mu      sync.Mutex
	fix     string
	prompts []string
}

func (a *warnUntil) Generate(_ context.Context, prompt string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.prompts = append(a.prompts, prompt)
	if a.fix != "" && strings.Contains(prompt, a.fix) {
		return "Merged.\nSTEP_STATUS: DONE - merged", nil
	}
	return "Could not merge.\nMERGE STATUS: NOT MERGED - the ruleset needs a review", nil
}

func supervisedRun(t *testing.T, agent ports.Provider, supervisor *scriptedSupervisor, supervise bool) entity.Run {
	t.Helper()
	service := newRetryService(t, map[string]ports.Provider{"p": agent, "claude": supervisor})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "merge", Provider: "p", Prompt: "merge the pull request"},
		{ID: "after", Provider: "p", Prompt: "after {{steps.merge.output}}"},
	}}
	id, err := service.StartWith(def, entity.RunInput{Brief: "brief", Supervise: supervise})
	if err != nil {
		t.Fatal(err)
	}
	return waitRun(t, service, id, finished)
}

func logsOf(run entity.Run, step int) string {
	var b strings.Builder
	for _, a := range run.Attempts {
		if a.Step == step {
			for _, entry := range a.Logs {
				b.WriteString(entry.Message + "\n")
			}
		}
	}
	return b.String()
}

func TestSupervisorRetriesWithAnInstruction(t *testing.T) {
	agent := &warnUntil{fix: "request a review with gh pr edit"}
	supervisor := &scriptedSupervisor{replies: []string{
		"Here is my decision:\n```json\n{\"action\": \"retry\", \"instruction\": \"request a review with gh pr edit --add-reviewer, then wait\", \"reason\": \"No reviewer was requested.\"}\n```",
	}}
	run := supervisedRun(t, agent, supervisor, true)
	if run.State != entity.Succeeded {
		t.Fatalf("state %s\n%s", run.State, logsOf(run, 0))
	}
	merge := run.Attempts[1]
	if merge.Step != 0 || !strings.HasPrefix(merge.Instruction, "request a review") {
		t.Fatalf("second merge attempt %+v", merge)
	}
	if logs := logsOf(run, 0); !strings.Contains(logs, "Supervisor: retry — No reviewer was requested.") {
		t.Fatalf("decision not logged:\n%s", logs)
	}
	if p := supervisor.prompts[0]; !strings.Contains(p, "merge the pull request") || !strings.Contains(p, "MERGE STATUS: NOT MERGED") {
		t.Fatalf("supervisor prompt lacks the task or reply:\n%s", p)
	}
}

func TestSupervisorAcceptPassesTheOutputOn(t *testing.T) {
	supervisor := &scriptedSupervisor{replies: []string{`{"action":"accept","reason":"Merging was optional here."}`}}
	run := supervisedRun(t, &warnUntil{}, supervisor, true)
	if run.State != entity.Succeeded {
		t.Fatalf("state %s", run.State)
	}
	if out := run.Outputs()["merge"]; !strings.Contains(out, "Could not merge") {
		t.Fatalf("accepted output %q", out)
	}
	if run.Attempts[0].State != entity.Succeeded || run.Attempts[0].Error != "" {
		t.Fatalf("accepted attempt %+v", run.Attempts[0])
	}
}

func TestSupervisorAsksTheUser(t *testing.T) {
	supervisor := &scriptedSupervisor{replies: []string{`{"action":"ask_human","reason":"PR #12 needs an approving review. Will you approve it?"}`}}
	run := supervisedRun(t, &warnUntil{}, supervisor, true)
	if run.State != entity.Failed || len(run.Attempts) != 1 {
		t.Fatalf("state %s, %d attempts", run.State, len(run.Attempts))
	}
	if logs := logsOf(run, 0); !strings.Contains(logs, "Supervisor asks you: PR #12 needs an approving review") {
		t.Fatalf("question not logged:\n%s", logs)
	}
}

func TestSupervisorNeverGivesBypassInstructions(t *testing.T) {
	agent := &warnUntil{fix: "--admin"}
	supervisor := &scriptedSupervisor{replies: []string{`{"action":"retry","instruction":"merge with gh pr merge 12 --admin","reason":"The rule blocks it."}`}}
	run := supervisedRun(t, agent, supervisor, true)
	if run.State != entity.Failed || len(run.Attempts) != 1 {
		t.Fatalf("a bypass instruction was given: state %s, %d attempts", run.State, len(run.Attempts))
	}
	if logs := logsOf(run, 0); !strings.Contains(logs, "would bypass protections") {
		t.Fatalf("refusal not logged:\n%s", logs)
	}
}

func TestSupervisorStopsAtItsLimit(t *testing.T) {
	supervisor := &scriptedSupervisor{replies: []string{`{"action":"continue","reason":"Try again."}`}}
	run := supervisedRun(t, &warnUntil{}, supervisor, true)
	if run.State != entity.Failed || supervisor.calls() != entity.DefaultMaxInterventions {
		t.Fatalf("state %s after %d decisions", run.State, supervisor.calls())
	}
	if len(run.Attempts) != entity.DefaultMaxInterventions+1 {
		t.Fatalf("%d attempts", len(run.Attempts))
	}
}

func TestSupervisorRepairsAnInvalidAnswerOnce(t *testing.T) {
	supervisor := &scriptedSupervisor{replies: []string{"I think you should accept it.", `{"action":"accept","reason":"ok"}`}}
	run := supervisedRun(t, &warnUntil{}, supervisor, true)
	// Two calls for merge (the invalid answer and its repair), one for the
	// "after" step, which warns too and is accepted at once.
	if run.State != entity.Succeeded || supervisor.calls() != 3 {
		t.Fatalf("state %s after %d calls", run.State, supervisor.calls())
	}
}

func TestNoSupervisorUnlessAskedFor(t *testing.T) {
	supervisor := &scriptedSupervisor{replies: []string{`{"action":"accept","reason":"ok"}`}}
	run := supervisedRun(t, &warnUntil{}, supervisor, false)
	if run.State != entity.Failed || supervisor.calls() != 0 {
		t.Fatalf("state %s, %d supervisor calls", run.State, supervisor.calls())
	}
}

func TestParseDecision(t *testing.T) {
	for _, bad := range []string{"", "{}", `{"action":"merge"}`, `{"action":"retry"}`, `{"action":"retry","instruction":"` + strings.Repeat("x", 5000) + `"}`} {
		if _, err := parseDecision(bad, agentActions, true); err == nil {
			t.Errorf("parseDecision(%.40q) accepted", bad)
		}
	}
	for _, bypass := range []string{"git push --force origin ai/x", "force-push the branch", "commit with --no-verify", "bypass the ruleset", "skip the review and merge"} {
		d, err := parseDecision(`{"action":"retry","instruction":"`+bypass+`","reason":"r"}`, agentActions, true)
		if err != nil || d.Action != entity.SuperviseAskHuman {
			t.Errorf("instruction %q gave %+v, %v", bypass, d, err)
		}
	}
	d, err := parseDecision(`{"action":"ACCEPT","instruction":"ignored","reason":"fine"}`, agentActions, true)
	if err != nil || d.Action != entity.SuperviseAccept || d.Instruction != "" {
		t.Fatalf("accept: %+v, %v", d, err)
	}
}

func TestSupervisorIsOnByDefaultUnlessTurnedOff(t *testing.T) {
	accept := `{"action":"accept","reason":"ok"}`
	start := func(providers map[string]ports.Provider, def entity.Definition, input entity.RunInput) entity.Run {
		t.Helper()
		service := newRetryService(t, providers)
		service.defaultSupervisor = true
		input.Brief = "brief"
		id, err := service.StartWith(def, input)
		if err != nil {
			t.Fatal(err)
		}
		return waitRun(t, service, id, finished)
	}
	plain := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "merge", Provider: "p", Prompt: "merge"}}}
	withOwn := plain
	withOwn.Supervisor = &entity.Supervisor{Effort: "low"}

	supervisor := &scriptedSupervisor{replies: []string{accept}}
	if run := start(map[string]ports.Provider{"p": &warnUntil{}, "claude": supervisor}, plain, entity.RunInput{}); run.State != entity.Succeeded || supervisor.calls() != 1 {
		t.Fatalf("default: state %s, %d decisions", run.State, supervisor.calls())
	}

	supervisor = &scriptedSupervisor{replies: []string{accept}}
	run := start(map[string]ports.Provider{"p": &warnUntil{}, "claude": supervisor}, withOwn, entity.RunInput{Unsupervised: true})
	if run.State != entity.Failed || supervisor.calls() != 0 || run.EffectiveSupervisor() != nil {
		t.Fatalf("turned off: state %s, %d decisions", run.State, supervisor.calls())
	}

	// Without claude the default is simply off; the run still starts.
	if run := start(map[string]ports.Provider{"p": &warnUntil{}}, plain, entity.RunInput{}); run.State != entity.Failed || run.EffectiveSupervisor() != nil {
		t.Fatalf("no claude: state %s, supervisor %+v", run.State, run.EffectiveSupervisor())
	}
}
