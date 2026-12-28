package provider

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

var schemaName = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// Postgres is a run database in one Postgres schema. It holds an advisory
// lock for its lifetime so only one app instance uses the schema at a time;
// startup recovery would otherwise mark another instance's runs interrupted.
type Postgres struct {
	DB      *sql.DB
	lock    *sql.Conn
	lockKey string
}

// NewPostgresClient connects to dsn, creates schema and the run and chat tables if
// needed, and locks the schema. Every connection uses schema as search_path.
func NewPostgresClient(ctx context.Context, dsn, schema string) (*Postgres, error) {
	if !schemaName.MatchString(schema) {
		return nil, fmt.Errorf("invalid schema name %q", schema)
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse database URL: %w", err)
	}
	cfg.RuntimeParams["search_path"] = schema
	db := stdlib.OpenDB(*cfg)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("connect to database: %w", err)
	}

	lock, err := db.Conn(ctx)
	if err != nil {
		db.Close()
		return nil, err
	}
	client := &Postgres{DB: db, lock: lock, lockKey: "runfoundry:" + schema}
	var locked bool
	if err := lock.QueryRowContext(ctx, "SELECT pg_try_advisory_lock(hashtext($1))", client.lockKey).Scan(&locked); err != nil {
		client.Close()
		return nil, err
	}
	if !locked {
		client.lockKey = ""
		client.Close()
		return nil, fmt.Errorf("lock run database: schema %q is in use by another instance", schema)
	}

	if _, err := db.ExecContext(ctx, `CREATE SCHEMA IF NOT EXISTS `+pgx.Identifier{schema}.Sanitize()); err != nil {
		client.Close()
		return nil, fmt.Errorf("create schema: %w", err)
	}
	if err := runMigrations(ctx, db); err != nil {
		client.Close()
		return nil, fmt.Errorf("migrate database: %w", err)
	}
	return client, nil
}

// Close releases the schema lock and closes all connections.
func (p *Postgres) Close() error {
	var unlockErr error
	if p.lockKey != "" {
		_, unlockErr = p.lock.ExecContext(context.Background(), "SELECT pg_advisory_unlock(hashtext($1))", p.lockKey)
	}
	return errors.Join(unlockErr, p.lock.Close(), p.DB.Close())
}

// OpenAdmin connects to dsn for local administration (the users command)
// without taking the instance lock, so it works while RunFoundry runs. It
// applies pending migrations, which are idempotent. The caller closes the
// returned pool.
func OpenAdmin(ctx context.Context, dsn, schema string) (*sql.DB, error) {
	if !schemaName.MatchString(schema) {
		return nil, fmt.Errorf("invalid schema name %q", schema)
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse database URL: %w", err)
	}
	cfg.RuntimeParams["search_path"] = schema
	db := stdlib.OpenDB(*cfg)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE SCHEMA IF NOT EXISTS `+pgx.Identifier{schema}.Sanitize()); err != nil {
		db.Close()
		return nil, fmt.Errorf("create schema: %w", err)
	}
	if err := runMigrations(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate database: %w", err)
	}
	return db, nil
}
