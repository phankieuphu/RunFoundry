package signal

import (
	"context"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// DryRun reads from the daemon but sends nothing: demo mode uses it so trying
// a workflow never sends a real message. It is a second safeguard behind the
// services' own write rule (entity.SignalWritesAllowed).
type DryRun struct {
	ports.Signal
}

// Send checks msg as a real send would and reports it as not sent.
func (DryRun) Send(_ context.Context, msg entity.SignalMessage) (entity.SignalSent, error) {
	if err := entity.ValidateSignalMessage(msg); err != nil {
		return entity.SignalSent{}, err
	}
	target := msg.GroupID
	if target == "" {
		target = msg.Recipient
	}
	return entity.SignalSent{Target: target, DryRun: true}, nil
}
