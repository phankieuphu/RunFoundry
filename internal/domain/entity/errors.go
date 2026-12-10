package entity

import "errors"

var (
	ErrBusy     = errors.New("a workflow is already running")
	ErrNotFound = errors.New("run not found")
	ErrState    = errors.New("action unavailable in this run state")

	ErrChatNotFound = errors.New("chat not found")
	ErrChatBusy     = errors.New("wait for the current reply or cancel it")
	// ErrInvalid marks bad caller input; wrap it with the detail.
	ErrInvalid = errors.New("invalid input")
)
