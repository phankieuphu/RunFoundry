package handler

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"runfoundry/internal/adapters/signal"
	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// signalDaemon is a fake signal-cli HTTP daemon that counts sends.
type signalDaemon struct {
	mu     sync.Mutex
	sends  []map[string]any
	server *httptest.Server
}

func newSignalDaemon(t *testing.T) *signalDaemon {
	t.Helper()
	d := &signalDaemon{}
	d.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/check" {
			return
		}
		var request map[string]any
		_ = json.NewDecoder(r.Body).Decode(&request)
		var result any
		switch request["method"] {
		case "listGroups":
			result = []map[string]any{
				{"id": "ZGVmZw==", "name": "Operations", "isMember": true},
				{"id": "YWJj+/8=", "name": "Engineering", "isMember": true},
				{"id": "YmxvY2s=", "name": "Blocked", "isMember": true, "isBlocked": true},
			}
		case "send":
			d.mu.Lock()
			d.sends = append(d.sends, request["params"].(map[string]any))
			d.mu.Unlock()
			result = map[string]any{"timestamp": 1781600000000, "results": []any{map[string]any{"type": "SUCCESS"}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request["id"], "result": result})
	}))
	t.Cleanup(d.server.Close)
	return d
}

func (d *signalDaemon) sendCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.sends)
}

// signalHandler wires the adapter as the application does: demo mode wraps
// it in signal.DryRun.
func signalHandler(client ports.Signal, live bool) http.Handler {
	if !live {
		client = signal.DryRun{Signal: client}
	}
	return New("127.0.0.1:7340", Options{Signal: client, Live: live})
}

func doJSON(t *testing.T, h http.Handler, method, path, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	request := httptest.NewRequest(method, "http://127.0.0.1:7340"+path, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, request)
	var decoded map[string]any
	_ = json.Unmarshal(recorder.Body.Bytes(), &decoded)
	return recorder, decoded
}

