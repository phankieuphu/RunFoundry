package yaml

import (
	"strings"
	"testing"

	"ai-workflow-runner/internal/domain/entity"
)

func TestGitHubStepRoundTrip(t *testing.T) {
	source := `version: 1
id: review
steps:
  - id: pr
    provider: github
    action: read_pull_request
    repo: me/app
  - id: file
    provider: github
    action: create_issue
    title: 'Bugs: {{ input.brief }}'
    labels: [bug, ai]
    needs: [pr]
  - id: review
    provider: claude
    prompt: 'Review: {{ steps.pr.output }}'
`
	def, err := Decode([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	step := def.Steps[0]
	if step.Action != entity.ActionReadPullRequest || step.Repo != "me/app" || step.Number != 0 || !step.IsGitHub() {
		t.Fatalf("decoded step = %+v", step)
	}
	data, err := Encode(def)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "action: read_pull_request") || !strings.Contains(text, "labels: [bug, ai]") || !strings.Contains(text, "repo: me/app") || strings.Contains(text, "number:") {
		t.Fatalf("encoded YAML:\n%s", text)
	}
	again, err := Decode(data)
	if err != nil || again.Steps[0].Action != step.Action || len(again.Steps[1].Labels) != 2 || again.Steps[0].Repo != step.Repo {
		t.Fatalf("round trip = %+v, %v", again.Steps[0], err)
	}
}
