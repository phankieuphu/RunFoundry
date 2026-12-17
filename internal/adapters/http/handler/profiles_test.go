package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"runfoundry/internal/adapters/profiles"
	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
	"runfoundry/internal/domain/services"
)

func TestProfileEndpoints(t *testing.T) {
	dir := t.TempDir()
	manager := services.NewProfileService(profiles.New(filepath.Join(dir, "profiles.json")), []string{"claude", "codex"})
	h := New("127.0.0.1:7340", Options{
		Profiles: manager,
		ProfileStatus: func(_ context.Context, profile entity.ProviderProfile) ports.ProfileStatus {
			return ports.ProfileStatus{Available: true, SignIn: "sign in " + profile.ConfigDir}
		},
	})
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:7340"
		req.Header.Set("Content-Type", "application/json")
		h.ServeHTTP(rec, req)
		return rec
	}

	configDir := filepath.Join(dir, "claude-work")
	if rec := do(http.MethodPut, "/api/profiles/claude/work", `{"configDir":"`+configDir+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("save status %d: %s", rec.Code, rec.Body)
	}
	if rec := do(http.MethodPut, "/api/profiles/claude/bad%20name", `{"configDir":"`+configDir+`"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad name status %d: %s", rec.Code, rec.Body)
	}
	rec := do(http.MethodGet, "/api/profiles", "")
	var listed []entity.ProviderProfile
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil || len(listed) != 1 || listed[0].ConfigDir != configDir {
		t.Fatalf("list %d %s (%v)", rec.Code, rec.Body, err)
	}
	rec = do(http.MethodGet, "/api/profiles/claude/work/status", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "sign in "+configDir) {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if rec := do(http.MethodGet, "/api/profiles/claude/nope/status", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("missing profile status %d", rec.Code)
	}
	if rec := do(http.MethodDelete, "/api/profiles/claude/work", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete status %d: %s", rec.Code, rec.Body)
	}
	if rec := do(http.MethodDelete, "/api/profiles/claude/work", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("second delete status %d", rec.Code)
	}
}
