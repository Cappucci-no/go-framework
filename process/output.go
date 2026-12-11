package process

import (
	"io"
	"strings"
	"sync"
	"time"
)

const (
	stdout = iota
	stderr
)

// output collects what a process writes, passes it to the runner's
// writers, and keeps the chunks that [Running.WaitUntil] hasn't read.
type output struct {
	quietly bool
	writers [2]io.Writer
	keep    bool

	// writeMu orders the writes from the two pipes, so the writers receive
	// them one at a time.
	writeMu  sync.Mutex
	buffers  [2]strings.Builder
	writeErr error
	idle     *time.Timer
	idleFor  time.Duration

	mu      sync.Mutex
	chunks  []string
	arrived chan struct{}
	closed  bool
}

// A stream is the writer that os/exec copies one of a process's pipes to.
// It never fails, so the copy never stops and the process never blocks on
// a full pipe.
type stream struct {
	output *output
	kind   int
}

func (s stream) Write(p []byte) (int, error) {
	s.output.push(s.kind, p)

	return len(p), nil
}

func (o *output) push(kind int, p []byte) {
	o.writeMu.Lock()
	defer o.writeMu.Unlock()

	if o.idle != nil {
		o.idle.Reset(o.idleFor)
	}
	if !o.quietly {
		o.buffers[kind].Write(p)
	}
	if w := o.writers[kind]; w != nil && o.writeErr == nil {
		_, o.writeErr = w.Write(p)
	}
	if !o.keep {
		return
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	o.chunks = append(o.chunks, string(p))
	if o.arrived != nil {
		close(o.arrived)
		o.arrived = nil
	}
}

// replay pushes a fake's output a line at a time, standard output first,
// so tests see the same chunks every run.
func (o *output) replay(out, errOut string) {
	for kind, text := range [2]string{out, errOut} {
		for line := range strings.Lines(text) {
			o.push(kind, []byte(line))
		}
	}
}

// next takes the oldest chunk that [Running.WaitUntil] hasn't read. When
// there's none yet, it returns a channel that's closed once one arrives,
// or nil once the output has ended.
func (o *output) next() (chunk string, ok bool, arrived <-chan struct{}) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if len(o.chunks) > 0 {
		chunk = o.chunks[0]
		o.chunks[0] = ""
		o.chunks = o.chunks[1:]
		return chunk, true, nil
	}
	if o.closed {
		return "", false, nil
	}
	if o.arrived == nil {
		o.arrived = make(chan struct{})
	}

	return "", false, o.arrived
}

// close marks the output as ended, once the process's pipes are closed.
func (o *output) close() {
	o.mu.Lock()
	defer o.mu.Unlock()

	o.closed = true
	if o.arrived != nil {
		close(o.arrived)
		o.arrived = nil
	}
}

func (o *output) result(command string, exitCode int) *Result {
	o.writeMu.Lock()
	defer o.writeMu.Unlock()

	return &Result{Command: command, ExitCode: exitCode, Output: o.buffers[stdout].String(), ErrorOutput: o.buffers[stderr].String()}
}

func (o *output) err() error {
	o.writeMu.Lock()
	defer o.writeMu.Unlock()

	return o.writeErr
}
