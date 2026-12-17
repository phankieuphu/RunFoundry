package aiprovider

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"runfoundry/internal/domain/ports"
)

// Provider invokes a local CLI in its non-interactive mode.
// Every CLI runs in a JSON event mode so text can be shown while it is
// generated. Each has its own event format, read by its decoder.
type Provider struct {
	binary string
	args   []string
	// isolatedArgs are added when the step runs in a temporary folder, and
	// workspaceArgs when it runs in the user's workspace folder (see
	// ports.WorkDir). Both are added after args.
	isolatedArgs  []string
	workspaceArgs []string
	decode        decoder
	// keepFolders is set with full access: an agent that may write files
	// never works in a folder that is deleted afterwards.
	keepFolders bool
}

// keptFoldersDir is where a full-access CLI without a workspace works. Its
// folders are never deleted by the app.
func keptFoldersDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "ai-workflow-runner", "scratch"), nil
}

// decoder reads one line of a CLI's JSON event stream. It returns new answer
// text to show (piece), the complete answer once known (result), or an error
// the CLI reported. Lines it does not recognise return all zero values.
type decoder func(line []byte) (piece string, result *string, err error)

// claudeReadTools are Claude's read-only file tools.
const claudeReadTools = "Read,Glob,Grep"

// NewCodex runs codex in its read-only sandbox: in a workspace it can read
// files there but not change them. "-" (read the prompt from stdin) must stay
// last, so codex takes no extra arguments.
func NewCodex() Provider {
	return Provider{binary: "codex", decode: decodeCodex, args: []string{
		"exec", "--json", "--ignore-user-config", "--sandbox", "read-only", "--skip-git-repo-check", "-",
	}}
}

func NewClaude() Provider {
	return Provider{binary: "claude", decode: decodeClaude, args: []string{
		"-p", "--output-format", "stream-json", "--verbose", "--include-partial-messages",
		// Sessions are kept (no --no-session-persistence) so a failed or
		// interrupted step can be resumed with everything it did so far.
		"--strict-mcp-config",
	},
		isolatedArgs: []string{"--tools", ""},
		// In a workspace Claude may read files, but not edit them or run commands.
		workspaceArgs: []string{"--tools", claudeReadTools, "--allowedTools", claudeReadTools},
	}
}

func NewAntigravity() Provider {
	return Provider{binary: "agy", decode: decodeAntigravity, args: []string{
		"--input-format", "stream-json", "--output-format", "stream-json", "--sandbox",
	}}
}

// FullAccess returns p with its sandbox and permission checks turned off: the
// CLI may edit files, run any command (git, tests, package managers) and use
// the network, in the workspace or anywhere else the user's account can
// reach. Only for runs the user explicitly started with -full-access.
func (p Provider) FullAccess() Provider {
	full := p
	full.isolatedArgs, full.workspaceArgs = nil, nil
	full.keepFolders = true
	switch p.binary {
	case "codex":
		full.args = []string{
			"exec", "--json", "--ignore-user-config", "--dangerously-bypass-approvals-and-sandbox", "--skip-git-repo-check", "-",
		}
	case "claude":
		full.args = append(slices.Clone(p.args), "--dangerously-skip-permissions")
	case "agy":
		full.args = []string{
			"--input-format", "stream-json", "--output-format", "stream-json", "--dangerously-skip-permissions",
		}
	}
	return full
}

// resumes reports whether the CLI keeps sessions that can be resumed. All
// three do: Claude (session_id, --resume), Codex (thread_id, exec resume) and
// Antigravity (conversation_id, --conversation).
func (p Provider) resumes() bool {
	return p.binary == "claude" || p.binary == "codex" || p.binary == "agy"
}

// sessionID returns the session ID a CLI reports in a JSON event, or "".
func sessionID(line []byte) string {
	var event struct {
		SessionID      string `json:"session_id"`
		ThreadID       string `json:"thread_id"`
		ConversationID string `json:"conversation_id"`
	}
	if json.Unmarshal(line, &event) != nil {
		return ""
	}
	for _, id := range []string{event.SessionID, event.ThreadID, event.ConversationID} {
		if id != "" {
			return id
		}
	}
	return ""
}

