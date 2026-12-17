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
