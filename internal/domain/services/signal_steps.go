package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// WithSignal lets workflows use Signal steps, sent through signal.
func WithSignal(signal ports.Signal) RunOption {
	return func(s *RunService) { s.signal = signal }
}

// WithSignalLiveWrites says whether this process may really send Signal
// messages (the app runs live). Runs still need the user's confirmation;
// without both, Signal steps only preview.
func WithSignalLiveWrites(live bool) RunOption {
	return func(s *RunService) { s.signalLive = live }
}

// WithSignalAttachments sets the only folder Signal steps may attach files
// from. Empty, the default, refuses every attachment.
func WithSignalAttachments(dir string) RunOption {
	return func(s *RunService) { s.signalAttachments = dir }
}

// signalCall is a Signal step with its message filled in, ready to run.
type signalCall struct {
	msg entity.SignalMessage
	// live is true when the message is really sent; otherwise it is only
	// checked and previewed.
	live bool
}

// signalOutput is a Signal step's output: what was sent, without the message
// or the recipient. Recipients and Failed count the daemon's per-recipient
// results; Failed > 0 marks a partial delivery.
type signalOutput struct {
	Timestamp  int64  `json:"timestamp"`
	Target     string `json:"target"`
	DryRun     bool   `json:"dryRun"`
	Recipients int    `json:"recipients,omitempty"`
	Failed     int    `json:"failed,omitempty"`
}

// validateSignal checks a step with provider "signal".
func (s *RunService) validateSignal(step entity.Step) error {
	if s.signal == nil {
		return fmt.Errorf("step %q uses Signal, but Signal steps are not available", step.ID)
	}
	if step.Prompt != "" || step.ResponseStructure != "" {
		return fmt.Errorf("step %q sends a Signal message; remove its prompt and response_structure", step.ID)
	}
	if step.Repo != "" || step.Number != 0 || step.Title != "" || step.Body != "" || len(step.Labels) != 0 ||
		step.Head != "" || step.Base != "" || step.Draft || step.Reason != "" {
		return fmt.Errorf("step %q: repo, number, title, body, labels, head, base, draft and reason are not used by Signal steps", step.ID)
	}
	if step.Project != "" || step.Issue != "" || step.IssueType != "" {
		return fmt.Errorf("step %q: project, issue and issue_type are only for provider %q", step.ID, entity.ProviderJira)
	}
	switch step.Action {
	case entity.SignalSend:
	case "":
		return fmt.Errorf("step %q: choose a Signal action: %s", step.ID, strings.Join(entity.SignalActions, ", "))
	default:
		return fmt.Errorf("step %q has unknown Signal action %q; use one of %s", step.ID, step.Action, strings.Join(entity.SignalActions, ", "))
	}
	if strings.TrimSpace(step.Message) == "" {
		return fmt.Errorf("step %q: send needs a message", step.ID)
	}
	if step.GroupID != "" && step.Recipient != "" {
		return fmt.Errorf("step %q: send to a group_id or a recipient, not both", step.ID)
	}
	if step.GroupID != "" && !entity.IsSignalGroupInput(step.GroupID) && !entity.ValidSignalGroupID(step.GroupID) {
		return fmt.Errorf("step %q: group_id must be a base64 Signal group ID or %s", step.ID, entity.SignalGroupInput)
	}
	if step.Recipient != "" && !entity.ValidSignalRecipient(step.Recipient) {
		return fmt.Errorf("step %q: recipient must be a phone number such as +15551234567 or a Signal account UUID", step.ID)
	}
	if len(step.Attachments) > entity.MaxSignalAttachments {
		return fmt.Errorf("step %q: a Signal message can have at most %d attachments", step.ID, entity.MaxSignalAttachments)
	}
	for _, name := range step.Attachments {
		if !entity.ValidSignalAttachmentName(name) {
			return fmt.Errorf("step %q: attachment %q must be a file name relative to the attachments folder (%s), such as reports/summary.pdf", step.ID, name, envSignalAttachments)
		}
	}
	return nil
}

// envSignalAttachments names the setting in errors.
const envSignalAttachments = "SIGNAL_ATTACHMENTS_DIR"