// withResume changes args to continue session id instead of starting a new
// one.
func (p Provider) withResume(args []string, id string) []string {
	switch p.binary {
	case "claude":
		return append(args, "--resume", id)
	case "agy":
		return append(args, "--conversation", id)
	case "codex":
		// "codex exec resume [options] <id> -". exec resume has no --sandbox
		// flag, so the read-only sandbox is set through config instead.
		resumed := []string{"exec", "resume"}
		for i := 1; i < len(args); i++ {
			switch {
			case args[i] == "--sandbox" && i+1 < len(args):
				resumed = append(resumed, "-c", fmt.Sprintf("sandbox_mode=%q", args[i+1]))
				i++
			case args[i] == "-" && i == len(args)-1:
				resumed = append(resumed, id, "-")
			default:
				resumed = append(resumed, args[i])
			}
		}
		return resumed
	}
	return args
}

// withTools gives the CLI a step's library skills and scripts. Claude loads
// the skills as a plugin and needs its Skill tool for them; Codex and
// Antigravity get the skills in the prompt. Claude and Antigravity are given
// the scripts folder; Codex runs them by path (only with full access, as its
// read-only sandbox runs nothing that writes).
func (p Provider) withTools(args []string, tools ports.Tools) []string {
	switch p.binary {
	case "claude":
		args = slices.Clone(args)
		if tools.PluginDir != "" {
			for i := 0; i+1 < len(args); i++ {
				if args[i] == "--tools" || args[i] == "--allowedTools" {
					args[i+1] = strings.TrimPrefix(args[i+1]+",Skill", ",")
				}
			}
			args = append(args, "--plugin-dir", tools.PluginDir)
		}
		if tools.ScriptsDir != "" {
			args = append(args, "--add-dir", tools.ScriptsDir)
		}
	case "agy":
		if tools.ScriptsDir != "" {
			args = append(slices.Clone(args), "--add-dir", tools.ScriptsDir)
		}
	}
	return args
}

// withModel adds the CLI's flags for the step's model and reasoning effort.
func (p Provider) withModel(args []string, model ports.Model) []string {
	var extra []string
	switch p.binary {
	case "codex":
		if model.Name != "" {
			extra = append(extra, "--model", model.Name)
		}
		if model.Effort != "" {
			extra = append(extra, "-c", fmt.Sprintf("model_reasoning_effort=%q", model.Effort))
		}
		if len(extra) > 0 && len(args) > 0 && args[len(args)-1] == "-" {
			// "-" (read the prompt from stdin) must stay last.
			return append(append(slices.Clone(args[:len(args)-1]), extra...), "-")
		}
	default:
		if model.Name != "" {
			extra = append(extra, "--model", model.Name)
		}
		if model.Effort != "" {
			extra = append(extra, "--effort", model.Effort)
		}
	}
	return append(args, extra...)
}

// commandEnv is the environment a CLI runs with: the app's, plus the
// variables on ctx (a profile's config folder, a GitHub token). nil, the
// app's own environment, when ctx has none.
func commandEnv(ctx context.Context) []string {
	extra := ports.EnvList(ctx)
	if len(extra) == 0 {
		return nil
	}
	return append(os.Environ(), extra...)
}

// Check verifies the installed binary and login status where the CLI exposes it.
func (p Provider) Check(ctx context.Context) (string, string, error) {
	versionCmd := exec.CommandContext(ctx, p.binary, "--version")
	versionCmd.Env = commandEnv(ctx)
	version, err := versionCmd.Output()
	if err != nil {
		return "", "", fmt.Errorf("check %s version: %w", p.binary, err)
	}
	var args []string
	switch p.binary {
	case "codex":
		args = []string{"login", "status"}
	case "claude":
		args = []string{"auth", "status", "--text"}
	default:
		return strings.TrimSpace(string(version)), "sign in interactively using agy", nil
	}
	statusCmd := exec.CommandContext(ctx, p.binary, args...)
	statusCmd.Env = commandEnv(ctx)
	status, err := statusCmd.CombinedOutput()
	detail := strings.TrimSpace(string(status))
	if _, lastLine, ok := strings.CutLast(detail, "\n"); ok {
		detail = lastLine
	}
	if err != nil {
		return strings.TrimSpace(string(version)), detail, fmt.Errorf("%s login check failed: %w", p.binary, err)
	}
	return strings.TrimSpace(string(version)), detail, nil
}

func (p Provider) Generate(ctx context.Context, prompt string) (string, error) {
	return p.GenerateStream(ctx, prompt, nil)
}

