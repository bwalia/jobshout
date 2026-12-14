// Package jobstest is an in-memory jobs.Store for tests, with the same guards
// as the Postgres one.
package jobstest

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	. "github.com/jobshout/server/internal/jobs" //nolint:revive // test helper mirrors the package
)

// MemStore is an in-memory jobs.Store.
type MemStore struct {
	mu      sync.Mutex
	jobs    map[uuid.UUID]*Job
	deleted map[uuid.UUID]bool
	events  map[uuid.UUID][]Event
	beats   map[uuid.UUID]time.Time
}

// NewMemStore returns an empty MemStore.
func NewMemStore() *MemStore {
	return &MemStore{jobs: map[uuid.UUID]*Job{}, deleted: map[uuid.UUID]bool{}, events: map[uuid.UUID][]Event{}, beats: map[uuid.UUID]time.Time{}}
}

func (m *MemStore) Insert(_ context.Context, j *Job) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.jobs[j.ID]; ok {
		return nil
	}
	c := *j
	m.jobs[j.ID] = &c
	return nil
}

func (m *MemStore) Get(_ context.Context, id uuid.UUID) (*Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok || m.deleted[id] {
		return nil, ErrNotFound
	}
	c := *j
	return &c, nil
}

func (m *MemStore) match(j *Job, f Filter, withStatus bool) bool {
	if m.deleted[j.ID] || j.OrgID != f.OrgID {
		return false
	}
	if f.UserID != nil && (j.UserID == nil || *j.UserID != *f.UserID) {
		return false
	}
	if withStatus && len(f.Statuses) > 0 {
		ok := false
		for _, s := range f.Statuses {
			ok = ok || s == j.Status
		}
		if !ok {
			return false
		}
	}
	if f.Source != "" && j.Source != f.Source {
		return false
	}
	if f.AgentID != nil && (j.AgentID == nil || *j.AgentID != *f.AgentID) {
		return false
	}
	if f.BoardTaskID != nil && (j.BoardTaskID == nil || *j.BoardTaskID != *f.BoardTaskID) {
		return false
	}
	if f.Search != "" && !strings.Contains(strings.ToLower(j.Title), strings.ToLower(f.Search)) {
		return false
	}
	return true
}

func (m *MemStore) List(_ context.Context, f Filter) (*Page, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := &Page{Data: []Job{}, Page: 1, Limit: 50}
	for _, j := range m.jobs {
		if m.match(j, f, true) {
			p.Data = append(p.Data, *j)
		}
	}
	sort.Slice(p.Data, func(a, b int) bool { return p.Data[a].CreatedAt.After(p.Data[b].CreatedAt) })
	p.Total = len(p.Data)
	return p, nil
}

func (m *MemStore) Counts(_ context.Context, f Filter) (map[string]int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]int{}
	for _, j := range m.jobs {
		if m.match(j, f, false) {
			out[j.Status]++
			out["all"]++
		}
	}
	return out, nil
}

func (m *MemStore) Sources(context.Context, Scope) ([]string, error) { return []string{}, nil }

func (m *MemStore) FinishedPerDay(_ context.Context, s Scope, from time.Time, loc *time.Location) (map[string]DayCount, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]DayCount{}
	for _, j := range m.jobs {
		if !m.match(j, Filter{Scope: s}, false) || j.CompletedAt == nil || j.CompletedAt.Before(from) {
			continue
		}
		day := j.CompletedAt.In(loc).Format("2006-01-02")
		d := out[day]
		d.Day = day
		switch j.Status {
		case StatusCompleted:
			d.Completed++
		case StatusFailed:
			d.Failed++
		default:
			continue
		}
		out[day] = d
	}
	return out, nil
}

