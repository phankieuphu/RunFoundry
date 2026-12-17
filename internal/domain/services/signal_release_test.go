package services

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// Release verification for the Signal integration: retry, resume and
// recovery paths must never send a message twice without the user's
// confirmation, and must never send for real without authorization.

// partialSignal reports that the daemon reached only some recipients.
type partialSignal struct{ *fakeSignal }

func (p partialSignal) Send(ctx context.Context, msg entity.SignalMessage) (entity.SignalSent, error) {
	sent, err := p.fakeSignal.Send(ctx, msg)
	sent.Recipients, sent.Failed = 3, 2
	return sent, err
}

// blockingSignal holds its first send until the step's context ends, then
// reports the outcome as unknown, as the HTTP adapter does when a send is
// cut off after the request left. Later sends succeed.
type blockingSignal struct {
	*fakeSignal
	once    sync.Once
	started chan struct{}
}

func (b *blockingSignal) Send(ctx context.Context, msg entity.SignalMessage) (entity.SignalSent, error) {
	first := false
	b.once.Do(func() { first = true })
	if !first {
		return b.fakeSignal.Send(ctx, msg)
	}
	b.fakeSignal.mu.Lock()
	b.fakeSignal.sends = append(b.fakeSignal.sends, msg)
	b.fakeSignal.mu.Unlock()
	close(b.started)
	<-ctx.Done()
	return entity.SignalSent{}, fmt.Errorf("%w (%w)", entity.ErrSignalDeliveryUnknown, ctx.Err())
}

func notifyThenAfter() entity.Definition {
	def := notifyWorkflow()
	def.Steps = append(def.Steps, entity.Step{ID: "after", Provider: "bot", Prompt: "after {{ steps.notify.output }}"})
	return def
}

func startNotify(t *testing.T, service ports.RunService, def entity.Definition, allowWrites bool) string {
	t.Helper()
	id, err := service.StartWith(def, entity.RunInput{Brief: "b",
		SignalGroups: map[string]string{"notify": "YWJjZA=="}, SignalAllowWrites: allowWrites})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func notifyAttempts(run entity.Run, step int) int {
	n := 0
	for _, attempt := range run.Attempts {
		if attempt.Step == step {
			n++
		}
	}
	return n
}

// A partial delivery is a sent message: it is recorded with its counts, it
// warns, and neither Retry nor an unconfirmed Retry step sends it again.
func TestPartialSignalDeliveryIsSentAndNeverResentImplicitly(t *testing.T) {
	signal := partialSignal{&fakeSignal{}}
	service := newSignalRunServiceWith(t, signal, true, &echoBot{fail: "after "})
	id := startNotify(t, service, notifyThenAfter(), true)
	run := waitRun(t, service, id, finished)
	if run.State != entity.Failed || len(signal.sent()) != 1 {
		t.Fatalf("state = %s, sends = %d", run.State, len(signal.sent()))
	}
	out := decodeSignalOutput(t, run.Attempts[1].Output)
	if out.DryRun || out.Recipients != 3 || out.Failed != 2 {
		t.Fatalf("output = %+v", out)
	}
	warned := false
	for _, entry := range run.Attempts[1].Logs {
		if entry.Level == "warn" && strings.Contains(entry.Message, "2 of 3 recipients") {
			warned = true
		}
	}
	if !warned || !run.SignalSent(1) {
		t.Fatalf("partial delivery: warned=%v sent=%v logs=%+v", warned, run.SignalSent(1), run.Attempts[1].Logs)
	}
	if err := service.RetryStep(id, "notify", false); !errors.Is(err, entity.ErrSignalResendUnconfirmed) {
		t.Fatalf("RetryStep(notify) unconfirmed = %v", err)
	}
	if err := service.Retry(id); err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Succeeded })
	if len(signal.sent()) != 1 || notifyAttempts(run, 1) != 1 {
		t.Fatalf("sends = %d, notify attempts = %d", len(signal.sent()), notifyAttempts(run, 1))
	}
}