// GenerateStream runs the CLI and passes answer text to onText (when not nil)
// as the CLI reports it. The CLI is stopped as soon as ctx ends.
func (p Provider) GenerateStream(ctx context.Context, prompt string, onText func(string)) (string, error) {
	if p.binary == "agy" {
		message, err := json.Marshal(map[string]any{
			"event": "user", "message": map[string]string{"content": prompt},
		})
		if err != nil {
			return "", err
		}
		prompt = string(message) + "\n"
	}
	// stop also ends the CLI when its output grows past the limits.
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	// A workspace belongs to the user and is never removed. Without one, the
	// CLI gets a temporary folder that is deleted afterwards.
	workDir := ports.WorkDir(ctx)
	args := append(slices.Clone(p.args), p.workspaceArgs...)
	if workDir == "" {
		parent := ""
		if p.keepFolders {
			dir, err := keptFoldersDir()
			if err != nil {
				return "", err
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return "", fmt.Errorf("create provider working directory: %w", err)
			}
			parent = dir
		}
		temp, err := os.MkdirTemp(parent, "ai-workflow-step-*")
		if err != nil {
			return "", fmt.Errorf("create provider working directory: %w", err)
		}
		if !p.keepFolders {
			defer os.RemoveAll(temp)
		}
		workDir = temp
		args = append(slices.Clone(p.args), p.isolatedArgs...)
	}
	args = p.withModel(args, ports.ModelOf(ctx))
	args = p.withTools(args, ports.ToolsOf(ctx))
	if id := ports.ResumeSession(ctx); id != "" {
		args = p.withResume(args, id)
	}
	cmd := exec.CommandContext(runCtx, p.binary, args...)
	if cmd.Err != nil {
		return "", fmt.Errorf("find %s on PATH: %w", p.binary, cmd.Err)
	}
	cmd.Dir = workDir
	cmd.Env = commandEnv(ctx)
	cmd.Stdin = strings.NewReader(prompt)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if err == syscall.ESRCH {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 2 * time.Second
	var diagnostics outputBuffer
	cmd.Stderr = &diagnostics
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("start %s: %w", p.binary, err)
	}
	result, readErr := p.read(stdout, onText, ports.SessionRecorder(ctx))
	if readErr != nil {
		stop() // Over a limit or a reported error: no need to wait for more.
	}
	runErr := cmd.Wait()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if readErr != nil {
		return "", readErr
	}
	if runErr != nil {
		detail := strings.TrimSpace(diagnostics.text.String())
		return "", invocationError{cause: fmt.Errorf("run %s: %w", p.binary, runErr), detail: detail[:min(len(detail), 2048)]}
	}
	if result == nil {
		return "", fmt.Errorf("%s returned no result", p.binary)
	}
	if strings.TrimSpace(*result) == "" {
		return "", fmt.Errorf("%s returned an empty response", p.binary)
	}
	return *result, nil
}

// Output limits. Event streams wrap every few words in JSON, so the raw
// stream is allowed to be much larger than the answer it carries.
const (
	maxOutputBytes = 4 << 20  // answer text
	maxStreamBytes = 32 << 20 // raw bytes read from the CLI
)

var errStreamTooLarge = errors.New("output stream too large")

// read decodes the event stream until it ends, a limit is passed or the CLI
// reports an error. It returns the complete answer, if one was reported.
func (p Provider) read(stdout io.Reader, onText func(string), onSession func(string)) (*string, error) {
	limited := &io.LimitedReader{R: stdout, N: maxStreamBytes + 1}
	reader := bufio.NewReaderSize(limited, 64<<10)
	var result *string
	shown := 0
	session := ""
	for {
		line, readErr := reader.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 {
			if onSession != nil && session == "" && p.resumes() {
				if id := sessionID(line); id != "" {
					session = id
					onSession(id)
				}
			}
			piece, final, err := p.decode(line)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", p.binary, err)
			}
			if piece != "" {
				shown += len(piece)
				if shown > maxOutputBytes {
					return nil, fmt.Errorf("%s response exceeds %d bytes", p.binary, maxOutputBytes)
				}
				if onText != nil {
					onText(piece)
				}
			}
			if final != nil {
				if len(*final) > maxOutputBytes {
					return nil, fmt.Errorf("%s response exceeds %d bytes", p.binary, maxOutputBytes)
				}
				result = final
			}
		}
		if limited.N <= 0 {
			return nil, fmt.Errorf("%s: %w (over %d bytes)", p.binary, errStreamTooLarge, maxStreamBytes)
		}
		if readErr == io.EOF {
			return result, nil
		}
		if readErr != nil {
			return nil, readErr
		}
	}
}

