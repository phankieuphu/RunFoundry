package aiprovider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	"ai-workflow-runner/internal/domain/ports"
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
		"exec", "--json", "--ignore-user-config", "--sandbox", "read-only", "--skip-git-repo-check", "--ephemeral", "-",
	}}
}

func NewClaude() Provider {
	return Provider{binary: "claude", decode: decodeClaude, args: []string{
		"-p", "--output-format", "stream-json", "--verbose", "--include-partial-messages",
		"--strict-mcp-config", "--no-session-persistence",
	},
		isolatedArgs: []string{"--tools", ""},
		// In a workspace Claude may read files, but not edit them or run commands.
		workspaceArgs: []string{"--tools", claudeReadTools, "--allowedTools", claudeReadTools},
	}
}

func NewAntigravity() Provider {
	return Provider{binary: "agy", decode: decodeAntigravity, args: []string{
		"--input-format", "stream-json", "--output-format", "stream-json", "--mode", "default", "--sandbox",
	}}
}

// Check verifies the installed binary and login status where the CLI exposes it.
func (p Provider) Check(ctx context.Context) (string, string, error) {
	version, err := exec.CommandContext(ctx, p.binary, "--version").Output()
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
	status, err := exec.CommandContext(ctx, p.binary, args...).CombinedOutput()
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
		temp, err := os.MkdirTemp("", "ai-workflow-step-*")
		if err != nil {
			return "", fmt.Errorf("create provider working directory: %w", err)
		}
		defer os.RemoveAll(temp)
		workDir = temp
		args = append(slices.Clone(p.args), p.isolatedArgs...)
	}
	cmd := exec.CommandContext(runCtx, p.binary, args...)
	if cmd.Err != nil {
		return "", fmt.Errorf("find %s on PATH: %w", p.binary, cmd.Err)
	}
	cmd.Dir = workDir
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
	result, readErr := p.read(stdout, onText)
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
func (p Provider) read(stdout io.Reader, onText func(string)) (*string, error) {
	limited := &io.LimitedReader{R: stdout, N: maxStreamBytes + 1}
	reader := bufio.NewReaderSize(limited, 64<<10)
	var result *string
	shown := 0
	for {
		line, readErr := reader.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 {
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
		}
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
			return "", nil, errors.New("did not return a successful result")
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
