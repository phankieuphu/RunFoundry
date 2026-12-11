package entity

// Update is one change pushed to a watcher of a run or chat. Either Snapshot
// is set, replacing the watcher's copy, or Text extends an item still being
// generated: for a run, the running attempt at index Part (several attempts
// can run at once); for a chat, the pending reply (Part is 0).
type Update[T any] struct {
	Snapshot *T
	Text     string
	Part     int
}
