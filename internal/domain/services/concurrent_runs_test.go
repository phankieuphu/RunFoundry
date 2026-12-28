package services

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

type gateProvider struct {
	mu      sync.Mutex
	entered map[string]chan struct{}
	release map[string]chan struct{}
}

func newGateProvider() *gateProvider {
	return &gateProvider{
		entered: make(map[string]chan struct{}),
		release: make(map[string]chan struct{}),
	}
}

func (g *gateProvider) allow(key string) (entered, release chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entered = make(chan struct{}, 1)
	release = make(chan struct{})
	g.entered[key] = entered
	g.release[key] = release
	return entered, release
}

func (g *gateProvider) Generate(ctx context.Context, prompt string) (string, error) {
	g.mu.Lock()
	entered := g.entered[prompt]
	release := g.release[prompt]
	g.mu.Unlock()
	if entered != nil {
		entered <- struct{}{}
	}
	if release == nil {
		return "done:" + prompt, nil
	}
	select {
	case <-release:
		return "done:" + prompt, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func TestConcurrentWorkflowRuns(t *testing.T) {
	gate := newGateProvider()
	service := newRetryService(t, map[string]ports.Provider{"gate": gate})
	def := entity.Definition{
		ID:      "parallel-wf",
		Version: 1,
		Steps: []entity.Step{
			{ID: "work", Provider: "gate", Prompt: "{{ input.brief }}"},
		},
	}

	entered1, release1 := gate.allow("one")
	entered2, release2 := gate.allow("two")
	entered3, release3 := gate.allow("three")

	id1, err := service.Start(def, "one", "")
	if err != nil {
		t.Fatalf("start 1: %v", err)
	}
	id2, err := service.Start(def, "two", "")
	if err != nil {
		t.Fatalf("start 2: %v", err)
	}
	id3, err := service.Start(def, "three", "")
	if err != nil {
		t.Fatalf("start 3: %v", err)
	}

	// All three runs must be executing inside the provider at the same time.
	for name, ch := range map[string]chan struct{}{"one": entered1, "two": entered2, "three": entered3} {
		select {
		case <-ch:
		case <-time.After(2 * time.Second):
			t.Fatalf("run %s did not start concurrently", name)
		}
	}

	// SetTitle must stay isolated per active run.
	if err := service.SetTitle(id1, "First Run"); err != nil {
		t.Fatalf("SetTitle 1: %v", err)
	}
	if err := service.SetTitle(id2, "Second Run"); err != nil {
		t.Fatalf("SetTitle 2: %v", err)
	}

	// Pausing run 1 must not pause or cancel runs 2 and 3.
	if err := service.Pause(id1); err != nil {
		t.Fatalf("Pause 1: %v", err)
	}
	r1 := waitRun(t, service, id1, func(r entity.Run) bool { return r.State == entity.Paused })
	if r1.Title != "First Run" {
		t.Fatalf("run 1 title = %q, want First Run", r1.Title)
	}

	// Canceling run 2 must leave run 3 running until released.
	if err := service.Cancel(id2); err != nil {
		t.Fatalf("Cancel 2: %v", err)
	}
	r2 := waitRun(t, service, id2, func(r entity.Run) bool { return r.State == entity.Canceled })
	if r2.Title != "Second Run" {
		t.Fatalf("run 2 title = %q, want Second Run", r2.Title)
	}
	if r3, err := service.Get(id3); err != nil || r3.State != entity.Running {
		t.Fatalf("run 3 was affected by pause/cancel of others: run=%+v err=%v", r3, err)
	}

	// Run 3 still finishes normally.
	close(release1)
	close(release2)
	close(release3)
	waitRun(t, service, id3, func(r entity.Run) bool { return r.State == entity.Succeeded })
}

func TestSameRunCannotStartTwiceAndCloseStopsAll(t *testing.T) {
	gate := newGateProvider()
	service := newRetryService(t, map[string]ports.Provider{"gate": gate})
	def := entity.Definition{
		ID:      "same-run-wf",
		Version: 1,
		Steps: []entity.Step{
			{ID: "work", Provider: "gate", Prompt: "{{ input.brief }}"},
		},
	}

	enteredA, _ := gate.allow("a")
	enteredB, _ := gate.allow("b")

	idA, err := service.Start(def, "a", "")
	if err != nil {
		t.Fatal(err)
	}
	idB, err := service.Start(def, "b", "")
	if err != nil {
		t.Fatal(err)
	}
	<-enteredA
	<-enteredB

	// Launching the same active run ID directly must still fail with ErrBusy.
	runA, err := service.Get(idA)
	if err != nil {
		t.Fatal(err)
	}
	service.mu.Lock()
	dupErr := service.launch(runA, nil, nil, nil, nil)
	service.mu.Unlock()
	if !errors.Is(dupErr, entity.ErrBusy) {
		t.Fatalf("duplicate launch of active run returned %v, want ErrBusy", dupErr)
	}

	// Close must stop and wait for every active run.
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{idA, idB} {
		run, err := service.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if run.State != entity.Interrupted {
			t.Fatalf("run %s state after Close = %s, want interrupted", id, run.State)
		}
	}
	if _, err := service.Start(def, "after-close", ""); !errors.Is(err, entity.ErrBusy) {
		t.Fatalf("start after Close returned %v, want ErrBusy", err)
	}
}
