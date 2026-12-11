package services

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"ai-workflow-runner/internal/domain/entity"
	"ai-workflow-runner/internal/domain/ports"
)

// readNotes is an agent that reads notes.txt from the folder it was given.
func readNotes(dirs *sync.Map, name string, fail *atomic.Bool) ports.Provider {
	return streamFunc(func(ctx context.Context, _ string, _ func(string)) (string, error) {
		dir := ports.WorkDir(ctx)
		dirs.Store(name, dir)
		if fail != nil && fail.Swap(false) {
			return "", errors.New("temporary failure")
		}
		data, err := os.ReadFile(filepath.Join(dir, "notes.txt"))
		if err != nil {
			return "", err
		}
		return name + " read " + string(data), nil
	})
}

func TestWorkspaceIsSharedByParallelAgentsAndKeptForRetry(t *testing.T) {
	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, "notes.txt"), []byte("known file"), 0600); err != nil {
		t.Fatal(err)
	}
	var dirs sync.Map
	var failB atomic.Bool
	failB.Store(true)
	service := newTestRunService(t, map[string]ports.Provider{
		"a": readNotes(&dirs, "a", nil),
		"b": readNotes(&dirs, "b", &failB),
		"c": streamFunc(func(context.Context, string, func(string)) (string, error) { return "combined", nil }),
	})
	// A path with a trailing slash and a dot segment is stored cleaned.
	id, err := service.Start(parallelDefinition(), "question", workspace+"/./")
	if err != nil {
		t.Fatal(err)
	}
	failed := waitRun(t, service, id, func(run entity.Run) bool { return run.State != entity.Running })
	if failed.State != entity.Failed || failed.Workspace != workspace {
		t.Fatalf("run %s in %q, want failed in %q", failed.State, failed.Workspace, workspace)
	}
	if out := attemptsOf(failed, 0)[0].Output; out != "a read known file" {
		t.Fatalf("agent A output = %q", out)
	}
	if !strings.Contains(attemptsOf(failed, 0)[0].Logs[1].Message, "Working directory: "+workspace) {
		t.Fatalf("attempt logs do not name the workspace: %+v", attemptsOf(failed, 0)[0].Logs)
	}

	// Retry runs in the same folder, which the run left in place.
	dirs.Delete("b")
	if err := service.Retry(id); err != nil {
		t.Fatal(err)
	}
	done := waitRun(t, service, id, func(run entity.Run) bool { return run.State != entity.Running })
	if done.State != entity.Succeeded {
		t.Fatalf("retry %s: %+v", done.State, done.Attempts)
	}
	for _, name := range []string{"a", "b"} {
		if dir, _ := dirs.Load(name); dir != workspace {
			t.Fatalf("agent %s ran in %v, want %s", name, dir, workspace)
		}
	}
	if b := attemptsOf(done, 1); b[len(b)-1].Output != "b read known file" {
		t.Fatalf("agent B output on retry = %q", b[len(b)-1].Output)
	}
	if _, err := os.Stat(filepath.Join(workspace, "notes.txt")); err != nil {
		t.Fatalf("workspace was not kept: %v", err)
	}
}

func TestWorkspaceMissingFolder(t *testing.T) {
	var dirs sync.Map
	var fail atomic.Bool
	fail.Store(true)
	service := newTestRunService(t, map[string]ports.Provider{"a": readNotes(&dirs, "a", &fail)})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "only", Provider: "a", Prompt: "go"}}}

	for _, bad := range []string{"relative/path", filepath.Join(t.TempDir(), "missing")} {
		if _, err := service.Start(def, "brief", bad); !errors.Is(err, entity.ErrInvalid) {
			t.Fatalf("start in %q returned %v", bad, err)
		}
	}
	file := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Start(def, "brief", file); err == nil || !strings.Contains(err.Error(), "not a folder") {
		t.Fatalf("start in a file returned %v", err)
	}

	// The folder disappears after a failed attempt: Retry names it and refuses.
	workspace := t.TempDir()
	id, err := service.Start(def, "brief", workspace)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Failed })
	if err := os.Remove(workspace); err != nil {
		t.Fatal(err)
	}
	err = service.Retry(id)
	if !errors.Is(err, entity.ErrState) || !strings.Contains(err.Error(), workspace) || !strings.Contains(err.Error(), "Restore the folder") {
		t.Fatalf("retry with a missing workspace returned %v", err)
	}
	if run, _ := service.Get(id); run.State != entity.Failed || run.Workspace != workspace {
		t.Fatalf("run changed after the refused retry: %s %q", run.State, run.Workspace)
	}
}

func TestWorkspaceRemovedDuringRunFailsTheStep(t *testing.T) {
	workspace := t.TempDir()
	var calls atomic.Int32
	service := newTestRunService(t, map[string]ports.Provider{
		"remover": streamFunc(func(ctx context.Context, _ string, _ func(string)) (string, error) {
			calls.Add(1)
			return "done", os.RemoveAll(ports.WorkDir(ctx))
		}),
	})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "first", Provider: "remover", Prompt: "go"},
		{ID: "second", Provider: "remover", Prompt: "go"},
	}}
	id, err := service.Start(def, "brief", workspace)
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, func(run entity.Run) bool { return run.State != entity.Running })
	second := attemptsOf(run, 1)
	if run.State != entity.Failed || len(second) != 1 || !strings.Contains(second[0].Error, "does not exist") || calls.Load() != 1 {
		t.Fatalf("second step should fail before calling the agent: %s %+v (calls %d)", run.State, second, calls.Load())
	}
}

func TestResolveWorkspaceExpandsHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	if got, err := ResolveWorkspace("~"); err != nil || got != filepath.Clean(home) {
		t.Fatalf("~ resolved to %q, %v", got, err)
	}
	if got, err := ResolveWorkspace("  "); err != nil || got != "" {
		t.Fatalf("blank resolved to %q, %v", got, err)
	}
}
