package signal

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"runfoundry/internal/domain/entity"
)

// fakeDaemon is a signal-cli HTTP daemon that records JSON-RPC requests.
type fakeDaemon struct {
	mu       sync.Mutex
	requests []map[string]any
	// reply returns the result or error for a request; nil uses defaults.
	reply  func(method string, id any, params map[string]any) any
	server *httptest.Server
}

func newFakeDaemon(t *testing.T) *fakeDaemon {
	t.Helper()
	d := &fakeDaemon{}
	d.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/check":
			w.WriteHeader(http.StatusOK)
			return
		case "/api/v1/rpc":
		default:
			http.NotFound(w, r)
			return
		}
		var request map[string]any
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		d.mu.Lock()
		d.requests = append(d.requests, request)
		reply := d.reply
		d.mu.Unlock()
		params, _ := request["params"].(map[string]any)
		method, _ := request["method"].(string)
		var body any
		if reply != nil {
			body = reply(method, request["id"], params)
		} else {
			body = defaultReply(method, request["id"])
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(d.server.Close)
	return d
}

func defaultReply(method string, id any) any {
	switch method {
	case "listGroups":
		return map[string]any{"jsonrpc": "2.0", "id": id, "result": []map[string]any{
			{"id": "ZGVmZw==", "name": "Operations", "isMember": true, "isBlocked": false, "members": []any{map[string]any{"number": "+15550000001"}}},
			{"id": "YWJj+/8=", "name": "engineering", "isMember": true, "isBlocked": false, "members": []any{}},
			{"id": "YmxvY2s=", "name": "Blocked", "isMember": true, "isBlocked": true},
			{"id": "bGVmdA==", "name": "Left", "isMember": false, "isBlocked": false},
			{"id": "YWJjZA==", "name": "Engineering", "isMember": true, "isBlocked": false},
		}}
	case "send":
		return map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{
			"timestamp": 1781600000000, "results": []any{map[string]any{"type": "SUCCESS"}}}}
	}
	return map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32601, "message": "Method not found"}}
}

func (d *fakeDaemon) sent() []map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	var sent []map[string]any
	for _, request := range d.requests {
		if request["method"] == "send" {
			sent = append(sent, request)
		}
	}
	return sent
}

func TestConfigured(t *testing.T) {
	for _, test := range []struct {
		url, account string
		ok           bool
	}{
		{"http://127.0.0.1:8080", "", true},
		{" http://127.0.0.1:8080/ ", "+15551234567", true},
		{"https://signal.internal", "", true},
		{"", "", false},
		{"   ", "", false},
		{"ftp://127.0.0.1", "", false},
		{"127.0.0.1:8080", "", false},
		{"http://user:pw@127.0.0.1:8080", "", false},
		{"http://127.0.0.1:8080?x=1", "", false},
		{"http://127.0.0.1:8080", "15551234567", false},
	} {
		err := New(test.url, test.account).Configured()
		if (err == nil) != test.ok {
			t.Errorf("New(%q, %q).Configured() = %v, want ok=%v", test.url, test.account, err, test.ok)
		}
		if err != nil && !errors.Is(err, entity.ErrSignalUnavailable) {
			t.Errorf("error %v does not wrap ErrSignalUnavailable", err)
		}
		if err != nil && strings.Contains(err.Error(), "pw") {
			t.Errorf("error leaks the URL: %v", err)
		}
	}
}

func TestUnconfiguredClientNeverCallsOut(t *testing.T) {
	client := New("", "")
	if err := client.Check(context.Background()); !errors.Is(err, entity.ErrSignalUnavailable) {
		t.Fatalf("Check = %v", err)
	}
	if _, err := client.ListGroups(context.Background()); !errors.Is(err, entity.ErrSignalUnavailable) {
		t.Fatalf("ListGroups = %v", err)
	}
	_, err := client.Send(context.Background(), entity.SignalMessage{GroupID: "YWJjZA==", Message: "hi"})
	if !errors.Is(err, entity.ErrSignalUnavailable) {
		t.Fatalf("Send = %v", err)
	}
}

func TestCheck(t *testing.T) {
	daemon := newFakeDaemon(t)
	if err := New(daemon.server.URL, "").Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	// A closed port is unavailable, not a protocol error.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	if err := New("http://"+address, "").Check(context.Background()); !errors.Is(err, entity.ErrSignalUnavailable) {
		t.Fatalf("Check on a closed port = %v", err)
	}
}

