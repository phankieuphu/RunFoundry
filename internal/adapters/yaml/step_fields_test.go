package yaml

import (
	"strings"
	"testing"
)

func TestCheckProfileAndAccountRoundTrip(t *testing.T) {
	source := `version: 1
id: w
steps:
  - id: retry
    provider: claude
    prompt: fix it
    check: make test
    profile: work
    github_account: my-bot
`
	definition, err := Decode([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	step := definition.Steps[0]
	if step.Check != "make test" || step.Profile != "work" || step.GitHubAccount != "my-bot" {
		t.Fatalf("decoded %+v", step)
	}
	data, err := Encode(definition)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"check: make test", "profile: work", "github_account: my-bot"} {
		if !strings.Contains(string(data), line) {
			t.Fatalf("encoded YAML lacks %q:\n%s", line, data)
		}
	}
}

func TestOnWarningAndSupervisorRoundTrip(t *testing.T) {
	source := `version: 1
id: w
on_warning: pass
supervisor: {}
steps:
  - id: merge
    provider: claude
    prompt: merge it
    on_warning: fail
`
	definition, err := Decode([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	if definition.OnWarning != "pass" || definition.Supervisor == nil || definition.Steps[0].OnWarning != "fail" {
		t.Fatalf("decoded %+v", definition)
	}
	data, err := Encode(definition)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Decode(data)
	if err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	if again.OnWarning != "pass" || again.Supervisor == nil || again.Steps[0].OnWarning != "fail" {
		t.Fatalf("round trip lost fields:\n%s", data)
	}
}

func TestOptionalStepRoundTrip(t *testing.T) {
	source := `version: 1
id: w
steps:
  - id: lint
    provider: claude
    prompt: lint it
    optional: true
  - id: build
    provider: claude
    prompt: build it
`
	definition, err := Decode([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	if !definition.Steps[0].Optional || definition.Steps[1].Optional {
		t.Fatalf("decoded %+v", definition.Steps)
	}
	data, err := Encode(definition)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(data), "optional: true") != 1 {
		t.Fatalf("encoded YAML:\n%s", data)
	}
}
