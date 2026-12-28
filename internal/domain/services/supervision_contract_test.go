package services

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"runfoundry/internal/domain/entity"
)

// supervisionContract mirrors docs/fixtures/supervision-contract.json, the
// values the web UI and the backend share. The web suite checks the same
// file, so a change on one side fails until the other side follows.
type supervisionContract struct {
	Fields              map[string]string   `json:"fields"`
	EnumValues          map[string][]string `json:"enumValues"`
	Operators           []string            `json:"operators"`
	Actions             []string            `json:"actions"`
	Capabilities        []string            `json:"capabilities"`
	FailureCategories   []string            `json:"failureCategories"`
	RetryableCategories []string            `json:"retryableCategories"`
	ExecutionStatuses   []string            `json:"executionStatuses"`
	Commands            []string            `json:"commands"`
}

func loadSupervisionContract(t *testing.T) supervisionContract {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "fixtures", "supervision-contract.json"))
	if err != nil {
		t.Fatal(err)
	}
	var contract supervisionContract
	if err := json.Unmarshal(raw, &contract); err != nil {
		t.Fatal(err)
	}
	return contract
}

func sameSet(t *testing.T, name string, got, want []string) {
	t.Helper()
	a, b := slices.Clone(got), slices.Clone(want)
	slices.Sort(a)
	slices.Sort(b)
	if !slices.Equal(a, b) {
		t.Errorf("%s: backend %v, contract %v", name, a, b)
	}
}

func TestSupervisionContractFixtureMatchesBackend(t *testing.T) {
	contract := loadSupervisionContract(t)
	typeNames := map[fieldType]string{typeString: "string", typeNumber: "number", typeBool: "boolean", typeStringList: "list"}
	fields := map[string]string{}
	for name, ft := range contextFields {
		fields[name] = typeNames[ft]
	}
	if len(fields) != len(contract.Fields) {
		t.Errorf("fields: backend %v, contract %v", fields, contract.Fields)
	}
	for name, want := range contract.Fields {
		if fields[name] != want {
			t.Errorf("field %s: backend %q, contract %q", name, fields[name], want)
		}
	}
	sameSet(t, "operators", comparisonOperators, contract.Operators)
	sameSet(t, "actions", ruleActions, contract.Actions)
	sameSet(t, "capabilities", knownCapabilities, contract.Capabilities)
	sameSet(t, "failure categories", FailureCategories, contract.FailureCategories)
	sameSet(t, "retryable categories", retryableCategories, contract.RetryableCategories)
	sameSet(t, "commands", entity.ExecutionCommands, contract.Commands)
	statuses := make([]string, 0, len(entity.ExecutionStatuses))
	for _, s := range entity.ExecutionStatuses {
		statuses = append(statuses, string(s))
	}
	sameSet(t, "execution statuses", statuses, contract.ExecutionStatuses)
	sameSet(t, "ci.status", []string{entity.CIPending, entity.CISuccess, entity.CIFailure, entity.CINone}, contract.EnumValues["ci.status"])
	sameSet(t, "pr.status", []string{entity.PullRequestOpen, entity.PullRequestClosed, entity.PullRequestMerged}, contract.EnumValues["pr.status"])
	sameSet(t, "step.status", []string{string(entity.Running), string(entity.Succeeded), string(entity.Failed),
		string(entity.Canceled), string(entity.Interrupted), string(entity.Paused)}, contract.EnumValues["step.status"])
}