func TestListGroupsFiltersAndSorts(t *testing.T) {
	daemon := newFakeDaemon(t)
	groups, err := New(daemon.server.URL, "+15551234567").ListGroups(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, group := range groups {
		ids = append(ids, group.Name+"="+group.ID)
	}
	want := "Engineering=YWJjZA==,engineering=YWJj+/8=,Operations=ZGVmZw=="
	if got := strings.Join(ids, ","); got != want {
		t.Fatalf("groups = %s, want %s", got, want)
	}
	if groups[2].MemberCount != 1 {
		t.Fatalf("member count = %d", groups[2].MemberCount)
	}
	request := daemon.requests[0]
	if request["jsonrpc"] != "2.0" || request["method"] != "listGroups" {
		t.Fatalf("request = %v", request)
	}
	if params := request["params"].(map[string]any); params["account"] != "+15551234567" {
		t.Fatalf("params = %v", params)
	}
}

func TestListGroupsEmpty(t *testing.T) {
	daemon := newFakeDaemon(t)
	daemon.reply = func(_ string, id any, _ map[string]any) any {
		return map[string]any{"jsonrpc": "2.0", "id": id, "result": []any{}}
	}
	groups, err := New(daemon.server.URL, "").ListGroups(context.Background())
	if err != nil || groups == nil || len(groups) != 0 {
		t.Fatalf("groups = %#v, %v", groups, err)
	}
	if _, has := daemon.requests[0]["params"]; has {
		t.Fatalf("account must be omitted without one: %v", daemon.requests[0])
	}
}

func TestSendToGroupKeepsIDExactly(t *testing.T) {
	daemon := newFakeDaemon(t)
	client := New(daemon.server.URL, "+15551234567")
	sent, err := client.Send(context.Background(), entity.SignalMessage{GroupID: "YWJj+/8=", Message: "Deployed."})
	if err != nil {
		t.Fatal(err)
	}
	if sent.Timestamp != 1781600000000 || sent.Target != "YWJj+/8=" || sent.DryRun {
		t.Fatalf("sent = %+v", sent)
	}
	requests := daemon.sent()
	if len(requests) != 1 {
		t.Fatalf("sends = %d", len(requests))
	}
	params := requests[0]["params"].(map[string]any)
	if params["groupId"] != "YWJj+/8=" || params["message"] != "Deployed." || params["account"] != "+15551234567" {
		t.Fatalf("params = %v", params)
	}
	if _, has := params["recipient"]; has {
		t.Fatalf("group send has a recipient: %v", params)
	}
}

func TestSendToRecipient(t *testing.T) {
	daemon := newFakeDaemon(t)
	_, err := New(daemon.server.URL, "").Send(context.Background(), entity.SignalMessage{Recipient: "+15559876543", Message: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	params := daemon.sent()[0]["params"].(map[string]any)
	recipients, _ := params["recipient"].([]any)
	if len(recipients) != 1 || recipients[0] != "+15559876543" {
		t.Fatalf("params = %v", params)
	}
	if _, has := params["account"]; has {
		t.Fatalf("account must be omitted: %v", params)
	}
}

func TestSendRejectsInvalidMessagesWithoutCallingOut(t *testing.T) {
	daemon := newFakeDaemon(t)
	client := New(daemon.server.URL, "")
	for _, msg := range []entity.SignalMessage{
		{Message: "no destination"},
		{GroupID: "YWJjZA==", Recipient: "+15559876543", Message: "both"},
		{GroupID: "not base64!", Message: "x"},
		{Recipient: "5559876543", Message: "x"},
		{GroupID: "YWJjZA==", Message: "   "},
		{GroupID: "YWJjZA==", Message: strings.Repeat("a", entity.MaxSignalMessageRunes+1)},
		// Attachments must be paths the run service resolved: absolute and clean.
		{GroupID: "YWJjZA==", Message: "x", Attachments: []string{"etc/passwd"}},
		{GroupID: "YWJjZA==", Message: "x", Attachments: []string{"/srv/files/../../etc/passwd"}},
		{GroupID: "YWJjZA==", Message: "x", Attachments: make([]string, entity.MaxSignalAttachments+1)},
	} {
		if _, err := client.Send(context.Background(), msg); !errors.Is(err, entity.ErrInvalid) {
			t.Errorf("Send(%+v) = %v, want ErrInvalid", msg.GroupID+msg.Recipient, err)
		}
	}
	if len(daemon.requests) != 0 {
		t.Fatalf("invalid messages reached the daemon: %d", len(daemon.requests))
	}
}

func TestProtocolFailures(t *testing.T) {
	cases := map[string]func(id any) any{
		"wrong id":      func(any) any { return map[string]any{"jsonrpc": "2.0", "id": 999, "result": map[string]any{}} },
		"wrong version": func(id any) any { return map[string]any{"jsonrpc": "1.0", "id": id, "result": map[string]any{}} },
		"no result":     func(id any) any { return map[string]any{"jsonrpc": "2.0", "id": id} },
		"bad result":    func(id any) any { return map[string]any{"jsonrpc": "2.0", "id": id, "result": "text"} },
	}
	for name, reply := range cases {
		t.Run(name, func(t *testing.T) {
			daemon := newFakeDaemon(t)
			daemon.reply = func(_ string, id any, _ map[string]any) any { return reply(id) }
			client := New(daemon.server.URL, "")
			if _, err := client.ListGroups(context.Background()); err == nil || errors.Is(err, entity.ErrSignalUnavailable) {
				t.Fatalf("ListGroups = %v, want a protocol error", err)
			}
			// After the request left, a send's outcome is unknown.
			_, err := client.Send(context.Background(), entity.SignalMessage{GroupID: "YWJjZA==", Message: "hi"})
			if !errors.Is(err, entity.ErrSignalDeliveryUnknown) {
				t.Fatalf("Send = %v, want ErrSignalDeliveryUnknown", err)
			}
		})
	}
}

func TestRPCErrorIsSanitizedAndDefinite(t *testing.T) {
	daemon := newFakeDaemon(t)
	daemon.reply = func(_ string, id any, _ map[string]any) any {
		return map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -1, "message": "Unregistered user +15559876543"}}
	}
	_, err := New(daemon.server.URL, "").Send(context.Background(), entity.SignalMessage{Recipient: "+15559876543", Message: "secret text"})
	if err == nil || errors.Is(err, entity.ErrSignalDeliveryUnknown) {
		t.Fatalf("Send = %v, want a definite rejection", err)
	}
	if strings.Contains(err.Error(), "+1555") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("error leaks data: %v", err)
	}
}

