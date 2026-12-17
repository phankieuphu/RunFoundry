package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"runfoundry/config"
	"runfoundry/internal/adapters/signal"
	"runfoundry/internal/domain/entity"
)

func TestSignalPortWiring(t *testing.T) {
	var sends atomic.Int32
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request map[string]any
		_ = json.NewDecoder(r.Body).Decode(&request)
		if request["method"] == "send" {
			sends.Add(1)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request["id"], "result": map[string]any{"timestamp": 1781600000000, "results": []any{map[string]any{"type": "SUCCESS"}}}})
	}))
	defer daemon.Close()
	msg := entity.SignalMessage{GroupID: "YWJjZA==", Message: "hi"}

	// Demo mode wraps the client so nothing is ever sent.
	demo := signalPort(config.Config{SignalURL: daemon.URL})
	if _, ok := demo.(signal.DryRun); !ok {
		t.Fatalf("demo port = %T, want signal.DryRun", demo)
	}
	if sent, err := demo.Send(context.Background(), msg); err != nil || !sent.DryRun || sends.Load() != 0 {
		t.Fatalf("demo send = %+v, %v, sends = %d", sent, err, sends.Load())
	}
	live := signalPort(config.Config{Live: true, SignalURL: daemon.URL})
	if sent, err := live.Send(context.Background(), msg); err != nil || sent.DryRun || sends.Load() != 1 {
		t.Fatalf("live send = %+v, %v, sends = %d", sent, err, sends.Load())
	}
	// Unconfigured or malformed settings report themselves on use only.
	for _, url := range []string{"", "ftp://x"} {
		port := signalPort(config.Config{Live: true, SignalURL: url})
		if err := port.Configured(); !errors.Is(err, entity.ErrSignalUnavailable) {
			t.Fatalf("Configured(%q) = %v", url, err)
		}
	}
}
