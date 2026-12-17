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
