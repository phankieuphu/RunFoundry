package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

var _ ports.Signal = (*fakeSignal)(nil)

// fakeSignal records sends. unknown makes that many sends fail as if the
// daemon may have delivered them.
type fakeSignal struct {
	mu          sync.Mutex
	unavailable bool
	sends       []entity.SignalMessage
	unknown     int
}

func (f *fakeSignal) Configured() error {
	if f.unavailable {
		return fmt.Errorf("%w: Signal is not connected", entity.ErrSignalUnavailable)
	}
	return nil
}

func (f *fakeSignal) Account() string { return "+15551234567" }

func (f *fakeSignal) Check(context.Context) error { return f.Configured() }

func (f *fakeSignal) ListGroups(context.Context) ([]entity.SignalGroup, error) {
	return []entity.SignalGroup{{ID: "YWJj+/8=", Name: "Engineering"}}, nil
}

func (f *fakeSignal) Send(_ context.Context, msg entity.SignalMessage) (entity.SignalSent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := entity.ValidateSignalMessage(msg); err != nil {
		return entity.SignalSent{}, err
	}
	f.sends = append(f.sends, msg)
	if f.unknown > 0 {
		f.unknown--
		return entity.SignalSent{}, fmt.Errorf("%w (%w)", entity.ErrSignalDeliveryUnknown, context.DeadlineExceeded)
	}
	target := msg.GroupID + msg.Recipient
	return entity.SignalSent{Timestamp: 1781600000000, Target: target}, nil
}

func (f *fakeSignal) sent() []entity.SignalMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]entity.SignalMessage(nil), f.sends...)
}

func newSignalRunService(t *testing.T, signal ports.Signal, live bool) *RunService {
	t.Helper()
	return newSignalRunServiceWith(t, signal, live, &echoBot{})
}

func newSignalRunServiceWith(t *testing.T, signal ports.Signal, live bool, bot ports.Provider) *RunService {
	t.Helper()
	service, err := NewRunService(NewRunner(map[string]ports.Provider{"bot": bot}),
		&memoryRuns{runs: make(map[string]entity.Run)}, nil, WithSignal(signal), WithSignalLiveWrites(live))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	rs := service.(*RunService)
	rs.retryDelay = func(int) time.Duration { return time.Millisecond }
	return rs
}

// notifyWorkflow reports and then sends the report to a group chosen at start.
func notifyWorkflow() entity.Definition {
	return entity.Definition{Version: 1, ID: "notify", Steps: []entity.Step{
		{ID: "report", Provider: "bot", Prompt: "summarize {{ input.brief }}"},
		{ID: "notify", Provider: "signal", Action: entity.SignalSend, GroupID: entity.SignalGroupInput,
			Message: "Done.\n{{ steps.report.output }}"},
	}}
}

func decodeSignalOutput(t *testing.T, raw string) signalOutput {
	t.Helper()
	var out signalOutput
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("output %q: %v", raw, err)
	}
	return out
}

func TestSignalStepSendsRenderedMessageWhenLiveAndConfirmed(t *testing.T) {
	signal := &fakeSignal{}
	service := newSignalRunService(t, signal, true)
	id, err := service.StartWith(notifyWorkflow(), entity.RunInput{Brief: "deploy",
		SignalGroups: map[string]string{"notify": "YWJj+/8="}, SignalAllowWrites: true})
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, finished)
	if run.State != entity.Succeeded {
		t.Fatalf("state = %s: %+v", run.State, lastAttempt(run))
	}
	sent := signal.sent()
	if len(sent) != 1 || sent[0].GroupID != "YWJj+/8=" || sent[0].Message != "Done.\n[summarize deploy]" {
		t.Fatalf("sent = %+v", sent)
	}
	out := decodeSignalOutput(t, output(run, "notify"))
	if out != (signalOutput{Timestamp: 1781600000000, Target: "group", DryRun: false}) {
		t.Fatalf("output = %+v", out)
	}
	if run.SignalGroups["notify"] != "YWJj+/8=" || !run.SignalAllowWrites {
		t.Fatalf("run inputs = %v %v", run.SignalGroups, run.SignalAllowWrites)
	}
	for _, entry := range lastAttempt(run).Logs {
		if strings.Contains(entry.Message, "summarize deploy") || strings.Contains(entry.Message, "YWJj") {
			t.Fatalf("log leaks the message or group: %q", entry.Message)
		}
	}
}

