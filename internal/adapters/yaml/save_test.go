package yaml

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"ai-workflow-runner/internal/domain/entity"
)

const bundledYAML = `version: 1
id: bundled
steps:
  - id: one
    provider: codex
    prompt: hi
`

func newTestRepository(t *testing.T) (*Repository, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "edits") // does not exist yet
	base := fstest.MapFS{"bundled.yaml": {Data: []byte(bundledYAML)}}
	return NewRepository(base, dir), dir
}

func definition(id, prompt string) entity.Definition {
	return entity.Definition{Version: 1, ID: id, Steps: []entity.Step{{ID: "one", Provider: "codex", Prompt: prompt}}}
}

func TestRepositoryLoadWithoutEditsDirectory(t *testing.T) {
	repo, _ := newTestRepository(t)
	definitions, err := repo.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := definitions["bundled"]; !ok || len(definitions) != 1 {
		t.Fatalf("unexpected definitions: %+v", definitions)
	}
}

func TestRepositorySaveOverridesBundled(t *testing.T) {
	repo, _ := newTestRepository(t)
	if err := repo.Save(definition("bundled", "edited")); err != nil {
		t.Fatal(err)
	}
	definitions, err := repo.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := definitions["bundled"].Steps[0].Prompt; got != "edited" {
		t.Fatalf("edit did not override bundled workflow: %q", got)
	}
}

func TestRepositoryDelete(t *testing.T) {
	repo, dir := newTestRepository(t)
	if err := repo.Delete("bundled"); !errors.Is(err, entity.ErrWorkflowReadOnly) {
		t.Fatalf("bundled delete: %v", err)
	}
	if err := repo.Delete("missing"); !errors.Is(err, entity.ErrWorkflowNotFound) {
		t.Fatalf("missing delete: %v", err)
	}

	// The file name does not have to match the workflow ID.
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := Encode(definition("mine", "hi"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "other-name.yml"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := repo.Delete("mine"); err != nil {
		t.Fatal(err)
	}
	definitions, err := repo.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := definitions["mine"]; ok {
		t.Fatal("deleted workflow still loads")
	}
}

func TestRepositorySaveReplacesFileWithOtherName(t *testing.T) {
	repo, dir := newTestRepository(t)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := Encode(definition("mine", "old"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "other-name.yaml"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := repo.Save(definition("mine", "new")); err != nil {
		t.Fatal(err)
	}
	// Two files with one ID would make the next Load fail as a duplicate.
	definitions, err := repo.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := definitions["mine"].Steps[0].Prompt; got != "new" {
		t.Fatalf("saved workflow not loaded: %q", got)
	}
}
