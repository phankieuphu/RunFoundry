package handler

import (
	_ "embed"
	"errors"
	"html/template"
	"log"
	"net/http"
	"sort"
	"strings"

	"ai-workflow-runner/internal/domain/entity"
	"ai-workflow-runner/internal/domain/ports"
)

//go:embed index.html
var page string

var view = template.Must(template.New("page").Parse(page))

type handler struct {
	service     ports.RunService
	definitions map[string]entity.Definition
	names       []string
	live        bool
}

type pageData struct {
	Live      bool
	Workflows []string
	History   []entity.Run
	Run       *entity.Run
}

func New(service ports.RunService, definitions map[string]entity.Definition, host string, live bool) http.Handler {
	h := handler{service: service, definitions: definitions, live: live}
	for name := range definitions {
		h.names = append(h.names, name)
	}
	sort.Strings(h.names)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", h.home)
	mux.HandleFunc("POST /runs", h.start)
	mux.HandleFunc("GET /runs/{id}", h.detail)
	mux.HandleFunc("POST /runs/{id}/cancel", h.cancel)
	mux.HandleFunc("POST /runs/{id}/retry", h.retry)
	mux.HandleFunc("GET /runs/{id}/export", h.export)
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host {
			http.Error(w, "unexpected host", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		protected.ServeHTTP(w, r)
	})
}

func (h handler) home(w http.ResponseWriter, r *http.Request) {
	history, err := h.service.List()
	if err != nil {
		log.Print(err)
		http.Error(w, "could not load run history", http.StatusInternalServerError)
		return
	}
	render(w, pageData{Live: h.live, Workflows: h.names, History: history})
}

func (h handler) detail(w http.ResponseWriter, r *http.Request) {
	run, err := h.service.Get(r.PathValue("id"))
	if err != nil {
		actionError(w, err)
		return
	}
	render(w, pageData{Live: h.live, Run: &run})
}

func (h handler) start(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid or oversized form", http.StatusBadRequest)
		return
	}
	definition, ok := h.definitions[r.PostForm.Get("workflow")]
	if !ok {
		http.Error(w, "choose a workflow", http.StatusBadRequest)
		return
	}
	brief := r.PostForm.Get("brief")
	if strings.TrimSpace(brief) == "" || len(brief) > entity.MaxPromptBytes {
		http.Error(w, "brief must be non-empty and at most 1 MiB", http.StatusBadRequest)
		return
	}
	id, err := h.service.Start(definition, brief)
	redirect(w, r, id, err)
}

func (h handler) cancel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	redirect(w, r, id, h.service.Cancel(id))
}

func (h handler) retry(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	redirect(w, r, id, h.service.Retry(id))
}

func (h handler) export(w http.ResponseWriter, r *http.Request) {
	run, err := h.service.Get(r.PathValue("id"))
	if err != nil {
		actionError(w, err)
		return
	}
	markdown, err := run.Markdown()
	if err != nil {
		actionError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+run.Definition.ID+`.md"`)
	if _, err := w.Write([]byte(markdown)); err != nil {
		log.Print(err)
	}
}

func render(w http.ResponseWriter, data pageData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := view.Execute(w, data); err != nil {
		log.Print(err)
	}
}

func redirect(w http.ResponseWriter, r *http.Request, id string, err error) {
	if err != nil {
		actionError(w, err)
		return
	}
	http.Redirect(w, r, "/runs/"+id, http.StatusSeeOther)
}

func actionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, entity.ErrNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, entity.ErrBusy), errors.Is(err, entity.ErrState):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		log.Print(err)
		http.Error(w, "workflow operation failed", http.StatusInternalServerError)
	}
}