// Pausing a run while a live send is in flight leaves its outcome unknown:
// Resume, Retry, Continue and retrying an upstream step all refuse, and only
// a confirmed Retry step sends again, exactly once.
func TestPausedSignalSendIsUncertainAndNotReplayed(t *testing.T) {
	signal := &blockingSignal{fakeSignal: &fakeSignal{}, started: make(chan struct{})}
	service := newSignalRunService(t, signal, true)
	id := startNotify(t, service, notifyWorkflow(), true)
	<-signal.started
	if err := service.Pause(id); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Paused })
	if last := lastAttempt(run); last.Step != 1 || !last.DeliveryUnknown {
		t.Fatalf("attempt = %+v", last)
	}
	for name, try := range map[string]func() error{
		"Resume":          func() error { return service.Resume(id) },
		"Retry":           func() error { return service.Retry(id) },
		"Continue":        func() error { return service.Continue(id, "") },
		"RetryStep(up)":   func() error { return service.RetryStep(id, "report", false) },
		"RetryStep(self)": func() error { return service.RetryStep(id, "notify", false) },
	} {
		if err := try(); !errors.Is(err, entity.ErrState) {
			t.Errorf("%s = %v, want ErrState", name, err)
		}
	}
	if len(signal.sent()) != 1 {
		t.Fatalf("refused retries sent: %d", len(signal.sent()))
	}
	if err := service.RetryStep(id, "notify", true); err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, service, id, finished)
	if run.State != entity.Succeeded || len(signal.sent()) != 2 {
		t.Fatalf("state = %s, sends = %d", run.State, len(signal.sent()))
	}
}

// A send that runs past the step's timeout is unknown and is not retried
// automatically, even with retries configured.
func TestTimedOutSignalSendIsUncertain(t *testing.T) {
	signal := &blockingSignal{fakeSignal: &fakeSignal{}, started: make(chan struct{})}
	service := newSignalRunService(t, signal, true)
	def := notifyWorkflow()
	def.Retries = 2
	def.Steps[1].Timeout = "50ms"
	id := startNotify(t, service, def, true)
	run := waitRun(t, service, id, finished)
	if run.State != entity.Failed || !lastAttempt(run).DeliveryUnknown || len(signal.sent()) != 1 || notifyAttempts(run, 1) != 1 {
		t.Fatalf("state = %s, attempt = %+v, sends = %d", run.State, lastAttempt(run), len(signal.sent()))
	}
	if err := service.Retry(id); !errors.Is(err, entity.ErrState) {
		t.Fatalf("Retry = %v, want ErrState", err)
	}
}

// Confirming a resend never grants writes: a run started without write
// confirmation previews, even when the resend is confirmed.
func TestResendConfirmationDoesNotAuthorizeWrites(t *testing.T) {
	signal := &fakeSignal{}
	service := newSignalRunServiceWith(t, signal, true, &echoBot{fail: "after "})
	id := startNotify(t, service, notifyThenAfter(), false)
	waitRun(t, service, id, finished)
	if err := service.RetryStep(id, "notify", true); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, func(run entity.Run) bool { return finished(run) && len(run.Attempts) == 5 })
	if len(signal.sent()) != 0 {
		t.Fatalf("sends = %d, want previews only", len(signal.sent()))
	}
	for _, attempt := range run.Attempts {
		if attempt.Step == 1 && !decodeSignalOutput(t, attempt.Output).DryRun {
			t.Fatalf("notify attempt was not a preview: %s", attempt.Output)
		}
	}
}

