package handler

import (
	"log"
	"net/http"
	"sort"

	"ai-workflow-runner/internal/adapters/yaml"
	"ai-workflow-runner/internal/domain/entity"
)

func (h *handler) workflow(id string) (entity.Definition, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	definition, ok := h.definitions[id]
	return definition, ok
}

func (h *handler) getWorkflowDefinition(w http.ResponseWriter, r *http.Request) {
	definition, ok := h.workflow(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "workflow not found")
		return
	}
	data, err := yaml.Encode(definition)
	if err != nil {
		actionError(w, err)
		return
	}
	type editableStep struct {
		stepJSON
		Prompt            string `json:"prompt"`
		ResponseStructure string `json:"responseStructure,omitempty"`
	}
	steps := make([]editableStep, 0, len(definition.Steps))
	for _, step := range definition.Steps {
		steps = append(steps, editableStep{
			stepJSON:          stepJSON{ID: step.ID, Provider: step.Provider, Timeout: step.Timeout},
			Prompt:            step.Prompt,
			ResponseStructure: step.ResponseStructure,
		})
	}
	writeJSON(w, http.StatusOK, struct {
		YAML  string         `json:"yaml"`
		Steps []editableStep `json:"steps"`
	}{YAML: string(data), Steps: steps})
}

func (h *handler) updateWorkflowDefinition(w http.ResponseWriter, r *http.Request) {
	if h.saveWorkflowEdit == nil {
		writeError(w, http.StatusServiceUnavailable, "workflow editing is unavailable")
		return
	}
	var request struct {
		YAML string `json:"yaml"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	data := []byte(request.YAML)
	definition, err := yaml.Decode(data)
	if err == nil {
		err = h.service.Validate(definition)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	creating := r.Method == http.MethodPost
	id := definition.ID
	if !creating && id != r.PathValue("id") {
		writeError(w, http.StatusBadRequest, "workflow ID cannot be changed")
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	_, exists := h.definitions[id]
	if creating && exists {
		writeError(w, http.StatusConflict, "workflow ID already exists")
		return
	}
	if !creating && !exists {
		writeError(w, http.StatusNotFound, "workflow not found")
		return
	}
	if err := h.saveWorkflowEdit(id, data); err != nil {
		log.Printf("save workflow edit: %v", err)
		writeError(w, http.StatusInternalServerError, "could not save workflow")
		return
	}
	h.definitions[id] = definition
	if creating {
		h.names = append(h.names, id)
		sort.Strings(h.names)
		writeJSON(w, http.StatusCreated, toWorkflowJSON(definition))
		return
	}
	writeJSON(w, http.StatusOK, toWorkflowJSON(definition))
}
