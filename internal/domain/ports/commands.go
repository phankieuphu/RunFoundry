package ports

import (
	"context"

	"runfoundry/internal/domain/entity"
)

// Commands runs the shell commands workflows name, such as a step's check.
type Commands interface {
	// Run runs command with sh -c in dir and returns its exit code and the
	// end of its combined output. err is set only when the command could not
	// be run or was stopped; a command that ran and failed has a non-zero
	// exitCode and a nil err.
	Run(ctx context.Context, dir, command string) (exitCode int, output string, err error)
}

// Profiles stores provider profiles (see entity.ProviderProfile).
type Profiles interface {
	// List returns every profile, sorted by provider and name.
	List() ([]entity.ProviderProfile, error)
	// Get returns one profile, or entity.ErrProfileNotFound.
	Get(provider, name string) (entity.ProviderProfile, error)
	// Save creates or replaces the profile with the same provider and name.
	Save(profile entity.ProviderProfile) error
	// Delete removes a profile, or returns entity.ErrProfileNotFound.
	Delete(provider, name string) error
}
