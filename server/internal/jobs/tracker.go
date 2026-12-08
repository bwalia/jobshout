package jobs

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/usage"
)

// Spec describes a job when it starts.
type Spec struct {
	// ID is assigned when empty.
	ID     uuid.UUID
	OrgID  uuid.UUID
	UserID *uuid.UUID
	Title  string
	// Source is the feature, in plain English ("Video Producer").
	Source string
	Type   string
	Input  any
	// CanPause: the work checks for a pause and can resume from a checkpoint.
	// CanStop defaults to true; set NoStop for work that can't be stopped.
	CanPause bool
	NoStop   bool
	RunKind  string
	RunID    *uuid.UUID
	// BoardTaskID links an agent launch to its Kanban task.
	BoardTaskID  *uuid.UUID
	AgentID      *uuid.UUID
	UsageEventID *uuid.UUID
	RetryOf      *uuid.UUID
	// Status is the starting status: running by default; pending for queued
	// work; completed for instant actions recorded after the fact.
	Status string
	Result any
	Error  string
}

// Options tune a Tracker.
type Options struct {
	// RecordInstant records quick actions (Instant) as completed jobs.
	RecordInstant bool
	// ControlTimeout bounds one Check against the database.
	ControlTimeout time.Duration
	// QueueSize is how many writes may wait; more are dropped. Default 4096.
	QueueSize int
	// WatchInterval is how often Track checks whether its job was stopped
	// from another replica. Default 3s.
	WatchInterval time.Duration
	// HeartbeatEvery is how often live work (Live, Track) marks its job as
	// still being worked on. Default 30s; keep it well under the
	// reconciler's OrphanAfter.
	HeartbeatEvery time.Duration
}

// Tracker writes jobs through an ordered background queue.
type Tracker struct {
	store  Store
	logger *zap.Logger
	opts   Options
	queue  chan op
	now    func() time.Time

	done      chan struct{}
	closeOnce sync.Once
	mu        sync.RWMutex
	closed    bool
}

type op struct {
	name string
	fn   func(ctx context.Context) error
}

// NewTracker starts a Tracker. Close flushes it.
func NewTracker(store Store, logger *zap.Logger, opts Options) *Tracker {
	if logger == nil {
		logger = zap.NewNop()
	}
	if opts.ControlTimeout <= 0 {
		opts.ControlTimeout = 2 * time.Second
	}
	if opts.QueueSize <= 0 {
		opts.QueueSize = 4096
	}
	if opts.WatchInterval <= 0 {
		opts.WatchInterval = 3 * time.Second
	}
	if opts.HeartbeatEvery <= 0 {
		opts.HeartbeatEvery = 30 * time.Second
	}
	t := &Tracker{
		store:  store,
		logger: logger,
		opts:   opts,
		queue:  make(chan op, opts.QueueSize),
		now:    time.Now,
		done:   make(chan struct{}),
	}
	go t.run()
	return t
}

var std atomic.Pointer[Tracker]

// SetDefault makes t the tracker the package-level helpers use.
func SetDefault(t *Tracker) { std.Store(t) }

// Default is the tracker set with SetDefault, or nil.
func Default() *Tracker { return std.Load() }

type ctxKey int

const (
	jobKey ctxKey = iota
	retryKey
)

// WithJob returns ctx carrying the job id, so Check and ProgressCtx find it.
func WithJob(ctx context.Context, id uuid.UUID) context.Context {
	return context.WithValue(ctx, jobKey, id)
}

// From is the job id on ctx, or uuid.Nil.
func From(ctx context.Context) uuid.UUID {
	if ctx == nil {
		return uuid.Nil
	}
	id, _ := ctx.Value(jobKey).(uuid.UUID)
	return id
}

// WithRetryOf marks work started under ctx as a retry of job id.
func WithRetryOf(ctx context.Context, id uuid.UUID) context.Context {
	return context.WithValue(ctx, retryKey, id)
}

func retryOf(ctx context.Context) *uuid.UUID {
	if ctx == nil {
		return nil
	}
	if id, ok := ctx.Value(retryKey).(uuid.UUID); ok && id != uuid.Nil {
		return &id
	}
	return nil
}

// ---- package-level helpers: safe to call with no tracker set ----

// Start records a new job and returns ctx carrying its id.
func Start(ctx context.Context, s Spec) (context.Context, uuid.UUID) {
	return std.Load().Start(ctx, s)
}

// RecordsQuick reports whether quick actions are recorded (RecordInstant).
func (t *Tracker) RecordsQuick() bool { return t != nil && t.opts.RecordInstant }

// Instant records an action that already finished, when RecordInstant is on.
func Instant(ctx context.Context, s Spec) { std.Load().Instant(ctx, s) }

// Link records which run does the job's work.
func Link(id uuid.UUID, runKind string, runID *uuid.UUID) { std.Load().Link(id, runKind, runID) }

// Progress reports progress (0–100) and a plain-English message.
func Progress(id uuid.UUID, pct int, msg string) { std.Load().Progress(id, &pct, msg) }

