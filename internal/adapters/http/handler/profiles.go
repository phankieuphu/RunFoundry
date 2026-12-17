package handler

import (
	"context"
	"net/http"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// ProfileManager stores provider profiles for the /api/profiles endpoints.
type ProfileManager interface {
	List() ([]entity.ProviderProfile, error)
	Get(provider, name string) (entity.ProviderProfile, error)
	Save(profile entity.ProviderProfile) (entity.ProviderProfile, error)
	Delete(provider, name string) error
}

func (h *handler) listProfiles(w http.ResponseWriter, r *http.Request) {
	profiles, err := h.profiles.List()
	if err != nil {
		actionError(w, err)
		return
	}
	if profiles == nil {
		profiles = []entity.ProviderProfile{}
	}
	writeJSON(w, http.StatusOK, profiles)
}

// saveProfile creates or replaces the profile named by the path.
func (h *handler) saveProfile(w http.ResponseWriter, r *http.Request) {
	var profile entity.ProviderProfile
	if !decodeJSON(w, r, &profile) {
		return
	}
	profile.Provider, profile.Name = r.PathValue("provider"), r.PathValue("name")
	saved, err := h.profiles.Save(profile)
	if err != nil {
		actionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (h *handler) deleteProfile(w http.ResponseWriter, r *http.Request) {
	if err := h.profiles.Delete(r.PathValue("provider"), r.PathValue("name")); err != nil {
		actionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// profileStatus checks whether the provider's CLI is signed in under the
// profile, and says how to sign it in.
func (h *handler) profileStatus(w http.ResponseWriter, r *http.Request) {
	profile, err := h.profiles.Get(r.PathValue("provider"), r.PathValue("name"))
	if err != nil {
		actionError(w, err)
		return
	}
	var status ports.ProfileStatus
	if h.profileCheck != nil {
		status = h.profileCheck(r.Context(), profile)
	}
	writeJSON(w, http.StatusOK, status)
}

// profileCheck probes a provider CLI under a profile.
type profileCheck func(context.Context, entity.ProviderProfile) ports.ProfileStatus
