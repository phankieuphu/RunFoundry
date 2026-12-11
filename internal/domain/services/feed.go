package services

import (
	"context"
	"strings"
	"sync"

	"ai-workflow-runner/internal/domain/entity"
)

// feed keeps the text being generated for each live item and wakes watchers
// when that text grows or the stored item changes. A key (a run or a chat)
// can have several live parts at once: a run's running attempts, by attempt
// index, or a chat's pending reply as part 0. The feed holds no other state;
// snapshots come from the repository with the live text laid over them.
type feed struct {
	mu     sync.Mutex
	topics map[string]*topic
}

type topic struct {
	// live holds the text of each part being generated.
	live map[int]*strings.Builder
	// seq counts appended pieces, across parts. It never goes back while the topic exists,
	// so a watcher can tell which pieces a snapshot already contains.
	seq      uint64
	watchers map[*watcher]struct{}
}

// signal is a text piece (changed false) or a request for a new snapshot.
type signal struct {
	seq     uint64
	part    int
	text    string
	changed bool
}

type watcher struct {
	wake   chan struct{} // capacity 1: one pending wake-up is enough
	queue  []signal
	resync bool
}

// maxQueuedSignals bounds what a slow watcher can pile up. Past it the queue
// is dropped and the watcher gets a fresh snapshot instead.
const maxQueuedSignals = 512

func newFeed() *feed { return &feed{topics: make(map[string]*topic)} }

func (f *feed) topicLocked(key string) *topic {
	t := f.topics[key]
	if t == nil {
		t = &topic{live: make(map[int]*strings.Builder), watchers: make(map[*watcher]struct{})}
		f.topics[key] = t
	}
	return t
}

func (f *feed) releaseLocked(key string, t *topic) {
	if len(t.live) == 0 && len(t.watchers) == 0 {
		delete(f.topics, key)
	}
}

func (f *feed) notifyLocked(t *topic, s signal) {
	for w := range t.watchers {
		if len(w.queue) >= maxQueuedSignals {
			w.queue, w.resync = nil, true
		} else {
			w.queue = append(w.queue, s)
		}
		select {
		case w.wake <- struct{}{}:
		default:
		}
	}
}

// start begins live text for part of key, seeded with prefix (output being
// continued). Call it after saving the item in its running state.
func (f *feed) start(key string, part int, prefix string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	text := &strings.Builder{}
	text.WriteString(prefix)
	f.topicLocked(key).live[part] = text
}

// append adds generated text to part of key and passes it to watchers.
func (f *feed) append(key string, part int, text string) {
	if text == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.topics[key]
	if t == nil || t.live[part] == nil {
		return
	}
	t.live[part].WriteString(text)
	t.seq++
	f.notifyLocked(t, signal{seq: t.seq, part: part, text: text})
}

// stop ends live text for part of key. Call it after saving the finished
// item, so a snapshot never shows the item finished without its final content.
func (f *feed) stop(key string, part int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.topics[key]
	if t == nil {
		return
	}
	delete(t.live, part)
	f.releaseLocked(key, t)
}

// changed tells watchers the stored item changed and they need a snapshot.
func (f *feed) changed(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t := f.topics[key]; t != nil {
		f.notifyLocked(t, signal{changed: true})
	}
}

// current returns the live text of each part of key and the last piece the
// texts include.
func (f *feed) current(key string) (parts map[int]string, seq uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	parts = make(map[int]string)
	t := f.topics[key]
	if t == nil {
		return parts, 0
	}
	for part, text := range t.live {
		parts[part] = text.String()
	}
	return parts, t.seq
}

func (f *feed) subscribe(key string) *watcher {
	f.mu.Lock()
	defer f.mu.Unlock()
	w := &watcher{wake: make(chan struct{}, 1)}
	f.topicLocked(key).watchers[w] = struct{}{}
	return w
}

func (f *feed) unsubscribe(key string, w *watcher) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t := f.topics[key]; t != nil {
		delete(t.watchers, w)
		f.releaseLocked(key, t)
	}
}

func (f *feed) drain(w *watcher) ([]signal, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	signals, resync := w.queue, w.resync
	w.queue, w.resync = nil, false
	return signals, resync
}

// watch streams key to the caller: a snapshot first, then live text, and a new
// snapshot whenever the item changes or the watcher falls behind. snapshot
// must read the feed's current text before loading the item, and return the
// seq that text includes.
func watch[T any](ctx context.Context, f *feed, key string, snapshot func() (T, uint64, error)) (<-chan entity.Update[T], error) {
	w := f.subscribe(key)
	first, sent, err := snapshot()
	if err != nil {
		f.unsubscribe(key, w)
		return nil, err
	}
	out := make(chan entity.Update[T], 16)
	go func() {
		defer close(out)
		defer f.unsubscribe(key, w)
		send := func(update entity.Update[T]) bool {
			select {
			case out <- update:
				return true
			case <-ctx.Done():
				return false
			}
		}
		resnapshot := func() bool {
			value, seq, err := snapshot()
			if err != nil {
				return false // End the stream; the client reconnects.
			}
			sent = seq
			return send(entity.Update[T]{Snapshot: &value})
		}
		if !send(entity.Update[T]{Snapshot: &first}) {
			return
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-w.wake:
			}
			signals, refresh := f.drain(w)
			for _, s := range signals {
				refresh = refresh || s.changed
			}
			if refresh && !resnapshot() {
				return
			}
			// Merge consecutive pieces of the same part into one update.
			var text strings.Builder
			part := 0
			flush := func() bool {
				if text.Len() == 0 {
					return true
				}
				update := entity.Update[T]{Text: text.String(), Part: part}
				text.Reset()
				return send(update)
			}
			for _, s := range signals {
				switch {
				case s.changed || s.seq <= sent:
					// Already in the snapshot.
				case s.seq == sent+1:
					if s.part != part && !flush() {
						return
					}
					part = s.part
					text.WriteString(s.text)
					sent = s.seq
				default:
					// A gap means pieces were lost: start over from a snapshot.
					text.Reset()
					if !resnapshot() {
						return
					}
				}
			}
			if !flush() {
				return
			}
		}
	}()
	return out, nil
}
