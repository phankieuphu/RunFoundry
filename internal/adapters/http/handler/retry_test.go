package handler

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"runfoundry/internal/adapters/signal"
	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// retryRecorder records retry calls and answers with err.
type retryRecorder struct {
	ports.RunService
	calls []string
	err   error
}

func (r *retryRecorder) Retry(id string) error {
	r.calls = append(r.calls, "retry "+id)
	return r.err
}

func (r *retryRecorder) RetryStep(id, step string, resendSignal bool) error {
	r.calls = append(r.calls, fmt.Sprintf("step %s %s %v", id, step, resendSignal))
	return r.err
}

func TestRetryPassesResendConfirmation(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  string
	}{
		{"", "retry r1"},
		{"?step=notify", "step r1 notify false"},
		{"?step=notify&resendSignal=false", "step r1 notify false"},
		{"?step=notify&resendSignal=true", "step r1 notify true"},
		{"?step=a%2Fnotify&resendSignal=true", "step r1 a/notify true"},
	} {
		runs := &retryRecorder{}
		h := New("127.0.0.1:7340", Options{Runs: runs})
		recorder, _ := doJSON(t, h, http.MethodPost, "/api/runs/r1/retry"+tc.query, "")
		if recorder.Code != http.StatusNoContent || len(runs.calls) != 1 || runs.calls[0] != tc.want {
			t.Errorf("%q: status %d, calls %v, want %q", tc.query, recorder.Code, runs.calls, tc.want)
		}
	}
}

// A resend confirmation that cannot be read, or that names no step, is
// refused before the service is called.
func TestRetryRejectsBadResendConfirmation(t *testing.T) {
	for _, query := range []string{
		"?step=notify&resendSignal=1",
		"?step=notify&resendSignal=TRUE",
		"?step=notify&resendSignal=",
		"?step=notify&resendSignal=true&resendSignal=false",
		"?resendSignal=true",
	} {
		runs := &retryRecorder{}
		h := New("127.0.0.1:7340", Options{Runs: runs})
		recorder, body := doJSON(t, h, http.MethodPost, "/api/runs/r1/retry"+query, "")
		if recorder.Code != http.StatusBadRequest || len(runs.calls) != 0 || body["error"] == "" {
			t.Errorf("%q: status %d, calls %v, body %v", query, recorder.Code, runs.calls, body)
		}
	}
}

// A retry that could send a Signal message twice answers 409 with the JSON
// error envelope; other run errors keep their usual statuses.
func TestRetryErrorStatuses(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
	}{
		{fmt.Errorf("%w: Signal step \"notify\" already sent its message", entity.ErrSignalResendUnconfirmed), http.StatusConflict},
		{fmt.Errorf("%w: Signal step \"notify\" may already have sent its message", entity.ErrState), http.StatusConflict},
		{entity.ErrBusy, http.StatusConflict},
		{fmt.Errorf("%w: run has no step", entity.ErrInvalid), http.StatusBadRequest},
		{entity.ErrNotFound, http.StatusNotFound},
		{fmt.Errorf("%w: not connected", entity.ErrSignalUnavailable), http.StatusServiceUnavailable},
	} {
		runs := &retryRecorder{err: tc.err}
		h := New("127.0.0.1:7340", Options{Runs: runs})
		recorder, body := doJSON(t, h, http.MethodPost, "/api/runs/r1/retry?step=notify", "")
		if recorder.Code != tc.want || body["error"] != tc.err.Error() {
			t.Errorf("%v: status %d body %v, want %d", tc.err, recorder.Code, body, tc.want)
		}
	}
}

// The Signal endpoints and the retry endpoint require the auth token when
// one is set.
func TestSignalEndpointsRequireToken(t *testing.T) {
	daemon := newSignalDaemon(t)
	runs := &retryRecorder{}
	h := New("127.0.0.1:7340", Options{Runs: runs, Signal: signal.New(daemon.server.URL, ""), Live: true, AuthToken: "secret"})
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/integrations/signal/status", ""},
		{http.MethodGet, "/api/integrations/signal/groups", ""},
		{http.MethodPost, "/api/integrations/signal/test", `{"groupId":"YWJj+/8=","allowWrites":true}`},
		{http.MethodPost, "/api/runs/r1/retry?step=notify&resendSignal=true", ""},
	} {
		recorder, _ := doJSON(t, h, tc.method, tc.path, tc.body)
		if recorder.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without token: %d", tc.method, tc.path, recorder.Code)
		}
	}
	if daemon.sendCount() != 0 || len(runs.calls) != 0 {
		t.Fatalf("unauthorized requests reached the daemon (%d) or the service (%v)", daemon.sendCount(), runs.calls)
	}
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:7340/api/runs/r1/retry?step=notify&resendSignal=true", nil)
	request.Header.Set("Authorization", "Bearer secret")
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNoContent || len(runs.calls) != 1 {
		t.Fatalf("with token: %d, calls %v", recorder.Code, runs.calls)
	}
}