func TestSendNoRecipientAccepted(t *testing.T) {
	daemon := newFakeDaemon(t)
	daemon.reply = func(_ string, id any, _ map[string]any) any {
		return map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"timestamp": 1, "results": []any{map[string]any{"type": "UNREGISTERED_FAILURE"}}}}
	}
	_, err := New(daemon.server.URL, "").Send(context.Background(), entity.SignalMessage{Recipient: "+15559876543", Message: "x"})
	if err == nil || errors.Is(err, entity.ErrSignalDeliveryUnknown) {
		t.Fatalf("Send = %v", err)
	}
}

// A daemon answer that does not show the message went out (an empty result,
// no timestamp, no recipient results) is an unknown delivery, never a
// success.
func TestSendIncludesAttachments(t *testing.T) {
	daemon := newFakeDaemon(t)
	client := New(daemon.server.URL, "")
	if _, err := client.Send(context.Background(), entity.SignalMessage{GroupID: "YWJjZA==", Message: "x",
		Attachments: []string{"/srv/files/report.pdf"}}); err != nil {
		t.Fatal(err)
	}
	if len(daemon.requests) != 1 {
		t.Fatalf("requests = %d", len(daemon.requests))
	}
	params, _ := daemon.requests[0]["params"].(map[string]any)
	got, _ := json.Marshal(params["attachments"])
	if string(got) != `["/srv/files/report.pdf"]` {
		t.Fatalf("attachments = %s", got)
	}
	// Without attachments the parameter is left out.
	if _, err := client.Send(context.Background(), entity.SignalMessage{GroupID: "YWJjZA==", Message: "x"}); err != nil {
		t.Fatal(err)
	}
	if params, _ := daemon.requests[1]["params"].(map[string]any); params["attachments"] != nil {
		t.Fatal("attachments sent without attachments")
	}
}

