package handler

import (
	"errors"
	"io/fs"
	"log"
	"net/http"
	"sort"

	"ai-workflow-runner/internal/domain/entity"
)

func (h *handler) workflow(id string) (entity.Definition, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	definition, ok := h.definitions[id]
	return definition, ok
}

func (h *handler) createWorkflow(w http.ResponseWriter, r *http.Request) {
	if h.saveWorkflow == nil {
		writeError(w, http.StatusServiceUnavailable, "workflow storage is unavailable")
		return
	}
	var definition entity.Definition
	if !decodeJSON(w, r, &definition) {
		return
	}
	if len(definition.ID) > 200 {
		writeError(w, http.StatusBadRequest, "workflow ID must be at most 200 characters")
		return
	}
	if err := h.service.Validate(definition); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if _, exists := h.definitions[definition.ID]; exists {
		writeError(w, http.StatusConflict, "workflow ID already exists")
		return
	}
	if err := h.saveWorkflow(definition); err != nil {
		if errors.Is(err, fs.ErrExist) {
			writeError(w, http.StatusConflict, "workflow file already exists")
			return
		}
		log.Printf("save workflow %q: %v", definition.ID, err)
		writeError(w, http.StatusInternalServerError, "could not save workflow")
		return
	}
	h.definitions[definition.ID] = definition
	h.names = append(h.names, definition.ID)
	sort.Strings(h.names)
	writeJSON(w, http.StatusCreated, toWorkflowJSON(definition))
}
