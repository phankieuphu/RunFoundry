package services

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

type memoryLibrary struct {
	skills  map[string]entity.Skill
	scripts map[string]entity.Script
}

func (m memoryLibrary) Skills() ([]entity.Skill, error) { return nil, nil }
func (m memoryLibrary) Skill(name string) (entity.Skill, error) {
	if skill, ok := m.skills[name]; ok {
		return skill, nil
	}
	return entity.Skill{}, fmt.Errorf("%w: skill %q", entity.ErrLibraryNotFound, name)
}
func (m memoryLibrary) SaveSkill(entity.Skill) error      { return nil }
func (m memoryLibrary) DeleteSkill(string) error          { return nil }
func (m memoryLibrary) Scripts() ([]entity.Script, error) { return nil, nil }
func (m memoryLibrary) Script(name string) (entity.Script, error) {
	if script, ok := m.scripts[name]; ok {
		return script, nil
	}
	return entity.Script{}, fmt.Errorf("%w: script %q", entity.ErrLibraryNotFound, name)
}
func (m memoryLibrary) SaveScript(entity.Script) error { return nil }
func (m memoryLibrary) DeleteScript(string) error      { return nil }

var testLibrary = memoryLibrary{
	skills: map[string]entity.Skill{
		"go-style": {Name: "go-style", Description: "Go conventions", Content: "Wrap every error."},
	},
	scripts: map[string]entity.Script{
		"run-tests": {Name: "run-tests", Description: "Run the unit tests", Content: "go test ./...\n"},
	},
}

func TestStepsGetLibrarySkillsAndScripts(t *testing.T) {
	var mu sync.Mutex
	prompts := map[string]string{}
	tools := map[string]ports.Tools{}
	record := func(id string) ports.Provider {
		return providerFunc(func(ctx context.Context, prompt string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			prompts[id], tools[id] = prompt, ports.ToolsOf(ctx)
			return "ok", nil
		})
	}
	toolsDir := t.TempDir()
	service, err := NewRunService(NewRunner(map[string]ports.Provider{"claude": record("claude"), "codex": record("codex")}),
		&memoryRuns{runs: make(map[string]entity.Run)}, nil, WithLibrary(testLibrary), WithToolsDir(toolsDir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "build", Provider: "claude", Prompt: "Build it", Skills: []string{"go-style"}, Scripts: []string{"run-tests"}},
		{ID: "review", Provider: "codex", Prompt: "Review it", Skills: []string{"go-style"}},
	}}
	id, err := service.Start(def, "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	if run := waitRun(t, service, id, finished); run.State != entity.Succeeded {
		t.Fatalf("state %s", run.State)
	}

	// Claude gets the skill as a plugin, and the script by path.
	claude := tools["claude"]
	skill, err := os.ReadFile(filepath.Join(claude.PluginDir, "skills", "go-style", "SKILL.md"))
	if err != nil || !strings.Contains(string(skill), "Wrap every error.") {
		t.Fatalf("plugin skill %q, %v", skill, err)
	}
	if _, err := os.Stat(filepath.Join(claude.PluginDir, ".claude-plugin", "plugin.json")); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(claude.ScriptsDir, "run-tests")
	info, err := os.Stat(script)
	if err != nil || info.Mode()&0o100 == 0 || !strings.HasPrefix(claude.ScriptsDir, toolsDir) {
		t.Fatalf("script %s: %v %v", script, info, err)
	}
	if data, _ := os.ReadFile(script); !strings.HasPrefix(string(data), "#!/bin/sh\n") {
		t.Fatalf("script = %q", data)
	}
	if p := prompts["claude"]; !strings.Contains(p, "/runfoundry:go-style") || !strings.Contains(p, script) || strings.Contains(p, "Wrap every error.") {
		t.Fatalf("claude prompt %q", p)
	}
	// Codex gets the skill's text in its prompt.
	if p := prompts["codex"]; !strings.Contains(p, "### Skill: go-style") || !strings.Contains(p, "Wrap every error.") {
		t.Fatalf("codex prompt %q", p)
	}
	if tools["codex"].PluginDir != "" {
		t.Fatalf("codex tools %+v", tools["codex"])
	}
}

func TestUnknownSkillOrScriptIsRefused(t *testing.T) {
	service, err := NewRunService(NewRunner(map[string]ports.Provider{"claude": &flaky{}}),
		&memoryRuns{runs: make(map[string]entity.Run)}, nil, WithLibrary(testLibrary))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	for _, step := range []entity.Step{
		{ID: "a", Provider: "claude", Prompt: "x", Skills: []string{"missing"}},
		{ID: "a", Provider: "claude", Prompt: "x", Scripts: []string{"missing"}},
		{ID: "a", Provider: "github", Action: entity.ActionCreateIssue, Title: "t", Skills: []string{"go-style"}},
	} {
		def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{step}}
		if _, err := service.Start(def, "brief", ""); err == nil {
			t.Errorf("%+v started", step)
		} else if step.Provider == "claude" && !errors.Is(err, entity.ErrLibraryNotFound) {
			t.Errorf("%+v: %v", step, err)
		}
	}
}