func TestSignalWriteAuthorizationMatrix(t *testing.T) {
	for _, test := range []struct {
		live, confirmed bool
		sends           int
	}{
		{false, false, 0}, {false, true, 0}, {true, false, 0}, {true, true, 1},
	} {
		t.Run(fmt.Sprintf("live=%v confirmed=%v", test.live, test.confirmed), func(t *testing.T) {
			signal := &fakeSignal{}
			service := newSignalRunService(t, signal, test.live)
			id, err := service.StartWith(notifyWorkflow(), entity.RunInput{Brief: "b",
				SignalGroups: map[string]string{"notify": "YWJjZA=="}, SignalAllowWrites: test.confirmed})
			if err != nil {
				t.Fatal(err)
			}
			run := waitRun(t, service, id, finished)
			if run.State != entity.Succeeded {
				t.Fatalf("state = %s", run.State)
			}
			if got := len(signal.sent()); got != test.sends {
				t.Fatalf("sends = %d, want %d", got, test.sends)
			}
			out := decodeSignalOutput(t, output(run, "notify"))
			if out.DryRun != (test.sends == 0) || (out.DryRun && out.Timestamp != 0) {
				t.Fatalf("output = %+v", out)
			}
		})
	}
}

func TestSignalDirectRecipientNeedsNoGroup(t *testing.T) {
	signal := &fakeSignal{}
	service := newSignalRunService(t, signal, true)
	def := entity.Definition{Version: 1, ID: "direct", Steps: []entity.Step{
		{ID: "notify", Provider: "signal", Action: entity.SignalSend, Recipient: "+15559876543", Message: "for {{ input.brief }}"},
	}}
	id, err := service.StartWith(def, entity.RunInput{Brief: "x", SignalAllowWrites: true})
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, finished)
	if sent := signal.sent(); run.State != entity.Succeeded || len(sent) != 1 || sent[0].Recipient != "+15559876543" {
		t.Fatalf("state = %s, sent = %+v", run.State, sent)
	}
	if out := decodeSignalOutput(t, output(run, "notify")); out.Target != "recipient" {
		t.Fatalf("output = %+v", out)
	}
	if strings.Contains(output(run, "notify"), "+1555") {
		t.Fatal("output names the recipient")
	}
}

func TestSignalStepValidation(t *testing.T) {
	service := newSignalRunService(t, &fakeSignal{}, true)
	send := func(change func(*entity.Step)) entity.Definition {
		step := entity.Step{ID: "s", Provider: "signal", Action: entity.SignalSend, GroupID: "YWJjZA==", Message: "hi"}
		change(&step)
		return entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{step}}
	}
	cases := map[string]entity.Definition{
		"no action":       send(func(s *entity.Step) { s.Action = "" }),
		"unknown action":  send(func(s *entity.Step) { s.Action = "broadcast" }),
		"no message":      send(func(s *entity.Step) { s.Message = "  " }),
		"both targets":    send(func(s *entity.Step) { s.Recipient = "+15559876543" }),
		"bad group":       send(func(s *entity.Step) { s.GroupID = "not base64!" }),
		"bad recipient":   send(func(s *entity.Step) { s.GroupID, s.Recipient = "", "5559876543" }),
		"prompt":          send(func(s *entity.Step) { s.Prompt = "x" }),
		"jira field":      send(func(s *entity.Step) { s.Issue = "ABC-1" }),
		"github field":    send(func(s *entity.Step) { s.Title = "x" }),
		"model":           send(func(s *entity.Step) { s.Model = "gpt" }),
		"bad placeholder": send(func(s *entity.Step) { s.Message = "{{ steps.missing.output }}" }),
		"agent with signal fields": {Version: 1, ID: "w", Steps: []entity.Step{
			{ID: "a", Provider: "bot", Prompt: "x", Message: "hi"}}},
	}
	for name, def := range cases {
		if err := service.Validate(def); err == nil {
			t.Errorf("%s: Validate passed", name)
		}
	}
	for name, def := range map[string]entity.Definition{
		"static group":  send(func(*entity.Step) {}),
		"ask for group": send(func(s *entity.Step) { s.GroupID = "" }),
		"placeholder":   send(func(s *entity.Step) { s.GroupID = "{{input.group_id}}" }),
		"recipient":     send(func(s *entity.Step) { s.GroupID, s.Recipient = "", "+15559876543" }),
	} {
		if err := service.Validate(def); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Without a Signal port, Signal steps are refused.
	plain := newTestRunService(t, map[string]ports.Provider{"bot": &echoBot{}})
	if err := plain.Validate(send(func(*entity.Step) {})); err == nil {
		t.Error("Signal step accepted without Signal")
	}
}

