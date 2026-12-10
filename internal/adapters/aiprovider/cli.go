package aiprovider

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// Provider invokes a local CLI in its non-interactive mode.
type Provider struct {
	binary string
	args   []string
}

func NewCodex() Provider {
	return Provider{binary: "codex", args: []string{
		"exec", "--ignore-user-config", "--sandbox", "read-only", "--skip-git-repo-check", "--ephemeral", "-",
	}}
}

func NewClaude() Provider {
	return Provider{binary: "claude", args: []string{
		"-p", "--output-format", "text", "--tools", "", "--strict-mcp-config", "--no-session-persistence",
	}}
}

func NewAntigravity() Provider {
	return Provider{binary: "agy", args: []string{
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
	if p.binary == "agy" {
		message, err := json.Marshal(map[string]any{
			"event": "user", "message": map[string]string{"content": prompt},
		})
		if err != nil {
			return "", err
		}
		prompt = string(message) + "\n"
	}
	cmd := exec.CommandContext(ctx, p.binary, p.args...)
	if cmd.Err != nil {
		return "", fmt.Errorf("find %s on PATH: %w", p.binary, cmd.Err)
	}
	workDir, err := os.MkdirTemp("", "ai-workflow-step-*")
	if err != nil {
		return "", fmt.Errorf("create provider working directory: %w", err)
	}
	defer os.RemoveAll(workDir)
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
	var output outputBuffer
	cmd.Stdout = &output
	var diagnostics outputBuffer
	cmd.Stderr = &diagnostics
	runErr := cmd.Run()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if runErr != nil {
		detail := strings.TrimSpace(diagnostics.text.String())
		return "", invocationError{cause: fmt.Errorf("run %s: %w", p.binary, runErr), detail: detail[:min(len(detail), 2048)]}
	}
	if output.truncated {
		return "", fmt.Errorf("%s response exceeds %d bytes", p.binary, maxOutputBytes)
	}
	result := output.text.String()
	if p.binary == "agy" {
		var err error
		result, err = antigravityResponse(result)
		if err != nil {
			return "", err
		}
	}
	if strings.TrimSpace(result) == "" {
		return "", fmt.Errorf("%s returned an empty response", p.binary)
	}
	return result, nil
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

func antigravityResponse(stream string) (string, error) {
	decoder := json.NewDecoder(strings.NewReader(stream))
	for decoder.More() {
		var event struct {
			Event  string
			Result struct {
				Status   string
				Response string
			}
		}
		if err := decoder.Decode(&event); err != nil {
			return "", fmt.Errorf("decode agy response: %w", err)
		}
		if event.Event == "result" {
			if event.Result.Status != "SUCCESS" {
				return "", fmt.Errorf("agy did not return a successful result")
			}
			return event.Result.Response, nil
		}
	}
	return "", fmt.Errorf("agy returned no result event")
}

const maxOutputBytes = 4 << 20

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