func (m *MemStore) UsageByAgent(_ context.Context, s Scope) ([]AgentUse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	by := map[uuid.UUID]*AgentUse{}
	for _, j := range m.jobs {
		// Deleted jobs count: they were still runs.
		if j.AgentID == nil || j.OrgID != s.OrgID || (s.UserID != nil && (j.UserID == nil || *j.UserID != *s.UserID)) {
			continue
		}
		u := by[*j.AgentID]
		if u == nil {
			u = &AgentUse{AgentID: *j.AgentID}
			by[*j.AgentID] = u
		}
		u.Runs++
		if j.Status == StatusFailed {
			u.Failed++
		}
		if j.CreatedAt.After(u.LastAt) {
			u.LastAt, u.LastStatus = j.CreatedAt, j.Status
		}
	}
	out := make([]AgentUse, 0, len(by))
	for _, u := range by {
		out = append(out, *u)
	}
	return out, nil
}

func (m *MemStore) Events(_ context.Context, id uuid.UUID, _ int) ([]Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Event{}, m.events[id]...), nil
}

func (m *MemStore) with(id uuid.UUID, fn func(j *Job) bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok || m.deleted[id] {
		return false
	}
	if fn(j) {
		j.UpdatedAt = time.Now()
		return true
	}
	return false
}

func (m *MemStore) Link(_ context.Context, id uuid.UUID, kind string, runID *uuid.UUID, canPause bool) error {
	m.with(id, func(j *Job) bool {
		j.RunKind = kind
		if runID != nil {
			j.RunID = runID
		}
		j.CanPause = j.CanPause || canPause
		return true
	})
	return nil
}

func (m *MemStore) Progress(_ context.Context, id uuid.UUID, pct *int, msg string) error {
	m.with(id, func(j *Job) bool {
		if j.Status != StatusPending && j.Status != StatusRunning {
			return false
		}
		if pct != nil {
			v := *pct
			j.Progress = &v
		}
		if msg != "" {
			j.ProgressMessage = msg
		}
		j.Status = StatusRunning
		return true
	})
	return nil
}

func (m *MemStore) SetStatus(_ context.Context, id uuid.UUID, c Change) (bool, error) {
	ok := m.with(id, func(j *Job) bool {
		allowed := false
		for _, f := range c.From {
			allowed = allowed || f == j.Status
		}
		if !allowed {
			return false
		}
		j.Status, j.ControlRequested = c.To, nil
		if c.Progress != nil {
			v := *c.Progress
			j.Progress = &v
		}
		if c.To == StatusFailed {
			j.ErrorMessage = c.Error
		}
		if len(c.Result) > 0 {
			j.Result = c.Result
		}
		now := time.Now()
		switch c.To {
		case StatusStopped:
			j.StoppedAt, j.StoppedBy, j.CompletedAt = &now, c.By, &now
		case StatusCompleted, StatusFailed:
			j.CompletedAt = &now
		case StatusPaused:
			j.PausedAt = &now
		}
		return true
	})
	if ok {
		m.mu.Lock()
		m.events[id] = append(m.events[id], Event{Kind: EventStatus, Status: c.To, Message: c.Message, ActorID: c.By})
		m.mu.Unlock()
	}
	return ok, nil
}

func (m *MemStore) RequestControl(_ context.Context, id uuid.UUID, sig Signal, _ *uuid.UUID) (bool, error) {
	return m.with(id, func(j *Job) bool {
		if j.Status != StatusRunning {
			return false
		}
		if sig == Continue {
			j.ControlRequested = nil
		} else {
			s := string(sig)
			j.ControlRequested = &s
		}
		return true
	}), nil
}

func (m *MemStore) PollControl(_ context.Context, id uuid.UUID) (Signal, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok {
		return Continue, StatusRunning, nil
	}
	if m.deleted[id] {
		return Stop, StatusStopped, nil
	}
	if j.ControlRequested == nil {
		return Continue, j.Status, nil
	}
	return Signal(*j.ControlRequested), j.Status, nil
}

func (m *MemStore) SaveCheckpoint(_ context.Context, id uuid.UUID, cp json.RawMessage) error {
	m.with(id, func(j *Job) bool { j.Checkpoint = cp; return true })
	return nil
}

