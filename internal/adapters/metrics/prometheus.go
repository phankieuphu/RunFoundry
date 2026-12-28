// Package metrics exposes supervise-mode telemetry in the Prometheus text
// exposition format (version 0.0.4). It has no dependencies: the few
// counters, one gauge and histograms supervise mode needs are kept here.
package metrics

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"runfoundry/internal/domain/ports"
)

// Supervision implements ports.SupervisionMetrics with the metrics the
// supervise-mode plan specifies. Labels are bounded enums (sources,
// actions, outcomes, categories), never run IDs or free text.
type Supervision struct {
	mu      sync.Mutex
	metrics []*family
	byName  map[string]*family
}

var _ ports.SupervisionMetrics = (*Supervision)(nil)

type kind string

const (
	counter   kind = "counter"
	gauge     kind = "gauge"
	histogram kind = "histogram"
)

// family is one metric with its labelled series.
type family struct {
	name, help string
	kind       kind
	labels     []string
	buckets    []float64
	series     map[string]*series
}

type series struct {
	labels []string
	value  float64
	// histograms
	counts []uint64
	sum    float64
	count  uint64
}

// Metric names, as the plan lists them.
const (
	DecisionsTotal            = "supervision_decisions_total"
	DecisionDurationSeconds   = "supervision_decision_duration_seconds"
	RetriesTotal              = "supervision_retries_total"
	RetryExhaustedTotal       = "supervision_retry_exhausted_total"
	InterventionsTotal        = "supervision_interventions_total"
	InterventionDurationSecs  = "supervision_intervention_duration_seconds"
	RecoveryTotal             = "supervision_recovery_total"
	DuplicatesPreventedTotal  = "supervision_duplicate_operations_prevented_total"
	SafetyBlocksTotal         = "supervision_safety_blocks_total"
	JobsPending               = "supervision_jobs_pending"
	EventDeliveryDurationSecs = "supervision_event_delivery_duration_seconds"
)

// NewSupervision returns the metrics, all registered and empty.
func NewSupervision() *Supervision {
	m := &Supervision{byName: make(map[string]*family)}
	m.add(DecisionsTotal, "Supervisor decisions by source, action and outcome.", counter, []string{"source", "action", "outcome"}, nil)
	m.add(DecisionDurationSeconds, "Time to choose a decision: deterministic evaluation, or AI diagnosis.", histogram, []string{"mode"},
		[]float64{0.0005, 0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 2, 5, 15, 30, 60, 180})
	m.add(RetriesTotal, "Retries scheduled, by kind (automatic, corrective, manual).", counter, []string{"kind"}, nil)
	m.add(RetryExhaustedTotal, "Steps that used their whole automatic retry budget.", counter, nil, nil)
	m.add(InterventionsTotal, "Human interventions requested, by reason.", counter, []string{"reason"}, nil)
	m.add(InterventionDurationSecs, "How long interventions waited for a resolution.", histogram, []string{"reason"},
		[]float64{10, 60, 300, 900, 3600, 4 * 3600, 12 * 3600, 24 * 3600, 3 * 24 * 3600, 7 * 24 * 3600})
	m.add(RecoveryTotal, "Supervised executions recovered after a restart or a lost lease, by status.", counter, []string{"status"}, nil)
	m.add(DuplicatesPreventedTotal, "External writes reconciled with an existing item instead of repeated.", counter, []string{"operation"}, nil)
	m.add(SafetyBlocksTotal, "Proposals the safety guard refused, by proposed action.", counter, []string{"action"}, nil)
	m.add(JobsPending, "Scheduled supervision jobs that are pending or claimed.", gauge, nil, nil)
	m.add(EventDeliveryDurationSecs, "Delay from a supervised execution change to its live event being written.", histogram, []string{"event"},
		[]float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2, 5, 10, 30})
	return m
}

func (m *Supervision) add(name, help string, k kind, labels []string, buckets []float64) {
	f := &family{name: name, help: help, kind: k, labels: labels, buckets: buckets, series: make(map[string]*series)}
	m.metrics = append(m.metrics, f)
	m.byName[name] = f
}

