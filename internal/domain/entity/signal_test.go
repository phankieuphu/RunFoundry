package entity

import (
	"errors"
	"strings"
	"testing"
)

func TestValidSignalGroupID(t *testing.T) {
	for id, want := range map[string]bool{
		"YWJjZA==": true, "YWJj+/8=": true, "ZGVmZw==": true,
		"": false, "YWJjZA": false, "not base64!": false, "YWJj ZA==": false, strings.Repeat("A", 132): false,
	} {
		if got := ValidSignalGroupID(id); got != want {
			t.Errorf("ValidSignalGroupID(%q) = %v, want %v", id, got, want)
		}
	}
}

func TestValidSignalRecipient(t *testing.T) {
	for recipient, want := range map[string]bool{
		"+15559876543": true, "+447700900123": true, "0b5c3a52-4a3f-4b77-9d2e-1f2a3b4c5d6e": true,
		"15559876543": false, "+0123456789": false, "+1": false, "alice": false, "": false,
	} {
		if got := ValidSignalRecipient(recipient); got != want {
			t.Errorf("ValidSignalRecipient(%q) = %v, want %v", recipient, got, want)
		}
	}
}

func TestValidateSignalMessage(t *testing.T) {
	valid := []SignalMessage{
		{GroupID: "YWJjZA==", Message: "hi"},
		{Recipient: "+15559876543", Message: "hi"},
		{GroupID: "YWJjZA==", Message: strings.Repeat("é", MaxSignalMessageRunes)},
	}
	for _, msg := range valid {
		if err := ValidateSignalMessage(msg); err != nil {
			t.Errorf("ValidateSignalMessage(%+v) = %v", msg, err)
		}
	}
	invalid := []SignalMessage{
		{Message: "hi"},
		{GroupID: "YWJjZA==", Recipient: "+15559876543", Message: "hi"},
		{GroupID: "YWJjZA==", Message: " \n\t"},
		{GroupID: "YWJjZA==", Message: strings.Repeat("a", MaxSignalMessageRunes+1)},
		{GroupID: "YWJjZA==", Message: "hi", Attachments: []string{"report.pdf"}},
		{Recipient: "+15559876543", Message: "\xff"},
	}
	for _, msg := range invalid {
		err := ValidateSignalMessage(msg)
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("ValidateSignalMessage(%+v) = %v, want ErrInvalid", msg, err)
		}
		if err != nil && strings.Contains(err.Error(), "+1555") {
			t.Errorf("error names the recipient: %v", err)
		}
	}
}

func TestSignalWritesAllowed(t *testing.T) {
	for _, test := range []struct{ live, confirmed, want bool }{
		{false, false, false}, {false, true, false}, {true, false, false}, {true, true, true},
	} {
		if got := SignalWritesAllowed(test.live, test.confirmed); got != test.want {
			t.Errorf("SignalWritesAllowed(%v, %v) = %v", test.live, test.confirmed, got)
		}
	}
}

func TestMaskSignalAccount(t *testing.T) {
	for account, want := range map[string]string{
		"": "", "+15551234567": "+••••4567", "123": "••••", "15551234567": "••••4567",
	} {
		if got := MaskSignalAccount(account); got != want {
			t.Errorf("MaskSignalAccount(%q) = %q, want %q", account, got, want)
		}
	}
}

func TestSignalTarget(t *testing.T) {
	run := Run{SignalGroups: map[string]string{"ask": "YWJjZA==", "placeholder": "ZGVmZw=="}}
	for _, test := range []struct {
		step             Step
		group, recipient string
		asks             bool
	}{
		{Step{ID: "ask", Provider: ProviderSignal}, "YWJjZA==", "", true},
		{Step{ID: "placeholder", Provider: ProviderSignal, GroupID: "{{input.group_id}}"}, "ZGVmZw==", "", true},
		{Step{ID: "static", Provider: ProviderSignal, GroupID: "YWJj+/8="}, "YWJj+/8=", "", false},
		{Step{ID: "direct", Provider: ProviderSignal, Recipient: "+15559876543"}, "", "+15559876543", false},
	} {
		group, recipient := run.SignalTarget(test.step)
		if group != test.group || recipient != test.recipient || test.step.AsksForSignalGroup() != test.asks {
			t.Errorf("%s: target = %q %q asks=%v", test.step.ID, group, recipient, test.step.AsksForSignalGroup())
		}
	}
}