func TestSignalStartInputs(t *testing.T) {
	service := newSignalRunService(t, &fakeSignal{}, true)
	for name, input := range map[string]entity.RunInput{
		"missing group": {Brief: "b"},
		"blank group":   {Brief: "b", SignalGroups: map[string]string{"notify": " "}},
		"invalid group": {Brief: "b", SignalGroups: map[string]string{"notify": "%%%"}},
		"unknown step":  {Brief: "b", SignalGroups: map[string]string{"notify": "YWJjZA==", "report": "YWJjZA=="}},
	} {
		if _, err := service.StartWith(notifyWorkflow(), input); !errors.Is(err, entity.ErrInvalid) {
			t.Errorf("%s: StartWith = %v, want ErrInvalid", name, err)
		}
	}
	unconfigured := newSignalRunService(t, &fakeSignal{unavailable: true}, true)
	_, err := unconfigured.StartWith(notifyWorkflow(), entity.RunInput{Brief: "b", SignalGroups: map[string]string{"notify": "YWJjZA=="}})
	if !errors.Is(err, entity.ErrSignalUnavailable) {
		t.Fatalf("StartWith unconfigured = %v", err)
	}
}

func TestSignalUnknownDeliveryIsNeverRetriedAutomatically(t *testing.T) {
	signal := &fakeSignal{unknown: 1}
	service := newSignalRunService(t, signal, true)
	def := notifyWorkflow()
	def.Retries = 3
	id, err := service.StartWith(def, entity.RunInput{Brief: "b",
		SignalGroups: map[string]string{"notify": "YWJjZA=="}, SignalAllowWrites: true})
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, finished)
	if run.State != entity.Failed || len(signal.sent()) != 1 {
		t.Fatalf("state = %s, sends = %d", run.State, len(signal.sent()))
	}
	last := lastAttempt(run)
	if !last.DeliveryUnknown || !strings.Contains(last.Error, "duplicate") {
		t.Fatalf("attempt = %+v", last)
	}
	// Retrying the whole run or continuing would repeat the send silently.
	if err := service.Retry(id); !errors.Is(err, entity.ErrState) {
		t.Fatalf("Retry = %v, want ErrState", err)
	}
	if err := service.Continue(id, ""); !errors.Is(err, entity.ErrState) {
		t.Fatalf("Continue = %v, want ErrState", err)
	}
	if err := service.RetryStep(id, "report", false); !errors.Is(err, entity.ErrState) {
		t.Fatalf("RetryStep(report) = %v, want ErrState", err)
	}
	if len(signal.sent()) != 1 {
		t.Fatalf("refused retries sent: %d", len(signal.sent()))
	}
	// Retrying the Signal step itself needs the user's confirmation.
	if err := service.RetryStep(id, "notify", false); !errors.Is(err, entity.ErrSignalResendUnconfirmed) || !errors.Is(err, entity.ErrState) {
		t.Fatalf("RetryStep(notify) unconfirmed = %v", err)
	}
	if len(signal.sent()) != 1 {
		t.Fatalf("unconfirmed retry sent: %d", len(signal.sent()))
	}
	if err := service.RetryStep(id, "notify", true); err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, service, id, finished)
	if run.State != entity.Succeeded || len(signal.sent()) != 2 {
		t.Fatalf("state = %s, sends = %d", run.State, len(signal.sent()))
	}
}

