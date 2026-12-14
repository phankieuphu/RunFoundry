package handler

import (
	"net/http"
	"slices"
	"strings"

	"runfoundry/internal/domain/entity"
)

// libraryItemJSON is a skill or a script.
type libraryItemJSON struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Content     string `json:"content"`
}

func sortByName(items []libraryItemJSON) []libraryItemJSON {
	slices.SortFunc(items, func(a, b libraryItemJSON) int { return strings.Compare(a.Name, b.Name) })
	return items
}

func (h *handler) listSkills(w http.ResponseWriter, _ *http.Request) {
	skills, err := h.library.Skills()
	if err != nil {
		actionError(w, err)
		return
	}
	items := make([]libraryItemJSON, len(skills))
	for i, skill := range skills {
		items[i] = libraryItemJSON{Name: skill.Name, Description: skill.Description, Content: skill.Content}
	}
	writeJSON(w, http.StatusOK, sortByName(items))
}

func (h *handler) getSkill(w http.ResponseWriter, r *http.Request) {
	skill, err := h.library.Skill(r.PathValue("name"))
	if err != nil {
		actionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, libraryItemJSON{Name: skill.Name, Description: skill.Description, Content: skill.Content})
}

func (h *handler) saveSkill(w http.ResponseWriter, r *http.Request) {
	var body libraryItemJSON
	if !decodeJSON(w, r, &body) {
		return
	}
	skill := entity.Skill{Name: r.PathValue("name"), Description: strings.TrimSpace(body.Description), Content: body.Content}
	if err := h.library.SaveSkill(skill); err != nil {
		actionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, libraryItemJSON{Name: skill.Name, Description: skill.Description, Content: skill.Content})
}

func (h *handler) deleteSkill(w http.ResponseWriter, r *http.Request) {
	if err := h.library.DeleteSkill(r.PathValue("name")); err != nil {
		actionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) listScripts(w http.ResponseWriter, _ *http.Request) {
	scripts, err := h.library.Scripts()
	if err != nil {
		actionError(w, err)
		return
	}
	items := make([]libraryItemJSON, len(scripts))
	for i, script := range scripts {
		items[i] = libraryItemJSON{Name: script.Name, Description: script.Description, Content: script.Content}
	}
	writeJSON(w, http.StatusOK, sortByName(items))
}

func (h *handler) getScript(w http.ResponseWriter, r *http.Request) {
	script, err := h.library.Script(r.PathValue("name"))
	if err != nil {
		actionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, libraryItemJSON{Name: script.Name, Description: script.Description, Content: script.Content})
}

func (h *handler) saveScript(w http.ResponseWriter, r *http.Request) {
	var body libraryItemJSON
	if !decodeJSON(w, r, &body) {
		return
	}
	script := entity.Script{Name: r.PathValue("name"), Description: strings.TrimSpace(body.Description), Content: body.Content}
	if err := h.library.SaveScript(script); err != nil {
		actionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, libraryItemJSON{Name: script.Name, Description: script.Description, Content: script.Content})
}

func (h *handler) deleteScript(w http.ResponseWriter, r *http.Request) {
	if err := h.library.DeleteScript(r.PathValue("name")); err != nil {
		actionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
