package repository_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	database_provider "runfoundry/internal/adapters/database/provider"
	"runfoundry/internal/adapters/repository"
	"runfoundry/internal/domain/entity"
)

func testStore(t *testing.T) *database_provider.Postgres {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("DATABASE_URL")
	}
	if dsn == "" {
		dsn = "postgres://localhost:5432/runfoundry?sslmode=disable"
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.Ping(); err != nil {
		admin.Close()
		t.Skipf("Postgres not available: %v", err)
	}
	var suffix [6]byte
	rand.Read(suffix[:])
	schema := "test_" + hex.EncodeToString(suffix[:])
	store, err := database_provider.NewPostgresClient(context.Background(), dsn, schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		store.Close()
		admin.Exec("DROP SCHEMA IF EXISTS " + schema + " CASCADE")
		admin.Close()
	})
	return store
}

func saveRun(t *testing.T, db *sql.DB, run entity.Run) {
	t.Helper()
	if err := repository.NewRunRepository(db).Save(run); err != nil {
		t.Fatal(err)
	}
}

func TestPreferenceRepositoryUpsert(t *testing.T) {
	store := testStore(t)
	repo := repository.NewPreferenceRepository(store.DB)
	ctx := context.Background()
	if _, found, err := repo.ModelPreference(ctx, "alice"); err != nil || found {
		t.Fatalf("empty: %v %v", found, err)
	}
	first, err := repo.SetModelPreference(ctx, "alice", "claude:opus")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	second, err := repo.SetModelPreference(ctx, "alice", "claude:sonnet")
	if err != nil || second.ModelID != "claude:sonnet" || !second.UpdatedAt.After(first.UpdatedAt) {
		t.Fatalf("second = %+v (first %+v) %v", second, first, err)
	}
	repo.SetModelPreference(ctx, "bob", "codex:default")
	got, found, err := repo.ModelPreference(ctx, "alice")
	if err != nil || !found || got.ModelID != "claude:sonnet" {
		t.Fatalf("reload = %+v %v %v", got, found, err)
	}
	var rows int
	store.DB.QueryRow(`SELECT COUNT(*) FROM user_model_preferences`).Scan(&rows)
	if rows != 2 {
		t.Fatalf("rows = %d", rows)
	}
	if err := repo.ClearModelPreference(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := repo.ClearModelPreference(ctx, "nobody"); err != nil {
		t.Fatalf("clear missing: %v", err)
	}
	if _, found, err := repo.ModelPreference(ctx, "alice"); err != nil || found {
		t.Fatalf("after clear: %v %v", found, err)
	}
	if got, found, _ := repo.ModelPreference(ctx, "bob"); !found || got.ModelID != "codex:default" {
		t.Fatalf("clear touched bob: %+v %v", got, found)
	}
}

func TestSupervisionRepositoryConcurrentCreate(t *testing.T) {
	store := testStore(t)
	saveRun(t, store.DB, entity.Run{ID: "r1", Definition: entity.Definition{Version: 1, ID: "w"}, State: entity.Failed, Created: time.Now()})
	repo := repository.NewSupervisionRepository(store.DB)
	ctx := context.Background()
	const n = 12
	ids := []string{
		"00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002", "00000000-0000-4000-8000-000000000003",
		"00000000-0000-4000-8000-000000000004", "00000000-0000-4000-8000-000000000005", "00000000-0000-4000-8000-000000000006",
		"00000000-0000-4000-8000-000000000007", "00000000-0000-4000-8000-000000000008", "00000000-0000-4000-8000-000000000009",
		"00000000-0000-4000-8000-00000000000a", "00000000-0000-4000-8000-00000000000b", "00000000-0000-4000-8000-00000000000c",
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	created := 0
	sessions := make(map[string]bool)
	// Each insert runs on its own pooled connection, so uniqueness comes
	// from Postgres, not from any lock in this process.
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, ok, err := repo.CreateIfAbsent(ctx, entity.Supervision{RunID: "r1", SessionID: ids[i], RequestedBy: "local", Status: entity.SupervisionStarting})
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			sessions[s.SessionID] = true
			if ok {
				created++
			}
		}()
	}
	wg.Wait()
	if created != 1 || len(sessions) != 1 {
		t.Fatalf("created = %d, sessions = %v", created, sessions)
	}
	var rows int
	store.DB.QueryRow(`SELECT COUNT(*) FROM run_supervisions`).Scan(&rows)
	if rows != 1 {
		t.Fatalf("rows = %d", rows)
	}
}