// resolveAttachments turns a step's attachment names into absolute paths of
// regular files inside the attachments folder, following symbolic links. A
// name that leaves the folder, or a missing folder, is refused: the daemon
// only ever gets files the operator put there.
func (s *RunService) resolveAttachments(names []string) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	if s.signalAttachments == "" {
		return nil, fmt.Errorf("%w: Signal attachments are turned off; set %s to the folder they may come from", entity.ErrInvalid, envSignalAttachments)
	}
	root, err := filepath.Abs(s.signalAttachments)
	if err == nil {
		root, err = filepath.EvalSymlinks(root)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: the Signal attachments folder (%s) cannot be read", entity.ErrInvalid, envSignalAttachments)
	}
	paths := make([]string, 0, len(names))
	for _, name := range names {
		if !entity.ValidSignalAttachmentName(name) {
			return nil, fmt.Errorf("%w: attachment %q is not a file name inside the attachments folder", entity.ErrInvalid, name)
		}
		path, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			return nil, fmt.Errorf("%w: attachment %q does not exist in the attachments folder", entity.ErrInvalid, name)
		}
		if rel, err := filepath.Rel(root, path); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return nil, fmt.Errorf("%w: attachment %q points outside the attachments folder", entity.ErrInvalid, name)
		}
		info, err := os.Stat(path)
		switch {
		case err != nil || !info.Mode().IsRegular():
			return nil, fmt.Errorf("%w: attachment %q is not a regular file", entity.ErrInvalid, name)
		case info.Size() > entity.MaxSignalAttachmentBytes:
			return nil, fmt.Errorf("%w: attachment %q is larger than %d MB", entity.ErrInvalid, name, entity.MaxSignalAttachmentBytes>>20)
		}
		paths = append(paths, path)
	}
	return paths, nil
}

// signalInputs checks that every Signal step that asks for a group has one,
// and returns the group IDs the run keeps. IDs are kept exactly as given.
func (s *RunService) signalInputs(def entity.Definition, given map[string]string) (map[string]string, error) {
	asks := make(map[string]bool)
	var kept map[string]string
	usesSignal := false
	for _, step := range def.Steps {
		if !step.IsSignal() {
			continue
		}
		usesSignal = true
		if len(step.Attachments) > 0 && s.signalAttachments == "" {
			return nil, fmt.Errorf("%w: step %q attaches files, but Signal attachments are turned off; set %s", entity.ErrInvalid, step.ID, envSignalAttachments)
		}
		if !step.AsksForSignalGroup() {
			continue
		}
		asks[step.ID] = true
		id := given[step.ID]
		if strings.TrimSpace(id) == "" {
			return nil, fmt.Errorf("%w: choose the Signal group for step %q", entity.ErrInvalid, step.ID)
		}
		if !entity.ValidSignalGroupID(id) {
			return nil, fmt.Errorf("%w: step %q: the Signal group ID is not a base64 group identifier", entity.ErrInvalid, step.ID)
		}
		if kept == nil {
			kept = make(map[string]string)
		}
		kept[step.ID] = id
	}
	for id := range given {
		if !asks[id] {
			return nil, fmt.Errorf("%w: %q is not a Signal step that asks for a group", entity.ErrInvalid, id)
		}
	}
	if usesSignal {
		if err := s.signal.Configured(); err != nil {
			return nil, err
		}
	}
	return kept, nil
}

// prepareSignal fills in the message of a Signal step for one attempt and
// decides, from this process and the run's confirmation, whether it is sent.
func (s *RunService) prepareSignal(run entity.Run, step entity.Step, outputs map[string]string) (signalCall, error) {
	groupID, recipient := run.SignalTarget(step)
	call := signalCall{live: entity.SignalWritesAllowed(s.signalLive, run.SignalAllowWrites)}
	message, err := renderPrompt(step.Message, run.Brief, outputs)
	if err != nil {
		return call, err
	}
	if strings.TrimSpace(message) == "" {
		return call, fmt.Errorf("the message is empty after filling in its placeholders")
	}
	message = cutRunes(message, entity.MaxSignalMessageRunes, "\n\n(Cut to fit 2,000 characters.)")
	attachments, err := s.resolveAttachments(step.Attachments)
	if err != nil {
		return call, err
	}
	call.msg = entity.SignalMessage{GroupID: groupID, Recipient: recipient, Message: message, Attachments: attachments}
	if err := entity.ValidateSignalMessage(call.msg); err != nil {
		return call, err
	}
	return call, nil
}

// describe is the log line for the start of the call. It never names the
// recipient or quotes the message.
func (c signalCall) describe() string {
	kind := "group"
	if c.msg.Recipient != "" {
		kind = "direct recipient"
	}
	if !c.live {
		return fmt.Sprintf("Previewing a Signal message to a %s (%d characters); nothing is sent. Live sends need live mode and the run's confirmation.",
			kind, len([]rune(c.msg.Message)))
	}
	return fmt.Sprintf("Sending a Signal message to a %s (%d characters)…", kind, len([]rune(c.msg.Message)))
}

