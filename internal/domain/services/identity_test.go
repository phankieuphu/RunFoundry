package services

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// memoryProfiles is an in-memory ports.Profiles.
type memoryProfiles struct {
	mu       sync.Mutex
	profiles []entity.ProviderProfile
}

func (m *memoryProfiles) List() ([]entity.ProviderProfile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]entity.ProviderProfile(nil), m.profiles...), nil
}

func (m *memoryProfiles) Get(provider, name string) (entity.ProviderProfile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.profiles {
		if p.Provider == provider && p.Name == name {
			return p, nil
		}
	}
	return entity.ProviderProfile{}, entity.ErrProfileNotFound
}

func (m *memoryProfiles) Save(profile entity.ProviderProfile) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.profiles = append(m.profiles, profile)
	return nil
}

func (m *memoryProfiles) Delete(provider, name string) error { return nil }

// envRecorder answers with a fixed text and records the env and profile of each call.
type envRecorder struct {
	mu       sync.Mutex
	env      []map[string]string
	profiles []string
	sessions []string
}

func (r *envRecorder) Generate(ctx context.Context, prompt string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.env = append(r.env, ports.EnvOf(ctx))
	r.profiles = append(r.profiles, ports.ProfileName(ctx))
	r.sessions = append(r.sessions, ports.ResumeSession(ctx))
	if record := ports.SessionRecorder(ctx); record != nil {
		record("sess-1")
	}
	if len(r.env) == 1 && strings.Contains(prompt, "fail first") {
		return "", errors.New("boom")
	}
	return "ok", nil
}

func newIdentityService(t *testing.T, providers map[string]ports.Provider) (*RunService, *fakeGitHub) {
	t.Helper()
	service := newRetryService(t, providers)
	service.profiles = &memoryProfiles{profiles: []entity.ProviderProfile{
		{Provider: "claude", Name: "work", ConfigDir: "/cfg/claude-work"},
		{Provider: "claude", Name: "personal", ConfigDir: "/cfg/claude-personal"},
		{Provider: "codex", Name: "work", ConfigDir: "/cfg/codex-work"},
	}}
	gh := &fakeGitHub{}
	service.github = gh
	return service, gh
}

func TestStepsRunAsTheirProfileAndGitHubAccount(t *testing.T) {
	claude, codex := &envRecorder{}, &envRecorder{}
	service, _ := newIdentityService(t, map[string]ports.Provider{"claude": claude, "codex": codex})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "a", Provider: "claude", Prompt: "x"},
		{ID: "b", Provider: "claude", Prompt: "y", Profile: "personal", GitHubAccount: "work-bot"},
		{ID: "c", Provider: "codex", Prompt: "z"},
	}}
	id, err := service.StartWith(def, entity.RunInput{Brief: "brief", GitHubAccount: "octo",
		Profiles: map[string]string{"claude": "work"}})
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, finished)
	if run.State != entity.Succeeded {
		t.Fatalf("state %s", run.State)
	}
	if claude.env[0]["CLAUDE_CONFIG_DIR"] != "/cfg/claude-work" || claude.env[0]["GH_TOKEN"] != "token-of-octo" ||
		claude.profiles[0] != "work" {
		t.Fatalf("step a ran with %v as %q", claude.env[0], claude.profiles[0])
	}
	if claude.env[1]["CLAUDE_CONFIG_DIR"] != "/cfg/claude-personal" || claude.env[1]["GITHUB_TOKEN"] != "token-of-work-bot" {
		t.Fatalf("step b ran with %v", claude.env[1])
	}
	// codex has no run profile: its default account, with the run's GitHub account.
	if _, ok := codex.env[0]["CODEX_HOME"]; ok || codex.env[0]["GH_TOKEN"] != "token-of-octo" || codex.profiles[0] != "" {
		t.Fatalf("step c ran with %v as %q", codex.env[0], codex.profiles[0])
	}
	if run.Attempts[0].Profile != "work" || run.Attempts[1].Profile != "personal" || run.Attempts[2].Profile != "" {
		t.Fatalf("attempt profiles %q %q %q", run.Attempts[0].Profile, run.Attempts[1].Profile, run.Attempts[2].Profile)
	}
}

