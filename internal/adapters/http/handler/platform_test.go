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
