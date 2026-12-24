package ports

import (
	"context"

	"runfoundry/internal/domain/entity"
)

// ModelCatalog lists the AI models users can choose, from the configured
// catalog and the providers that are available.
type ModelCatalog interface {
	// Models returns every configured model with its current availability,
	// in display order.
	Models(ctx context.Context) ([]entity.AIModel, error)
	// Lookup returns one model; entity.ErrInvalidModel when it is unknown.
	Lookup(ctx context.Context, id string) (entity.AIModel, error)
}

// PreferenceRepository persists per-principal preferences.
type PreferenceRepository interface {
	// ModelPreference returns the principal's model preference; found is
	// false when there is none.
	ModelPreference(ctx context.Context, principal string) (entity.ModelPreference, bool, error)
	// SetModelPreference atomically stores the principal's model preference.
	SetModelPreference(ctx context.Context, principal, modelID string) (entity.ModelPreference, error)
	// ClearModelPreference removes the principal's model preference; it is
	// not an error when there is none.
	ClearModelPreference(ctx context.Context, principal string) error
}

// ModelPreferenceService manages the model a principal uses for new runs.
type ModelPreferenceService interface {
	Get(ctx context.Context, principal string) (entity.ModelPreference, error)
	// Set validates modelID against the catalog and saves it.
	Set(ctx context.Context, principal, modelID string) (entity.ModelPreference, error)
	// Clear removes the saved model, so new runs use each workflow step's
	// own or its provider's default model again.
	Clear(ctx context.Context, principal string) error
	// Resolve returns the model a new run uses: explicitID when set (it
	// must be valid and available), else the saved preference, else nil
	// for each step's own or its provider's default model (always nil
	// without a principal and explicitID). A saved model
	// that became unavailable is an error, never silently replaced.
	Resolve(ctx context.Context, principal, explicitID string) (*entity.ModelSelection, error)
}

// SupervisionRepository persists one supervision session per run.
type SupervisionRepository interface {
	// Get returns the run's session; found is false when it has none.
	Get(ctx context.Context, runID string) (entity.Supervision, bool, error)
	// CreateIfAbsent stores supervision unless the run already has a
	// session, atomically across processes. It returns the stored session
	// and whether this call created it.
	CreateIfAbsent(ctx context.Context, supervision entity.Supervision) (entity.Supervision, bool, error)
	// Transition moves the session to status when its revision is still
	// expectedRevision, bumping the revision; entity.ErrStaleRevision
	// otherwise.
	Transition(ctx context.Context, runID string, expectedRevision int64, status entity.SupervisionStatus, errorCode string) (entity.Supervision, error)
	// ListOpen returns sessions that are starting, active or waiting for
	// the user, for recovery after a restart.
	ListOpen(ctx context.Context) ([]entity.Supervision, error)
}

// SupervisionService turns the supervisor on for existing runs.
type SupervisionService interface {
	// Status returns the run's supervision with its current eligibility.
	Status(ctx context.Context, principal, runID string) (entity.SupervisionView, error)
	// Activate supervises the run. A repeated request returns the existing
	// session with created false and changes nothing.
	Activate(ctx context.Context, principal, runID string) (view entity.SupervisionView, created bool, err error)
	// Retry activates a failed session again when its revision is still
	// expectedRevision.
	Retry(ctx context.Context, principal, runID string, expectedRevision int64) (entity.SupervisionView, error)
}