// get returns the series of name with label values, creating it.
func (m *Supervision) get(name string, values ...string) *series {
	f := m.byName[name]
	key := strings.Join(values, "\xff")
	s := f.series[key]
	if s == nil {
		s = &series{labels: values}
		if f.kind == histogram {
			s.counts = make([]uint64, len(f.buckets))
		}
		f.series[key] = s
	}
	return s
}

func (m *Supervision) inc(name string, values ...string) {
	m.mu.Lock()
	m.get(name, values...).value++
	m.mu.Unlock()
}

func (m *Supervision) observe(name string, v float64, values ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f := m.byName[name]
	s := m.get(name, values...)
	for i, upper := range f.buckets {
		if v <= upper {
			s.counts[i]++
		}
	}
	s.sum += v
	s.count++
}

func (m *Supervision) Decision(source, action, outcome, mode string, evaluation time.Duration) {
	m.inc(DecisionsTotal, source, action, outcome)
	if evaluation > 0 {
		m.observe(DecisionDurationSeconds, evaluation.Seconds(), mode)
	}
}

func (m *Supervision) RetryScheduled(kind string)          { m.inc(RetriesTotal, kind) }
func (m *Supervision) RetryExhausted()                     { m.inc(RetryExhaustedTotal) }
func (m *Supervision) InterventionRequested(reason string) { m.inc(InterventionsTotal, reason) }
func (m *Supervision) InterventionResolved(reason string, waited time.Duration) {
	m.observe(InterventionDurationSecs, max(waited, 0).Seconds(), reason)
}
func (m *Supervision) Recovered(status string)               { m.inc(RecoveryTotal, status) }
func (m *Supervision) DuplicateOperationPrevented(op string) { m.inc(DuplicatesPreventedTotal, op) }
func (m *Supervision) SafetyBlocked(action string)           { m.inc(SafetyBlocksTotal, action) }
func (m *Supervision) EventDelivered(e string, d time.Duration) {
	m.observe(EventDeliveryDurationSecs, max(d, 0).Seconds(), e)
}

func (m *Supervision) JobsPending(count int) {
	m.mu.Lock()
	m.get(JobsPending).value = float64(count)
	m.mu.Unlock()
}

// Value returns a counter or gauge value, for tests.
func (m *Supervision) Value(name string, values ...string) float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.byName[name].series[strings.Join(values, "\xff")]; s != nil {
		if m.byName[name].kind == histogram {
			return float64(s.count)
		}
		return s.value
	}
	return 0
}

// Handler serves the metrics in the Prometheus text format.
func (m *Supervision) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		m.Write(w)
	})
}

// Write writes every metric in the Prometheus text format.
func (m *Supervision) Write(w io.Writer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, f := range m.metrics {
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", f.name, f.help, f.name, f.kind)
		keys := make([]string, 0, len(f.series))
		for key := range f.series {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		if len(keys) == 0 && len(f.labels) == 0 && f.kind != histogram {
			fmt.Fprintf(w, "%s 0\n", f.name)
		}
		for _, key := range keys {
			s := f.series[key]
			if f.kind != histogram {
				fmt.Fprintf(w, "%s%s %s\n", f.name, labelText(f.labels, s.labels, "", ""), number(s.value))
				continue
			}
			for i, upper := range f.buckets {
				fmt.Fprintf(w, "%s_bucket%s %d\n", f.name, labelText(f.labels, s.labels, "le", number(upper)), s.counts[i])
			}
			fmt.Fprintf(w, "%s_bucket%s %d\n", f.name, labelText(f.labels, s.labels, "le", "+Inf"), s.count)
			fmt.Fprintf(w, "%s_sum%s %s\n", f.name, labelText(f.labels, s.labels, "", ""), number(s.sum))
			fmt.Fprintf(w, "%s_count%s %d\n", f.name, labelText(f.labels, s.labels, "", ""), s.count)
		}
	}
}

func labelText(names, values []string, extraName, extraValue string) string {
	var parts []string
	for i, name := range names {
		parts = append(parts, name+`="`+escape(values[i])+`"`)
	}
	if extraName != "" {
		parts = append(parts, extraName+`="`+extraValue+`"`)
	}
	if len(parts) == 0 {
		return ""
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func escape(v string) string {
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`, `"`, `\"`).Replace(v)
}

func number(v float64) string {
	if math.IsInf(v, 1) {
		return "+Inf"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}