func (m *MemStore) ClaimResume(_ context.Context, id uuid.UUID, _ *uuid.UUID) (json.RawMessage, bool, error) {
	var cp json.RawMessage
	ok := m.with(id, func(j *Job) bool {
		if j.Status != StatusPaused {
			return false
		}
		j.Status, j.PausedAt, j.ControlRequested = StatusRunning, nil, nil
		cp = j.Checkpoint
		return true
	})
	return cp, ok, nil
}

func (m *MemStore) SoftDelete(_ context.Context, id uuid.UUID, _ *uuid.UUID) error {
	m.mu.Lock()
	m.deleted[id] = true
	m.mu.Unlock()
	return nil
}

func (m *MemStore) AddEvent(_ context.Context, id uuid.UUID, ev Event) error {
	m.mu.Lock()
	m.events[id] = append(m.events[id], ev)
	m.mu.Unlock()
	return nil
}

func (m *MemStore) filter(keep func(j *Job) bool) []Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Job{}
	for _, j := range m.jobs {
		if !m.deleted[j.ID] && keep(j) {
			out = append(out, *j)
		}
	}
	return out
}

func (m *MemStore) ActiveLinked(context.Context, int) ([]Job, error) {
	return m.filter(func(j *Job) bool { return IsActive(j.Status) && j.RunKind != "" }), nil
}

func (m *MemStore) ActiveByBoardTask(_ context.Context, id uuid.UUID) ([]Job, error) {
	return m.filter(func(j *Job) bool { return IsActive(j.Status) && j.BoardTaskID != nil && *j.BoardTaskID == id }), nil
}

func (m *MemStore) Finished(_ context.Context, s Scope, since time.Time, _ int) ([]Job, error) {
	return m.filter(func(j *Job) bool {
		return j.OrgID == s.OrgID && (j.Status == StatusCompleted || j.Status == StatusFailed) &&
			j.CompletedAt != nil && j.CompletedAt.After(since)
	}), nil
}

func (m *MemStore) Stale(_ context.Context, before time.Time, _ int) ([]Job, error) {
	m.mu.Lock()
	beats := make(map[uuid.UUID]bool, len(m.beats))
	for id := range m.beats {
		beats[id] = true
	}
	m.mu.Unlock()
	return m.filter(func(j *Job) bool {
		return (j.Status == StatusRunning || j.Status == StatusPending) && j.UpdatedAt.Before(before) && !beats[j.ID]
	}), nil
}

func (m *MemStore) Beat(_ context.Context, id uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if j, ok := m.jobs[id]; ok && !m.deleted[id] && (j.Status == StatusRunning || j.Status == StatusPending) {
		m.beats[id] = time.Now()
	}
	return nil
}

func (m *MemStore) BeatRun(_ context.Context, kind string, runID uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, j := range m.jobs {
		if j.RunKind == kind && j.RunID != nil && *j.RunID == runID && !m.deleted[id] &&
			(j.Status == StatusRunning || j.Status == StatusPending) {
			m.beats[id] = time.Now()
		}
	}
	return nil
}

func (m *MemStore) Orphaned(_ context.Context, before time.Time, _ int) ([]Job, error) {
	m.mu.Lock()
	beats := make(map[uuid.UUID]time.Time, len(m.beats))
	for id, t := range m.beats {
		beats[id] = t
	}
	m.mu.Unlock()
	return m.filter(func(j *Job) bool {
		b, ok := beats[j.ID]
		return ok && (j.Status == StatusRunning || j.Status == StatusPending) && b.Before(before)
	}), nil
}

// SetBeat backdates a job's heartbeat (orphan sweep tests).
func (m *MemStore) SetBeat(id uuid.UUID, t time.Time) {
	m.mu.Lock()
	m.beats[id] = t
	m.mu.Unlock()
}

// HasBeat reports whether the job has a heartbeat.
func (m *MemStore) HasBeat(id uuid.UUID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.beats[id]
	return ok
}

// SetUpdated backdates a job (stale sweep tests).
func (m *MemStore) SetUpdated(id uuid.UUID, t time.Time) {
	m.mu.Lock()
	m.jobs[id].UpdatedAt = t
	m.mu.Unlock()
}
