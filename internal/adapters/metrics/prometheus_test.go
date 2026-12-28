package metrics

import (
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSupervisionMetricsExposition(t *testing.T) {
	m := NewSupervision()
	m.Decision("default", "retry", "pending", "deterministic", 2*time.Millisecond)
	m.Decision("default", "retry", "pending", "deterministic", 0)
	m.Decision("ai", "fix_and_retry", "succeeded", "ai", 3*time.Second)
	m.RetryScheduled("automatic")
	m.RetryScheduled("corrective")
	m.RetryExhausted()
	m.InterventionRequested("approval_required")
	m.InterventionResolved("approval_required", 90*time.Second)
	m.Recovered("retrying")
	m.DuplicateOperationPrevented("create_pull_request")
	m.SafetyBlocked("fix_and_retry")
	m.JobsPending(4)
	m.EventDelivered("supervision.execution.updated", 30*time.Millisecond)

	recorder := httptest.NewRecorder()
	m.Handler().ServeHTTP(recorder, httptest.NewRequest("GET", "/metrics", nil))
	body := recorder.Body.String()
	if ct := recorder.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Fatalf("content type %q", ct)
	}
	for _, want := range []string{
		"# TYPE supervision_decisions_total counter",
		`supervision_decisions_total{source="default",action="retry",outcome="pending"} 2`,
		`supervision_decisions_total{source="ai",action="fix_and_retry",outcome="succeeded"} 1`,
		"# TYPE supervision_decision_duration_seconds histogram",
		`supervision_decision_duration_seconds_bucket{mode="deterministic",le="0.005"} 1`,
		`supervision_decision_duration_seconds_bucket{mode="ai",le="2"} 0`,
		`supervision_decision_duration_seconds_bucket{mode="ai",le="+Inf"} 1`,
		`supervision_decision_duration_seconds_count{mode="ai"} 1`,
		`supervision_retries_total{kind="automatic"} 1`,
		`supervision_retries_total{kind="corrective"} 1`,
		"supervision_retry_exhausted_total 1",
		`supervision_interventions_total{reason="approval_required"} 1`,
		`supervision_intervention_duration_seconds_sum{reason="approval_required"} 90`,
		`supervision_recovery_total{status="retrying"} 1`,
		`supervision_duplicate_operations_prevented_total{operation="create_pull_request"} 1`,
		`supervision_safety_blocks_total{action="fix_and_retry"} 1`,
		"supervision_jobs_pending 4",
		`supervision_event_delivery_duration_seconds_count{event="supervision.execution.updated"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in:\n%s", want, body)
		}
	}
}

func TestSupervisionMetricsDefaultsAndEscaping(t *testing.T) {
	m := NewSupervision()
	var b strings.Builder
	m.Write(&b)
	// Unlabelled counters and the gauge are present from the start.
	for _, want := range []string{"supervision_retry_exhausted_total 0", "supervision_jobs_pending 0"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
	m.InterventionRequested("a\"b\\c\nd")
	b.Reset()
	m.Write(&b)
	if !strings.Contains(b.String(), `reason="a\"b\\c\nd"`) {
		t.Fatalf("label not escaped:\n%s", b.String())
	}
}

func TestSupervisionMetricsConcurrent(t *testing.T) {
	m := NewSupervision()
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				m.RetryScheduled("automatic")
				m.Decision("rule", "pause", "succeeded", "deterministic", time.Millisecond)
				var b strings.Builder
				m.Write(&b)
			}
		}()
	}
	wg.Wait()
	if got := m.Value(RetriesTotal, "automatic"); got != 2000 {
		t.Fatalf("retries = %v", got)
	}
}