func TestResumedSessionKeepsItsProfile(t *testing.T) {
	claude := &envRecorder{}
	service, _ := newIdentityService(t, map[string]ports.Provider{"claude": claude})
	retries := 1
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "a", Provider: "claude", Prompt: "fail first", Retries: &retries},
	}}
	id, err := service.StartWith(def, entity.RunInput{Brief: "brief", Profiles: map[string]string{"claude": "work"}})
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, finished)
	if run.State != entity.Succeeded || len(claude.env) != 2 {
		t.Fatalf("state %s after %d calls", run.State, len(claude.env))
	}
	if claude.sessions[1] != "sess-1" || claude.env[1]["CLAUDE_CONFIG_DIR"] != "/cfg/claude-work" {
		t.Fatalf("retry resumed %q with %v", claude.sessions[1], claude.env[1])
	}
}

func TestGitHubStepsUseTheRunAccount(t *testing.T) {
	service, gh := newIdentityService(t, map[string]ports.Provider{"claude": &envRecorder{}})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "issue", Provider: entity.ProviderGitHub, Action: entity.ActionCreateIssue, Repo: "o/r", Title: "t"},
		{ID: "issue2", Provider: entity.ProviderGitHub, Action: entity.ActionCreateIssue, Repo: "o/r", Title: "t2",
			GitHubAccount: "work-bot"},
	}}
	id, err := service.StartWith(def, entity.RunInput{Brief: "brief", GitHubAccount: "octo"})
	if err != nil {
		t.Fatal(err)
	}
	if run := waitRun(t, service, id, finished); run.State != entity.Succeeded {
		t.Fatalf("state %s", run.State)
	}
	gh.mu.Lock()
	defer gh.mu.Unlock()
	if strings.Join(gh.accounts, ",") != "octo,work-bot" {
		t.Fatalf("GitHub calls ran as %q", gh.accounts)
	}
}

func TestUnknownProfilesAreRejectedAtStart(t *testing.T) {
	service, _ := newIdentityService(t, map[string]ports.Provider{"claude": &envRecorder{}, "codex": &envRecorder{}})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "a", Provider: "claude", Prompt: "x"}}}
	if _, err := service.StartWith(def, entity.RunInput{Brief: "b", Profiles: map[string]string{"codex": "nope"}}); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("unknown run profile: %v", err)
	}
	def.Steps[0].Profile = "home"
	if _, err := service.StartWith(def, entity.RunInput{Brief: "b"}); err == nil || !strings.Contains(err.Error(), `step "a" uses claude profile "home"`) {
		t.Fatalf("unknown step profile: %v", err)
	}
	def.Steps[0].Profile = "work"
	if _, err := service.StartWith(def, entity.RunInput{Brief: "b", GitHubAccount: "bad login!"}); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("bad account: %v", err)
	}
}

func TestProfileServiceChecksAndCreatesTheConfigFolder(t *testing.T) {
	store := &memoryProfiles{}
	service := NewProfileService(store, []string{"claude", "codex", "antigravity"})
	dir := filepath.Join(t.TempDir(), "claude-work")
	saved, err := service.Save(entity.ProviderProfile{Provider: "claude", Name: "work", ConfigDir: dir + "/"})
	if err != nil {
		t.Fatal(err)
	}
	if saved.ConfigDir != dir {
		t.Fatalf("config dir %q", saved.ConfigDir)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("config folder not created: %v", err)
	}
	home, _ := os.UserHomeDir()
	for _, bad := range []entity.ProviderProfile{
		{Provider: "nope", Name: "x", ConfigDir: dir},
		{Provider: "claude", Name: "bad name", ConfigDir: dir},
		{Provider: "claude", Name: "x", ConfigDir: "relative/dir"},
		{Provider: "claude", Name: "x"},
		{Provider: "antigravity", Name: "x", ConfigDir: filepath.Join(home, ".agy-x")},
		{Provider: "codex", Name: "x", Env: map[string]string{"BAD-NAME": "1"}},
	} {
		if _, err := service.Save(bad); !errors.Is(err, entity.ErrInvalid) {
			t.Errorf("Save(%+v) = %v, want ErrInvalid", bad, err)
		}
	}
	if _, err := service.Save(entity.ProviderProfile{Provider: "antigravity", Name: "x", Env: map[string]string{"HOME": dir}}); err != nil {
		t.Fatalf("env-only profile: %v", err)
	}
}