func TestMalformedSendResultIsDeliveryUnknown(t *testing.T) {
	for name, result := range map[string]any{
		"empty object":      map[string]any{},
		"zero timestamp":    map[string]any{"timestamp": 0, "results": []any{map[string]any{"type": "SUCCESS"}}},
		"seconds timestamp": map[string]any{"timestamp": 1781600000, "results": []any{map[string]any{"type": "SUCCESS"}}},
		"no results":        map[string]any{"timestamp": 1781600000000},
		"empty results":     map[string]any{"timestamp": 1781600000000, "results": []any{}},
	} {
		t.Run(name, func(t *testing.T) {
			daemon := newFakeDaemon(t)
			daemon.reply = func(_ string, id any, _ map[string]any) any {
				return map[string]any{"jsonrpc": "2.0", "id": id, "result": result}
			}
			sent, err := New(daemon.server.URL, "").Send(context.Background(), entity.SignalMessage{GroupID: "YWJjZA==", Message: "x"})
			if !errors.Is(err, entity.ErrSignalDeliveryUnknown) {
				t.Fatalf("Send = %+v, %v; want ErrSignalDeliveryUnknown", sent, err)
			}
		})
	}
}

func TestOversizedResponseRejected(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":[{"name":"`)
		chunk := strings.Repeat("a", 64<<10)
		for written := 0; written <= maxResponseBytes; written += len(chunk) {
			if _, err := io.WriteString(w, chunk); err != nil {
				return
			}
		}
		_, _ = io.WriteString(w, `"}]}`)
	}))
	defer server.Close()
	_, err := New(server.URL, "").ListGroups(context.Background())
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("ListGroups = %v", err)
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	var hits int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/api/v1/rpc", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	_, err := New(server.URL, "").Send(context.Background(), entity.SignalMessage{GroupID: "YWJjZA==", Message: "x"})
	if err == nil || hits != 0 {
		t.Fatalf("Send = %v, redirect target hits = %d", err, hits)
	}
}

func TestSendTimeoutIsUnknownAndNotRetried(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := New(server.URL, "").Send(ctx, entity.SignalMessage{GroupID: "YWJjZA==", Message: "x"})
	if !errors.Is(err, entity.ErrSignalDeliveryUnknown) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Send = %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Fatalf("daemon calls = %d, want exactly 1", calls)
	}
}

func TestReadTimeoutKeepsDeadline(t *testing.T) {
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
	_, err := New(server.URL, "").ListGroups(ctx)
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, entity.ErrSignalDeliveryUnknown) {
		t.Fatalf("ListGroups = %v", err)
	}
}