// failingAfter is notifyWorkflow with a step after the send that fails once,
// so the run can be retried from its first step.
func failingAfter(t *testing.T, signal *fakeSignal, live bool) (*RunService, string) {
	t.Helper()
	service := newSignalRunServiceWith(t, signal, live, &echoBot{fail: "after "})
	def := notifyWorkflow()
	def.Steps = append(def.Steps, entity.Step{ID: "after", Provider: "bot", Prompt: "after {{ steps.notify.output }}"})
	id, err := service.StartWith(def, entity.RunInput{Brief: "b",
		SignalGroups: map[string]string{"notify": "YWJjZA=="}, SignalAllowWrites: true})
	if err != nil {
		t.Fatal(err)
	}
	if run := waitRun(t, service, id, finished); run.State != entity.Failed {
		t.Fatalf("state = %s", run.State)
	}
	if err := service.RetryStep(id, "report", false); err != nil {
		t.Fatal(err)
	}
	return service, id
}

func TestRetryingEarlierStepDoesNotResendSignal(t *testing.T) {
	signal := &fakeSignal{}
	service, id := failingAfter(t, signal, true)
	run := waitRun(t, service, id, func(run entity.Run) bool { return finished(run) && len(run.Attempts) > 3 })
	if run.State != entity.Succeeded || len(signal.sent()) != 1 {
		t.Fatalf("state = %s, sends = %d", run.State, len(signal.sent()))
	}
	notifyAttempts := 0
	for _, attempt := range run.Attempts {
		if attempt.Step == 1 {
			notifyAttempts++
		}
	}
	if notifyAttempts != 1 {
		t.Fatalf("notify ran %d times", notifyAttempts)
	}
}

func TestPreviewSignalStepIsRepeatedOnRetry(t *testing.T) {
	signal := &fakeSignal{}
	service, id := failingAfter(t, signal, false)
	run := waitRun(t, service, id, func(run entity.Run) bool { return finished(run) && len(run.Attempts) == 6 })
	if run.State != entity.Succeeded || len(signal.sent()) != 0 {
		t.Fatalf("state = %s, sends = %d", run.State, len(signal.sent()))
	}
}

func TestSignalMessageIsCutToLimit(t *testing.T) {
	signal := &fakeSignal{}
	service := newSignalRunService(t, signal, true)
	def := entity.Definition{Version: 1, ID: "long", Steps: []entity.Step{
		{ID: "notify", Provider: "signal", Action: entity.SignalSend, GroupID: "YWJjZA==", Message: "{{ input.brief }}"},
	}}
	id, err := service.StartWith(def, entity.RunInput{Brief: strings.Repeat("x", 5000), SignalAllowWrites: true})
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, finished)
	sent := signal.sent()
	if run.State != entity.Succeeded || len(sent) != 1 || len([]rune(sent[0].Message)) != entity.MaxSignalMessageRunes {
		t.Fatalf("state = %s, sends = %d", run.State, len(sent))
	}
}

func TestInterruptedLiveSignalSendIsUncertain(t *testing.T) {
	runs := &memoryRuns{runs: make(map[string]entity.Run)}
	def := notifyWorkflow()
	runs.runs["r"] = entity.Run{ID: "r", Definition: def, Brief: "b", State: entity.Running,
		SignalGroups: map[string]string{"notify": "YWJjZA=="}, SignalAllowWrites: true,
		Attempts: []entity.Attempt{
			{Step: 0, State: entity.Succeeded, Output: "ok"},
			{Step: 1, State: entity.Running},
		}}
	service, err := NewRunService(NewRunner(map[string]ports.Provider{"bot": &echoBot{}}), runs, nil,
		WithSignal(&fakeSignal{}), WithSignalLiveWrites(true))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	run := mustGet(t, service, "r")
	if run.State != entity.Interrupted || !run.Attempts[1].DeliveryUnknown || run.Attempts[0].DeliveryUnknown {
		t.Fatalf("run = %+v", run)
	}
	if err := service.Retry("r"); !errors.Is(err, entity.ErrState) {
		t.Fatalf("Retry = %v, want ErrState", err)
	}
}

