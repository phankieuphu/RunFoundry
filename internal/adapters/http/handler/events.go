package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"runfoundry/internal/domain/entity"
)

// Server-sent events. A stream opens with a "snapshot" event holding the same
// JSON as the matching GET endpoint, then sends "text" events with new text
// for an item being generated, and a new "snapshot" after every other change.
// Run text events carry "attempt", the index of the running attempt the text
// extends: steps of a run can generate text at the same time.
// EventSource reconnects on its own and gets a fresh snapshot.

const (
	// eventsHeartbeat keeps idle streams open through proxies and lets a dead
	// client be noticed.
	eventsHeartbeat = 15 * time.Second
	// eventsWriteTimeout bounds each write; the server's WriteTimeout would
	// otherwise end every stream after 30 seconds.
	eventsWriteTimeout = 30 * time.Second
)

type textEventJSON struct {
	Text    string `json:"text"`
	Attempt *int   `json:"attempt,omitempty"`
}

func (h *handler) runEvents(w http.ResponseWriter, r *http.Request) {
	updates, err := h.service.Watch(r.Context(), r.PathValue("id"))
	if err != nil {
		actionError(w, err)
		return
	}
	// Each snapshot carries the run's supervision; a change of it is also
	// sent as a "supervision.updated" event. Clients drop events whose
	// revision is older than the one they have.
	// Supervise-mode events follow, each in an envelope with an eventId
	// for deduplication and the execution revision.
	var last *supervisionJSON
	var execution *executionEvents
	if h.executions != nil {
		execution = &executionEvents{executions: h.executions, runID: r.PathValue("id"), metrics: h.metrics}
	}
	streamEvents(w, r.Context(), updates, true, func(run *entity.Run) any {
		result := toRunJSON(*run)
		result.Supervision = h.supervisionOf(r, run.ID)
		return result
	}, func(snapshot any) []namedEvent {
		var events []namedEvent
		current := snapshot.(runJSON).Supervision
		if current != nil && (last == nil || last.Revision != current.Revision || last.Status != current.Status ||
			last.Eligible != current.Eligible) {
			last = current
			events = append(events, namedEvent{"supervision.updated", current})
		}
		if execution != nil {
			events = append(events, execution.next(r.Context())...)
		}
		return events
	})
}

func (h *handler) chatEvents(w http.ResponseWriter, r *http.Request) {
	updates, err := h.chats.Watch(r.Context(), r.PathValue("id"))
	if err != nil {
		actionError(w, err)
		return
	}
	streamEvents(w, r.Context(), updates, false, func(chat *entity.Chat) any { return toChatJSON(*chat) }, nil)
}

// streamEvents writes updates until the client leaves, the server shuts down
// (which cancels ctx) or the watch ends. withPart adds each text update's part
// to its event as "attempt".
// extra, when set, may add more events after each snapshot.
func streamEvents[T any](w http.ResponseWriter, ctx context.Context, updates <-chan entity.Update[T], withPart bool, snapshot func(*T) any,
	extra func(snapshot any) []namedEvent) {
	controller := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	write := func(event string, value any) bool {
		data, err := json.Marshal(value)
		if err != nil {
			return false
		}
		if err := controller.SetWriteDeadline(time.Now().Add(eventsWriteTimeout)); err != nil {
			return false
		}
		if event == "" {
			_, err = fmt.Fprint(w, ": ping\n\n")
		} else {
			_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
		}
		return err == nil && controller.Flush() == nil
	}

	heartbeat := time.NewTicker(eventsHeartbeat)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			if !write("", nil) {
				return
			}
		case update, ok := <-updates:
			if !ok {
				return
			}
			var sent bool
			if update.Snapshot != nil {
				value := snapshot(update.Snapshot)
				sent = write("snapshot", value)
				if sent && extra != nil {
					for _, event := range extra(value) {
						if sent = write(event.name, event.data); !sent {
							break
						}
					}
				}
			} else {
				event := textEventJSON{Text: update.Text}
				if withPart {
					event.Attempt = &update.Part
				}
				sent = write("text", event)
			}
			if !sent {
				return
			}
		}
	}
}

func (h *handler) continueRun(w http.ResponseWriter, r *http.Request) {
	if h.guardRunControl(w, r, "continue") {
		return
	}
	// ?step= continues one step; without it, every step with partial output.
	if err := h.service.Continue(r.PathValue("id"), r.URL.Query().Get("step")); err != nil {
		actionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
