package entity

import (
	"errors"
	"fmt"
)

var (
	ErrBusy     = errors.New("a workflow is already running")
	ErrNotFound = errors.New("run not found")
	ErrState    = errors.New("action unavailable in this run state")

	ErrWorkflowNotFound = errors.New("workflow not found")
	ErrWorkflowExists   = errors.New("workflow ID already exists")
	// ErrWorkflowReadOnly marks a bundled workflow, which cannot be deleted.
	ErrWorkflowReadOnly = errors.New("bundled workflows cannot be deleted")

	ErrChatNotFound = errors.New("chat not found")
	// ErrLibraryNotFound marks a skill or script the library does not have.
	ErrLibraryNotFound = errors.New("not in the library")
	// ErrProfileNotFound is returned for a provider profile that does not exist.
	ErrProfileNotFound = errors.New("provider profile not found")
	ErrChatBusy        = errors.New("wait for the current reply or cancel it")
	// ErrInvalid marks bad caller input; wrap it with the detail.
	ErrInvalid = errors.New("invalid input")
	// ErrGitHubUnavailable marks a missing or signed-out GitHub CLI; wrap it
	// with what the user can do about it.
	ErrGitHubUnavailable = errors.New("GitHub is unavailable")
	// ErrJiraUnavailable marks Jira credentials that are missing or
	// rejected; wrap it with what the user can do about it.
	ErrJiraUnavailable = errors.New("Jira is unavailable")
	// ErrSignalUnavailable marks a missing or invalid Signal configuration
	// or an unreachable signal-cli daemon; nothing was sent.
	ErrSignalUnavailable = errors.New("signal unavailable")
	// ErrSignalDeliveryUnknown marks a send whose outcome is unknown: the
	// daemon may have sent the message, so repeating it may send it twice.
	ErrSignalDeliveryUnknown = errors.New("Signal did not confirm delivery; the message may have been sent, and retrying could send a duplicate")
	// ErrSignalResendUnconfirmed refuses to run a Signal step again that
	// sent, or may have sent, its message until the user confirms the
	// resend. It wraps ErrState.
	ErrSignalResendUnconfirmed = fmt.Errorf("%w: confirm sending the Signal message again", ErrState)
)
