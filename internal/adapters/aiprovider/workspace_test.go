package aiprovider

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"runfoundry/internal/domain/ports"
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

func TestFullAccessRemovesSandboxAndToolLimits(t *testing.T) {
	installFakeClaude(t)
	workspace := t.TempDir()
	ctx, cancel := context.WithTimeout(ports.WithWorkDir(context.Background(), workspace), 5*time.Second)
	defer cancel()
	output, err := NewClaude().FullAccess().Generate(ctx, "edit files")
	if err != nil {
		t.Fatal(err)
	}
	dir, args, _ := splitFake(t, output)
	if dir != realPath(t, workspace) {
		t.Fatalf("ran in %s, want the workspace %s", dir, workspace)
	}
	if !strings.Contains(args, "--dangerously-skip-permissions") || strings.Contains(args, "--tools") {
		t.Fatalf("full access args = %q", args)
	}

	codex := strings.Join(NewCodex().FullAccess().args, " ")
	if strings.Contains(codex, "read-only") || !strings.Contains(codex, "--dangerously-bypass-approvals-and-sandbox") || !strings.HasSuffix(codex, " -") {
		t.Fatalf("codex full access args = %q", codex)
	}
	agy := strings.Join(NewAntigravity().FullAccess().args, " ")
	if strings.Contains(agy, "--sandbox") || !strings.Contains(agy, "--dangerously-skip-permissions") {
		t.Fatalf("agy full access args = %q", agy)
	}
	if got := strings.Join(NewCodex().args, " "); !strings.Contains(got, "--sandbox read-only") {
		t.Fatalf("default codex lost its sandbox: %q", got)
	}
}

func TestWithModelAddsFlagsPerCLI(t *testing.T) {
	model := ports.Model{Name: "m1", Effort: "low"}
	codex := strings.Join(NewCodex().withModel(NewCodex().args, model), " ")
	if !strings.HasSuffix(codex, `--model m1 -c model_reasoning_effort="low" -`) {
		t.Fatalf("codex args = %q", codex)
	}
	claude := strings.Join(NewClaude().withModel(NewClaude().args, model), " ")
	if !strings.HasSuffix(claude, "--model m1 --effort low") {
		t.Fatalf("claude args = %q", claude)
	}
	agy := strings.Join(NewAntigravity().withModel(NewAntigravity().args, model), " ")
	if !strings.HasSuffix(agy, "--model m1 --effort low") || strings.Contains(agy, "--mode ") {
		t.Fatalf("agy args = %q", agy)
	}
	if got := NewCodex().withModel(NewCodex().args, ports.Model{}); strings.Join(got, " ") != strings.Join(NewCodex().args, " ") {
		t.Fatalf("no model changed the args: %q", got)
	}
}

// fakeClaudeSession reports a session ID, then answers with its arguments.
const fakeClaudeSession = `#!/bin/sh
cat >/dev/null
printf '{"type":"system","subtype":"init","session_id":"sess-42"}\n'
printf '{"type":"result","subtype":"success","is_error":false,"session_id":"sess-42","result":"%s"}\n' "$*"
`

func TestClaudeKeepsReportsAndResumesSessions(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(fakeClaudeSession), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/bin:/usr/bin")
	var sessions []string
	ctx := ports.WithSessionRecorder(context.Background(), func(id string) { sessions = append(sessions, id) })
	ctx = ports.WithResumeSession(ctx, "sess-41")
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	args, err := NewClaude().Generate(ctx, "continue")
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0] != "sess-42" {
		t.Fatalf("sessions reported = %v", sessions)
	}
	if !strings.Contains(args, "--resume sess-41") || strings.Contains(args, "no-session-persistence") {
		t.Fatalf("args = %q", args)
	}
}

func TestFullAccessKeepsItsFolderWithoutWorkspace(t *testing.T) {
	installFakeClaude(t)
	t.Setenv("HOME", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	output, err := NewClaude().FullAccess().Generate(ctx, "write code")
	if err != nil {
		t.Fatal(err)
	}
	dir, _, _ := splitFake(t, output)
	if !strings.Contains(dir, filepath.Join("ai-workflow-runner", "scratch")) {
		t.Fatalf("ran in %s, want a kept scratch folder", dir)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("full-access folder was deleted: %v", err)
	}
}

func TestResumeArgsPerCLI(t *testing.T) {
	codex := NewCodex()
	args := codex.withResume(codex.withModel(codex.args, ports.Model{Effort: "low"}), "thread-1")
	want := `exec resume --json --ignore-user-config -c sandbox_mode="read-only" --skip-git-repo-check -c model_reasoning_effort="low" thread-1 -`
	if got := strings.Join(args, " "); got != want {
		t.Fatalf("codex resume args\n got %s\nwant %s", got, want)
	}
	full := NewCodex().FullAccess()
	if got := strings.Join(full.withResume(full.args, "thread-1"), " "); !strings.HasPrefix(got, "exec resume ") ||
		!strings.Contains(got, "--dangerously-bypass-approvals-and-sandbox") || !strings.HasSuffix(got, " thread-1 -") {
		t.Fatalf("codex full-access resume args = %s", got)
	}
	if got := strings.Join(NewAntigravity().withResume(NewAntigravity().args, "conv-1"), " "); !strings.HasSuffix(got, "--conversation conv-1") {
		t.Fatalf("agy resume args = %s", got)
	}
	for _, line := range []string{
		`{"type":"system","session_id":"s1"}`, `{"type":"thread.started","thread_id":"s1"}`, `{"event":"init","conversation_id":"s1"}`,
	} {
		if sessionID([]byte(line)) != "s1" {
			t.Fatalf("no session in %s", line)
		}
	}
	if strings.Contains(strings.Join(NewCodex().args, " "), "--ephemeral") {
		t.Fatal("codex still runs without keeping its session")
	}
}

func TestAntigravityFailureSaysWhatAgyReported(t *testing.T) {
	_, _, err := decodeAntigravity([]byte(`{"event":"result","result":{"status":"ERROR","response":"","error":"quota exceeded"}}`))
	if err == nil || err.Error() != "did not return a successful result (status ERROR: quota exceeded)" {
		t.Fatalf("err = %v", err)
	}
}

func TestToolsArgs(t *testing.T) {
	tools := ports.Tools{PluginDir: "/t/plugin", ScriptsDir: "/t/scripts"}
	// Read-only Claude also gets its Skill tool, or plugin skills cannot load.
	got := strings.Join(NewClaude().withTools([]string{"-p", "--tools", "Read,Glob", "--allowedTools", "Read,Glob"}, tools), " ")
	if got != "-p --tools Read,Glob,Skill --allowedTools Read,Glob,Skill --plugin-dir /t/plugin --add-dir /t/scripts" {
		t.Fatalf("claude: %s", got)
	}
	if got := strings.Join(NewClaude().withTools([]string{"--tools", ""}, ports.Tools{PluginDir: "/p"}), " "); got != "--tools Skill --plugin-dir /p" {
		t.Fatalf("isolated claude: %q", got)
	}
	if got := strings.Join(NewAntigravity().withTools([]string{"--sandbox"}, tools), " "); got != "--sandbox --add-dir /t/scripts" {
		t.Fatalf("agy: %s", got)
	}
	args := []string{"exec", "--json", "-"}
	if got := NewCodex().withTools(args, tools); strings.Join(got, " ") != "exec --json -" {
		t.Fatalf("codex: %v", got)
	}
}
