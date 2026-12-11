package github

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"ai-workflow-runner/internal/domain/entity"
)

// TestLiveCloseIssue closes a real issue with the real gh. It is skipped
// unless GH_LIVE_REPO and GH_LIVE_ISSUE are set:
//
//	GH_LIVE_REPO=owner/repo GH_LIVE_ISSUE=12 go test ./internal/adapters/github/ -run TestLiveCloseIssue -v
func TestLiveCloseIssue(t *testing.T) {
	repo, number := os.Getenv("GH_LIVE_REPO"), os.Getenv("GH_LIVE_ISSUE")
	if repo == "" || number == "" {
		t.Skip("set GH_LIVE_REPO and GH_LIVE_ISSUE to close a real issue")
	}
	n, err := strconv.Atoi(number)
	if err != nil {
		t.Fatalf("GH_LIVE_ISSUE = %q: %v", number, err)
	}
	reason := os.Getenv("GH_LIVE_REASON")
	if reason == "" {
		reason = "completed"
	}
	issue := entity.Created{Number: n, URL: fmt.Sprintf("https://github.com/%s/issues/%d", repo, n)}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	closed, err := New().CloseIssue(ctx, repo, issue, reason)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("closed #%d %s", closed.Number, closed.URL)

	// Ask GitHub for the issue again to confirm it really is closed.
	view, err := New().run(ctx, maxJSONBytes, "issue", "view", number, "--repo", repo, "--json", "state,stateReason")
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ State, StateReason string }
	if err := json.Unmarshal(view, &got); err != nil {
		t.Fatalf("gh issue view: %v: %s", err, view)
	}
	t.Logf("state = %s, reason = %s", got.State, got.StateReason)
	if got.State != "CLOSED" {
		t.Fatalf("issue is %s, want CLOSED", got.State)
	}
}
