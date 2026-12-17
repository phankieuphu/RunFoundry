package signal

import (
	"context"
	"errors"
	"testing"

	"runfoundry/internal/domain/entity"
)

func TestDryRunReadsButNeverSends(t *testing.T) {
	daemon := newFakeDaemon(t)
	dry := DryRun{Signal: New(daemon.server.URL, "+15551234567")}
	if err := dry.Configured(); err != nil {
		t.Fatal(err)
	}
	if dry.Account() != "+15551234567" {
		t.Fatalf("account = %q", dry.Account())
	}
	if err := dry.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	groups, err := dry.ListGroups(context.Background())
	if err != nil || len(groups) != 3 {
		t.Fatalf("groups = %v, %v", groups, err)
	}
	sent, err := dry.Send(context.Background(), entity.SignalMessage{GroupID: "YWJjZA==", Message: "hello"})
	if err != nil || !sent.DryRun || sent.Timestamp != 0 || sent.Target != "YWJjZA==" {
		t.Fatalf("sent = %+v, %v", sent, err)
	}
	if n := len(daemon.sent()); n != 0 {
		t.Fatalf("dry run sent %d messages", n)
	}
	// It validates like a real send.
	if _, err := dry.Send(context.Background(), entity.SignalMessage{Message: "x"}); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("Send without destination = %v", err)
	}
}