// A run that really sent, reopened by a process that may not send (writes
// turned off), previews the step again without asking and sends nothing.
func TestSentRunReopenedWithoutLiveWritesOnlyPreviews(t *testing.T) {
	runs := &memoryRuns{runs: make(map[string]entity.Run)}
	live := &fakeSignal{}
	first, err := NewRunService(NewRunner(map[string]ports.Provider{"bot": &echoBot{fail: "after "}}), runs, nil,
		WithSignal(live), WithSignalLiveWrites(true))
	if err != nil {
		t.Fatal(err)
	}
	id := startNotify(t, first, notifyThenAfter(), true)
	waitRun(t, first, id, finished)
	first.Close()
	if len(live.sent()) != 1 {
		t.Fatalf("live sends = %d", len(live.sent()))
	}

	preview := &fakeSignal{}
	second, err := NewRunService(NewRunner(map[string]ports.Provider{"bot": &echoBot{}}), runs, nil,
		WithSignal(preview), WithSignalLiveWrites(false))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { second.Close() })
	if err := second.RetryStep(id, "notify", false); err != nil {
		t.Fatalf("RetryStep without live writes = %v", err)
	}
	run := waitRun(t, second, id, func(run entity.Run) bool { return run.State == entity.Succeeded })
	if len(preview.sent()) != 0 || len(live.sent()) != 1 {
		t.Fatalf("sends after reopening: preview=%d live=%d", len(preview.sent()), len(live.sent()))
	}
	if !decodeSignalOutput(t, output(run, "notify")).DryRun {
		t.Fatalf("notify output = %s", output(run, "notify"))
	}
}

// Restarting after a delivery was saved keeps it: retrying the run sends
// nothing more.
func TestRestartAfterSavedDeliveryDoesNotResend(t *testing.T) {
	runs := &memoryRuns{runs: make(map[string]entity.Run)}
	runs.runs["r"] = entity.Run{ID: "r", Definition: notifyThenAfter(), Brief: "b", State: entity.Running,
		SignalGroups: map[string]string{"notify": "YWJj+/8="}, SignalAllowWrites: true,
		Attempts: []entity.Attempt{
			{Step: 0, State: entity.Succeeded, Output: "ok"},
			{Step: 1, State: entity.Succeeded, Output: `{"timestamp":1781600000000,"target":"group","dryRun":false}`},
			{Step: 2, State: entity.Running},
		}}
	signal := &fakeSignal{}
	service, err := NewRunService(NewRunner(map[string]ports.Provider{"bot": &echoBot{}}), runs, nil,
		WithSignal(signal), WithSignalLiveWrites(true))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	run := mustGet(t, service, "r")
	if run.State != entity.Interrupted || run.Attempts[1].DeliveryUnknown || run.Attempts[2].DeliveryUnknown {
		t.Fatalf("restored run = %+v", run)
	}
	if err := service.Retry("r"); err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, service, "r", func(run entity.Run) bool { return run.State == entity.Succeeded })
	if len(signal.sent()) != 0 || notifyAttempts(run, 1) != 1 || run.SignalGroups["notify"] != "YWJj+/8=" {
		t.Fatalf("sends = %d, notify attempts = %d, groups = %v", len(signal.sent()), notifyAttempts(run, 1), run.SignalGroups)
	}
}

// A preview cut off by a restart sent nothing, so it is not uncertain: in
// demo mode, or for a run without write confirmation, Retry runs it again.
func TestRestartDuringPreviewIsNotUncertain(t *testing.T) {
	for _, tc := range []struct {
		name        string
		live        bool
		allowWrites bool
	}{
		{"demo mode", false, true},
		{"writes not confirmed", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runs := &memoryRuns{runs: make(map[string]entity.Run)}
			runs.runs["r"] = entity.Run{ID: "r", Definition: notifyWorkflow(), Brief: "b", State: entity.Running,
				SignalGroups: map[string]string{"notify": "YWJjZA=="}, SignalAllowWrites: tc.allowWrites,
				Attempts: []entity.Attempt{
					{Step: 0, State: entity.Succeeded, Output: "ok"},
					{Step: 1, State: entity.Running},
				}}
			signal := &fakeSignal{}
			service, err := NewRunService(NewRunner(map[string]ports.Provider{"bot": &echoBot{}}), runs, nil,
				WithSignal(signal), WithSignalLiveWrites(tc.live))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { service.Close() })
			if run := mustGet(t, service, "r"); run.State != entity.Interrupted || run.Attempts[1].DeliveryUnknown {
				t.Fatalf("restored run = %+v", run)
			}
			if err := service.Retry("r"); err != nil {
				t.Fatal(err)
			}
			waitRun(t, service, "r", func(run entity.Run) bool { return run.State == entity.Succeeded })
			if len(signal.sent()) != 0 {
				t.Fatalf("sends = %d", len(signal.sent()))
			}
		})
	}
}

