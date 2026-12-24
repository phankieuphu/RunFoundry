package entity

import (
	"errors"
	"regexp"
	"time"
)

// AIModel is one model a user can choose for new runs and chats. ID is the
// stable public identifier ("claude:opus"); ProviderModel is what the
// provider CLI's --model flag receives and never leaves the server. An empty
// ProviderModel means the CLI's own default model.
type AIModel struct {
	ID            string
	Name          string
	Provider      string
	ProviderModel string
	Available     bool
	IsDefault     bool
	Capabilities  []string
	// UnavailableReason explains why Available is false.
	UnavailableReason string
}

// Model capabilities.
const (
	ModelCapabilityChat = "chat"
	ModelCapabilityRun  = "run"
)

// ModelPreference is the model a principal chose for new runs. ModelID is
// empty when the principal has not chosen one.
type ModelPreference struct {
	PrincipalID string
	ModelID     string
	UpdatedAt   time.Time
}

// ModelSelection is a validated model to apply to a new run.
type ModelSelection struct {
	ID            string
	Provider      string
	ProviderModel string
	// Explicit is true when the run request named the model, rather than it
	// coming from the user's saved preference.
	Explicit bool
}

// LocalPrincipal is the stable identity of the single user of an
// installation without per-user authentication.
const LocalPrincipal = "local"

var (
	// ErrInvalidModel marks a model ID the catalog does not know.
	ErrInvalidModel = errors.New("unknown model")
	// ErrModelUnavailable marks a known model that cannot be used now.
	ErrModelUnavailable = errors.New("the selected model is unavailable")
	// ErrModelIncompatible marks a model that applies to no step of a workflow.
	ErrModelIncompatible = errors.New("the selected model cannot run any step of this workflow")
	// ErrForbidden marks an action the principal may not take.
	ErrForbidden = errors.New("forbidden")
	// ErrUnauthenticated marks a request without a trusted identity.
	ErrUnauthenticated = errors.New("authentication required")
)

// modelID is "provider:name": lower-case provider, then letters, digits and
// . _ - for the name.
var modelID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}:[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidModelID reports whether id is a well-formed public model ID.
func ValidModelID(id string) bool { return modelID.MatchString(id) }

// principalID bounds a principal identifier.
var principalID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._@-]{0,127}$`)

// ValidPrincipalID reports whether id is a well-formed principal identifier.
func ValidPrincipalID(id string) bool { return principalID.MatchString(id) }
