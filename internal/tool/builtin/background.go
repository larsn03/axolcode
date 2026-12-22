package builtin

import (
	"bytes"
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/larsn03/axolcode/internal/backend"
)

// Background tasks: one manager per session, keyed by short id.
type bgTask struct {
	buf   bytes.Buffer
	mu    sync.Mutex
	done  bool
	exit  int
	cmd   cancellable
	start time.Time
}

type cancellable interface{ Kill() }

var (
	bgMu    sync.Mutex
	bgTasks = map[string]*bgTask{}
	bgSeq   int
)

// StartBackground launches dir/command detached from the agent turn and
// returns its id. Output accumulates in memory.
func StartBackground(ctx context.Context, be backend.Backend, dir, command string, timeout time.Duration) (string, error) {
	bgMu.Lock()
	bgSeq++
	id := fmt.Sprintf("bgt-%d", bgSeq)
	t := &bgTask{start: time.Now()}
	bgTasks[id] = t
	bgMu.Unlock()

	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	go func() {
		defer cancel()
		out, err := be.Run(cctx, dir, command, timeout)
		t.mu.Lock()
		defer t.mu.Unlock()
		t.buf.WriteString(out.Combined)
		t.exit = out.ExitCode
		t.done = true
		if err != nil {
			t.buf.WriteString("\n[error] " + err.Error())
			t.done = true
		}
		if out.TimedOut {
			t.buf.WriteString(fmt.Sprintf("\n[killed after %s]", timeout))
		}
	}()
	return id, nil
}

// ReadBackground returns output not yet read, plus state.
func ReadBackground(id string) (data string, done bool, exit int, ok bool) {
	bgMu.Lock()
	t, ok := bgTasks[id]
	bgMu.Unlock()
	if !ok {
		return "", false, 0, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	data = t.buf.String()
	t.buf.Reset()
	return data, t.done, t.exit, true
}

// StopBackground is a no-op placeholder until per-task handles exist.
func StopBackground(id string) bool {
	bgMu.Lock()
	_, ok := bgTasks[id]
	bgMu.Unlock()
	return ok
}

// ResetBackground clears all tasks (new session).
func ResetBackground() {
	bgMu.Lock()
	bgTasks = map[string]*bgTask{}
	bgMu.Unlock()
}
