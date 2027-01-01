package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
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

// identityRecheck is how often a multi-user stream checks its caller's
// session and permissions again, so a revocation ends it within seconds.
var identityRecheck = 3 * time.Second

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
	caller, identified := callerOf(r)
	if h.executions != nil {
		execution = &executionEvents{executions: h.executions, runID: r.PathValue("id"), metrics: h.metrics, names: &actorNames{identity: h.identity}}
		if identified {
			execution.caller = &caller
		}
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
	}, h.streamGuard(r, &caller))
}

func (h *handler) chatEvents(w http.ResponseWriter, r *http.Request) {
	updates, err := h.chats.Watch(r.Context(), r.PathValue("id"))
	if err != nil {
		actionError(w, err)
		return
	}
	caller, _ := callerOf(r)
	streamEvents(w, r.Context(), updates, false, func(chat *entity.Chat) any { return toChatJSON(*chat) }, nil, h.streamGuard(r, &caller))
}

type identityEventJSON struct {
	EventID    string         `json:"eventId"`
	UserID     string         `json:"userId,omitempty"`
	Reason     string         `json:"reason,omitempty"`
	OccurredAt time.Time      `json:"occurredAt"`
	Data       map[string]any `json:"data,omitempty"`
}

// streamGuard revalidates a multi-user stream's credential. It ends the
// stream when the session is revoked or expired or the account disabled,
// and tells the client when the caller's permissions changed (it then
// refetches its controls, whatever the execution revision). current is
// updated in place, so the stream's own filtering follows. Storage
// failures end the stream without an event: the client reconnects and
// gets an authoritative answer. Nil without identities.
func (h *handler) streamGuard(r *http.Request, current *entity.Principal) func() ([]namedEvent, bool) {
	cred, ok := r.Context().Value(credentialKey{}).(credential)
	if h.identity == nil || !ok {
		return nil
	}
	return func() ([]namedEvent, bool) {
		now := time.Now().UTC()
		event := identityEventJSON{UserID: current.UserID, OccurredAt: now}
		p, err := h.identity.Revalidate(r.Context(), cred.secret)
		switch {
		case err == nil:
		case errors.Is(err, entity.ErrAuthUnavailable):
			return nil, true
		case errors.Is(err, entity.ErrAccountDisabled):
			event.EventID, event.Reason = "identity:disabled:"+current.UserID, "account_disabled"
			return []namedEvent{{"identity.account.disabled", event}}, true
		default:
			event.EventID, event.Reason = "identity:revoked:"+current.SessionID+current.TokenID, "session_revoked"
			return []namedEvent{{"identity.session.revoked", event}}, true
		}
		changed := p.Role != current.Role || !slices.Equal(p.Permissions, current.Permissions)
		*current = p
		if !changed {
			return nil, false
		}
		event.EventID = "identity:permissions:" + strconv.FormatInt(now.UnixNano(), 10)
		event.Data = map[string]any{"role": optional(string(p.Role)), "permissions": h.toPrincipalJSON(p).Permissions}
		// A caller who may no longer read runs loses the stream too.
		return []namedEvent{{"identity.permissions.updated", event}}, !p.Can(entity.PermRunsRead)
	}
}

// streamEvents writes updates until the client leaves, the server shuts down
// (which cancels ctx) or the watch ends. withPart adds each text update's part
// to its event as "attempt".
// extra, when set, may add more events after each snapshot.
// guard, when set, runs every identityRecheck; it may add events and end
// the stream.
func streamEvents[T any](w http.ResponseWriter, ctx context.Context, updates <-chan entity.Update[T], withPart bool, snapshot func(*T) any,
	extra func(snapshot any) []namedEvent, guard func() ([]namedEvent, bool)) {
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
	var recheck <-chan time.Time
	if guard != nil {
		ticker := time.NewTicker(identityRecheck)
		defer ticker.Stop()
		recheck = ticker.C
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-recheck:
			events, end := guard()
			for _, event := range events {
				if !write(event.name, event.data) {
					return
				}
			}
			if end {
				return
			}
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

// fixPromotionJSON is what saving a run's fix steps into its workflow did.
type fixPromotionJSON struct {
	Workflow string        `json:"workflow"`
	Promoted []string      `json:"promoted"`
	Skipped  []fixSkipJSON `json:"skipped"`
}

type fixSkipJSON struct {
	Step   string `json:"step"`
	Reason string `json:"reason"`
}

// promoteRunFixes saves the fix steps the supervisor added to a stopped run
// into the workflow the run came from. The user asks for it on the run page.
func (h *handler) promoteRunFixes(w http.ResponseWriter, r *http.Request) {
	run, err := h.service.Get(r.PathValue("id"))
	if err != nil {
		actionError(w, err)
		return
	}
	if run.State == entity.Running {
		writeError(w, http.StatusConflict, "the run is still running; save its fix steps once it stops")
		return
	}
	result, err := h.workflows.SaveRunFixes(run)
	if err != nil {
		actionError(w, err)
		return
	}
	if err := h.service.MarkFixesPromoted(run.ID, result.Promoted); err != nil {
		actionError(w, err)
		return
	}
	out := fixPromotionJSON{Workflow: result.Workflow, Promoted: append([]string{}, result.Promoted...), Skipped: []fixSkipJSON{}}
	for _, skip := range result.Skipped {
		out.Skipped = append(out.Skipped, fixSkipJSON(skip))
	}
	writeJSON(w, http.StatusOK, out)
}
