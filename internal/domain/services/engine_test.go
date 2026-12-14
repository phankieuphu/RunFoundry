package services

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestEvalCondition(t *testing.T) {
	outputs := map[string]string{"review": "Found CRITICAL security issue in auth.go"}
	cases := []struct {
		when string
		want bool
	}{
		{"", true},
		{"always", true},
		{"on_success", true},
		{"never", false},
		{"contains:critical", true},
		{"contains:nonexistent", false},
		{"not_contains:critical", false},
		{"not_contains:nonexistent", true},
		{"contains:deploy", true}, // matches brief
	}
	for _, tc := range cases {
		if got := EvalCondition(tc.when, "Deploy production release", outputs); got != tc.want {
			t.Errorf("EvalCondition(%q) = %v, want %v", tc.when, got, tc.want)
		}
	}
}

func TestProviderLimiterEnforcesCap(t *testing.T) {
	limiter := NewProviderLimiter(map[string]int{"claude": 2})
	var inFlight, maxSeen atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release, err := limiter.Acquire(context.Background(), "claude")
			if err != nil {
				t.Errorf("Acquire failed: %v", err)
				return
			}
			defer release()
			cur := inFlight.Add(1)
			for {
				prev := maxSeen.Load()
				if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(15 * time.Millisecond)
			inFlight.Add(-1)
		}()
	}
	wg.Wait()
	if got := maxSeen.Load(); got > 2 {
		t.Fatalf("max concurrent = %d, want <= 2", got)
	}
}

func TestRedactSecrets(t *testing.T) {
	input := "Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.abcdef123456\n" +
		"token=ghp_1234567890abcdefghij123456\n" +
		"openai=sk-proj-1234567890abcdefghij123456\n" +
		"api_token=superSecretJiraToken999\n" +
		"safe=hello-world"
	got := RedactSecrets(input)
	for _, leaked := range []string{"eyJhbGci", "ghp_12345", "sk-proj-12345", "superSecretJiraToken999"} {
		if strings.Contains(got, leaked) {
			t.Errorf("secret %q was not redacted: %s", leaked, got)
		}
	}
	if !strings.Contains(got, "safe=hello-world") {
		t.Errorf("non-secret text was unexpectedly altered: %s", got)
	}
}
