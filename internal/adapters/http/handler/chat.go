package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"runfoundry/internal/domain/entity"
)

type chatSummaryJSON struct {
	ID       string    `json:"id"`
	Provider string    `json:"provider"`
	Title    string    `json:"title"`
	Created  time.Time `json:"created"`
	Updated  time.Time `json:"updated"`
	// RunID is the run the chat is linked to; absent when none.
	RunID string `json:"runId,omitempty"`
}

type messageJSON struct {
	Role    string    `json:"role"`
	Content string    `json:"content"`
	State   string    `json:"state"`
	Error   string    `json:"error"`
	Created time.Time `json:"created"`
}

type chatJSON struct {
	chatSummaryJSON
	Pending  bool          `json:"pending"`
	Messages []messageJSON `json:"messages"`
}

type createChatRequest struct {
	Provider string `json:"provider"`
	Content  string `json:"content"`
	// Supervision is an optional supervise-mode policy; omitted keeps the
	// original request and {"id"} response.
	Supervision json.RawMessage `json:"supervision"`
}

type sendMessageRequest struct {
	Content string `json:"content"`
}

// linkRunRequest links a chat to runId; null unlinks it.
type linkRunRequest struct {
	RunID *string `json:"runId"`
}

func (h *handler) listChats(w http.ResponseWriter, r *http.Request) {
	chats, err := h.chats.List()
	if err != nil {
		actionError(w, err)
		return
	}
	summaries := make([]chatSummaryJSON, 0, len(chats))
	for _, chat := range chats {
		summaries = append(summaries, toChatSummaryJSON(chat))
	}
	writeJSON(w, http.StatusOK, summaries)
}

func (h *handler) createChat(w http.ResponseWriter, r *http.Request) {
	var request createChatRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	if present(request.Supervision) {
		h.createSupervisedChat(w, r, request)
		return
	}
	id, err := h.chats.Create(request.Provider, request.Content)
	if err != nil {
		actionError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, startResponse{ID: id})
}

func (h *handler) getChat(w http.ResponseWriter, r *http.Request) {
	chat, err := h.chats.Get(r.PathValue("id"))
	if err != nil {
		actionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toChatJSON(chat))
}

func toChatJSON(chat entity.Chat) chatJSON {
	messages := make([]messageJSON, len(chat.Messages))
	for i, message := range chat.Messages {
		messages[i] = messageJSON{
			Role: string(message.Role), Content: message.Content, State: string(message.State),
			Error: message.Error, Created: message.Created,
		}
	}
	return chatJSON{chatSummaryJSON: toChatSummaryJSON(chat), Pending: chat.Pending(), Messages: messages}
}

// sendMessage answers 202: the reply is generated in the background.
func (h *handler) sendMessage(w http.ResponseWriter, r *http.Request) {
	var request sendMessageRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	if err := h.chats.Send(r.PathValue("id"), request.Content); err != nil {
		actionError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (h *handler) cancelReply(w http.ResponseWriter, r *http.Request) {
	if err := h.chats.Cancel(r.PathValue("id")); err != nil {
		actionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func toChatSummaryJSON(chat entity.Chat) chatSummaryJSON {
	return chatSummaryJSON{ID: chat.ID, Provider: chat.Provider, Title: chat.Title, Created: chat.Created, Updated: chat.Updated, RunID: chat.RunID}
}

// linkChatRun links the chat to an existing run (PUT) or unlinks it (DELETE,
// or PUT with a null runId) and answers with the chat.
func (h *handler) linkChatRun(w http.ResponseWriter, r *http.Request) {
	runID := ""
	if r.Method == http.MethodPut {
		var request linkRunRequest
		if !decodeAPIJSON(w, r, &request, false) {
			return
		}
		if request.RunID != nil {
			runID = strings.TrimSpace(*request.RunID)
			if runID == "" {
				writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "choose a run, or send null to unlink it")
				return
			}
			if _, err := h.service.Get(runID); err != nil {
				apiError(w, err)
				return
			}
		}
	}
	id := r.PathValue("id")
	if err := h.chats.LinkRun(id, runID); err != nil {
		if errors.Is(err, entity.ErrChatNotFound) {
			writeAPIError(w, http.StatusNotFound, codeChatNotFound, "chat not found")
			return
		}
		apiError(w, err)
		return
	}
	chat, err := h.chats.Get(id)
	if err != nil {
		apiError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toChatJSON(chat))
}