func TestRequestIDsAreUnique(t *testing.T) {
	daemon := newFakeDaemon(t)
	client := New(daemon.server.URL, "")
	for range 3 {
		if _, err := client.ListGroups(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[float64]bool{}
	for _, request := range daemon.requests {
		id := request["id"].(float64)
		if seen[id] {
			t.Fatalf("duplicate request id %v", id)
		}
		seen[id] = true
	}
}

// signal-cli fixtures in the shape signal-cli 0.13 answers "send" over
// JSON-RPC, with recipient addresses that must never reach the result or an
// error.
const (
	fixtureGroupSuccess = `{"timestamp":1781600000000,"results":[
		{"recipientAddress":{"uuid":"0b1f7e2c-4d3a-4f5e-9a8b-1c2d3e4f5a6b","number":"+15550000001"},"groupId":"YWJjZA==","type":"SUCCESS"},
		{"recipientAddress":{"uuid":"1c2d3e4f-5a6b-4c7d-8e9f-0a1b2c3d4e5f","number":"+15550000002"},"groupId":"YWJjZA==","type":"SUCCESS"}]}`
	fixtureGroupPartial = `{"timestamp":1781600000000,"results":[
		{"recipientAddress":{"number":"+15550000001"},"type":"SUCCESS"},
		{"recipientAddress":{"number":"+15550000002"},"type":"UNREGISTERED_FAILURE"},
		{"recipientAddress":{"number":"+15550000003"},"type":"NETWORK_FAILURE"}]}`
	fixtureAllFailed = `{"timestamp":1781600000000,"results":[
		{"recipientAddress":{"number":"+15550000001"},"type":"RATE_LIMIT_FAILURE"},
		{"recipientAddress":{"number":"+15550000002"},"type":"IDENTITY_FAILURE"}]}`
)

func sendWithResult(t *testing.T, raw string) (entity.SignalSent, error) {
	t.Helper()
	daemon := newFakeDaemon(t)
	daemon.reply = func(_ string, id any, _ map[string]any) any {
		return map[string]any{"jsonrpc": "2.0", "id": id, "result": json.RawMessage(raw)}
	}
	return New(daemon.server.URL, "").Send(context.Background(), entity.SignalMessage{GroupID: "YWJjZA==", Message: "x"})
}

func TestSendClassifiesSignalCLIResponses(t *testing.T) {
	sent, err := sendWithResult(t, fixtureGroupSuccess)
	if err != nil || sent != (entity.SignalSent{Timestamp: 1781600000000, Target: "YWJjZA==", Recipients: 2}) {
		t.Fatalf("success = %+v, %v", sent, err)
	}

	// A partial delivery reached someone: it is sent, never a failure that
	// could be retried to the whole group without confirmation.
	sent, err = sendWithResult(t, fixtureGroupPartial)
	if err != nil || sent.Timestamp != 1781600000000 || sent.Recipients != 3 || sent.Failed != 2 {
		t.Fatalf("partial = %+v, %v", sent, err)
	}

	_, err = sendWithResult(t, fixtureAllFailed)
	if err == nil || errors.Is(err, entity.ErrSignalDeliveryUnknown) {
		t.Fatalf("all failed = %v, want a definite failure", err)
	}
	if strings.Contains(err.Error(), "+1555") {
		t.Fatalf("error leaks a recipient: %v", err)
	}
}

// Results the adapter does not understand cannot prove a failure, so they
// must not allow an unconfirmed retry: the outcome is unknown.
func TestSendUnrecognizedResultTypesAreUnknown(t *testing.T) {
	for name, raw := range map[string]string{
		"missing type":         `{"timestamp":1781600000000,"results":[{"recipientAddress":{"number":"+15550000001"}}]}`,
		"renamed type":         `{"timestamp":1781600000000,"results":[{"kind":"SUCCESS"}]}`,
		"new failure type":     `{"timestamp":1781600000000,"results":[{"type":"SOMETHING_NEW"}]}`,
		"known and unknown":    `{"timestamp":1781600000000,"results":[{"type":"NETWORK_FAILURE"},{"type":"SOMETHING_NEW"}]}`,
		"lowercase success":    `{"timestamp":1781600000000,"results":[{"type":"success"}]}`,
		"microsecond time":     `{"timestamp":1781600000000000,"results":[{"type":"SUCCESS"}]}`,
		"negative time":        `{"timestamp":-1781600000000,"results":[{"type":"SUCCESS"}]}`,
		"results not an array": `{"timestamp":1781600000000,"results":{"type":"SUCCESS"}}`,
		"result is a string":   `"sent"`,
	} {
		t.Run(name, func(t *testing.T) {
			sent, err := sendWithResult(t, raw)
			if !errors.Is(err, entity.ErrSignalDeliveryUnknown) {
				t.Fatalf("Send = %+v, %v; want ErrSignalDeliveryUnknown", sent, err)
			}
			if strings.Contains(err.Error(), "+1555") {
				t.Fatalf("error leaks a recipient: %v", err)
			}
		})
	}
}

func TestTimestampBounds(t *testing.T) {
	for _, tc := range []struct {
		timestamp int64
		ok        bool
	}{
		{minTimestamp - 1, false}, {minTimestamp, true}, {maxTimestamp, true}, {maxTimestamp + 1, false},
	} {
		_, err := classify(sendResult{Timestamp: tc.timestamp, Results: []recipientResult{{Type: resultSuccess}}}, "g")
		if (err == nil) != tc.ok {
			t.Errorf("timestamp %d: err = %v, want ok=%v", tc.timestamp, err, tc.ok)
		}
	}
}

// The request matches signal-cli's JSON-RPC "send" parameters: groupId as a
// string, recipient as an array, attachments as an array of host paths, and
// the account when one is configured.
func TestSendRequestShape(t *testing.T) {
	daemon := newFakeDaemon(t)
	client := New(daemon.server.URL, "+15551234567")
	if _, err := client.Send(context.Background(), entity.SignalMessage{Recipient: "+15559876543", Message: "hi",
		Attachments: []string{"/srv/a.pdf", "/srv/b.png"}}); err != nil {
		t.Fatal(err)
	}
	request := daemon.sent()[0]
	if request["jsonrpc"] != "2.0" || request["method"] != "send" {
		t.Fatalf("request = %v", request)
	}
	got, _ := json.Marshal(request["params"])
	want := `{"account":"+15551234567","attachments":["/srv/a.pdf","/srv/b.png"],"message":"hi","recipient":["+15559876543"]}`
	if string(got) != want {
		t.Fatalf("params = %s\nwant %s", got, want)
	}
}
