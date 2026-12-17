package repository

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"runfoundry/internal/adapters/database/models"
	"runfoundry/internal/domain/entity"
)

// TestSignalRunRoundTrip stores and restores a run through its JSON model,
// as Save and Get do.
func TestSignalRunRoundTrip(t *testing.T) {
	run := entity.Run{
		ID: "r", Brief: "b", State: entity.Failed, Created: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Definition: entity.Definition{Version: 1, ID: "notify", Steps: []entity.Step{
			{ID: "notify", Provider: "signal", Action: "send", GroupID: "{{ input.group_id }}", Message: "hi {{ input.brief }}"},
			{ID: "direct", Provider: "signal", Action: "send", Recipient: "+15559876543", Message: "x"},
		}},
		SignalGroups:      map[string]string{"notify": "YWJj+/8="},
		SignalAllowWrites: true,
	}
	data, err := json.Marshal(toRunModel(run))
	if err != nil {
		t.Fatal(err)
	}
	var model models.Run
	if err := json.Unmarshal(data, &model); err != nil {
		t.Fatal(err)
	}
	if got := toRunDomain(model); !reflect.DeepEqual(got, run) {
		t.Fatalf("round trip:\n got %+v\nwant %+v", got, run)
	}

	attempt := entity.Attempt{Step: 0, State: entity.Failed, Error: "unknown", DeliveryUnknown: true}
	data, err = json.Marshal(toAttemptModel(attempt))
	if err != nil {
		t.Fatal(err)
	}
	var stored models.Attempt
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatal(err)
	}
	if got := toAttemptDomain(stored); !got.DeliveryUnknown {
		t.Fatalf("attempt = %+v", got)
	}
}

// TestHistoricalRunWithoutSignalFields loads a run stored before Signal
// existed.
func TestHistoricalRunWithoutSignalFields(t *testing.T) {
	stored := `{"ID":"old","Definition":{"Version":1,"ID":"w","Steps":[{"ID":"a","Provider":"claude","Prompt":"x","Timeout":""}]},
		"Brief":"b","JiraIssues":{"read":"ABC-1"},"State":"succeeded","Created":"2025-01-01T00:00:00Z"}`
	var model models.Run
	if err := json.Unmarshal([]byte(stored), &model); err != nil {
		t.Fatal(err)
	}
	run := toRunDomain(model)
	if run.SignalGroups != nil || run.SignalAllowWrites || run.Definition.Steps[0].IsSignal() || run.JiraIssues["read"] != "ABC-1" {
		t.Fatalf("run = %+v", run)
	}
	var attempt models.Attempt
	if err := json.Unmarshal([]byte(`{"Step":0,"State":"succeeded","Output":"ok","Error":""}`), &attempt); err != nil {
		t.Fatal(err)
	}
	if toAttemptDomain(attempt).DeliveryUnknown {
		t.Fatal("old attempt marked uncertain")
	}
	// Runs without Signal fields store no Signal keys.
	data, err := json.Marshal(toRunModel(run))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"SignalGroups", "SignalAllowWrites", "GroupID", "Recipient", "Message", "DeliveryUnknown"} {
		if strings.Contains(string(data), `"`+key+`"`) {
			t.Fatalf("stored %s for a run without Signal: %s", key, data)
		}
	}
}

// TestSignalDeliveryStateRoundTrip stores the Signal state a restart needs:
// static and chosen group IDs with "+", "/" and "=", recipients, message
// templates, attachment names, a sent result and an uncertain attempt. Every
// value comes back unchanged, so a restored run keeps its delivery state.
func TestSignalDeliveryStateRoundTrip(t *testing.T) {
	run := entity.Run{
		ID: "r", Brief: "b", State: entity.Interrupted, Created: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Definition: entity.Definition{Version: 1, ID: "notify", Steps: []entity.Step{
			{ID: "chosen", Provider: "signal", Action: "send", GroupID: "{{ input.group_id }}", Message: "{{ steps.x.output }}"},
			{ID: "static", Provider: "signal", Action: "send", GroupID: "a+b/c==", Message: "m",
				Attachments: []string{"reports/summary.pdf", "img/a b.png"}},
			{ID: "direct", Provider: "signal", Action: "send", Recipient: "0b1f7e2c-4d3a-4f5e-9a8b-1c2d3e4f5a6b", Message: "m"},
		}},
		SignalGroups:      map[string]string{"chosen": "Zm9v+/8+/w=="},
		SignalAllowWrites: true,
		Attempts: []entity.Attempt{
			{Step: 0, State: entity.Succeeded, Output: `{"timestamp":1781600000000,"target":"group","dryRun":false,"recipients":3,"failed":1}`},
			{Step: 1, State: entity.Interrupted, Error: "application stopped", DeliveryUnknown: true},
			{Step: 2, State: entity.Succeeded, Output: `{"timestamp":0,"target":"recipient","dryRun":true}`},
		},
	}
	data, err := json.Marshal(toRunModel(run))
	if err != nil {
		t.Fatal(err)
	}
	var model models.Run
	if err := json.Unmarshal(data, &model); err != nil {
		t.Fatal(err)
	}
	got := toRunDomain(model)
	for i, attempt := range run.Attempts {
		data, err := json.Marshal(toAttemptModel(attempt))
		if err != nil {
			t.Fatal(err)
		}
		var stored models.Attempt
		if err := json.Unmarshal(data, &stored); err != nil {
			t.Fatal(err)
		}
		restored := toAttemptDomain(stored)
		if len(restored.Logs) == 0 {
			restored.Logs = nil // no logs, stored as an empty list
		}
		got.Attempts = append(got.Attempts, restored)
		if !reflect.DeepEqual(got.Attempts[i], attempt) {
			t.Fatalf("attempt %d:\n got %+v\nwant %+v", i, got.Attempts[i], attempt)
		}
	}
	if !reflect.DeepEqual(got.Definition, run.Definition) || !reflect.DeepEqual(got.SignalGroups, run.SignalGroups) ||
		got.SignalAllowWrites != run.SignalAllowWrites {
		t.Fatalf("run:\n got %+v\nwant %+v", got, run)
	}
	// What the services decide from the restored run is unchanged too.
	if !got.SignalSent(0) || !got.SignalResendRisk(1) || got.SignalSent(2) || got.SignalResendRisk(2) {
		t.Fatalf("restored delivery state: sent0=%v risk1=%v sent2=%v risk2=%v",
			got.SignalSent(0), got.SignalResendRisk(1), got.SignalSent(2), got.SignalResendRisk(2))
	}
	if groupID, _ := got.SignalTarget(got.Definition.Steps[0]); groupID != "Zm9v+/8+/w==" {
		t.Fatalf("chosen group = %q", groupID)
	}
}
