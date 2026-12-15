package main

import (
	"context"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Diagnostics are optional and cannot authorize effects, retry, or acceptance.
// A phase event describes entry to an existing call, not its success.
const providerLifecycleSchema = "agent-dispatch.lifecycle-event/v1"

type lifecycleKey struct{}
type lifecycleRecord struct {
	Schema      string `json:"schema"`
	Timestamp   string `json:"timestamp"`
	Component   string `json:"component"`
	Stage       string `json:"stage"`
	Phase       string `json:"phase"`
	OperationID string `json:"operation_id"`
	Event       string `json:"event"`
	Level       string `json:"level"`
	Outcome     string `json:"outcome,omitempty"`
	ProducerSeq uint64 `json:"producer_seq"`
}
type providerLifecycle struct {
	id                     string
	level                  int
	cadence                time.Duration
	heartbeatEnabled       bool
	phase                  string
	mu                     sync.Mutex
	finishOnce             sync.Once
	pending                chan lifecycleRecord
	stop, stopped, drained chan struct{}
	gap                    bool
	closed                 bool
	sequence               uint64
}

func validDiagnosticID(id string) bool {
	return len(id) == 32 && strings.Trim(id, "0123456789abcdef") == ""
}
func lifecycleSettings(getenv func(string) string) (int, time.Duration) {
	level := 2
	switch strings.ToLower(strings.TrimSpace(getenv("GARM_PROVIDER_LIFECYCLE_LEVEL"))) {
	case "off":
		level = 0
	case "error":
		level = 1
	case "debug":
		level = 3
	}
	cadence := 30 * time.Second
	raw := strings.TrimSpace(getenv("GARM_PROVIDER_HEARTBEAT_INTERVAL_SECONDS"))
	if len(raw) > 0 && len(raw) <= 4 && strings.Trim(raw, "0123456789") == "" {
		if n, e := strconv.Atoi(raw); e == nil && n <= 3600 {
			cadence = time.Duration(n) * time.Second
		}
	}
	return level, cadence
}

// Enable only on a negotiated, explicitly opted-in external provider call.
// No raw diagnostics, environment, request/response or credential is emitted.
func beginProviderLifecycle(ctx context.Context, sink io.Writer, getenv func(string) string) (context.Context, *providerLifecycle) {
	id := getenv("GARM_DIAGNOSTIC_OPERATION_ID")
	if getenv("GARM_PROVIDER_DIAGNOSTICS") != "1" || !validDiagnosticID(id) {
		return ctx, nil
	}
	level, cadence := lifecycleSettings(getenv)
	return startProviderLifecycleMode(ctx, sink, id, level, cadence, getenv("GARM_PROVIDER_HEARTBEAT_MODE"))
}
func startProviderLifecycle(ctx context.Context, sink io.Writer, id string, level int, cadence time.Duration) (context.Context, *providerLifecycle) {
	return startProviderLifecycleMode(ctx, sink, id, level, cadence, "inherit")
}

// Explicit on/off overrides event verbosity; zero cadence always disables.
// Unknown mode inherits the existing behavior for compatibility.
func startProviderLifecycleMode(ctx context.Context, sink io.Writer, id string, level int, cadence time.Duration, mode string) (context.Context, *providerLifecycle) {
	pulse := level >= 2
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "on":
		pulse = true
	case "off":
		pulse = false
	}
	pulse = pulse && cadence > 0
	l := &providerLifecycle{id: id, level: level, cadence: cadence, heartbeatEnabled: pulse, phase: "provider_call", pending: make(chan lifecycleRecord, 64), stop: make(chan struct{}), stopped: make(chan struct{}), drained: make(chan struct{})}
	go func() {
		defer close(l.drained)
		writer := checkedDiagnosticWriter{sink}
		needsBoundary := false
		markGap := func() {
			l.mu.Lock()
			l.gap = true
			l.mu.Unlock()
		}
		for e := range l.pending {
			if needsBoundary {
				// A partial frame may remain in the stream. Delimit it before
				// another JSON record; never replay the damaged frame.
				if _, err := writer.Write([]byte("\n")); err != nil {
					markGap()
					continue
				}
				needsBoundary = false
			}
			// json.Encoder retains its first write error. Use a fresh encoder
			// per record so a recovered sink can carry later gap/terminal data.
			if json.NewEncoder(writer).Encode(e) != nil {
				needsBoundary = true
				markGap()
			}
		}
	}()
	l.mu.Lock()
	l.emit("started", "info", 2, "")
	l.mu.Unlock()
	go func() {
		defer close(l.stopped)
		if !pulse {
			return
		}
		t := time.NewTicker(cadence)
		defer t.Stop()
		for {
			select {
			case <-l.stop:
				return
			case <-t.C:
				l.mu.Lock()
				l.emit("heartbeat", "info", 2, "")
				l.mu.Unlock()
			}
		}
	}()
	return context.WithValue(ctx, lifecycleKey{}, l), l
}

