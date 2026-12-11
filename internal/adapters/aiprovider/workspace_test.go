package aiprovider

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ai-workflow-runner/internal/domain/ports"
)

// fakeClaude answers with its working directory, its arguments and the
// contents of notes.txt in that directory, separated by "|".
const fakeClaude = `#!/bin/sh
cat >/dev/null
printf '{"type":"result","subtype":"success","is_error":false,"result":"%s"}\n' "$(pwd -P)|$*|$(cat notes.txt 2>/dev/null)"
`

func installFakeClaude(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(fakeClaude), 0700); err != nil {
		t.Fatal(err)
	}
	// The fake needs sh, cat and pwd as well as itself.
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/bin:/usr/bin")
}

func realPath(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func TestCLIRunsInWorkspaceAndKeepsIt(t *testing.T) {
	installFakeClaude(t)
	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, "notes.txt"), []byte("known file"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(ports.WithWorkDir(context.Background(), workspace), 5*time.Second)
	defer cancel()
	output, err := NewClaude().Generate(ctx, "read notes.txt")
	if err != nil {
		t.Fatal(err)
	}
	dir, args, content := splitFake(t, output)
	if dir != realPath(t, workspace) {
		t.Fatalf("ran in %s, want the workspace %s", dir, workspace)
	}
	if content != "known file" {
		t.Fatalf("could not read the workspace file, got %q", content)
	}
	if !strings.Contains(args, "--tools Read,Glob,Grep") || !strings.Contains(args, "--allowedTools Read,Glob,Grep") {
		t.Fatalf("read-only tools were not enabled: %q", args)
	}
	if _, err := os.Stat(filepath.Join(workspace, "notes.txt")); err != nil {
		t.Fatalf("workspace was changed after the step: %v", err)
	}
}

func TestCLIWithoutWorkspaceUsesTemporaryFolder(t *testing.T) {
	installFakeClaude(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	output, err := NewClaude().Generate(ctx, "hello")
	if err != nil {
		t.Fatal(err)
	}
	dir, args, _ := splitFake(t, output)
	if !strings.Contains(filepath.Base(dir), "ai-workflow-step-") {
		t.Fatalf("ran in %s, want a temporary step folder", dir)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("temporary folder %s was not removed: %v", dir, err)
	}
	if strings.Contains(args, "Read") {
		t.Fatalf("tools enabled without a workspace: %q", args)
	}
}

func splitFake(t *testing.T, output string) (dir, args, content string) {
	t.Helper()
	parts := strings.SplitN(output, "|", 3)
	if len(parts) != 3 {
		t.Fatalf("unexpected fake output %q", output)
	}
	return parts[0], parts[1], parts[2]
}
