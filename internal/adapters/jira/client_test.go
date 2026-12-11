package jira

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"ai-workflow-runner/internal/domain/entity"
)

// fakeJira serves the parts of the Jira REST API the client uses.
type fakeJira struct {
	mu       sync.Mutex
	auth     []string
	created  []map[string]any
	comments []comment
	// noV3Search answers 404 to the Cloud search, like Data Center.
	noV3Search bool
}

func (f *fakeJira) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	reply := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	switch {
	case r.URL.Path == "/rest/api/2/myself":
		reply(200, map[string]string{"accountId": "me-1", "displayName": "Pat"})
	case r.URL.Path == "/rest/api/2/project/search":
		if r.URL.Query().Get("startAt") == "0" {
			reply(200, map[string]any{"values": []project{{"ZED", "Zed"}, {"ABC", "Alpha"}}, "isLast": false})
		} else {
			reply(200, map[string]any{"values": []project{{"MID", "Middle"}}, "isLast": true})
		}
	case r.URL.Path == "/rest/api/2/issue/ABC-1" && r.Method == http.MethodGet:
		reply(200, map[string]any{"key": "ABC-1", "fields": map[string]any{
			"summary": "Login fails", "description": "Steps to reproduce", "status": map[string]string{"name": "To Do"},
			"issuetype": map[string]string{"name": "Bug"}, "project": map[string]string{"key": "ABC", "name": "Alpha"},
			"labels": []string{"auth"}, "assignee": nil, "reporter": map[string]string{"displayName": "Sam"},
		}})
	case r.URL.Path == "/rest/api/2/issue/ABC-1/comment" && r.Method == http.MethodGet:
		newest := append([]comment(nil), f.comments...)
		for i, j := 0, len(newest)-1; i < j; i, j = i+1, j-1 {
			newest[i], newest[j] = newest[j], newest[i]
		}
		reply(200, map[string]any{"comments": newest, "total": len(newest)})
	case r.URL.Path == "/rest/api/2/issue/ABC-1/comment" && r.Method == http.MethodPost:
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		c := comment{ID: fmt.Sprint(100 + len(f.comments)), Author: user{AccountID: "me-1", DisplayName: "Pat"},
			Body: body["body"], Created: fmt.Sprintf("2026-12-11T10:%02d:00.000+0000", len(f.comments))}
		f.comments = append(f.comments, c)
		reply(201, c)
	case strings.HasPrefix(r.URL.Path, "/rest/api/2/issue/") && r.Method == http.MethodGet:
		reply(404, map[string]any{"errorMessages": []string{"Issue does not exist or you do not have permission to see it."}})
	case r.URL.Path == "/rest/api/2/issue" && r.Method == http.MethodPost:
		var body struct{ Fields map[string]any }
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Fields["issuetype"].(map[string]any)["name"] == "Nope" {
			reply(400, map[string]any{"errors": map[string]string{"issuetype": "Specify a valid issue type"}})
			return
		}
		f.created = append(f.created, body.Fields)
		reply(201, map[string]string{"key": fmt.Sprintf("ABC-%d", 10+len(f.created))})
	case r.URL.Path == "/rest/api/3/search/jql" && f.noV3Search:
		reply(404, map[string]any{})
	case r.URL.Path == "/rest/api/3/search/jql" || r.URL.Path == "/rest/api/2/search":
		var body struct{ JQL string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		if !strings.Contains(body.JQL, `project = "ABC" AND reporter = currentUser()`) {
			reply(400, map[string]any{"errorMessages": []string{"bad jql " + body.JQL}})
			return
		}
		var issues []map[string]any
		for i, fields := range f.created {
			issues = append(issues, map[string]any{"key": fmt.Sprintf("ABC-%d", 11+i), "fields": map[string]any{"summary": fields["summary"]}})
		}
		reply(200, map[string]any{"issues": issues})
	default:
		reply(404, map[string]any{})
	}
}

func newFake(t *testing.T, email string) (*fakeJira, Client) {
	t.Helper()
	fake := &fakeJira{}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	return fake, New(server.URL+"/", email, "secret-token")
}

func TestConfigured(t *testing.T) {
	for _, c := range []Client{New("", "a@b.c", "t"), New("https://x.atlassian.net", "a@b.c", "")} {
		if err := c.Configured(); !errors.Is(err, entity.ErrJiraUnavailable) || !strings.Contains(err.Error(), EnvToken) {
			t.Fatalf("Configured = %v", err)
		}
	}
	if err := New("http://jira.example.com", "a@b.c", "t").Configured(); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("plain http to a remote host was accepted: %v", err)
	}
	if err := New("https://x.atlassian.net/", "a@b.c", "t").Configured(); err != nil {
		t.Fatal(err)
	}
	// Unconfigured calls fail before any request.
	if _, err := New("", "", "").ReadIssue(context.Background(), "ABC-1"); !errors.Is(err, entity.ErrJiraUnavailable) {
		t.Fatalf("ReadIssue = %v", err)
	}
}