// target is the label a Signal step's output shows instead of the
// destination.
func (c signalCall) target() string {
	if c.msg.Recipient != "" {
		return "recipient"
	}
	return "group"
}

// runSignal sends or previews the message and returns the step output. A
// live send is attempted once; it is never repeated here.
func (s *RunService) runSignal(ctx context.Context, call signalCall) (string, error) {
	sent := entity.SignalSent{DryRun: true}
	if call.live {
		var err error
		sent, err = s.signal.Send(ctx, call.msg)
		if err != nil {
			return "", err
		}
	} else if err := entity.ValidateSignalMessage(call.msg); err != nil {
		return "", err
	}
	out := signalOutput{Timestamp: sent.Timestamp, Target: call.target(), DryRun: sent.DryRun,
		Recipients: sent.Recipients, Failed: sent.Failed}
	if sent.DryRun {
		out = signalOutput{Target: call.target(), DryRun: true}
	}
	data, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// partialDeliveryNote is the warning for a Signal step whose message reached
// only some recipients; empty otherwise. The step still counts as sent, so
// it is never repeated to the whole group without the user's confirmation.
func partialDeliveryNote(step entity.Step, output string) string {
	if !step.IsSignal() {
		return ""
	}
	var out signalOutput
	if json.Unmarshal([]byte(output), &out) != nil || out.DryRun || out.Failed <= 0 {
		return ""
	}
	return fmt.Sprintf("Signal accepted the message, but %d of %d recipients could not be sent to. It is not resent automatically; "+
		"retrying this step and confirming the resend would send it to every recipient again", out.Failed, out.Recipients)
}

// signalUncertain returns the Signal steps among those that would run again
// (all unfinished steps when only is nil) whose last attempt may have sent
// its message. explicit is the step the user chose to retry on purpose,
// which is allowed; -1 for none.
func signalUncertain(run entity.Run, only map[int]bool, explicit int) []string {
	outputs := run.Outputs()
	var uncertain []string
	for i, step := range run.Definition.Steps {
		if !step.IsSignal() || i == explicit {
			continue
		}
		if only != nil && !only[i] {
			continue
		}
		if only == nil {
			if _, done := outputs[step.ID]; done {
				continue
			}
		}
		if last := lastAttemptOf(run, i); last != nil && last.DeliveryUnknown {
			uncertain = append(uncertain, step.ID)
		}
	}
	return uncertain
}

// uncertainError refuses to repeat Signal sends that may have been
// delivered, unless the user retries each such step on its own.
func uncertainError(steps []string) error {
	if len(steps) == 0 {
		return nil
	}
	return fmt.Errorf("%w: Signal step %s may already have sent its message; check the group, then retry that step on its own if it should be sent again",
		entity.ErrState, strings.Join(quoted(steps), ", "))
}

func quoted(values []string) []string {
	result := make([]string, len(values))
	for i, value := range values {
		result[i] = fmt.Sprintf("%q", value)
	}
	return result
}

// sentSignals returns the Signal steps that already sent their message for
// real, other than explicit (the step the user chose to send again; -1 for
// none). A run keeps their results instead of sending them again.
func sentSignals(run entity.Run, explicit int) map[int]bool {
	var sent map[int]bool
	for i := range run.Definition.Steps {
		if i == explicit || !run.SignalSent(i) {
			continue
		}
		if sent == nil {
			sent = make(map[int]bool)
		}
		sent[i] = true
	}
	return sent
}

// confirmResend refuses to run Signal step i again when its message was
// sent, or may have been, and this run would really send it again, unless
// the user confirmed the resend.
func (s *RunService) confirmResend(run entity.Run, i int, confirmed bool) error {
	if confirmed || !run.SignalResendRisk(i) || !entity.SignalWritesAllowed(s.signalLive, run.SignalAllowWrites) {
		return nil
	}
	return fmt.Errorf("%w: Signal step %q %s; retrying it could deliver the message twice. Check the group, then confirm the resend to send it again",
		entity.ErrSignalResendUnconfirmed, run.Definition.Steps[i].ID, resendReason(run, i))
}

func resendReason(run entity.Run, i int) string {
	if run.SignalSent(i) {
		return "already sent its message"
	}
	return "may already have sent its message"
}

func lastAttemptOf(run entity.Run, step int) *entity.Attempt {
	for j := len(run.Attempts) - 1; j >= 0; j-- {
		if run.Attempts[j].Step == step {
			return &run.Attempts[j]
		}
	}
	return nil
}

// deliveryUnknown reports whether a step's error means a Signal message may
// have been sent.
func deliveryUnknown(step entity.Step, err error) bool {
	return step.IsSignal() && errors.Is(err, entity.ErrSignalDeliveryUnknown)
}
