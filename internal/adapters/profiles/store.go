// Package profiles keeps provider profiles in a JSON file in the user's
// config folder.
package profiles

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// Store implements ports.Profiles with one JSON file.
type Store struct {
	path string
	mu   sync.Mutex
}

var _ ports.Profiles = (*Store)(nil)

// New stores profiles in path, created on the first save.
func New(path string) *Store { return &Store{path: path} }

func (s *Store) List() ([]entity.ProviderProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

func (s *Store) Get(provider, name string) (entity.ProviderProfile, error) {
	profiles, err := s.List()
	if err != nil {
		return entity.ProviderProfile{}, err
	}
	for _, profile := range profiles {
		if profile.Provider == provider && profile.Name == name {
			return profile, nil
		}
	}
	return entity.ProviderProfile{}, fmt.Errorf("%w: %s/%s", entity.ErrProfileNotFound, provider, name)
}

func (s *Store) Save(profile entity.ProviderProfile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	profiles, err := s.read()
	if err != nil {
		return err
	}
	profiles = slices.DeleteFunc(profiles, func(p entity.ProviderProfile) bool {
		return p.Provider == profile.Provider && p.Name == profile.Name
	})
	return s.write(append(profiles, profile))
}

func (s *Store) Delete(provider, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	profiles, err := s.read()
	if err != nil {
		return err
	}
	kept := slices.DeleteFunc(slices.Clone(profiles), func(p entity.ProviderProfile) bool {
		return p.Provider == provider && p.Name == name
	})
	if len(kept) == len(profiles) {
		return fmt.Errorf("%w: %s/%s", entity.ErrProfileNotFound, provider, name)
	}
	return s.write(kept)
}

func (s *Store) read() ([]entity.ProviderProfile, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var profiles []entity.ProviderProfile
	if err := json.Unmarshal(data, &profiles); err != nil {
		return nil, fmt.Errorf("read %s: %w", s.path, err)
	}
	return profiles, nil
}

// write saves profiles sorted, atomically, readable only by the user: env
// values may hold secrets.
func (s *Store) write(profiles []entity.ProviderProfile) error {
	slices.SortFunc(profiles, func(a, b entity.ProviderProfile) int {
		return cmp.Or(cmp.Compare(a.Provider, b.Provider), cmp.Compare(a.Name, b.Name))
	})
	data, err := json.MarshalIndent(profiles, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(s.path), ".profiles-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(append(data, '\n'))
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(file.Name(), s.path)
}