// Message reports a step without changing the percentage.
func Message(id uuid.UUID, msg string) { std.Load().Progress(id, nil, msg) }

// Complete marks the job completed with result (nil, a Result, or any JSON).
func Complete(id uuid.UUID, result any) { std.Load().Complete(id, result) }

// Fail marks the job failed.
func Fail(id uuid.UUID, errMsg string) { std.Load().Fail(id, errMsg) }

// Paused acknowledges a pause: the worker saved checkpoint and returned.
func Paused(id uuid.UUID, checkpoint any) { std.Load().Paused(id, checkpoint) }

// Check tells a worker whether to continue, pause or stop. Call it between
// units of work. Errors read as Continue: tracking never stops real work.
func Check(ctx context.Context) Signal { return std.Load().Check(ctx) }

// BoardTaskDone completes the active jobs of a board task that reached done.
func BoardTaskDone(taskID uuid.UUID) { std.Load().BoardTaskDone(taskID) }

// ---- Tracker methods ----

// Start records s as a job. A nil tracker returns ctx with a fresh id that is
// never written, so callers need no nil checks.
func (t *Tracker) Start(ctx context.Context, s Spec) (context.Context, uuid.UUID) {
	if s.ID == uuid.Nil {
		s.ID = uuid.New()
	}
	if t == nil {
		return WithJob(ctx, s.ID), s.ID
	}
	if s.RetryOf == nil {
		s.RetryOf = retryOf(ctx)
	}
	// Work started inside a tracked request or launch links to its usage
	// event, so the job's cost shows in Usage.
	if s.UsageEventID == nil {
		if ev, ok := usage.EventFrom(ctx); ok && ev != uuid.Nil {
			s.UsageEventID = &ev
		}
	}
	// Likewise its owner and org, when the caller didn't name them: the
	// user the request acts for (set by the usage middleware).
	if a, ok := usage.ActorFrom(ctx); ok {
		if s.UserID == nil && a.UserID != nil && (a.OrgID == nil || s.OrgID == uuid.Nil || *a.OrgID == s.OrgID) {
			s.UserID = a.UserID
		}
		if s.OrgID == uuid.Nil && a.OrgID != nil {
			s.OrgID = *a.OrgID
		}
	}
	j := t.jobFrom(s)
	t.enqueue(op{name: "insert", fn: func(ctx context.Context) error {
		if err := t.store.Insert(ctx, j); err != nil {
			return err
		}
		msg := "Started"
		switch j.Status {
		case StatusPending:
			msg = "Queued"
		case StatusCompleted:
			msg = "Completed"
		case StatusFailed:
			msg = j.ErrorMessage
		}
		return t.store.AddEvent(ctx, j.ID, Event{Kind: EventStatus, Status: j.Status, Message: msg, ActorID: j.UserID})
	}})
	return WithJob(ctx, s.ID), s.ID
}

// Instant records s as an already-completed job when RecordInstant is on.
func (t *Tracker) Instant(ctx context.Context, s Spec) {
	if t == nil || !t.opts.RecordInstant {
		return
	}
	if s.Status == "" {
		s.Status = StatusCompleted
	}
	s.NoStop = true
	t.Start(ctx, s)
}

func (t *Tracker) jobFrom(s Spec) *Job {
	now := t.now()
	status := s.Status
	if !ValidStatus(status) {
		status = StatusRunning
	}
	j := &Job{
		ID: s.ID, OrgID: s.OrgID, UserID: s.UserID,
		Title: truncate(s.Title, 500), Source: truncate(s.Source, 120), Type: truncate(s.Type, 60),
		Status: status, CanPause: s.CanPause, CanStop: !s.NoStop,
		RunKind: s.RunKind, RunID: s.RunID, BoardTaskID: s.BoardTaskID, AgentID: s.AgentID,
		UsageEventID: s.UsageEventID, RetryOf: s.RetryOf, ErrorMessage: s.Error,
		Input: marshal(s.Input), Result: marshal(s.Result),
		CreatedAt: now, UpdatedAt: now,
	}
	if j.Title == "" {
		j.Title = "Untitled task"
	}
	if status != StatusPending {
		j.StartedAt = &now
	}
	if status == StatusCompleted || status == StatusFailed {
		j.CompletedAt = &now
		hundred := 100
		if status == StatusCompleted {
			j.Progress = &hundred
		}
	}
	return j
}

// Link records the run behind job id, and whether its driver can pause it.
func (t *Tracker) Link(id uuid.UUID, runKind string, runID *uuid.UUID) {
	if t == nil || id == uuid.Nil {
		return
	}
	t.enqueue(op{name: "link", fn: func(ctx context.Context) error {
		canPause := false
		if d, ok := LookupDriver(runKind); ok && d.CanPause != nil {
			if j, err := t.store.Get(ctx, id); err == nil {
				j.RunKind, j.RunID = runKind, runID
				canPause = d.CanPause(ctx, j)
			}
		}
		return t.store.Link(ctx, id, runKind, runID, canPause)
	}})
}