func mustGet(t *testing.T, service ports.RunService, id string) entity.Run {
	t.Helper()
	run, err := service.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

// scriptedBot answers "[prompt]". It fails the first fail[prefix] calls
// whose prompt starts with prefix, and holds the call listed in hold until
// release is closed.
type scriptedBot struct {
	mu      sync.Mutex
	calls   map[string]int
	order   []string
	fail    map[string]int
	hold    string
	holdOn  int
	held    chan struct{}
	release chan struct{}
}

func (b *scriptedBot) Generate(_ context.Context, prompt string) (string, error) {
	b.mu.Lock()
	prefix, _, _ := strings.Cut(prompt, " ")
	b.calls[prefix]++
	n := b.calls[prefix]
	b.order = append(b.order, fmt.Sprintf("%s#%d", prefix, n))
	failing := n <= b.fail[prefix]
	holding := prefix == b.hold && n == b.holdOn
	b.mu.Unlock()
	if holding {
		close(b.held)
		<-b.release
		b.mu.Lock()
		b.order = append(b.order, fmt.Sprintf("%s#%d done", prefix, n))
		b.mu.Unlock()
	}
	if failing {
		return "", errors.New("provider failed")
	}
	return "[" + prompt + "]", nil
}

func (b *scriptedBot) seen() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.order...)
}

// Retrying a step before a sent Signal step keeps the send, waits for the
// retried step before running what comes after the send, and a later
// whole-run Retry after a failure does not send again.
func TestUpstreamRetryKeepsSignalSentAndOrdered(t *testing.T) {
	signal := &fakeSignal{}
	bot := &scriptedBot{calls: map[string]int{}, fail: map[string]int{"publish": 2},
		hold: "summarize", holdOn: 2, held: make(chan struct{}), release: make(chan struct{})}
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(bot.release) }) })
	service := newSignalRunServiceWith(t, signal, true, bot)
	def := notifyWorkflow()
	def.Steps = append(def.Steps, entity.Step{ID: "publish", Provider: "bot", Prompt: "publish {{ steps.notify.output }}"})
	id, err := service.StartWith(def, entity.RunInput{Brief: "b",
		SignalGroups: map[string]string{"notify": "YWJjZA=="}, SignalAllowWrites: true})
	if err != nil {
		t.Fatal(err)
	}
	if run := waitRun(t, service, id, finished); run.State != entity.Failed || len(signal.sent()) != 1 {
		t.Fatalf("state = %s, sends = %d", run.State, len(signal.sent()))
	}
	if err := service.RetryStep(id, "report", false); err != nil {
		t.Fatal(err)
	}
	<-bot.held
	// While report runs again, publish must not start.
	time.Sleep(100 * time.Millisecond)
	for _, call := range bot.seen() {
		if call == "publish#2" {
			t.Fatalf("publish ran before the retried report finished: %v", bot.seen())
		}
	}
	once.Do(func() { close(bot.release) })
	run := waitRun(t, service, id, finished)
	if run.State != entity.Failed {
		t.Fatalf("state after upstream retry = %s (publish should fail once)", run.State)
	}
	order := bot.seen()
	if i, j := indexOf(order, "summarize#2 done"), indexOf(order, "publish#2"); i < 0 || j < i {
		t.Fatalf("order = %v", order)
	}
	// The sent notification stays done, so Retry does not send it again.
	if _, done := run.Outputs()["notify"]; !done {
		t.Fatalf("notify is not done after the upstream retry")
	}
	if err := service.Retry(id); err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, service, id, func(run entity.Run) bool { return finished(run) && run.State == entity.Succeeded })
	if len(signal.sent()) != 1 {
		t.Fatalf("sends = %d, want exactly 1", len(signal.sent()))
	}
	notifyAttempts := 0
	for _, attempt := range run.Attempts {
		if attempt.Step == 1 {
			notifyAttempts++
		}
	}
	if notifyAttempts != 1 {
		t.Fatalf("notify ran %d times", notifyAttempts)
	}
}

func indexOf(values []string, value string) int {
	for i, v := range values {
		if v == value {
			return i
		}
	}
	return -1
}

