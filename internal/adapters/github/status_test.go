package github

import (
	"context"
	"slices"
	"strings"
	"testing"

	"runfoundry/internal/domain/entity"
)

func TestPullRequestStateIsReadOnly(t *testing.T) {
	cli, dir := fakeGH(t, `cat <<'JSON'
{"number":42,"url":"https://github.com/me/app/pull/42","state":"OPEN","isDraft":false,"mergeable":"MERGEABLE",
 "reviewDecision":"REVIEW_REQUIRED","headRefOid":"abc123","statusCheckRollup":[
 {"__typename":"CheckRun","name":"build","status":"COMPLETED","conclusion":"SUCCESS"},
 {"__typename":"CheckRun","name":"lint","status":"COMPLETED","conclusion":"FAILURE"},
 {"__typename":"CheckRun","name":"e2e","status":"IN_PROGRESS","conclusion":""},
 {"__typename":"StatusContext","context":"ci/legacy","state":"PENDING"}]}
JSON`)
	state, err := cli.PullRequestState(context.Background(), "me/app", 42)
	if err != nil {
		t.Fatal(err)
	}
	if state.Status != entity.PullRequestOpen || !state.Mergeable || state.Merged || state.ReviewDecision != "REVIEW_REQUIRED" ||
		state.HeadSHA != "abc123" || state.CIStatus != entity.CIFailure || !slices.Equal(state.FailedChecks, []string{"lint"}) ||
		!slices.Equal(state.PendingChecks, []string{"ci/legacy", "e2e"}) {
		t.Fatalf("state = %+v", state)
	}
	args := read(t, dir+"/args")
	if !strings.HasPrefix(args, "pr\nview\n42\n--repo\nme/app\n--json\n") {
		t.Fatalf("args = %q", args)
	}
	for _, write := range []string{"merge", "create", "edit", "close", "review", "rerun"} {
		if strings.Contains(args, "\n"+write+"\n") || strings.HasPrefix(args, write+"\n") {
			t.Fatalf("status read ran a write (%s): %q", write, args)
		}
	}
}

func TestPullRequestStateSummaries(t *testing.T) {
	cases := []struct {
		json, status, ci  string
		merged, mergeable bool
	}{
		{`{"number":1,"state":"MERGED","mergeable":"UNKNOWN","statusCheckRollup":[]}`, entity.PullRequestMerged, entity.CINone, true, false},
		{`{"number":1,"state":"CLOSED","mergeable":"CONFLICTING","statusCheckRollup":[{"__typename":"CheckRun","name":"a","status":"QUEUED"}]}`,
			entity.PullRequestClosed, entity.CIPending, false, false},
		{`{"number":1,"state":"OPEN","mergeable":"MERGEABLE","statusCheckRollup":[{"__typename":"CheckRun","name":"a","status":"COMPLETED","conclusion":"SKIPPED"},
			{"__typename":"StatusContext","context":"b","state":"SUCCESS"}]}`, entity.PullRequestOpen, entity.CISuccess, false, true},
		// Unknown conclusions never count as success.
		{`{"number":1,"state":"OPEN","statusCheckRollup":[{"__typename":"CheckRun","name":"a","status":"COMPLETED","conclusion":"WEIRD"}]}`,
			entity.PullRequestOpen, entity.CIPending, false, false},
	}
	for _, c := range cases {
		state, err := parsePullRequestState("me/app", []byte(c.json))
		if err != nil || state.Status != c.status || state.CIStatus != c.ci || state.Merged != c.merged || state.Mergeable != c.mergeable {
			t.Errorf("%s = %+v %v", c.json, state, err)
		}
	}
	if _, err := (CLI{binary: "gh"}).PullRequestState(context.Background(), "not a repo", 1); err == nil {
		t.Error("invalid repository accepted")
	}
	if _, err := (CLI{binary: "gh"}).PullRequestState(context.Background(), "me/app", 0); err == nil {
		t.Error("invalid number accepted")
	}
}

func TestPullRequestStateNotFound(t *testing.T) {
	cli, _ := fakeGH(t, `echo 'GraphQL: Could not resolve to a PullRequest with the number of 9.' >&2; exit 1`)
	if _, err := cli.PullRequestState(context.Background(), "me/app", 9); err == nil || !strings.Contains(err.Error(), "#9 was not found") {
		t.Fatalf("err = %v", err)
	}
}
