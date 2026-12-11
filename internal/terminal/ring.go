package terminal

// ring keeps the most recent output of a session, so a browser that
// reattaches sees what happened while it was away.
type ring struct {
	data []byte
	next int // where the next byte goes
	full bool
}

func newRing(size int) *ring {
	return &ring{data: make([]byte, size)}
}

func (r *ring) Write(p []byte) {
	if len(p) >= len(r.data) {
		copy(r.data, p[len(p)-len(r.data):])
		r.next, r.full = 0, true
		return
	}
	n := copy(r.data[r.next:], p)
	if n < len(p) {
		copy(r.data, p[n:])
		r.full = true
	}
	end := r.next + len(p)
	if end >= len(r.data) {
		r.full = true
	}
	r.next = end % len(r.data)
}

// Bytes returns the buffered output, oldest first.
func (r *ring) Bytes() []byte {
	if !r.full {
		return append([]byte(nil), r.data[:r.next]...)
	}
	out := make([]byte, 0, len(r.data))
	out = append(out, r.data[r.next:]...)
	return append(out, r.data[:r.next]...)
}