// Many confirmed retries at once start the resend once.
func TestConcurrentConfirmedRetriesResendOnce(t *testing.T) {
	signal := &fakeSignal{unknown: 1}
	service := newSignalRunService(t, signal, true)
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "notify", Provider: "signal", Action: entity.SignalSend, GroupID: "YWJjZA==", Message: "hi"},
	}}
	id, err := service.StartWith(def, entity.RunInput{Brief: "b", SignalAllowWrites: true})
	if err != nil {
		t.Fatal(err)
	}
	if run := waitRun(t, service, id, finished); !lastAttempt(run).DeliveryUnknown {
		t.Fatalf("attempt = %+v", lastAttempt(run))
	}
	const callers = 8
	var wg sync.WaitGroup
	errs := make([]error, callers)
	for i := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = service.RetryStep(id, "notify", true)
		}()
	}
	wg.Wait()
	accepted := 0
	for _, err := range errs {
		switch {
		case err == nil:
			accepted++
		case !errors.Is(err, entity.ErrBusy) && !errors.Is(err, entity.ErrState):
			t.Errorf("RetryStep = %v", err)
		}
	}
	run := waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Succeeded })
	if accepted != 1 || len(signal.sent()) != 2 || notifyAttempts(run, 0) != 2 {
		t.Fatalf("accepted = %d, sends = %d, attempts = %d", accepted, len(signal.sent()), notifyAttempts(run, 0))
	}
}

// Each instance of a nested workflow sends to its own destinations: the
// group chosen for that instance's step, and the step's own recipient.
func TestNestedSignalStepsKeepDistinctDestinations(t *testing.T) {
	signal := &fakeSignal{}
	workflows := &catalog{defs: map[string]entity.Definition{"child": {Version: 1, ID: "child", Steps: []entity.Step{
		{ID: "report", Provider: "bot", Prompt: "report {{ input.brief }}"},
		{ID: "notify", Provider: "signal", Action: entity.SignalSend, GroupID: entity.SignalGroupInput,
			Message: "group {{ steps.report.output }}"},
		{ID: "direct", Provider: "signal", Action: entity.SignalSend, Recipient: "+15559876543",
			Message: "direct {{ steps.report.output }}", Needs: needs("report")},
	}}}}
	service, err := NewRunService(NewRunner(map[string]ports.Provider{"bot": &echoBot{}}),
		&memoryRuns{runs: make(map[string]entity.Run)}, nil,
		WithWorkflows(workflows.lookup), WithSignal(signal), WithSignalLiveWrites(true))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	def := entity.Definition{Version: 1, ID: "parent", Steps: []entity.Step{
		{ID: "a", Uses: "child", With: map[string]string{"brief": "alpha"}, Needs: needs()},
		{ID: "b", Uses: "child", With: map[string]string{"brief": "beta"}, Needs: needs()},
	}}
	groups := map[string]string{"a/notify": "YWJj+/8=", "b/notify": "ZGVmZw=="}
	id, err := service.StartWith(def, entity.RunInput{Brief: "top", SignalGroups: groups, SignalAllowWrites: true})
	if err != nil {
		t.Fatal(err)
	}
	if run := waitRun(t, service, id, finished); run.State != entity.Succeeded {
		t.Fatalf("state = %s: %+v", run.State, lastAttempt(run))
	}
	var got []string
	for _, msg := range signal.sent() {
		got = append(got, msg.GroupID+msg.Recipient+" "+msg.Message)
	}
	slices.Sort(got)
	want := []string{
		"+15559876543 direct [report alpha]",
		"+15559876543 direct [report beta]",
		"YWJj+/8= group [report alpha]",
		"ZGVmZw== group [report beta]",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("sends =\n%q\nwant\n%q", got, want)
	}

	// A template naming a step the instance does not have is refused
	// before anything runs.
	workflows.set(entity.Definition{Version: 1, ID: "child", Steps: []entity.Step{
		{ID: "notify", Provider: "signal", Action: entity.SignalSend, GroupID: "YWJjZA==", Message: "{{ steps.missing.output }}"},
	}})
	before := len(signal.sent())
	if _, err := service.StartWith(def, entity.RunInput{Brief: "top", SignalAllowWrites: true}); err == nil {
		t.Fatal("StartWith accepted a template naming a missing step")
	}
	if len(signal.sent()) != before {
		t.Fatal("a refused workflow sent")
	}
}

