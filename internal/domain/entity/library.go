package entity

import (
	"fmt"
	"regexp"
	"strings"
)

// Skill is a named set of instructions from the user's library that agent
// steps can follow. Claude loads it as a real skill; other providers get it
// in the prompt.
type Skill struct {
	Name        string
	Description string
	// Content is the skill's Markdown instructions, without front matter.
	Content string
}

// Script is a named executable from the user's library that agents may run
// while they work on a step, such as a test, lint or deploy-preview script.
type Script struct {
	Name        string
	Description string
	// Content is the script's source. Without a "#!" line it runs with sh.
	Content string
}

// MaxLibraryItemBytes bounds a skill's or script's content.
const MaxLibraryItemBytes = 256 << 10

var libraryName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// ValidateLibraryItem checks a skill's or script's name, description and
// content. kind ("skill" or "script") names it in errors.
func ValidateLibraryItem(kind, name, description, content string) error {
	switch {
	case !libraryName.MatchString(name):
		return fmt.Errorf("%w: %s name %q must be 1-64 lowercase letters, digits or dashes, starting with a letter or digit", ErrInvalid, kind, name)
	case strings.TrimSpace(description) == "":
		return fmt.Errorf("%w: %s %q needs a description: it tells the agent when to use it", ErrInvalid, kind, name)
	case strings.ContainsAny(description, "\r\n"):
		return fmt.Errorf("%w: %s %q: the description must be one line", ErrInvalid, kind, name)
	case strings.TrimSpace(content) == "":
		return fmt.Errorf("%w: %s %q is empty", ErrInvalid, kind, name)
	case len(content) > MaxLibraryItemBytes:
		return fmt.Errorf("%w: %s %q is larger than %d KiB", ErrInvalid, kind, name, MaxLibraryItemBytes>>10)
	}
	return nil
}

func (s Skill) Validate() error {
	return ValidateLibraryItem("skill", s.Name, s.Description, s.Content)
}

func (s Script) Validate() error {
	return ValidateLibraryItem("script", s.Name, s.Description, s.Content)
}