// Progress records progress on an active job.
func (t *Tracker) Progress(id uuid.UUID, pct *int, msg string) {
	if t == nil || id == uuid.Nil {
		return
	}
	if pct != nil {
		p := clampProgress(*pct)
		pct = &p
	}
	msg = truncate(msg, 500)
	t.enqueue(op{name: "progress", fn: func(ctx context.Context) error {
		return t.store.Progress(ctx, id, pct, msg)
	}})
}

// Complete marks an active job completed. A stopped job stays stopped.
func (t *Tracker) Complete(id uuid.UUID, result any) {
	if t == nil || id == uuid.Nil {
		return
	}
	hundred := 100
	c := Change{To: StatusCompleted, From: ActiveStatuses, Result: marshal(result), Progress: &hundred, Message: "Completed"}
	t.enqueue(op{name: "complete", fn: func(ctx context.Context) error {
		_, err := t.store.SetStatus(ctx, id, c)
		return err
	}})
}

// Fail marks an active job failed.
func (t *Tracker) Fail(id uuid.UUID, errMsg string) {
	if t == nil || id == uuid.Nil {
		return
	}
	if errMsg == "" {
		errMsg = "The task failed"
	}
	c := Change{To: StatusFailed, From: ActiveStatuses, Error: truncate(errMsg, 2000), Message: truncate(errMsg, 500)}
	t.enqueue(op{name: "fail", fn: func(ctx context.Context) error {
		_, err := t.store.SetStatus(ctx, id, c)
		return err
	}})
}

// Paused saves checkpoint and moves a running job to paused.
func (t *Tracker) Paused(id uuid.UUID, checkpoint any) {
	if t == nil || id == uuid.Nil {
		return
	}
	raw := marshal(checkpoint)
	t.enqueue(op{name: "paused", fn: func(ctx context.Context) error {
		if raw != nil {
			if err := t.store.SaveCheckpoint(ctx, id, raw); err != nil {
				return err
			}
		}
		_, err := t.store.SetStatus(ctx, id, Change{To: StatusPaused, From: []string{StatusRunning}, Message: "Paused"})
		return err
	}})
}

// BoardTaskDone completes the active jobs of board task taskID.
func (t *Tracker) BoardTaskDone(taskID uuid.UUID) {
	if t == nil || taskID == uuid.Nil {
		return
	}
	hundred := 100
	t.enqueue(op{name: "board_done", fn: func(ctx context.Context) error {
		js, err := t.store.ActiveByBoardTask(ctx, taskID)
		if err != nil {
			return err
		}
		for _, j := range js {
			if _, err := t.store.SetStatus(ctx, j.ID, Change{To: StatusCompleted, From: ActiveStatuses, Progress: &hundred, Message: "Completed"}); err != nil {
				return err
			}
		}
		return nil
	}})
}

// Check reads the job's control state. A cancelled ctx is a Stop.
func (t *Tracker) Check(ctx context.Context) Signal {
	if ctx != nil && ctx.Err() != nil {
		return Stop
	}
	id := From(ctx)
	if t == nil || id == uuid.Nil {
		return Continue
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), t.opts.ControlTimeout)
	defer cancel()
	sig, status, err := t.store.PollControl(cctx, id)
	if err != nil {
		t.logger.Debug("jobs: control check failed; carrying on", zap.String("job_id", id.String()), zap.Error(err))
		return Continue
	}
	switch status {
	case StatusStopped:
		return Stop
	case StatusPaused:
		return Pause
	}
	if sig == Pause || sig == Stop {
		return sig
	}
	return Continue
}

// enqueue never blocks: a full queue drops the write with a warning.
func (t *Tracker) enqueue(o op) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.closed {
		return
	}
	select {
	case t.queue <- o:
	default:
		t.logger.Warn("jobs: queue full; dropping a task update", zap.String("op", o.name))
	}
}

func (t *Tracker) run() {
	defer close(t.done)
	for o := range t.queue {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := o.fn(ctx); err != nil {
			t.logger.Warn("jobs: task update failed", zap.String("op", o.name), zap.Error(err))
		}
		cancel()
	}
}

// Flush waits until every write queued so far is done (tests, shutdown).
func (t *Tracker) Flush() {
	if t == nil {
		return
	}
	ch := make(chan struct{})
	t.enqueue(op{name: "flush", fn: func(context.Context) error { close(ch); return nil }})
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
	}
}

// Close flushes and stops the tracker.
func (t *Tracker) Close() {
	if t == nil {
		return
	}
	t.closeOnce.Do(func() {
		t.mu.Lock()
		t.closed = true
		close(t.queue)
		t.mu.Unlock()
		<-t.done
	})
}

func marshal(v any) json.RawMessage {
	switch x := v.(type) {
	case nil:
		return nil
	case json.RawMessage:
		if len(x) == 0 {
			return nil
		}
		return x
	case []byte:
		if len(x) == 0 || !json.Valid(x) {
			return nil
		}
		return x
	}
	b, err := json.Marshal(v)
	if err != nil || string(b) == "null" {
		return nil
	}
	return b
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
