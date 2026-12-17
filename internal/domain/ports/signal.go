package ports

import (
	"context"

	"runfoundry/internal/domain/entity"
)

// Signal sends messages through an externally managed signal-cli daemon as
// the configured account. It never administers groups or reads messages.
// Errors meant for the user wrap entity.ErrSignalUnavailable when Signal is
// not configured or its daemon cannot be reached (nothing was sent), and
// entity.ErrSignalDeliveryUnknown when a send may have been delivered. They
// never include message text, recipients or raw daemon responses.
type Signal interface {
	// Configured returns nil when the daemon address is set and valid,
	// without calling the daemon.
	Configured() error
	// Account returns the configured account, empty when the daemon's own
	// default is used. Callers mask it before showing it.
	Account() string
	// Check returns nil when the daemon answers.
	Check(ctx context.Context) error
	// ListGroups returns the groups the account is a member of and has not
	// blocked, sorted by name then ID.
	ListGroups(ctx context.Context) ([]entity.SignalGroup, error)
	// Send sends msg once. It is never retried automatically.
	Send(ctx context.Context, msg entity.SignalMessage) (entity.SignalSent, error)
}
