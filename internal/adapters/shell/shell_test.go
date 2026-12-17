package shell

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"runfoundry/internal/domain/ports"
)

func TestRunReportsExitCodeOutputAndEnv(t *testing.T) {
	dir := t.TempDir()
	ctx := ports.WithEnv(context.Background(), map[string]string{"RF_TEST": "from-env"})
	code, out, err := Runner{}.Run(ctx, dir, `echo "$RF_TEST in $(basename "$PWD")"; echo oops >&2; exit 3`)
	if err != nil {
		t.Fatal(err)
	}
	if code != 3 || !strings.Contains(out, "from-env in ") || !strings.Contains(out, "oops") {
		t.Fatalf("code %d, output %q", code, out)
	}
	if code, _, err := (Runner{}).Run(context.Background(), dir, "true"); code != 0 || err != nil {
		t.Fatalf("true: code %d, err %v", code, err)
	}
}

func TestRunKeepsTheEndOfLongOutput(t *testing.T) {
	_, out, err := Runner{}.Run(context.Background(), t.TempDir(), `i=0; while [ $i -lt 3000 ]; do echo "line $i ........"; i=$((i+1)); done`)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > MaxOutputBytes+64 || !strings.HasPrefix(out, "…(earlier output cut)") || !strings.Contains(out, "line 2999") {
		t.Fatalf("output of %d bytes: %q…", len(out), out[:80])
	}
}

func TestRunStopsAtTheDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, _, err := Runner{}.Run(ctx, t.TempDir(), "sleep 30 & sleep 30")
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 5*time.Second {
		t.Fatalf("err %v after %s", err, time.Since(started))
	}
}