func TestReadIssueAndProjects(t *testing.T) {
	fake, client := newFake(t, "pat@example.com")
	ctx := context.Background()
	account, err := client.Account(ctx)
	if err != nil || account.Name != "Pat" || account.ID != "me-1" {
		t.Fatalf("Account = %+v, %v", account, err)
	}
	if !strings.HasPrefix(fake.auth[0], "Basic ") {
		t.Fatalf("Cloud auth = %q", fake.auth[0])
	}
	projects, err := client.Projects(ctx)
	if err != nil || len(projects) != 3 || projects[0].Key != "ABC" || projects[2].Key != "ZED" {
		t.Fatalf("Projects = %+v, %v", projects, err)
	}
	if _, err := client.AddComment(ctx, "ABC-1", "first"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.AddComment(ctx, "ABC-1", "second"); err != nil {
		t.Fatal(err)
	}
	text, err := client.ReadIssue(ctx, "ABC-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# ABC-1: Login fails", "/browse/ABC-1", "**Type:** Bug", "**Status:** To Do",
		"**Assignee:** Unassigned", "**Labels:** auth", "Steps to reproduce", "## Comments (2)"} {
		if !strings.Contains(text, want) {
			t.Fatalf("issue text lacks %q:\n%s", want, text)
		}
	}
	if strings.Index(text, "first") > strings.Index(text, "second") {
		t.Fatalf("comments are not oldest first:\n%s", text)
	}
	if _, err := client.ReadIssue(ctx, "ABC-404"); err == nil || !strings.Contains(err.Error(), "ABC-404 was not found") {
		t.Fatalf("missing issue = %v", err)
	}
	for _, header := range fake.auth {
		if strings.Contains(header, "secret-token") {
			t.Fatal("the token was sent in clear text instead of basic auth")
		}
	}
}

func TestCreateIssueFindAndComment(t *testing.T) {
	fake, client := newFake(t, "")
	ctx := context.Background()
	created, err := client.CreateIssue(ctx, "ABC", entity.NewJiraIssue{Summary: "Fix login", Description: "Details", Type: "Bug", Labels: []string{"ai"}})
	if err != nil || created.Key != "ABC-11" || !strings.HasSuffix(created.URL, "/browse/ABC-11") {
		t.Fatalf("CreateIssue = %+v, %v", created, err)
	}
	if fake.auth[0] != "Bearer secret-token" {
		t.Fatalf("Data Center auth = %q", fake.auth[0])
	}
	fields := fake.created[0]
	if fields["summary"] != "Fix login" || fields["description"] != "Details" || fields["project"].(map[string]any)["key"] != "ABC" {
		t.Fatalf("created fields = %v", fields)
	}
	if _, err := client.CreateIssue(ctx, "ABC", entity.NewJiraIssue{Summary: "x", Type: "Nope"}); err == nil ||
		!strings.Contains(err.Error(), "issuetype: Specify a valid issue type") {
		t.Fatalf("invalid type = %v", err)
	}

	found, ok, err := client.FindIssue(ctx, "ABC", "Fix login")
	if err != nil || !ok || found.Key != "ABC-11" {
		t.Fatalf("FindIssue = %+v, %v, %v", found, ok, err)
	}
	if _, ok, err := client.FindIssue(ctx, "ABC", "Fix log"); err != nil || ok {
		t.Fatalf("FindIssue matched a different summary: %v, %v", ok, err)
	}
	fake.noV3Search = true
	if _, ok, err := client.FindIssue(ctx, "ABC", "Fix login"); err != nil || !ok {
		t.Fatalf("FindIssue on Data Center = %v, %v", ok, err)
	}

	comment, err := client.AddComment(ctx, "ABC-1", "Looks good")
	if err != nil || !strings.Contains(comment.URL, "focusedCommentId=100") {
		t.Fatalf("AddComment = %+v, %v", comment, err)
	}
	if found, ok, err := client.FindComment(ctx, "ABC-1", "Looks good\n"); err != nil || !ok || found.URL != comment.URL {
		t.Fatalf("FindComment = %+v, %v, %v", found, ok, err)
	}
	if _, ok, err := client.FindComment(ctx, "ABC-1", "Other"); err != nil || ok {
		t.Fatalf("FindComment matched other text: %v, %v", ok, err)
	}
}

func TestRejectedCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	_, err := New(server.URL, "pat@example.com", "wrong").Account(context.Background())
	if !errors.Is(err, entity.ErrJiraUnavailable) || !strings.Contains(err.Error(), EnvToken) || strings.Contains(err.Error(), "wrong") {
		t.Fatalf("Account = %v", err)
	}
}
