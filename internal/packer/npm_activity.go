package packer

import (
	"bytes"
	"sync/atomic"
	"time"
)

// os/exec sends both output streams to the same writer serially. Retain
// just the beginning of each line, even if a URL spans multiple writes.
type npmActivity struct {
	prefix    []byte
	count     atomic.Int64
	lastCount int64
	changedAt time.Duration
}

func (a *npmActivity) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) != 0 {
		line, rest, end := bytes.Cut(p, []byte{'\n'})
		a.prefix = append(a.prefix, line[:min(len(line), 16-len(a.prefix))]...)
		if end {
			if bytes.HasPrefix(a.prefix, []byte("npm http fetch ")) || bytes.HasPrefix(a.prefix, []byte("npm http cache ")) {
				a.count.Add(1)
			}
			a.prefix = a.prefix[:0]
		}
		p = rest
	}
	return n, nil
}

func (a *npmActivity) stalled(elapsed time.Duration) bool {
	if n := a.count.Load(); n != a.lastCount {
		a.lastCount = n
		a.changedAt = elapsed
	}
	return elapsed-a.changedAt >= 30*time.Second
}
