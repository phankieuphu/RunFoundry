package models

import "time"

// The JSON field names are the stored format. Keep them stable so existing
// databases stay readable when domain entities change.

type Run struct {
	ID         string
	Definition Definition
	Brief      string
	State      string
	Created    time.Time
}

type Definition struct {
	Version int
	ID      string
	Steps   []Step
}

type Step struct {
	ID                string
	Provider          string
	Prompt            string
	Timeout           string
	ResponseStructure string `json:",omitempty"`
}

type Attempt struct {
	Step   int
	State  string
	Output string
	Error  string
}