// Rerunning a Signal step that already sent needs confirmation when the run
// would really send again; a preview run does not.
func TestRerunningSentSignalStepNeedsConfirmation(t *testing.T) {
	def := notifyWorkflow()
	def.Steps = append(def.Steps, entity.Step{ID: "after", Provider: "bot", Prompt: "after {{ steps.notify.output }}"})
	signal := &fakeSignal{}
	service := newSignalRunServiceWith(t, signal, true, &echoBot{fail: "after "})
	id, err := service.StartWith(def, entity.RunInput{Brief: "b",
		SignalGroups: map[string]string{"notify": "YWJjZA=="}, SignalAllowWrites: true})
	if err != nil {
		t.Fatal(err)
	}
	if run := waitRun(t, service, id, finished); run.State != entity.Failed {
		t.Fatalf("state = %s", run.State)
	}
	if err := service.RetryStep(id, "notify", false); !errors.Is(err, entity.ErrSignalResendUnconfirmed) {
		t.Fatalf("RetryStep unconfirmed = %v", err)
	}
	if err := service.RetryStep(id, "notify", true); err != nil {
		t.Fatal(err)
	}
	if run := waitRun(t, service, id, func(run entity.Run) bool { return finished(run) && len(run.Attempts) == 5 }); run.State != entity.Succeeded || len(signal.sent()) != 2 {
		t.Fatalf("state = %s, sends = %d", run.State, len(signal.sent()))
	}

	preview := newSignalRunServiceWith(t, &fakeSignal{}, false, &echoBot{fail: "after "})
	id, err = preview.StartWith(def, entity.RunInput{Brief: "b",
		SignalGroups: map[string]string{"notify": "YWJjZA=="}, SignalAllowWrites: true})
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, preview, id, finished)
	if err := preview.RetryStep(id, "notify", false); err != nil {
		t.Fatalf("preview rerun: %v", err)
	}
}

// A Signal step whose delivery is unknown cannot be retried while the run's
// other steps still run unless the user confirms the resend.
func TestUncertainSignalRetryWhileRunningNeedsConfirmation(t *testing.T) {
	signal := &fakeSignal{unknown: 1}
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	service, err := NewRunService(NewRunner(map[string]ports.Provider{
		"slow": providerFunc(func(context.Context, string) (string, error) { <-release; return "slow done", nil }),
	}), &memoryRuns{runs: make(map[string]entity.Run)}, nil, WithSignal(signal), WithSignalLiveWrites(true))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "slow", Provider: "slow", Prompt: "x", Needs: needs()},
		{ID: "notify", Provider: "signal", Action: entity.SignalSend, GroupID: "YWJjZA==", Message: "hi", Needs: needs()},
	}}
	id, err := service.StartWith(def, entity.RunInput{Brief: "b", SignalAllowWrites: true})
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, service, id, func(run entity.Run) bool {
		for _, attempt := range run.Attempts {
			if attempt.Step == 1 && attempt.State == entity.Failed && attempt.DeliveryUnknown {
				return true
			}
		}
		return false
	})
	if err := service.RetryStep(id, "notify", false); !errors.Is(err, entity.ErrSignalResendUnconfirmed) {
		t.Fatalf("RetryStep while running, unconfirmed = %v", err)
	}
	if len(signal.sent()) != 1 {
		t.Fatalf("sends = %d", len(signal.sent()))
	}
	if err := service.RetryStep(id, "notify", true); err != nil {
		t.Fatalf("RetryStep while running, confirmed = %v", err)
	}
	once.Do(func() { close(release) })
	if run := waitRun(t, service, id, finished); run.State != entity.Succeeded || len(signal.sent()) != 2 {
		t.Fatalf("state = %s, sends = %d", run.State, len(signal.sent()))
	}
}

// Signal steps inside a Run workflow step use their own instance's outputs
// and the brief the parent gave that instance.
func TestNestedSignalStepRewritesMessage(t *testing.T) {
	signal := &fakeSignal{}
	workflows := &catalog{defs: map[string]entity.Definition{"child": {Version: 1, ID: "child", Steps: []entity.Step{
		{ID: "report", Provider: "bot", Prompt: "report {{ input.brief }}"},
		{ID: "notify", Provider: "signal", Action: entity.SignalSend, GroupID: "YWJjZA==",
			Message: "brief={{ input.brief }} out={{ steps.report.output }}"},
	}}}}
	service, err := NewRunService(NewRunner(map[string]ports.Provider{"bot": &echoBot{}}),
		&memoryRuns{runs: make(map[string]entity.Run)}, nil,
		WithWorkflows(workflows.lookup), WithSignal(signal), WithSignalLiveWrites(true))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	def := entity.Definition{Version: 1, ID: "parent", Steps: []entity.Step{
		{ID: "report", Provider: "bot", Prompt: "parent {{ input.brief }}"},
		{ID: "a", Uses: "child", With: map[string]string{"brief": "alpha"}, Needs: needs("report")},
		{ID: "b", Uses: "child", Needs: needs("report")},
	}}
	id, err := service.StartWith(def, entity.RunInput{Brief: "top", SignalAllowWrites: true})
	if err != nil {
		t.Fatal(err)
	}
	if run := waitRun(t, service, id, finished); run.State != entity.Succeeded {
		t.Fatalf("state = %s: %+v", run.State, lastAttempt(run))
	}
	var messages []string
	for _, msg := range signal.sent() {
		messages = append(messages, msg.Message)
	}
	slices.Sort(messages)
	want := []string{"brief=alpha out=[report alpha]", "brief=top out=[report top]"}
	if !slices.Equal(messages, want) {
		t.Fatalf("messages = %q, want %q", messages, want)
	}
}

