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
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	output, err := NewAntigravity().Generate(ctx, "line 1\nline 2")
	if err != nil || output != "final answer" {
		t.Fatalf("unexpected response %q, %v", output, err)
	}
}

func TestAntigravityRejectsUnsuccessfulResult(t *testing.T) {
	output, err := antigravityResponse(`{"event":"result","result":{"status":"ERROR","response":"partial"}}`)
	if output != "" || err == nil || !strings.Contains(err.Error(), "successful result") {
		t.Fatalf("unexpected response %q, %v", output, err)
	}
}
