package services

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// maxProfileEnv bounds the extra variables of one profile.
const maxProfileEnv = 20

// ProfileService manages provider profiles: the accounts each AI CLI can run
// as on this machine.
type ProfileService struct {
	store     ports.Profiles
	providers []string
}

// NewProfileService serves the profiles in store for the given provider IDs.
func NewProfileService(store ports.Profiles, providers []string) *ProfileService {
	return &ProfileService{store: store, providers: providers}
}

func (s *ProfileService) List() ([]entity.ProviderProfile, error) { return s.store.List() }

func (s *ProfileService) Get(provider, name string) (entity.ProviderProfile, error) {
	return s.store.Get(provider, name)
}

func (s *ProfileService) Delete(provider, name string) error { return s.store.Delete(provider, name) }

// Save checks and stores profile, and creates its config folder so the CLI
// can be signed in there. It returns the profile as stored.
func (s *ProfileService) Save(profile entity.ProviderProfile) (entity.ProviderProfile, error) {
	profile, err := s.normalize(profile)
	if err != nil {
		return profile, err
	}
	if profile.ConfigDir != "" {
		if err := os.MkdirAll(profile.ConfigDir, 0o700); err != nil {
			return profile, fmt.Errorf("create the profile's config folder: %w", err)
		}
	}
	return profile, s.store.Save(profile)
}

func (s *ProfileService) normalize(profile entity.ProviderProfile) (entity.ProviderProfile, error) {
	invalid := func(format string, args ...any) (entity.ProviderProfile, error) {
		return profile, fmt.Errorf("%w: "+format, append([]any{entity.ErrInvalid}, args...)...)
	}
	if !slices.Contains(s.providers, profile.Provider) {
		return invalid("unknown provider %q", profile.Provider)
	}
	if !entity.ValidProfileName(profile.Name) {
		return invalid("a profile name has 1 to 40 letters, digits, - or _, starting with a letter or digit")
	}
	if dir := strings.TrimSpace(profile.ConfigDir); dir != "" {
		if entity.ProfileConfigEnv[profile.Provider] == "" {
			return invalid("%s has no config folder setting; use environment variables instead", profile.Provider)
		}
		dir, err := expandHome(dir)
		if err != nil {
			return profile, err
		}
		if !filepath.IsAbs(dir) {
			return invalid("the config folder must be an absolute path or start with ~/")
		}
		profile.ConfigDir = filepath.Clean(dir)
	}
	if len(profile.Env) > maxProfileEnv {
		return invalid("a profile has at most %d environment variables", maxProfileEnv)
	}
	for key, value := range profile.Env {
		if !entity.ValidEnvName(key) {
			return invalid("%q is not an environment variable name", key)
		}
		if strings.ContainsRune(value, 0) || len(value) > 4096 {
			return invalid("the value of %s is too long or not text", key)
		}
	}
	if len(profile.Env) == 0 {
		profile.Env = nil
	}
	if profile.ConfigDir == "" && profile.Env == nil {
		return invalid("give a config folder or at least one environment variable")
	}
	return profile, nil
}

// expandHome replaces a leading ~ with the user's home folder.
func expandHome(path string) (string, error) {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, strings.TrimPrefix(path, "~")), nil
}