func attachmentService(t *testing.T, signal *fakeSignal, dir string) *RunService {
	t.Helper()
	service, err := NewRunService(NewRunner(map[string]ports.Provider{"bot": &echoBot{}}),
		&memoryRuns{runs: make(map[string]entity.Run)}, nil,
		WithSignal(signal), WithSignalLiveWrites(true), WithSignalAttachments(dir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	return service.(*RunService)
}

func attachDef(names ...string) entity.Definition {
	return entity.Definition{Version: 1, ID: "attach", Steps: []entity.Step{
		{ID: "notify", Provider: "signal", Action: entity.SignalSend, GroupID: "YWJjZA==", Message: "see file", Attachments: names},
	}}
}

// Files in the attachments folder are sent by their resolved path.
func TestSignalAttachmentInsideFolderIsSent(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "reports"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "reports", "summary.pdf"), []byte("pdf"), 0o600); err != nil {
		t.Fatal(err)
	}
	signal := &fakeSignal{}
	service := attachmentService(t, signal, dir)
	id, err := service.StartWith(attachDef("reports/summary.pdf"), entity.RunInput{Brief: "b", SignalAllowWrites: true})
	if err != nil {
		t.Fatal(err)
	}
	if run := waitRun(t, service, id, finished); run.State != entity.Succeeded {
		t.Fatalf("state = %s: %+v", run.State, lastAttempt(run))
	}
	root, _ := filepath.EvalSymlinks(dir)
	sent := signal.sent()
	if len(sent) != 1 || len(sent[0].Attachments) != 1 || sent[0].Attachments[0] != filepath.Join(root, "reports", "summary.pdf") {
		t.Fatalf("sent = %+v", sent)
	}
}

// Attachments outside the folder, missing files, folders and a missing
// attachments setting are refused before anything is sent.
func TestSignalAttachmentsOutsideFolderAreRefused(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Symlink(secret, filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "folder"), 0o755); err != nil {
		t.Fatal(err)
	}

	service := attachmentService(t, &fakeSignal{}, dir)
	for _, name := range []string{"../secret.txt", "/etc/passwd", "a/../b", "./x", `a\b`, "C:x"} {
		if err := service.Validate(attachDef(name)); err == nil {
			t.Errorf("Validate accepted attachment %q", name)
		}
	}
	if err := service.Validate(attachDef(make([]string, entity.MaxSignalAttachments+1)...)); err == nil {
		t.Error("Validate accepted too many attachments")
	}
	for _, name := range []string{"link.txt", "missing.txt", "folder"} {
		signal := &fakeSignal{}
		service := attachmentService(t, signal, dir)
		id, err := service.StartWith(attachDef(name), entity.RunInput{Brief: "b", SignalAllowWrites: true})
		if err != nil {
			t.Fatal(err)
		}
		run := waitRun(t, service, id, finished)
		if run.State != entity.Failed || len(signal.sent()) != 0 {
			t.Errorf("%s: state = %s, sends = %d", name, run.State, len(signal.sent()))
		}
	}
	// Without an attachments folder, the run does not start.
	signal := &fakeSignal{}
	off := attachmentService(t, signal, "")
	if _, err := off.StartWith(attachDef("x.txt"), entity.RunInput{Brief: "b", SignalAllowWrites: true}); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("StartWith without attachments folder = %v", err)
	}
	if len(signal.sent()) != 0 {
		t.Fatal("sent without attachments folder")
	}
}
