package models

import "time"

// Chat is the JSON stored in chats.data. Keep the field names stable so
// existing databases stay readable when domain entities change.
type Chat struct {
	Messages []Message
	// RunID is the linked run; absent in older chats.
	RunID string `json:",omitempty"`
}

type Message struct {
	Role    string
	Content string
	State   string
	Error   string
	Created time.Time
}
