package aiprovider

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAntigravityStream(t *testing.T) {
	directory := t.TempDir()
	fake := `#!/bin/sh
[ "$1" = "--input-format" ] && [ "$2" = "stream-json" ] || exit 1
IFS= read -r line
[ "$line" = '{"event":"user","message":{"content":"line 1\nline 2"}}' ] || exit 2
printf '%s\n' '{"event":"init"}' '{"event":"result","result":{"status":"SUCCESS","response":"final answer"}}'
`
	if err := os.WriteFile(filepath.Join(directory, "agy"), []byte(fake), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
	// The deadline only guards against a hang; the fake CLI can take seconds to
	// start when the whole suite runs in parallel on a busy machine.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	output, err := NewAntigravity().Generate(ctx, "line 1\nline 2")
	if err != nil || output != "final answer" {
		t.Fatalf("unexpected response %q, %v", output, err)
	}
}

func TestAntigravityRejectsUnsuccessfulResult(t *testing.T) {
	_, result, err := decodeAntigravity([]byte(`{"event":"result","result":{"status":"ERROR","response":"partial"}}`))
	if result != nil || err == nil || !strings.Contains(err.Error(), "successful result") {
		t.Fatalf("unexpected result %v, %v", result, err)
	}
}

// Event lines below are trimmed copies of real CLI output.
func TestDecoders(t *testing.T) {
	text := func(s string) *string { return &s }
	tests := []struct {
		name   string
		decode decoder
		line   string
		piece  string
		result *string
		err    string
	}{
		{"claude delta", decodeClaude, `{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"one two"}}}`, "one two", nil, ""},
		{"claude thinking is not shown", decodeClaude, `{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hmm"}}}`, "", nil, ""},
		{"claude full message is not repeated", decodeClaude, `{"type":"assistant","message":{"content":[{"type":"text","text":"one two"}]}}`, "", nil, ""},
		{"claude result", decodeClaude, `{"type":"result","subtype":"success","is_error":false,"result":"one two"}`, "", text("one two"), ""},
		{"claude error", decodeClaude, `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"overloaded"}`, "", nil, "overloaded"},
		{"claude stray line", decodeClaude, `not json`, "", nil, ""},
		{"codex message", decodeCodex, `{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"one two"}}`, "one two\n\n", text("one two"), ""},
		{"codex other item", decodeCodex, `{"type":"item.completed","item":{"id":"item_1","type":"reasoning","text":"plan"}}`, "", nil, ""},
		{"codex usage", decodeCodex, `{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":2}}`, "", nil, ""},
		{"codex failed", decodeCodex, `{"type":"turn.failed","error":{"message":"rate limited"}}`, "", nil, "rate limited"},
		{"agy delta", decodeAntigravity, `{"event":"step_update","step_update":{"step_index":2,"state":"ACTIVE","step_type":"agent_response","text_delta":"one two"}}`, "one two", nil, ""},
		{"agy other step", decodeAntigravity, `{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"system_message"}}`, "", nil, ""},
		{"agy result", decodeAntigravity, `{"event":"result","result":{"status":"SUCCESS","response":"one two\n"}}`, "", text("one two\n"), ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			piece, result, err := test.decode([]byte(test.line))
			if piece != test.piece {
				t.Errorf("piece = %q, want %q", piece, test.piece)
			}
			if (result == nil) != (test.result == nil) || (result != nil && *result != *test.result) {
				t.Errorf("result = %v, want %v", result, test.result)
			}
			if test.err == "" && err != nil || test.err != "" && (err == nil || !strings.Contains(err.Error(), test.err)) {
				t.Errorf("err = %v, want %q", err, test.err)
			}
		})
	}
}

func fakeCLI(t *testing.T, name, script string) {
	t.Helper()
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, name), []byte("#!/bin/sh\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	// Keep the system tools the script uses; the fake comes first.
	t.Setenv("PATH", directory+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestClaudeStreamsPieces(t *testing.T) {
	fakeCLI(t, "claude", `cat >/dev/null
printf '%s\n' '{"type":"system","subtype":"init"}' \
  '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hello"}}}' \
  '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":", world"}}}' \
  '{"type":"result","subtype":"success","is_error":false,"result":"Hello, world"}'
`)
	var pieces []string
	output, err := NewClaude().GenerateStream(context.Background(), "hi", func(text string) { pieces = append(pieces, text) })
	if err != nil || output != "Hello, world" {
		t.Fatalf("unexpected response %q, %v", output, err)
	}
	if strings.Join(pieces, "|") != "Hello|, world" {
		t.Fatalf("unexpected pieces %q", pieces)
	}
}

func TestClaudeWithoutResultFails(t *testing.T) {
	fakeCLI(t, "claude", `cat >/dev/null
printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hel"}}}'
`)
	var pieces []string
	_, err := NewClaude().GenerateStream(context.Background(), "hi", func(text string) { pieces = append(pieces, text) })
	if err == nil || !strings.Contains(err.Error(), "no result") || len(pieces) != 1 {
		t.Fatalf("unexpected error %v with pieces %q", err, pieces)
	}
}

func TestStreamTimeoutKeepsPiecesAlreadySent(t *testing.T) {
	fakeCLI(t, "claude", `cat >/dev/null
printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"partial"}}}'
sleep 10
`)
	// Long enough for the fake script to start on a busy machine.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var pieces []string
	started := time.Now()
	_, err := NewClaude().GenerateStream(ctx, "hi", func(text string) { pieces = append(pieces, text) })
	if err != context.DeadlineExceeded || strings.Join(pieces, "") != "partial" {
		t.Fatalf("unexpected error %v with pieces %q", err, pieces)
	}
	if time.Since(started) > 6*time.Second {
		t.Fatal("the CLI was not stopped at the deadline")
	}
}
