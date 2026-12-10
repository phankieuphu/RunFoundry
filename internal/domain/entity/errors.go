package entity

import "errors"

var (
	ErrBusy     = errors.New("a workflow is already running")
	ErrNotFound = errors.New("run not found")
	ErrState    = errors.New("action unavailable in this run state")
)