// Detect a truncated diagnostic frame even when an underlying writer
// incorrectly returns a short count with a nil error. This does not retry
// the frame or claim that a subsequent gap record reached the observer.
type checkedDiagnosticWriter struct{ io.Writer }

func (w checkedDiagnosticWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	return n, err
}

func (l *providerLifecycle) record(kind, level, outcome string) lifecycleRecord {
	return lifecycleRecord{providerLifecycleSchema, time.Now().UTC().Format(time.RFC3339Nano), "external-provider", "provisioning", l.phase, l.id, kind, level, outcome, l.sequence}
}

// Caller holds mu. The ordinal is allocated before the nonblocking enqueue;
// attempted selected diagnostic frames lost at queue or sink can leave holes.
// Intentionally suppressed events consume no ordinal. Never wrap into reuse.
func (l *providerLifecycle) enqueue(kind, level, outcome string) bool {
	if l.sequence >= 9007199254740991 {
		return false
	}
	l.sequence++
	select {
	case l.pending <- l.record(kind, level, outcome):
		return true
	default:
		return false
	}
}

// Caller holds mu. Never wait for the sink or retain raw output. If a gap
// cannot itself be delivered, the observer must still treat coverage as unknown.
func (l *providerLifecycle) emit(kind, level string, threshold int, outcome string) {
	if l.closed || (kind == "heartbeat" && !l.heartbeatEnabled) || (kind != "heartbeat" && l.level < threshold) {
		return
	}
	if l.gap {
		if !l.enqueue("diagnostic_gap", "error", "coverage_unknown") {
			return
		}
		l.gap = false
	}
	if !l.enqueue(kind, level, outcome) {
		l.gap = true
	}
}
func providerPhase(ctx context.Context, phase string) {
	l, _ := ctx.Value(lifecycleKey{}).(*providerLifecycle)
	if l == nil {
		return
	}
	switch phase {
	case "provider_call", "validate", "connect", "create", "readback", "delete", "start", "stop", "list", "reconcile":
	default:
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.phase == phase {
		return
	}
	l.phase = phase
	l.emit("started", "info", 2, "")
}

// Finishing drains the heartbeat producer before terminal reporting. A stuck
// sink is bounded by the drain budget and never changes the CLI exit code.
// The external provider process is short-lived; an undrainable writer goroutine
// may remain until process exit. Native effect/exit/readback remains authoritative.
func (l *providerLifecycle) finish(code int) {
	if l == nil {
		return
	}
	l.finishOnce.Do(func() {
		close(l.stop)
		<-l.stopped
		l.mu.Lock()
		if code == 0 {
			l.emit("completed", "info", 2, "provider_call_returned")
		} else {
			l.emit("failed", "error", 1, "provider_call_failed")
		}
		l.closed = true
		close(l.pending)
		l.mu.Unlock()
		t := time.NewTimer(100 * time.Millisecond)
		defer t.Stop()
		select {
		case <-l.drained:
		case <-t.C:
		}
	})
}
