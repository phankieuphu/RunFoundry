package entity

import (
	"errors"
	"time"
)

// SupervisionStatus is where a run's supervision session is in its
// lifecycle. A run without a session is SupervisionInactive, which is
// never stored.
type SupervisionStatus string

const (
	SupervisionInactive       SupervisionStatus = "inactive"
	SupervisionStarting       SupervisionStatus = "starting"
	SupervisionActive         SupervisionStatus = "active"
	SupervisionWaitingForUser SupervisionStatus = "waiting_for_user"
	SupervisionCompleted      SupervisionStatus = "completed"
	SupervisionFailed         SupervisionStatus = "failed"
)

// Stored reports whether status may be persisted.
func (s SupervisionStatus) Stored() bool {
	switch s {
	case SupervisionStarting, SupervisionActive, SupervisionWaitingForUser, SupervisionCompleted, SupervisionFailed:
		return true
	}
	return false
}

// Open reports whether a session in status still follows its run.
func (s SupervisionStatus) Open() bool {
	return s == SupervisionStarting || s == SupervisionActive || s == SupervisionWaitingForUser
}

// Supervision is the one supervision session of a run.
type Supervision struct {
	RunID       string
	SessionID   string
	RequestedBy string
	Status      SupervisionStatus
	ErrorCode   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	StartedAt   time.Time
	CompletedAt time.Time
	Revision    int64
}

// SupervisionView is a session with the run's current eligibility, as the
// API reports it. Session is nil for a run that was never supervised
// through a session.
type SupervisionView struct {
	RunID     string
	SessionID string
	Status    SupervisionStatus
	Eligible  bool
	// Reason is a machine-readable code: why the run is ineligible, or the
	// state of its session.
	Reason    string
	Revision  int64
	UpdatedAt time.Time
	ErrorCode string
}

// Reasons and error codes reported with a SupervisionView.
const (
	ReasonAlreadyRequested       = "ALREADY_REQUESTED"
	ReasonAlreadyActive          = "ALREADY_ACTIVE"
	ReasonWaitingForUser         = "WAITING_FOR_USER"
	ReasonCompleted              = "SUPERVISION_COMPLETED"
	ReasonActivationFailed       = "ACTIVATION_FAILED"
	ReasonConfigured             = "SUPERVISED_BY_CONFIGURATION"
	ReasonRunFinished            = "RUN_FINISHED"
	ReasonNoSupervisableSteps    = "NO_SUPERVISABLE_STEPS"
	ReasonProviderUnavailable    = "PROVIDER_UNAVAILABLE"
	ErrorCodeEngineBusy          = "ENGINE_BUSY"
	ErrorCodeEngineRejected      = "ENGINE_REJECTED"
	ErrorCodeInterrupted         = "INTERRUPTED"
	ErrorCodeStorage             = "STORAGE_ERROR"
	ErrorCodeProviderUnavailable = "PROVIDER_UNAVAILABLE"
)

var (
	// ErrRunNotEligible marks a run whose state does not allow the
	// supervision change; wrap it with the reason.
	ErrRunNotEligible = errors.New("run is not eligible for supervision")
	// ErrStaleRevision marks a change based on an outdated revision.
	ErrStaleRevision = errors.New("the supervision state changed; reload it and try again")
	// ErrProviderUnavailable marks a provider the action needs that is not
	// available.
	ErrProviderUnavailable = errors.New("provider unavailable")
)
