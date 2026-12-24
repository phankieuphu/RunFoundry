package handler

import (
	"net/http"
	"time"

	"runfoundry/internal/domain/entity"
)

type modelJSON struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Provider          string   `json:"provider"`
	Available         bool     `json:"available"`
	IsDefault         bool     `json:"isDefault"`
	Capabilities      []string `json:"capabilities"`
	UnavailableReason string   `json:"unavailableReason,omitempty"`
}

type modelsResponse struct {
	Models []modelJSON `json:"models"`
}

type modelPreferenceJSON struct {
	ModelID   *string    `json:"modelId"`
	UpdatedAt *time.Time `json:"updatedAt"`
}

// setModelPreferenceRequest sets modelId; a null modelId clears the
// preference, like DELETE.
type setModelPreferenceRequest struct {
	ModelID *string `json:"modelId"`
}

// listModels returns the configured models. The provider's own model name
// stays on the server.
func (h *handler) listModels(w http.ResponseWriter, r *http.Request) {
	models, err := h.models.Models(r.Context())
	if err != nil {
		apiError(w, err)
		return
	}
	result := modelsResponse{Models: make([]modelJSON, len(models))}
	for i, model := range models {
		capabilities := model.Capabilities
		if capabilities == nil {
			capabilities = []string{}
		}
		result.Models[i] = modelJSON{ID: model.ID, Name: model.Name, Provider: model.Provider, Available: model.Available,
			IsDefault: model.IsDefault, Capabilities: capabilities, UnavailableReason: model.UnavailableReason}
	}
	writeJSON(w, http.StatusOK, result)
}

func toModelPreferenceJSON(preference entity.ModelPreference) modelPreferenceJSON {
	if preference.ModelID == "" {
		return modelPreferenceJSON{}
	}
	id, updated := preference.ModelID, preference.UpdatedAt.UTC()
	return modelPreferenceJSON{ModelID: &id, UpdatedAt: &updated}
}

func (h *handler) getModelPreference(w http.ResponseWriter, r *http.Request) {
	preference, err := h.preferences.Get(r.Context(), principalOf(r))
	if err != nil {
		apiError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toModelPreferenceJSON(preference))
}

func (h *handler) setModelPreference(w http.ResponseWriter, r *http.Request) {
	var request setModelPreferenceRequest
	if !decodeAPIJSON(w, r, &request, false) {
		return
	}
	if request.ModelID == nil {
		h.clearModelPreference(w, r)
		return
	}
	if *request.ModelID == "" {
		writeAPIError(w, http.StatusUnprocessableEntity, codeInvalidModel, "choose a model, or send null to use workflow defaults")
		return
	}
	preference, err := h.preferences.Set(r.Context(), principalOf(r), *request.ModelID)
	if err != nil {
		apiError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toModelPreferenceJSON(preference))
}

// clearModelPreference removes the saved model: new runs use each workflow
// step's own or its provider's default model again.
func (h *handler) clearModelPreference(w http.ResponseWriter, r *http.Request) {
	if err := h.preferences.Clear(r.Context(), principalOf(r)); err != nil {
		apiError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, modelPreferenceJSON{})
}
