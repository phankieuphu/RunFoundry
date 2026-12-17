package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"runfoundry/internal/domain/ports"
)

func TestRequireAuthToken(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	protected := requireAuthToken("secret-token-123", inner)

	// Missing token on /api/* is rejected.
	rec := httptest.NewRecorder()
	protected.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/info", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d, want 401", rec.Code)
	}

	// Valid Bearer token succeeds.
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/info", nil)
	req.Header.Set("Authorization", "Bearer secret-token-123")
	protected.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid bearer status = %d, want 200", rec.Code)
	}

	// Non-API UI routes remain accessible so the SPA shell can load.
	rec = httptest.NewRecorder()
	protected.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("SPA route status = %d, want 200", rec.Code)
	}
}

func TestListProvidersEndpoint(t *testing.T) {
	h := New("127.0.0.1:7340", Options{
		ProviderStatus: func(context.Context) []ports.ProviderStatus {
			return []ports.ProviderStatus{
				{
					ProviderDescriptor: ports.ProviderDescriptor{
						ID:          "claude",
						Name:        "Claude Code",
						Kind:        ports.ProviderKindCLI,
						Implemented: true,
					},
					Available: true,
					Status:    "Demo mode",
				},
			}
		},
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7340/api/providers", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/providers status = %d, want 200", rec.Code)
	}
	var got []ports.ProviderStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(got) != 1 || got[0].ID != "claude" || !got[0].Available {
		t.Fatalf("unexpected providers payload: %+v", got)
	}
}

func TestDetectAgentSetupEndpoint(t *testing.T) {
	h := New("127.0.0.1:7340", Options{
		Live: true,
		ProviderStatus: func(context.Context) []ports.ProviderStatus {
			return []ports.ProviderStatus{
				{
					ProviderDescriptor: ports.ProviderDescriptor{
						ID:          "claude",
						Name:        "Claude Code",
						Kind:        ports.ProviderKindCLI,
						Implemented: true,
					},
					Available: true,
					Version:   "2.1.0",
					Status:    "Signed in",
				},
				{
					ProviderDescriptor: ports.ProviderDescriptor{
						ID:          "codex",
						Name:        "OpenAI Codex CLI",
						Kind:        ports.ProviderKindCLI,
						Implemented: true,
					},
					Available: false,
					Error:     "codex not found in PATH",
				},
			}
		},
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7340/api/agent-setup/detect", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/agent-setup/detect status = %d, want 200", rec.Code)
	}
	var got agentSetupDetectJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.OS == "" || got.Arch == "" || got.Platform == "" {
		t.Fatalf("missing host platform metadata: %+v", got)
	}
	if !got.Live || got.CheckedAt.IsZero() {
		t.Fatalf("unexpected live/checkedAt metadata: %+v", got)
	}
	if len(got.Providers) != 2 || !got.Providers[0].Available || got.Providers[1].Available {
		t.Fatalf("unexpected providers detection result: %+v", got.Providers)
	}
}

func TestNormalizePlatform(t *testing.T) {
	cases := map[string]string{
		"darwin":  "macos",
		"windows": "windows",
		"linux":   "linux",
		"freebsd": "linux",
	}
	for goos, want := range cases {
		if got := normalizePlatform(goos); got != want {
			t.Errorf("normalizePlatform(%q) = %q, want %q", goos, got, want)
		}
	}
}
