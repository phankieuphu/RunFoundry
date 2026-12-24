package handler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// fakeSupervision answers like the service would for one run.
type fakeSupervision struct {
	view      entity.SupervisionView
	created   bool
	err       error
	principal string
	revision  int64
}

func (f *fakeSupervision) Status(_ context.Context, principal, _ string) (entity.SupervisionView, error) {
	f.principal = principal
	return f.view, f.err
}

func (f *fakeSupervision) Activate(_ context.Context, principal, _ string) (entity.SupervisionView, bool, error) {
	f.principal = principal
	return f.view, f.created, f.err
}

func (f *fakeSupervision) Retry(_ context.Context, principal, _ string, revision int64) (entity.SupervisionView, error) {
	f.principal, f.revision = principal, revision
	return f.view, f.err
}

func doAuthorized(t *testing.T, h http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, "http://127.0.0.1:7340"+path, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Authorization", "Bearer "+token)
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, request)
	return recorder
}

var starting = entity.SupervisionView{RunID: "run-1042", SessionID: "cde76dc9-441e-4858-8b80-12cb70d7d203",
	Status: entity.SupervisionStarting, Reason: entity.ReasonAlreadyRequested, Revision: 1,
	UpdatedAt: time.Date(2026, 12, 24, 8, 10, 0, 0, time.UTC)}

func TestSuperviseResponses(t *testing.T) {
	for _, tc := range []struct {
		name    string
		fake    *fakeSupervision
		body    string
		status  int
		code    string
		session string
	}{
		{"new session", &fakeSupervision{view: starting, created: true}, "{}", http.StatusAccepted, "", starting.SessionID},
		{"empty body", &fakeSupervision{view: starting, created: true}, "", http.StatusAccepted, "", starting.SessionID},
		{"repeated", &fakeSupervision{view: starting}, "{}", http.StatusOK, "", starting.SessionID},
		{"completed run", &fakeSupervision{err: entity.ErrRunNotEligible}, "{}", http.StatusConflict, codeRunNotEligible, ""},
		{"missing run", &fakeSupervision{err: entity.ErrNotFound}, "{}", http.StatusNotFound, codeRunNotFound, ""},
		{"no supervisor provider", &fakeSupervision{err: entity.ErrProviderUnavailable}, "{}", http.StatusServiceUnavailable, codeProviderUnavailable, ""},
		{"forbidden", &fakeSupervision{err: entity.ErrForbidden}, "{}", http.StatusForbidden, codeForbidden, ""},
		{"unknown field", &fakeSupervision{view: starting}, `{"x":1}`, http.StatusBadRequest, codeInvalidRequest, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := signedIn(New("127.0.0.1:7340", Options{Runs: &modelStartRecorder{}, Supervision: tc.fake, LocalSessionKey: testSessionKey}))
			recorder, body := doJSON(t, h, http.MethodPost, "/api/runs/run-1042/supervise", tc.body)
			if recorder.Code != tc.status || (tc.code != "" && body["code"] != tc.code) {
				t.Fatalf("%d %s", recorder.Code, recorder.Body)
			}
			if tc.session != "" && (body["sessionId"] != tc.session || body["status"] != "starting" || body["reason"] != "ALREADY_REQUESTED") {
				t.Fatalf("body %s", recorder.Body)
			}
		})
	}
}

func TestSuperviseRejectsCrossOriginBrowserRequest(t *testing.T) {
	fake := &fakeSupervision{view: starting, created: true}
	h := signedIn(New("127.0.0.1:7340", Options{Runs: &modelStartRecorder{}, Supervision: fake, LocalSessionKey: testSessionKey}))
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:7340/api/runs/run-1042/supervise", strings.NewReader("{}"))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden || fake.principal != "" {
		t.Fatalf("cross-site: %d, principal %q", recorder.Code, fake.principal)
	}
}

// Without the session cookie the handler passes no principal, which the
// supervision service refuses for Activate and Retry.
func TestSuperviseWithoutSessionHasNoPrincipal(t *testing.T) {
	fake := &fakeSupervision{err: entity.ErrUnauthenticated}
	h := New("127.0.0.1:7340", Options{Runs: &modelStartRecorder{}, Supervision: fake, LocalSessionKey: testSessionKey})
	recorder, body := doJSON(t, h, http.MethodPost, "/api/runs/run-1042/supervise", "{}")
	if recorder.Code != http.StatusUnauthorized || body["code"] != codeUnauthorized || fake.principal != "" {
		t.Fatalf("%d %s (principal %q)", recorder.Code, recorder.Body, fake.principal)
	}
}

