package jobs

import (
	"bytes"
	"strings"
	"sync"
	"unicode/utf8"
)

// Output collects what a job prints. It keeps the last maxOutput bytes and
// counts everything written, so readers can ask for what is new since an
// offset. It is safe for concurrent use.
type Output struct {
	mu      sync.Mutex
	buf     []byte
	written int64 // total bytes ever written
	closed  bool
}

func newOutput() *Output { return &Output{} }

// Write appends p. Writing after the job ended is ignored.
func (o *Output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return len(p), nil
	}
	o.buf = append(o.buf, p...)
	o.written += int64(len(p))
	if over := len(o.buf) - maxOutput; over > 0 {
		o.buf = append(o.buf[:0], o.buf[over:]...)
	}
	return len(p), nil
}

// Printf-like helpers are not needed; jobs write lines with Line.

// Line writes s and a newline.
func (o *Output) Line(s string) {
	_, _ = o.Write([]byte(s + "\n"))
}

func (o *Output) close() {
	o.mu.Lock()
	o.closed = true
	o.mu.Unlock()
}

// since returns the output from offset from on, the next offset, and
// whether output before the returned part was dropped.
func (o *Output) since(from int64) ([]byte, int64, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	start := o.written - int64(len(o.buf)) // offset of buf[0]
	dropped := from < start
	from = max(from, start)
	if from > o.written {
		from = o.written
	}
	part := bytes.Clone(o.buf[from-start:])
	// Never cut a character in two at the start.
	for len(part) > 0 && !utf8.RuneStart(part[0]) {
		part = part[1:]
	}
	return part, o.written, dropped
}

// lastLine returns the last non-empty line, for the job list.
func (o *Output) lastLine() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	text := strings.TrimRight(string(o.buf[max(0, len(o.buf)-4096):]), "\r\n ")
	if i := strings.LastIndexAny(text, "\r\n"); i >= 0 {
		text = text[i+1:]
	}
	if len(text) > 200 {
		text = text[:200]
	}
	return strings.ToValidUTF8(text, "")
}
