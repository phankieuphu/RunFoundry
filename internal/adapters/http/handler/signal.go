package handler

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"runfoundry/internal/domain/entity"
)

// The Signal endpoints serve the Integrations page and the run form. A
// missing or unreachable daemon answers 503, a timeout 504 and other daemon
// failures 502. Messages never include message text, phone numbers or raw
// daemon responses.

const (
	// signalTimeout bounds one daemon call made for an endpoint.
	signalTimeout = 30 * time.Second
	// signalStatusTimeout bounds the health check of the status endpoint.
	signalStatusTimeout = 5 * time.Second
	// signalTestMessage is the only text the test endpoint sends, so it
	// cannot be used to send arbitrary messages.
	signalTestMessage = "RunFoundry test message: Signal notifications are connected."
)

type signalStatusJSON struct {
	Configured        bool   `json:"configured"`
	Reachable         bool   `json:"reachable"`
	Account           string `json:"account"`
	LiveWritesEnabled bool   `json:"liveWritesEnabled"`
}

type signalGroupJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type signalTestRequest struct {
	GroupID     string `json:"groupId"`
	AllowWrites bool   `json:"allowWrites"`
}

type signalTestResultJSON struct {
	Timestamp int64  `json:"timestamp"`
	Target    string `json:"target"`
	DryRun    bool   `json:"dryRun"`
}

// signalStatus always answers 200: an unconfigured or unreachable daemon is
// a state to show, not a failure.
func (h *handler) signalStatus(w http.ResponseWriter, r *http.Request) {
	status := signalStatusJSON{}
	if h.signal.Configured() == nil {
		status.Configured = true
		status.Account = entity.MaskSignalAccount(h.signal.Account())
		ctx, cancel := context.WithTimeout(r.Context(), signalStatusTimeout)
		status.Reachable = h.signal.Check(ctx) == nil
		cancel()
		status.LiveWritesEnabled = status.Reachable && h.live
	}
	writeJSON(w, http.StatusOK, status)
}

func (h *handler) signalGroups(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), signalTimeout)
	defer cancel()
	groups, err := h.signal.ListGroups(ctx)
	if err != nil {
		signalError(w, err)
		return
	}
	result := make([]signalGroupJSON, len(groups))
	for i, group := range groups {
		result[i] = signalGroupJSON{ID: group.ID, Name: group.Name}
	}
	writeJSON(w, http.StatusOK, result)
}

// signalTest previews, or with live mode and allowWrites sends, the fixed
// test message to a group the account belongs to.
func (h *handler) signalTest(w http.ResponseWriter, r *http.Request) {
	var request signalTestRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	if request.GroupID == "" {
		writeError(w, http.StatusBadRequest, "choose a Signal group")
		return
	}
	msg := entity.SignalMessage{GroupID: request.GroupID, Message: signalTestMessage}
	if err := entity.ValidateSignalMessage(msg); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.signal.Configured(); err != nil {
		signalError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), signalTimeout)
	defer cancel()
	// Only groups the account still belongs to and has not blocked.
	groups, err := h.signal.ListGroups(ctx)
	if err != nil {
		signalError(w, err)
		return
	}
	if !slices.ContainsFunc(groups, func(group entity.SignalGroup) bool { return group.ID == request.GroupID }) {
		writeError(w, http.StatusBadRequest, "choose a Signal group this account is a member of")
		return
	}
	if !entity.SignalWritesAllowed(h.live, request.AllowWrites) {
		writeJSON(w, http.StatusOK, signalTestResultJSON{Target: request.GroupID, DryRun: true})
		return
	}
	sent, err := h.signal.Send(ctx, msg)
	if err != nil {
		signalError(w, err)
		return
	}
	result := signalTestResultJSON{Timestamp: sent.Timestamp, Target: request.GroupID, DryRun: sent.DryRun}
	if sent.DryRun {
		result.Timestamp = 0
	}
	writeJSON(w, http.StatusOK, result)
}

func signalError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, entity.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, entity.ErrSignalUnavailable):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, entity.ErrSignalDeliveryUnknown) && errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, entity.ErrSignalDeliveryUnknown.Error())
	case errors.Is(err, entity.ErrSignalDeliveryUnknown):
		writeError(w, http.StatusBadGateway, entity.ErrSignalDeliveryUnknown.Error())
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, "the signal-cli daemon did not answer in time")
	default:
		writeError(w, http.StatusBadGateway, err.Error())
	}
}
