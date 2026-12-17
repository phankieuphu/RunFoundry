package entity

import (
	"encoding/base64"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ProviderSignal is the provider of steps that send a Signal message through
// an externally managed signal-cli daemon instead of asking an AI.
const ProviderSignal = "signal"

// SignalSend sends one message to a group or a direct recipient.
const SignalSend = "send"

// SignalActions lists the Signal actions in the order the editor offers them.
var SignalActions = []string{SignalSend}

// SignalGroupInput is the group_id placeholder that asks for the group when
// the run starts, like an empty group_id with no recipient.
const SignalGroupInput = "{{ input.group_id }}"

const (
	// MaxSignalMessageRunes bounds one Signal message. signal-cli turns
	// longer texts into attachments, which steps do not send.
	MaxSignalMessageRunes = 2000
	// maxSignalGroupIDBytes bounds a group ID; real IDs are 24 or 44 bytes.
	maxSignalGroupIDBytes = 128
)

var (
	signalPhone      = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)
	signalUUID       = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	signalGroupInput = regexp.MustCompile(`^\{\{\s*input\.group_id\s*\}\}$`)
)

// SignalStatus is whether Signal is set up and its daemon answers.
type SignalStatus struct {
	Configured bool
	Reachable  bool
	// Account is the configured account, masked for display.
	Account string
}

// SignalGroup is a group the Signal account belongs to.
type SignalGroup struct {
	// ID is the group's base64 identifier, kept exactly as signal-cli gives it.
	ID          string
	Name        string
	Description string
	MemberCount int
}

// SignalMessage is one message to send. Exactly one of GroupID and
// Recipient is set.
type SignalMessage struct {
	GroupID   string
	Recipient string
	Message   string
	// Attachments are absolute paths of files inside the configured
	// attachments folder, already resolved and checked by the services.
	Attachments []string
}

// SignalSent is what a send reported.
type SignalSent struct {
	// Timestamp is the message's Unix time in milliseconds; 0 for a preview.
	Timestamp int64
	// Target is the group ID or recipient the message went to.
	Target string
	// DryRun is true when nothing was sent.
	DryRun bool
	// Recipients is how many per-recipient results the daemon reported, and
	// Failed how many of them failed. Failed > 0 is a partial delivery: the
	// daemon sent the message to some recipients only. It still counts as
	// sent, so it is never repeated without the user's confirmation.
	Recipients int
	Failed     int
}

// ValidSignalGroupID reports whether id is a base64 Signal group ID. The ID
// is only checked, never decoded and re-encoded, so it is kept exactly.
func ValidSignalGroupID(id string) bool {
	if id == "" || len(id) > maxSignalGroupIDBytes {
		return false
	}
	decoded, err := base64.StdEncoding.DecodeString(id)
	return err == nil && len(decoded) > 0
}

// ValidSignalRecipient reports whether recipient is a phone number in E.164
// form ("+15551234567") or a Signal account UUID.
func ValidSignalRecipient(recipient string) bool {
	return signalPhone.MatchString(recipient) || signalUUID.MatchString(recipient)
}

// ValidSignalAccount reports whether account is a signal-cli account: a
// phone number in E.164 form.
func ValidSignalAccount(account string) bool { return signalPhone.MatchString(account) }

// IsSignalGroupInput reports whether a group_id asks for the group when the
// run starts.
func IsSignalGroupInput(groupID string) bool { return signalGroupInput.MatchString(groupID) }

// ValidateSignalMessage checks a message before anything is sent, for live
// sends and previews alike. Errors wrap ErrInvalid and never include the
// message or the recipient.
func ValidateSignalMessage(msg SignalMessage) error {
	hasGroup, hasRecipient := msg.GroupID != "", msg.Recipient != ""
	switch {
	case hasGroup && hasRecipient:
		return fmt.Errorf("%w: a Signal message goes to a group or to a recipient, not both", ErrInvalid)
	case !hasGroup && !hasRecipient:
		return fmt.Errorf("%w: choose a Signal group or recipient", ErrInvalid)
	case hasGroup && !ValidSignalGroupID(msg.GroupID):
		return fmt.Errorf("%w: the Signal group ID is not a base64 group identifier", ErrInvalid)
	case hasRecipient && !ValidSignalRecipient(msg.Recipient):
		return fmt.Errorf("%w: a Signal recipient must be a phone number such as +15551234567 or an account UUID", ErrInvalid)
	}
	if strings.TrimSpace(msg.Message) == "" {
		return fmt.Errorf("%w: the Signal message is empty", ErrInvalid)
	}
	if !utf8.ValidString(msg.Message) {
		return fmt.Errorf("%w: the Signal message is not valid UTF-8", ErrInvalid)
	}
	if utf8.RuneCountInString(msg.Message) > MaxSignalMessageRunes {
		return fmt.Errorf("%w: the Signal message is longer than %d characters", ErrInvalid, MaxSignalMessageRunes)
	}
	if len(msg.Attachments) > MaxSignalAttachments {
		return fmt.Errorf("%w: a Signal message can have at most %d attachments", ErrInvalid, MaxSignalAttachments)
	}
	for _, path := range msg.Attachments {
		// Only paths the run service resolved inside the attachments folder
		// reach here; anything else is refused.
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return fmt.Errorf("%w: a Signal attachment must be a file in the attachments folder", ErrInvalid)
		}
	}
	return nil
}

// MaxSignalAttachments bounds the files one Signal message carries.
const MaxSignalAttachments = 10

// MaxSignalAttachmentBytes bounds one attached file (Signal's own limit is
// about 100 MB).
const MaxSignalAttachmentBytes = 100 << 20

// ValidSignalAttachmentName reports whether name is a file name relative to
// the attachments folder: forward slashes, no "." or ".." parts, not
// absolute, no backslashes or control characters.
func ValidSignalAttachmentName(name string) bool {
	if name == "" || len(name) > 512 || strings.HasPrefix(name, "/") || strings.ContainsAny(name, "\\:") {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

// SignalWritesAllowed is the one rule for whether a Signal message is really
// sent: the app runs live and the caller confirmed writes. Anything else is a
// preview. A caller's confirmation never overrides demo mode.
func SignalWritesAllowed(live, confirmed bool) bool { return live && confirmed }

// MaskSignalAccount hides all but the last four digits of an account, such
// as "+••••4567". An empty account stays empty.
func MaskSignalAccount(account string) string {
	if account == "" {
		return ""
	}
	runes := []rune(account)
	if len(runes) <= 4 {
		return "••••"
	}
	prefix := ""
	if runes[0] == '+' {
		prefix = "+"
	}
	return prefix + "••••" + string(runes[len(runes)-4:])
}

// IsSignal reports whether the step sends a Signal message.
func (s Step) IsSignal() bool { return s.Provider == ProviderSignal }

// AsksForSignalGroup reports whether the step sends to a group chosen when
// the run starts.
func (s Step) AsksForSignalGroup() bool {
	return s.IsSignal() && s.Recipient == "" && (s.GroupID == "" || IsSignalGroupInput(s.GroupID))
}

// SignalTarget returns the group or recipient a Signal step sends to in this
// run: the step's own values first, then the group chosen for it.
func (r Run) SignalTarget(step Step) (groupID, recipient string) {
	if step.AsksForSignalGroup() {
		return r.SignalGroups[step.ID], ""
	}
	return step.GroupID, step.Recipient
}
