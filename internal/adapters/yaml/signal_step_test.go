package yaml

import (
	"reflect"
	"strings"
	"testing"

	"runfoundry/internal/domain/entity"
)

func TestSignalStepRoundTrip(t *testing.T) {
	source := `version: 1
id: notify
steps:
  - id: report
    provider: claude
    prompt: 'Summarize {{ input.brief }}'
  - id: notify
    provider: signal
    action: send
    needs: [report]
    group_id: "{{ input.group_id }}"
    message: |
      Workflow completed.

      {{ steps.report.output }}
  - id: team
    provider: signal
    action: send
    group_id: "YWJj+/8="
    message: Done
    attachments: [reports/summary.pdf]
  - id: direct
    provider: signal
    action: send
    recipient: "+15559876543"
    message: "Done for {{ input.brief }}"
`
	def, err := Decode([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	notify, team, direct := def.Steps[1], def.Steps[2], def.Steps[3]
	if !notify.IsSignal() || notify.Action != entity.SignalSend || !notify.AsksForSignalGroup() ||
		!strings.HasPrefix(notify.Message, "Workflow completed.\n\n") {
		t.Fatalf("notify = %+v", notify)
	}
	if team.GroupID != "YWJj+/8=" || team.AsksForSignalGroup() || len(team.Attachments) != 1 || team.Attachments[0] != "reports/summary.pdf" {
		t.Fatalf("team = %+v", team)
	}
	if direct.Recipient != "+15559876543" || direct.GroupID != "" {
		t.Fatalf("direct = %+v", direct)
	}
	data, err := Encode(def)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(def, again) {
		t.Fatalf("round trip changed the workflow:\n%s", data)
	}
}

func TestSignalStepRejectsUnknownFields(t *testing.T) {
	_, err := Decode([]byte(`version: 1
id: notify
steps:
  - id: notify
    provider: signal
    action: send
    group_id: "YWJjZA=="
    message: hi
    attachment_path: /etc/passwd
`))
	if err == nil {
		t.Fatal("an unknown field was accepted")
	}
}
