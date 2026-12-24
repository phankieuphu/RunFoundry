//go:build unix

package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

// errLocked means another process holds the lock.
var errLocked = errors.New("lock is held by another process")

// fileLock is an exclusive flock(2) lock. The OS releases it when the
// process exits, so a crash never leaves a stale lock behind.
type fileLock struct{ file *os.File }

// tryLock takes the lock at path without waiting; errLocked means it is held.
func tryLock(path string) (*fileLock, error) {
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, errLocked
		}
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return &fileLock{file: file}, nil
}

// waitLock takes the lock at path, polling until ctx ends.
func waitLock(ctx context.Context, path string, poll time.Duration) (*fileLock, error) {
	for {
		lock, err := tryLock(path)
		if !errors.Is(err, errLocked) {
			return lock, err
		}
		select {
		case <-ctx.Done():
			return nil, errLocked
		case <-time.After(poll):
		}
	}
}

// isLocked reports whether some process holds the lock at path.
func isLocked(path string) (bool, error) {
	lock, err := tryLock(path)
	if errors.Is(err, errLocked) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	lock.Unlock()
	return false, nil
}

// Unlock releases the lock.
func (l *fileLock) Unlock() {
	if l == nil || l.file == nil {
		return
	}
	syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	l.file.Close()
	l.file = nil
}

// checkOwner refuses a state directory owned by another user.
func checkOwner(path string, info os.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if ok && int(stat.Uid) != os.Getuid() {
		return fmt.Errorf("%s belongs to another user", path)
	}
	return nil
}