func TestSignalStatus(t *testing.T) {
	daemon := newSignalDaemon(t)
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedURL := "http://" + closed.Addr().String()
	closed.Close()
	for _, test := range []struct {
		name   string
		client *signal.Client
		live   bool
		want   string
	}{
		{"connected live", signal.New(daemon.server.URL, "+15551234567"), true,
			`{"configured":true,"reachable":true,"account":"+••••4567","liveWritesEnabled":true}`},
		{"connected demo", signal.New(daemon.server.URL, "+15551234567"), false,
			`{"configured":true,"reachable":true,"account":"+••••4567","liveWritesEnabled":false}`},
		{"unconfigured", signal.New("", ""), true,
			`{"configured":false,"reachable":false,"account":"","liveWritesEnabled":false}`},
		{"unreachable", signal.New(closedURL, "+15551234567"), true,
			`{"configured":true,"reachable":false,"account":"+••••4567","liveWritesEnabled":false}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder, _ := doJSON(t, signalHandler(test.client, test.live), http.MethodGet, "/api/integrations/signal/status", "")
			if recorder.Code != http.StatusOK || strings.TrimSpace(recorder.Body.String()) != test.want {
				t.Fatalf("status %d: %s, want %s", recorder.Code, recorder.Body.String(), test.want)
			}
		})
	}
}

func TestSignalGroupsEndpoint(t *testing.T) {
	daemon := newSignalDaemon(t)
	h := signalHandler(signal.New(daemon.server.URL, ""), false)
	recorder, _ := doJSON(t, h, http.MethodGet, "/api/integrations/signal/groups", "")
	want := `[{"id":"YWJj+/8=","name":"Engineering"},{"id":"ZGVmZw==","name":"Operations"}]`
	if recorder.Code != http.StatusOK || strings.TrimSpace(recorder.Body.String()) != want {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	recorder, body := doJSON(t, signalHandler(signal.New("", ""), true), http.MethodGet, "/api/integrations/signal/groups", "")
	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(body["error"].(string), "SIGNAL_CLI_URL") {
		t.Fatalf("unconfigured: %d %v", recorder.Code, body)
	}
}

func TestSignalTestWriteMatrix(t *testing.T) {
	for _, test := range []struct {
		name  string
		live  bool
		body  string
		sends int
	}{
		{"demo preview", false, `{"groupId":"YWJj+/8="}`, 0},
		{"demo confirmed", false, `{"groupId":"YWJj+/8=","allowWrites":true}`, 0},
		{"live preview", true, `{"groupId":"YWJj+/8=","allowWrites":false}`, 0},
		{"live confirmed", true, `{"groupId":"YWJj+/8=","allowWrites":true}`, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			daemon := newSignalDaemon(t)
			h := signalHandler(signal.New(daemon.server.URL, "+15551234567"), test.live)
			recorder, body := doJSON(t, h, http.MethodPost, "/api/integrations/signal/test", test.body)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
			}
			if daemon.sendCount() != test.sends {
				t.Fatalf("sends = %d, want %d", daemon.sendCount(), test.sends)
			}
			wantTimestamp := 0.0
			if test.sends == 1 {
				wantTimestamp = 1781600000000
			}
			if body["target"] != "YWJj+/8=" || body["dryRun"] != (test.sends == 0) || body["timestamp"] != wantTimestamp {
				t.Fatalf("body = %v", body)
			}
			if test.sends == 1 {
				params := daemon.sends[0]
				if params["groupId"] != "YWJj+/8=" || params["message"] != signalTestMessage {
					t.Fatalf("sent params = %v", params)
				}
			}
		})
	}
}

func TestSignalTestRejectsBadRequests(t *testing.T) {
	daemon := newSignalDaemon(t)
	h := signalHandler(signal.New(daemon.server.URL, ""), true)
	for _, test := range []struct {
		body string
		code int
	}{
		{`{}`, http.StatusBadRequest},
		{`{"groupId":"not base64!","allowWrites":true}`, http.StatusBadRequest},
		{`{"groupId":"YmxvY2s=","allowWrites":true}`, http.StatusBadRequest}, // blocked group
		{`{"groupId":"bm9wZQ==","allowWrites":true}`, http.StatusBadRequest}, // not a member
		{`{"groupId":"YWJj+/8=","message":"custom text"}`, http.StatusBadRequest},
		{`{"recipient":"+15559876543"}`, http.StatusBadRequest},
		{`not json`, http.StatusBadRequest},
	} {
		recorder, _ := doJSON(t, h, http.MethodPost, "/api/integrations/signal/test", test.body)
		if recorder.Code != test.code {
			t.Errorf("%s: status %d, want %d", test.body, recorder.Code, test.code)
		}
	}
	if daemon.sendCount() != 0 {
		t.Fatalf("bad requests sent %d messages", daemon.sendCount())
	}
	recorder, _ := doJSON(t, signalHandler(signal.New("", ""), true), http.MethodPost, "/api/integrations/signal/test",
		`{"groupId":"YWJj+/8=","allowWrites":true}`)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured: status %d", recorder.Code)
	}
}

func TestSignalErrorMapping(t *testing.T) {
	recorder := httptest.NewRecorder()
	signalError(recorder, contextDeadlineUnknown())
	if recorder.Code != http.StatusGatewayTimeout || !strings.Contains(recorder.Body.String(), "duplicate") {
		t.Fatalf("unknown timeout: %d %s", recorder.Code, recorder.Body.String())
	}
}

// contextDeadlineUnknown is the error of a send that timed out after the
// daemon received it, produced by the real adapter.
func contextDeadlineUnknown() error {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := signal.New(server.URL, "").Send(ctx, entity.SignalMessage{GroupID: "YWJjZA==", Message: "x"})
	return err
}

// startRecorder records the input of a started run.
type startRecorder struct {
	ports.RunService
	input entity.RunInput
}

func (s *startRecorder) StartWith(_ entity.Definition, input entity.RunInput) (string, error) {
	s.input = input
	return "run-1", nil
}

type oneWorkflow struct{ ports.WorkflowService }

func (oneWorkflow) Get(string) (entity.Definition, error) {
	return entity.Definition{Version: 1, ID: "notify"}, nil
}

func TestStartRunPassesSignalInputs(t *testing.T) {
	runs := &startRecorder{}
	h := New("127.0.0.1:7340", Options{Runs: runs, Workflows: oneWorkflow{}})
	recorder, _ := doJSON(t, h, http.MethodPost, "/api/runs",
		`{"workflow":"notify","inputs":{"brief":"b"},"signalGroups":{"notify":"YWJj+/8="},"signalAllowWrites":true}`)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	if runs.input.SignalGroups["notify"] != "YWJj+/8=" || !runs.input.SignalAllowWrites {
		t.Fatalf("input = %+v", runs.input)
	}
	// Both fields are optional and default to no groups and no writes.
	recorder, _ = doJSON(t, h, http.MethodPost, "/api/runs", `{"workflow":"notify","inputs":{"brief":"b"}}`)
	if recorder.Code != http.StatusCreated || runs.input.SignalGroups != nil || runs.input.SignalAllowWrites {
		t.Fatalf("status %d, input = %+v", recorder.Code, runs.input)
	}
}