func TestSupervisionStatusAndRetry(t *testing.T) {
	inactive := &fakeSupervision{view: entity.SupervisionView{RunID: "run-1042", Status: entity.SupervisionInactive, Eligible: true}}
	h := signedIn(New("127.0.0.1:7340", Options{Runs: &modelStartRecorder{}, Supervision: inactive, LocalSessionKey: testSessionKey}))
	recorder, _ := doJSON(t, h, http.MethodGet, "/api/runs/run-1042/supervision", "")
	want := `{"runId":"run-1042","sessionId":null,"status":"inactive","eligible":true,"reason":null,"revision":0,"updatedAt":null}`
	if recorder.Code != http.StatusOK || strings.TrimSpace(recorder.Body.String()) != want || inactive.principal != entity.LocalPrincipal {
		t.Fatalf("%d %s (principal %q)", recorder.Code, recorder.Body, inactive.principal)
	}

	retry := &fakeSupervision{view: starting}
	h = signedIn(New("127.0.0.1:7340", Options{Runs: &modelStartRecorder{}, Supervision: retry, LocalSessionKey: testSessionKey}))
	recorder, _ = doJSON(t, h, http.MethodPost, "/api/runs/run-1042/supervision/retry", `{"expectedRevision":3}`)
	if recorder.Code != http.StatusAccepted || retry.revision != 3 {
		t.Fatalf("retry: %d %s %d", recorder.Code, recorder.Body, retry.revision)
	}
	for _, body := range []string{`{}`, `{"expectedRevision":0}`, ``} {
		recorder, decoded := doJSON(t, h, http.MethodPost, "/api/runs/run-1042/supervision/retry", body)
		if recorder.Code != http.StatusBadRequest && recorder.Code != http.StatusUnsupportedMediaType || decoded["code"] != codeInvalidRequest {
			t.Errorf("%q: %d %s", body, recorder.Code, recorder.Body)
		}
	}
	stale := &fakeSupervision{err: entity.ErrStaleRevision}
	h = signedIn(New("127.0.0.1:7340", Options{Runs: &modelStartRecorder{}, Supervision: stale, LocalSessionKey: testSessionKey}))
	recorder, decoded := doJSON(t, h, http.MethodPost, "/api/runs/run-1042/supervision/retry", `{"expectedRevision":2}`)
	if recorder.Code != http.StatusConflict || decoded["code"] != codeStaleRevision {
		t.Fatalf("stale: %d %s", recorder.Code, recorder.Body)
	}
}

func TestRunIncludesSupervisionAndModels(t *testing.T) {
	runs := &modelStartRecorder{run: entity.Run{ID: "run-1042", State: entity.Running, Definition: entity.Definition{ID: "w"},
		SelectedModelID: "claude:opus", EffectiveModels: map[string]string{"planning": "claude:opus"}}}
	h := signedIn(New("127.0.0.1:7340", Options{Runs: runs, Supervision: &fakeSupervision{view: starting}, LocalSessionKey: testSessionKey}))
	recorder, body := doJSON(t, h, http.MethodGet, "/api/runs/run-1042", "")
	supervision, _ := body["supervision"].(map[string]any)
	if recorder.Code != http.StatusOK || body["selectedModelId"] != "claude:opus" || supervision["sessionId"] != starting.SessionID {
		t.Fatalf("%d %s", recorder.Code, recorder.Body)
	}
}

// watchRecorder sends one snapshot, then closes.
type watchRecorder struct {
	modelStartRecorder
}

func (w *watchRecorder) Watch(context.Context, string) (<-chan entity.Update[entity.Run], error) {
	updates := make(chan entity.Update[entity.Run], 2)
	run := w.run
	updates <- entity.Update[entity.Run]{Snapshot: &run}
	updates <- entity.Update[entity.Run]{Snapshot: &run}
	close(updates)
	return updates, nil
}

var _ ports.RunService = (*watchRecorder)(nil)

func TestRunEventsSendSupervisionUpdatedOnce(t *testing.T) {
	runs := &watchRecorder{modelStartRecorder{run: entity.Run{ID: "run-1042", State: entity.Running, Definition: entity.Definition{ID: "w"}}}}
	server := httptest.NewServer(nil)
	defer server.Close()
	server.Config.Handler = New(strings.TrimPrefix(server.URL, "http://"), Options{Runs: runs, Supervision: &fakeSupervision{view: starting}})
	response, err := http.Get(server.URL + "/api/runs/run-1042/events")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(response.Body)
	body := string(data)
	if strings.Count(body, "event: snapshot") != 2 || strings.Count(body, "event: supervision.updated") != 1 ||
		!strings.Contains(body, `"revision":1`) {
		t.Fatalf("events %d:\n%s", response.StatusCode, body)
	}
}
