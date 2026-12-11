package github

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ai-workflow-runner/internal/domain/entity"
)

// fakeGH writes a gh stand-in that saves its arguments and stdin, then runs
// script.
func fakeGH(t *testing.T, script string) (CLI, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "gh")
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + dir + "/args\n/bin/cat > " + dir + "/stdin\n" + script + "\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return CLI{binary: path}, dir
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestCreateIssueSendsBodyOnStdin(t *testing.T) {
	cli, dir := fakeGH(t, "echo https://github.com/me/app/issues/57")
	created, err := cli.CreateIssue(context.Background(), "me/app", entity.NewIssue{
		Title: "Bugs", Body: "secret --body text", Labels: []string{"bug", "ai review"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Number != 57 || created.URL != "https://github.com/me/app/issues/57" {
		t.Fatalf("created = %+v", created)
	}
	if got := read(t, dir+"/stdin"); got != "secret --body text" {
		t.Fatalf("stdin = %q", got)
	}
	args := read(t, dir+"/args")
	want := "issue\ncreate\n--repo\nme/app\n--title\nBugs\n--body-file\n-\n--label\nbug\n--label\nai review\n"
	if args != want || strings.Contains(args, "secret") {
		t.Fatalf("args = %q", args)
	}
}

func TestCreatePullRequestReturnsExistingOne(t *testing.T) {
	cli, dir := fakeGH(t, `echo 'a pull request for branch "feat" into branch "master" already exists:' >&2
echo https://github.com/me/app/pull/12 >&2
exit 1`)
	created, err := cli.CreatePullRequest(context.Background(), "me/app", entity.NewPullRequest{Title: "T", Head: "feat", Draft: true})
	if err != nil {
		t.Fatal(err)
	}
	if !created.Existing || created.Number != 12 {
		t.Fatalf("created = %+v", created)
	}
	if args := read(t, dir+"/args"); !strings.Contains(args, "--head\nfeat\n--draft\n") || strings.Contains(args, "--base") {
		t.Fatalf("args = %q", args)
	}
}

func TestCreatePullRequestExplainsEmptyBranch(t *testing.T) {
	cli, _ := fakeGH(t, `echo 'pull request create failed: GraphQL: No commits between master and feat (createPullRequest)' >&2; exit 1`)
	_, err := cli.CreatePullRequest(context.Background(), "me/app", entity.NewPullRequest{Title: "T", Head: "feat"})
	if err == nil || !strings.Contains(err.Error(), "push commits to it first") {
		t.Fatalf("err = %v", err)
	}
}

func TestCloseIssueBuildsCommand(t *testing.T) {
	cli, dir := fakeGH(t, "")
	closed, err := cli.CloseIssue(context.Background(), "me/app", entity.Created{Number: 57}, "not planned")
	if err != nil {
		t.Fatal(err)
	}
	if closed.Number != 57 || closed.URL != "https://github.com/me/app/issues/57" {
		t.Fatalf("closed = %+v", closed)
	}
	if got, want := read(t, dir+"/args"), "issue\nclose\n57\n--repo\nme/app\n--reason\nnot planned\n"; got != want {
		t.Fatalf("args = %q, want %q", got, want)
	}
}

func TestCloseIssueWithoutReason(t *testing.T) {
	cli, dir := fakeGH(t, "")
	if _, err := cli.CloseIssue(context.Background(), "me/app", entity.Created{Number: 3}, ""); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir+"/args"); strings.Contains(got, "--reason") {
		t.Fatalf("args = %q", got)
	}
}

func TestClosePullRequestBuildsCommand(t *testing.T) {
	cli, dir := fakeGH(t, "")
	closed, err := cli.ClosePullRequest(context.Background(), "me/app", entity.Created{Number: 12})
	if err != nil {
		t.Fatal(err)
	}
	if closed.URL != "https://github.com/me/app/pull/12" {
		t.Fatalf("closed = %+v", closed)
	}
	if got, want := read(t, dir+"/args"), "pr\nclose\n12\n--repo\nme/app\n"; got != want {
		t.Fatalf("args = %q, want %q", got, want)
	}
}

func TestClosePullRequestReportsGhError(t *testing.T) {
	cli, _ := fakeGH(t, `echo 'Pull request me/app#12 can not be closed because it was already merged' >&2; exit 1`)
	_, err := cli.ClosePullRequest(context.Background(), "me/app", entity.Created{Number: 12})
	if err == nil || !strings.Contains(err.Error(), "already merged") {
		t.Fatalf("err = %v", err)
	}
}
