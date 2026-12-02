package agentengine

import (
	"encoding/json"
	"regexp"
	"strings"
	"sync"
)

// event is one SSE frame.
type event struct {
	Name string
	Data []byte
}

// bus fans engine events out to SSE subscribers and in-process listeners.
type bus struct {
	mu        sync.Mutex
	subs      map[int]chan event
	seq       int
	closed    bool
	listeners []func(name string, data any)
}

func newBus() *bus { return &bus{subs: map[int]chan event{}} }

func (b *bus) publish(name string, data any) {
	raw, err := json.Marshal(data)
	if err != nil {
		return
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	for id, ch := range b.subs {
		select {
		case ch <- event{Name: name, Data: raw}:
		default:
			// A stalled reader reconnects and re-reads the full state.
			close(ch)
			delete(b.subs, id)
		}
	}
	ls := append([]func(string, any){}, b.listeners...)
	b.mu.Unlock()
	for _, fn := range ls {
		fn(name, data)
	}
}

func (b *bus) subscribe() (int, <-chan event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	ch := make(chan event, 1024)
	if b.closed {
		close(ch)
		return b.seq, ch
	}
	b.subs[b.seq] = ch
	return b.seq, ch
}

func (b *bus) unsubscribe(id int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if ch, ok := b.subs[id]; ok {
		close(ch)
		delete(b.subs, id)
	}
}

func (b *bus) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	for id, ch := range b.subs {
		close(ch)
		delete(b.subs, id)
	}
}

// OnEvent registers an in-process listener (notifications, quotas).
func (e *Engine) OnEvent(fn func(name string, data any)) {
	e.bus.mu.Lock()
	e.bus.listeners = append(e.bus.listeners, fn)
	e.bus.mu.Unlock()
}

// textRing keeps the newest bytes of a session's escape-free output, with an
// absolute offset so a waiter can scan only what arrived after it started.
type textRing struct {
	mu   sync.Mutex
	max  int
	buf  []byte
	base int64 // absolute offset of buf[0]
}

func newTextRing(max int) *textRing { return &textRing{max: max} }

func (r *textRing) write(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf = append(r.buf, s...)
	if over := len(r.buf) - r.max; over > 0 {
		r.buf = append([]byte(nil), r.buf[over:]...)
		r.base += int64(over)
	}
}

// end is the absolute offset after the newest byte.
func (r *textRing) end() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.base + int64(len(r.buf))
}

// since returns the text from absolute offset off (clamped to what is kept).
func (r *textRing) since(off int64) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := off - r.base
	if i < 0 {
		i = 0
	}
	if i > int64(len(r.buf)) {
		return ""
	}
	return string(r.buf[i:])
}

var ansiRe = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b\[[0-?]*[ -/]*[@-~]|\x1b[()][A-Za-z0-9]|\x1b[@-_=>78]`)

func stripANSI(s string) string {
	s = ansiRe.ReplaceAllString(s, "")
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}