func TestSupervisionRepositoryTransitions(t *testing.T) {
	store := testStore(t)
	saveRun(t, store.DB, entity.Run{ID: "r1", Definition: entity.Definition{Version: 1, ID: "w"}, State: entity.Running, Created: time.Now()})
	repo := repository.NewSupervisionRepository(store.DB)
	ctx := context.Background()
	s, created, err := repo.CreateIfAbsent(ctx, entity.Supervision{RunID: "r1", SessionID: "cde76dc9-441e-4858-8b80-12cb70d7d203",
		RequestedBy: "local", Status: entity.SupervisionStarting})
	if err != nil || !created || s.Revision != 1 || !s.StartedAt.IsZero() {
		t.Fatalf("create = %+v %v %v", s, created, err)
	}
	failed, err := repo.Transition(ctx, "r1", 1, entity.SupervisionFailed, entity.ErrorCodeEngineBusy)
	if err != nil || failed.Revision != 2 || failed.ErrorCode != entity.ErrorCodeEngineBusy {
		t.Fatalf("fail = %+v %v", failed, err)
	}
	if _, err := repo.Transition(ctx, "r1", 1, entity.SupervisionActive, ""); !errors.Is(err, entity.ErrStaleRevision) {
		t.Fatalf("stale = %v", err)
	}
	// Concurrent transitions from the same revision: exactly one wins.
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := repo.Transition(ctx, "r1", 2, entity.SupervisionStarting, ""); err == nil {
				mu.Lock()
				wins++
				mu.Unlock()
			} else if !errors.Is(err, entity.ErrStaleRevision) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("%d concurrent transitions won", wins)
	}
	active, err := repo.Transition(ctx, "r1", 3, entity.SupervisionActive, "")
	if err != nil || active.StartedAt.IsZero() || active.ErrorCode != "" || !active.CompletedAt.IsZero() {
		t.Fatalf("active = %+v %v", active, err)
	}
	open, err := repo.ListOpen(ctx)
	if err != nil || len(open) != 1 || open[0].SessionID != s.SessionID {
		t.Fatalf("open = %+v %v", open, err)
	}
	done, err := repo.Transition(ctx, "r1", 4, entity.SupervisionCompleted, "")
	if err != nil || done.CompletedAt.IsZero() || !done.StartedAt.Equal(active.StartedAt) {
		t.Fatalf("done = %+v %v", done, err)
	}
	if open, _ := repo.ListOpen(ctx); len(open) != 0 {
		t.Fatalf("open after completion = %+v", open)
	}
	if _, err := repo.Transition(ctx, "r1", 5, entity.SupervisionInactive, ""); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("inactive is not storable: %v", err)
	}
}

func TestRunModelSnapshotRoundTrip(t *testing.T) {
	store := testStore(t)
	runs := repository.NewRunRepository(store.DB)
	run := entity.Run{ID: "r", Definition: entity.Definition{Version: 1, ID: "w"}, Brief: "b", State: entity.Succeeded,
		Created: time.Now().UTC().Truncate(time.Microsecond), SelectedModelID: "claude:opus",
		EffectiveModels: map[string]string{"plan": "claude:opus", "build": "codex:default"}}
	if err := runs.Save(run); err != nil {
		t.Fatal(err)
	}
	got, err := runs.Get("r")
	if err != nil || got.SelectedModelID != "claude:opus" || got.EffectiveModels["build"] != "codex:default" {
		t.Fatalf("got %+v %v", got, err)
	}
}

func TestChatRepositoryKeepsRunLink(t *testing.T) {
	store := testStore(t)
	repo := repository.NewChatRepository(store.DB)
	now := time.Now().UTC()
	chat := entity.Chat{ID: "c1", Provider: "claude", Title: "t", Created: now, Updated: now, RunID: "run-1042",
		Messages: []entity.Message{{Role: entity.User, Content: "hi", State: entity.Succeeded, Created: now}}}
	if err := repo.Save(chat); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Get("c1")
	if err != nil || got.RunID != "run-1042" || len(got.Messages) != 1 {
		t.Fatalf("got %+v %v", got, err)
	}
	// Chats saved before the link existed read as unlinked.
	if _, err := store.DB.Exec(`INSERT INTO chats (id, provider, title, created, updated, data) VALUES ('old', 'claude', 't', NOW(), NOW(), '{"Messages":[]}')`); err != nil {
		t.Fatal(err)
	}
	if old, err := repo.Get("old"); err != nil || old.RunID != "" {
		t.Fatalf("old = %+v %v", old, err)
	}
}