// decodeClaude reads `claude -p --output-format stream-json
// --include-partial-messages`: text arrives in content_block_delta events and
// the answer in the final "result" event.
func decodeClaude(line []byte) (string, *string, error) {
	var event struct {
		Type  string
		Event struct {
			Type  string
			Delta struct {
				Type string
				Text string
			}
		}
		Subtype string
		IsError bool `json:"is_error"`
		Result  *string
	}
	if json.Unmarshal(line, &event) != nil {
		return "", nil, nil // Not an event; ignore stray output.
	}
	switch {
	case event.Type == "stream_event" && event.Event.Type == "content_block_delta" && event.Event.Delta.Type == "text_delta":
		return event.Event.Delta.Text, nil, nil
	case event.Type == "result" && (event.IsError || event.Subtype != "success"):
		detail := event.Subtype
		if event.Result != nil && *event.Result != "" {
			detail = *event.Result
		}
		return "", nil, fmt.Errorf("reported an error: %s", detail)
	case event.Type == "result":
		if event.Result == nil {
			return "", nil, errors.New("result event has no text")
		}
		return "", event.Result, nil
	}
	return "", nil, nil
}

// decodeCodex reads `codex exec --json`. Codex does not send partial text:
// each agent message arrives complete, and the last one is the answer.
func decodeCodex(line []byte) (string, *string, error) {
	var event struct {
		Type    string
		Message string
		Item    struct {
			Type string
			Text string
		}
		Error struct {
			Message string
		}
	}
	if json.Unmarshal(line, &event) != nil {
		return "", nil, nil
	}
	switch event.Type {
	case "item.completed":
		if event.Item.Type == "agent_message" {
			text := event.Item.Text
			return text + "\n\n", &text, nil
		}
	case "turn.failed":
		return "", nil, fmt.Errorf("reported an error: %s", event.Error.Message)
	case "error":
		return "", nil, fmt.Errorf("reported an error: %s", event.Message)
	}
	return "", nil, nil
}

// decodeAntigravity reads `agy --output-format stream-json`: text arrives in
// agent_response step updates and the answer in the "result" event.
func decodeAntigravity(line []byte) (string, *string, error) {
	var event struct {
		Event      string
		StepUpdate struct {
			StepType  string `json:"step_type"`
			TextDelta string `json:"text_delta"`
		} `json:"step_update"`
		Result struct {
			Status   string
			Response string
			Error    json.RawMessage
		}
		Error json.RawMessage
	}
	if json.Unmarshal(line, &event) != nil {
		return "", nil, nil
	}
	switch event.Event {
	case "step_update":
		if event.StepUpdate.StepType == "agent_response" {
			return event.StepUpdate.TextDelta, nil, nil
		}
	case "result":
		if event.Result.Status != "SUCCESS" {
			// Say what agy reported, so a failure can be told apart from
			// a quota limit or a sign-in problem.
			detail := "status " + cmp.Or(event.Result.Status, "missing")
			for _, extra := range []string{string(event.Result.Error), string(event.Error), event.Result.Response} {
				var text string
				if json.Unmarshal([]byte(extra), &text) == nil {
					extra = text
				}
				if extra = strings.TrimSpace(extra); extra != "" && extra != "null" {
					detail += ": " + truncate(extra, 500)
					break
				}
			}
			return "", nil, fmt.Errorf("did not return a successful result (%s)", detail)
		}
		return "", &event.Result.Response, nil
	}
	return "", nil, nil
}

type invocationError struct {
	cause  error
	detail string
}

func (e invocationError) Error() string {
	if e.detail == "" {
		return e.Summary()
	}
	return e.Summary() + ": " + e.detail
}

func (e invocationError) Summary() string { return e.cause.Error() }
func (e invocationError) Unwrap() error   { return e.cause }

type outputBuffer struct {
	text      strings.Builder
	truncated bool
}

func (b *outputBuffer) Write(data []byte) (int, error) {
	remaining := maxOutputBytes - b.text.Len()
	if len(data) > remaining {
		b.truncated = true
	}
	b.text.Write(data[:min(len(data), remaining)])
	return len(data), nil
}

// truncate cuts text to at most limit bytes on a rune boundary.
func truncate(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	text = strings.ToValidUTF8(text[:limit], "")
	return text + "…"
}
