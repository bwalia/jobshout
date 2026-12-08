// Package usage records what users do (usage events) and what each AI model
// call cost, for the Usage dashboard.
//
// Track is the one helper every feature calls. It never blocks and never
// fails the action it describes: events go to a bounded queue drained by a
// background writer, and a full queue or a database error drops the event
// with a warning.
//
// Each AI call is recorded by internal/llmbench (the single wrapper around
// every model client) and priced with this package's Book when it is written.
// A call is tied to an event by the event ID on its context (Begin), or else
// to the newest event for the same board task.
package usage

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// Statuses.
const (
	StatusSuccess   = "success"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
	StatusRunning   = "running"
)

// Sources: where the action was started.
const (
	SourceWeb       = "web"
	SourceChat      = "chat"
	SourceAPI       = "api"
	SourceScheduler = "scheduler"
	SourceSystem    = "system"
	SourceBackfill  = "backfill"
)

// Event is one thing a user did.
type Event struct {
	ID     uuid.UUID
	OrgID  *uuid.UUID
	UserID *uuid.UUID
	// Feature is the product area ("Video Producer", "Tasks"); Action what
	// happened, snake_case ("video_generated", "task_paused").
	Feature string
	Action  string
	// AgentName is the agent that did the work, when one did; AgentID its id.
	AgentName    string
	AgentID      *uuid.UUID
	ResourceType string // task, video, agent, article, image, workflow, ...
	ResourceID   string
	ResourceName string
	TaskID       *uuid.UUID
	// Quantity of Unit used: 1 video, 45 seconds, 3 images.
	Quantity    *float64
	Unit        string
	CreditsUsed *float64
	Status      string
	Error       string
	DurationMs  *int
	Source      string
	Metadata    map[string]any
	BackfillKey string
	CreatedAt   time.Time
}

// Finish closes an event started with Begin: the one with ID, or (ID unset)
// every still-running event of TaskID.
type Finish struct {
	ID         uuid.UUID
	TaskID     *uuid.UUID
	Status     string
	Error      string
	DurationMs *int
	Quantity   *float64
	Unit       string
	Metadata   map[string]any
}

// Store persists events.
type Store interface {
	InsertEvents(ctx context.Context, evs []Event) error
	FinishEvent(ctx context.Context, f Finish) error
}

// Tracker queues events for a Store.
type Tracker struct {
	store     Store
	logger    *zap.Logger
	queue     chan op
	batchSize int
	interval  time.Duration
	now       func() time.Time

	done      chan struct{}
	closeOnce sync.Once
	mu        sync.RWMutex
	closed    bool
}

type op struct {
	ev  *Event
	fin *Finish
}

// NewTracker starts a Tracker. Call Close on shutdown to flush.
func NewTracker(store Store, logger *zap.Logger) *Tracker {
	if logger == nil {
		logger = zap.NewNop()
	}
	t := &Tracker{
		store:     store,
		logger:    logger,
		queue:     make(chan op, 4096),
		batchSize: 100,
		interval:  time.Second,
		now:       time.Now,
		done:      make(chan struct{}),
	}
	go t.run()
	return t
}

var std atomic.Pointer[Tracker]

// SetDefault makes t the tracker the package-level functions use.
func SetDefault(t *Tracker) { std.Store(t) }

// Track records ev with the default tracker. It returns ev's ID (assigned
// here when empty) so later events can refer to it. Safe to call when no
// tracker is set: it then does nothing.
func Track(ctx context.Context, ev Event) uuid.UUID { return std.Load().Track(ctx, ev) }

// Begin records ev as running and returns a context carrying its ID, so the
// AI calls made under it are linked to it. Close it with End.
func Begin(ctx context.Context, ev Event) (context.Context, uuid.UUID) {
	return std.Load().Begin(ctx, ev)
}

// End closes an event started with Begin.
func End(f Finish) { std.Load().End(f) }

// EndTask closes every still-running event of a board task: the task
// finished (status success), failed or was stopped (cancelled).
func EndTask(taskID uuid.UUID, status, errMsg string) {
	std.Load().End(Finish{TaskID: &taskID, Status: status, Error: errMsg})
}

// Track records ev. See the package-level Track.
func (t *Tracker) Track(ctx context.Context, ev Event) uuid.UUID {
	if ev.ID == uuid.Nil {
		ev.ID = uuid.New()
	}
	if t == nil {
		return ev.ID
	}
	t.fill(ctx, &ev)
	t.enqueue(op{ev: &ev})
	return ev.ID
}

// Begin records ev as running. See the package-level Begin.
func (t *Tracker) Begin(ctx context.Context, ev Event) (context.Context, uuid.UUID) {
	if ev.Status == "" {
		ev.Status = StatusRunning
	}
	id := t.Track(ctx, ev)
	return WithEvent(ctx, id), id
}

