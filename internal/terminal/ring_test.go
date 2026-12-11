package terminal

import (
	"strings"
	"testing"
)

func TestRing(t *testing.T) {
	tests := []struct {
		name   string
		writes []string
		want   string
	}{
		{"empty", nil, ""},
		{"partly filled", []string{"ab", "c"}, "abc"},
		{"exactly full", []string{"abcd", "efgh"}, "abcdefgh"},
		{"wraps around", []string{"abcdef", "ghij"}, "cdefghij"},
		{"wraps several times", []string{"abc", "def", "ghi", "jkl"}, "efghijkl"},
		{"single write larger than the buffer", []string{"0123456789"}, "23456789"},
		{"large write after wrapping", []string{"abcde", "0123456789"}, "23456789"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRing(8)
			for _, w := range tt.writes {
				r.Write([]byte(w))
			}
			if got := string(r.Bytes()); got != tt.want {
				t.Errorf("Bytes() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRingBytesIsACopy(t *testing.T) {
	r := newRing(8)
	r.Write([]byte("abc"))
	b := r.Bytes()
	r.Write([]byte(strings.Repeat("x", 8)))
	if string(b) != "abc" {
		t.Errorf("earlier Bytes() result changed to %q", b)
	}
}