// Attachment limits: exactly 10 files and a 100 MB file are accepted; an
// 11th file or one byte more is refused before anything is sent, and
// refusals never reveal the folder's path.
func TestSignalAttachmentLimitBoundaries(t *testing.T) {
	dir := t.TempDir()
	var ten []string
	for i := range entity.MaxSignalAttachments {
		name := fmt.Sprintf("f%d.txt", i)
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		ten = append(ten, name)
	}
	sparse := func(name string, size int64) {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := f.Truncate(size); err != nil {
			t.Fatal(err)
		}
	}
	sparse("max.bin", entity.MaxSignalAttachmentBytes)
	sparse("over.bin", entity.MaxSignalAttachmentBytes+1)

	for _, tc := range []struct {
		name  string
		files []string
		ok    bool
	}{
		{"ten files", ten, true},
		{"100 MB", []string{"max.bin"}, true},
		{"over 100 MB", []string{"over.bin"}, false},
		{"over 100 MB after valid files", []string{"f0.txt", "over.bin"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			signal := &fakeSignal{}
			service := attachmentService(t, signal, dir)
			id, err := service.StartWith(attachDef(tc.files...), entity.RunInput{Brief: "b", SignalAllowWrites: true})
			if err != nil {
				t.Fatal(err)
			}
			run := waitRun(t, service, id, finished)
			if tc.ok {
				if run.State != entity.Succeeded || len(signal.sent()) != 1 || len(signal.sent()[0].Attachments) != len(tc.files) {
					t.Fatalf("state = %s, sends = %d: %+v", run.State, len(signal.sent()), lastAttempt(run))
				}
				return
			}
			if run.State != entity.Failed || len(signal.sent()) != 0 {
				t.Fatalf("state = %s, sends = %d", run.State, len(signal.sent()))
			}
			if strings.Contains(lastAttempt(run).Error, dir) {
				t.Fatalf("error reveals the attachments folder: %s", lastAttempt(run).Error)
			}
		})
	}
	service := attachmentService(t, &fakeSignal{}, dir)
	if _, err := service.StartWith(attachDef(append(ten, "f0.txt")...), entity.RunInput{Brief: "b", SignalAllowWrites: true}); err == nil {
		t.Fatal("StartWith accepted 11 attachments")
	}
}

// A symlinked folder inside the attachments folder that points outside it
// is refused, and so is an attachments folder that does not exist.
func TestSignalAttachmentEscapesAreRefused(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ root, name string }{
		{dir, "escape/secret.txt"},
		{filepath.Join(dir, "missing-root"), "secret.txt"},
	} {
		signal := &fakeSignal{}
		service := attachmentService(t, signal, tc.root)
		id, err := service.StartWith(attachDef(tc.name), entity.RunInput{Brief: "b", SignalAllowWrites: true})
		if err != nil {
			t.Fatal(err)
		}
		run := waitRun(t, service, id, finished)
		if run.State != entity.Failed || len(signal.sent()) != 0 {
			t.Fatalf("%s: state = %s, sends = %d", tc.name, run.State, len(signal.sent()))
		}
		if msg := lastAttempt(run).Error; strings.Contains(msg, outside) || strings.Contains(msg, dir) {
			t.Fatalf("%s: error reveals a path: %s", tc.name, msg)
		}
	}
}
