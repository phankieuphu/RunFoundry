package provider

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	_ "modernc.org/sqlite"
)

// SQLite is an exclusively locked SQLite database with the run schema applied.
type SQLite struct {
	DB   *sql.DB
	lock *os.File
}

func NewSQLiteClient(path string) (*SQLite, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("lock run database: %w", err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		lock.Close()
		return nil, err
	}
	if err := file.Close(); err != nil {
		lock.Close()
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		lock.Close()
		return nil, err
	}
	db.SetMaxOpenConns(1)
	client := &SQLite{DB: db, lock: lock}
	_, err = db.Exec(`
        PRAGMA foreign_keys = ON;
        CREATE TABLE IF NOT EXISTS runs (
            id TEXT PRIMARY KEY,
            created TEXT NOT NULL,
            data BLOB NOT NULL
        );
        CREATE TABLE IF NOT EXISTS attempts (
            run_id TEXT NOT NULL REFERENCES runs(id),
            sequence INTEGER NOT NULL,
            data BLOB NOT NULL,
            PRIMARY KEY (run_id, sequence)
        );
    `)
	if err != nil {
		client.Close()
		return nil, err
	}
	return client, nil
}

func (s *SQLite) Close() error {
	return errors.Join(s.DB.Close(), s.lock.Close())
}