// End closes an event. See the package-level End.
func (t *Tracker) End(f Finish) {
	if t == nil || (f.ID == uuid.Nil && f.TaskID == nil) {
		return
	}
	if f.Status == "" {
		f.Status = StatusSuccess
	}
	f.Error = clip(f.Error, 1024)
	t.enqueue(op{fin: &f})
}

// fill completes an event from its context and defaults.
func (t *Tracker) fill(ctx context.Context, ev *Event) {
	if a, ok := ActorFrom(ctx); ok {
		if ev.OrgID == nil {
			ev.OrgID = a.OrgID
		}
		if ev.UserID == nil {
			ev.UserID = a.UserID
		}
		if ev.Source == "" {
			ev.Source = a.Source
		}
	}
	if ev.Status == "" {
		ev.Status = StatusSuccess
	}
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = t.now().UTC()
	}
	ev.Feature = clip(ev.Feature, 60)
	ev.Action = clip(ev.Action, 80)
	ev.AgentName = clip(ev.AgentName, 200)
	ev.ResourceType = clip(ev.ResourceType, 40)
	ev.ResourceID = clip(ev.ResourceID, 100)
	ev.ResourceName = clip(strings.TrimSpace(ev.ResourceName), 300)
	ev.Error = clip(ev.Error, 1024)
	ev.Source = clip(ev.Source, 20)
}

func (t *Tracker) enqueue(o op) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.closed {
		return
	}
	select {
	case t.queue <- o:
	default:
		t.logger.Warn("usage: queue full, dropping event")
	}
}

// run writes queued ops in order: pending inserts are flushed before a
// Finish so it always finds its row.
func (t *Tracker) run() {
	defer close(t.done)
	ticker := time.NewTicker(t.interval)
	defer ticker.Stop()
	batch := make([]Event, 0, t.batchSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := t.store.InsertEvents(ctx, batch); err != nil {
			t.logger.Warn("usage: dropping events after write failure", zap.Int("events", len(batch)), zap.Error(err))
		}
		cancel()
		batch = batch[:0]
	}
	for {
		select {
		case o, ok := <-t.queue:
			if !ok {
				flush()
				return
			}
			if o.ev != nil {
				batch = append(batch, *o.ev)
				if len(batch) >= t.batchSize {
					flush()
				}
				continue
			}
			flush()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			if err := t.store.FinishEvent(ctx, *o.fin); err != nil {
				t.logger.Warn("usage: finishing event failed", zap.Stringer("event", o.fin.ID), zap.Error(err))
			}
			cancel()
		case <-ticker.C:
			flush()
		}
	}
}

// Close stops accepting events and waits (up to ctx) for queued ones.
func (t *Tracker) Close(ctx context.Context) error {
	if t == nil {
		return nil
	}
	t.closeOnce.Do(func() {
		t.mu.Lock()
		t.closed = true
		close(t.queue)
		t.mu.Unlock()
	})
	select {
	case <-t.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ── context ────────────────────────────────────────────────────────────────

// Actor is who is acting on a context.
type Actor struct {
	OrgID  *uuid.UUID
	UserID *uuid.UUID
	Source string
}

type actorKey struct{}
type eventKey struct{}

// WithActor returns ctx acting for org and user (either may be "").
func WithActor(ctx context.Context, orgID, userID, source string) context.Context {
	return context.WithValue(ctx, actorKey{}, Actor{OrgID: ParseID(orgID), UserID: ParseID(userID), Source: source})
}

// ActorFrom returns the actor on ctx.
func ActorFrom(ctx context.Context) (Actor, bool) {
	if ctx == nil {
		return Actor{}, false
	}
	a, ok := ctx.Value(actorKey{}).(Actor)
	return a, ok
}

// WithEvent returns ctx whose AI calls belong to event id.
func WithEvent(ctx context.Context, id uuid.UUID) context.Context {
	return context.WithValue(ctx, eventKey{}, id)
}

// EventFrom returns the event on ctx.
func EventFrom(ctx context.Context) (uuid.UUID, bool) {
	if ctx == nil {
		return uuid.Nil, false
	}
	id, ok := ctx.Value(eventKey{}).(uuid.UUID)
	return id, ok && id != uuid.Nil
}

// ParseID parses a UUID string; nil when empty or invalid.
func ParseID(s string) *uuid.UUID {
	id, err := uuid.Parse(strings.TrimSpace(s))
	if err != nil || id == uuid.Nil {
		return nil
	}
	return &id
}

// Ptr helpers for optional fields.
func Float(v float64) *float64 { return &v }
func Int(v int) *int           { return &v }

// Since is the milliseconds elapsed since start, for DurationMs.
func Since(start time.Time) *int { return Int(int(time.Since(start).Milliseconds())) }

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}
