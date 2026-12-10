package entity

// Definition is a versioned, ordered list of steps loaded from a workflow file.
type Definition struct {
	Version int
	ID      string
	Steps   []Step
}

// Step sends one rendered prompt to one provider.
type Step struct {
	ID       string
	Provider string
	Prompt   string
	Timeout  string
}

// MaxPromptBytes bounds a brief and every rendered prompt.
const MaxPromptBytes = 1 << 20
