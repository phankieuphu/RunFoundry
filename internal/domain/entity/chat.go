package entity

import (
	"strings"
	"time"
	"unicode/utf8"
)

type Role string

const (
	User      Role = "user"
	Assistant Role = "assistant"
)

// Chat is a free-form conversation with one provider, outside any workflow.
type Chat struct {
	ID       string
	Provider string
	Title    string
	Created  time.Time
	Updated  time.Time
	Messages []Message
	// RunID links the chat to a workflow run (empty when none), so the chat
	// can show the run and supervise it. It is set explicitly, never
	// guessed from the conversation.
	RunID string
}

// Message is one turn. User messages are always Succeeded. An assistant
// message is Running while its reply is generated, then Succeeded, Failed,
// Canceled or Interrupted.
type Message struct {
	Role    Role
	Content string
	State   State
	Error   string
	Created time.Time
}

// maxTitleRunes bounds the title taken from the first message.
const maxTitleRunes = 60

// ChatTitle derives a one-line title from the first message.
func ChatTitle(content string) string {
	title := strings.Join(strings.Fields(content), " ")
	if utf8.RuneCountInString(title) <= maxTitleRunes {
		return title
	}
	runes := []rune(title)
	return string(runes[:maxTitleRunes-1]) + "…"
}

// Pending reports whether the chat is waiting for an assistant reply.
func (c Chat) Pending() bool {
	if len(c.Messages) == 0 {
		return false
	}
	last := c.Messages[len(c.Messages)-1]
	return last.Role == Assistant && last.State == Running
}

// FinishReply settles the pending assistant message.
func (c *Chat) FinishReply(state State, content, detail string) {
	if !c.Pending() {
		return
	}
	reply := &c.Messages[len(c.Messages)-1]
	reply.State, reply.Content, reply.Error = state, content, detail
}

const transcriptHeader = "You are a helpful assistant in a chat. The conversation so far is below. " +
	"Reply only with the assistant's next message, without a speaker label.\n\n"

const omittedNote = "(Earlier messages were omitted.)\n\n"

// Prompt renders the conversation before the pending reply as one prompt.
// A chat with one message sends it unchanged. Longer chats send a transcript,
// dropping the oldest turns to stay within MaxPromptBytes. Assistant replies
// that did not succeed are left out.
func (c Chat) Prompt() (string, error) {
	var turns []Message
	for _, message := range c.Messages {
		if message.Role == User || message.State == Succeeded {
			turns = append(turns, message)
		}
	}
	if len(turns) == 0 || turns[len(turns)-1].Role != User {
		return "", ErrInvalid
	}
	if len(turns) == 1 {
		return turns[0].Content, nil
	}

	budget := MaxPromptBytes - len(transcriptHeader) - len(omittedNote)
	var blocks []string
	for i := len(turns) - 1; i >= 0; i-- {
		label := "User"
		if turns[i].Role == Assistant {
			label = "Assistant"
		}
		block := label + ":\n" + turns[i].Content + "\n\n"
		if len(block) > budget {
			break
		}
		budget -= len(block)
		blocks = append(blocks, block)
	}
	if len(blocks) == 0 {
		return "", ErrInvalid
	}
	var prompt strings.Builder
	prompt.WriteString(transcriptHeader)
	if len(blocks) < len(turns) {
		prompt.WriteString(omittedNote)
	}
	for i := len(blocks) - 1; i >= 0; i-- {
		prompt.WriteString(blocks[i])
	}
	prompt.WriteString("Assistant:\n")
	return prompt.String(), nil
}
