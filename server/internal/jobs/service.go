package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/usage"
)

// ErrForbidden is a caller who may see a job but not control it (viewers).
var ErrForbidden = errors.New("you can't control this task")

// Caller is who is asking.
type Caller struct {
	OrgID  uuid.UUID
	UserID *uuid.UUID
	Role   string
}

// Admin reports whether the caller is an org admin (sees and controls every
// job in the org).
func (c Caller) Admin() bool { return c.Role == "admin" || c.Role == "owner" }

func (c Caller) readOnly() bool { return c.Role == "viewer" || c.Role == "finance" }

func (c Caller) owns(j *Job) bool {
	return c.UserID != nil && j.UserID != nil && *c.UserID == *j.UserID
}

// Visible reports whether c may see j: their own, or any in the org for an
// admin.
func (c Caller) Visible(j *Job) bool {
	return j != nil && j.OrgID == c.OrgID && (c.Admin() || c.owns(j))
}

// MayControl reports whether c may press j's buttons.
func (c Caller) MayControl(j *Job) bool {
	return c.Visible(j) && !c.readOnly() && (c.Admin() || c.owns(j))
}

// Outcome is the result of one action: the job before and after.
type Outcome struct {
	Job    *Job   `json:"job,omitempty"`
	From   string `json:"from,omitempty"`
	To     string `json:"to,omitempty"`
	NewJob *Job   `json:"new_job,omitempty"`
}

// Service reads jobs for callers and carries out their actions.
type Service struct {
	store   Store
	tracker *Tracker
	logger  *zap.Logger
}

// NewService returns a Service. tracker may be nil (tests); retry then reads
// the new job without waiting for queued writes.
func NewService(store Store, tracker *Tracker, logger *zap.Logger) *Service {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &Service{store: store, tracker: tracker, logger: logger}
}

// ActionsFor lists what may be done to j now.
func ActionsFor(j *Job, may bool) []string {
	if !may {
		return []string{}
	}
	d, _ := LookupDriver(j.RunKind)
	out := []string{}
	switch j.Status {
	case StatusRunning:
		if j.CanPause && j.ControlRequested == nil {
			out = append(out, ActionPause)
		}
		if j.CanStop {
			out = append(out, ActionStop)
		}
	case StatusPending:
		if j.CanStop {
			out = append(out, ActionStop)
		}
	case StatusPaused:
		if d.Resume != nil {
			out = append(out, ActionResume)
		}
		out = append(out, ActionStop)
	case StatusFailed, StatusStopped:
		if d.Retry != nil {
			out = append(out, ActionRetry)
		}
	}
	return append(out, ActionDelete)
}

func (s *Service) decorate(c Caller, j *Job) *Job {
	j.Actions = ActionsFor(j, c.MayControl(j))
	j.HasCheckpoint = len(j.Checkpoint) > 0
	return j
}

// Get returns a job the caller may see.
func (s *Service) Get(ctx context.Context, c Caller, id uuid.UUID) (*Job, error) {
	j, err := s.store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if !c.Visible(j) {
		return nil, ErrNotFound
	}
	return s.decorate(c, j), nil
}

// List returns the caller's jobs; an admin asking for everyone gets the
// org's.
func (s *Service) List(ctx context.Context, c Caller, f Filter, everyone bool) (*Page, error) {
	f.Scope = s.scope(c, everyone)
	p, err := s.store.List(ctx, f)
	if err != nil {
		return nil, err
	}
	if p.Counts, err = s.store.Counts(ctx, f); err != nil {
		return nil, err
	}
	if p.Sources, err = s.store.Sources(ctx, f.Scope); err != nil {
		return nil, err
	}
	for i := range p.Data {
		s.decorate(c, &p.Data[i])
	}
	return p, nil
}

func (s *Service) scope(c Caller, everyone bool) Scope {
	sc := Scope{OrgID: c.OrgID}
	if !(everyone && c.Admin()) {
		sc.UserID = c.UserID
		if sc.UserID == nil {
			nobody := uuid.Nil
			sc.UserID = &nobody
		}
	}
	return sc
}

// LatestForBoardTask is the newest job launched for a board card in org, or
// ErrNotFound. Callers check who may act on the card themselves.
func (s *Service) LatestForBoardTask(ctx context.Context, orgID, taskID uuid.UUID) (*Job, error) {
	p, err := s.store.List(ctx, Filter{Scope: Scope{OrgID: orgID}, BoardTaskID: &taskID, Limit: 1, Page: 1})
	if err != nil {
		return nil, err
	}
	if len(p.Data) == 0 {
		return nil, ErrNotFound
	}
	return &p.Data[0], nil
}

// MaxThroughputDays bounds the Runs chart's window.
const MaxThroughputDays = 90

// Throughput is jobs finished per day over the last days days (today
// included) in loc, oldest first, with a zero for every quiet day so a chart
// draws the gaps instead of joining the busy days into a flat line. Scope is
// the same as List: the caller's own jobs, or the org's for an admin asking
// for everyone.
func (s *Service) Throughput(ctx context.Context, c Caller, everyone bool, days int, loc *time.Location, now time.Time) ([]DayCount, error) {
	if days < 1 {
		days = 7
	}
	if days > MaxThroughputDays {
		days = MaxThroughputDays
	}
	if loc == nil {
		loc = time.UTC
	}
	today := now.In(loc)
	first := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -(days - 1))
	got, err := s.store.FinishedPerDay(ctx, s.scope(c, everyone), first, loc)
	if err != nil {
		return nil, err
	}
	out := make([]DayCount, 0, days)
	for i := 0; i < days; i++ {
		day := first.AddDate(0, 0, i).Format("2006-01-02")
		d := got[day]
		d.Day = day
		out = append(out, d)
	}
	return out, nil
}

// AgentUse is one agent's use in a scope: the Agents page's "Used 2h ago"
// and "New" badge, from the same jobs as the Jobs and Runs pages.
type AgentUse struct {
	AgentID    uuid.UUID `json:"agent_id"`
	LastAt     time.Time `json:"last_at"`
	LastStatus string    `json:"last_status"`
	Runs       int       `json:"runs"`
	Failed     int       `json:"failed"`
}

// UsageByAgent is AgentUse for each agent the caller (or, for an admin
// asking for everyone, the org) has run.
func (s *Service) UsageByAgent(ctx context.Context, c Caller, everyone bool) ([]AgentUse, error) {
	return s.store.UsageByAgent(ctx, s.scope(c, everyone))
}

// Summary is what the nav badge and the finish toasts need.
type Summary struct {
	Running  int            `json:"running"`
	Counts   map[string]int `json:"counts"`
	Finished []Job          `json:"finished"`
}

// Summary counts the caller's own jobs and lists those finished since since.
func (s *Service) Summary(ctx context.Context, c Caller, since *time.Time) (*Summary, error) {
	sc := s.scope(c, false)
	counts, err := s.store.Counts(ctx, Filter{Scope: sc})
	if err != nil {
		return nil, err
	}
	out := &Summary{Running: counts[StatusRunning] + counts[StatusPending], Counts: counts, Finished: []Job{}}
	if since != nil {
		js, err := s.store.Finished(ctx, sc, *since, 20)
		if err != nil {
			return nil, err
		}
		for i := range js {
			s.decorate(c, &js[i])
		}
		out.Finished = js
	}
	return out, nil
}

// Events returns a job's history, if the caller may see the job.
func (s *Service) Events(ctx context.Context, c Caller, id uuid.UUID) ([]Event, error) {
	if _, err := s.Get(ctx, c, id); err != nil {
		return nil, err
	}
	return s.store.Events(ctx, id, 200)
}

// Do carries out action on job id for c.
func (s *Service) Do(ctx context.Context, c Caller, id uuid.UUID, action string) (*Outcome, error) {
	j, err := s.store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if !c.Visible(j) {
		return nil, ErrNotFound
	}
	if !c.MayControl(j) {
		return nil, ErrForbidden
	}
	out := &Outcome{From: j.Status}
	switch action {
	case ActionPause:
		err = s.pause(ctx, c, j)
	case ActionResume:
		err = s.resume(ctx, c, j)
	case ActionStop:
		err = s.stop(ctx, c, j)
	case ActionRetry:
		out.NewJob, err = s.retry(ctx, c, j)
	case ActionDelete:
		err = s.delete(ctx, c, j)
	default:
		return nil, invalid(fmt.Sprintf("Unknown action %q", action))
	}
	if err != nil {
		return nil, err
	}
	if action == ActionDelete {
		out.To = "deleted"
		return out, nil
	}
	if after, gerr := s.store.Get(ctx, id); gerr == nil {
		out.Job = s.decorate(c, after)
		out.To = after.Status
	}
	return out, nil
}

// BulkResult is one id's outcome in a bulk action.
type BulkResult struct {
	ID      uuid.UUID `json:"id"`
	OK      bool      `json:"ok"`
	Error   string    `json:"error,omitempty"`
	Outcome *Outcome  `json:"-"`
}

// Bulk applies action to every id, carrying on past failures.
func (s *Service) Bulk(ctx context.Context, c Caller, action string, ids []uuid.UUID) []BulkResult {
	out := make([]BulkResult, 0, len(ids))
	for _, id := range ids {
		o, err := s.Do(ctx, c, id, action)
		r := BulkResult{ID: id, OK: err == nil, Outcome: o}
		if err != nil {
			r.Error = err.Error()
		}
		out = append(out, r)
	}
	return out
}

// ClearFinished deletes the caller's completed jobs and returns how many.
func (s *Service) ClearFinished(ctx context.Context, c Caller) ([]uuid.UUID, error) {
	p, err := s.store.List(ctx, Filter{Scope: s.scope(c, false), Statuses: []string{StatusCompleted}, Limit: 500, Page: 1})
	if err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	for i := range p.Data {
		if err := s.store.SoftDelete(ctx, p.Data[i].ID, c.UserID); err == nil {
			ids = append(ids, p.Data[i].ID)
		}
	}
	return ids, nil
}

func (s *Service) pause(ctx context.Context, c Caller, j *Job) error {
	if j.Status != StatusRunning {
		return invalid(fmt.Sprintf("Only a running task can be paused; this one is %s.", j.Status))
	}
	if !j.CanPause {
		return invalid("This kind of task can't be paused, only stopped.")
	}
	if j.ControlRequested != nil {
		return invalid("This task is already pausing.")
	}
	ok, err := s.store.RequestControl(ctx, j.ID, Pause, c.UserID)
	if err != nil {
		return err
	}
	if !ok {
		return invalid("The task is no longer running.")
	}
	if d, found := LookupDriver(j.RunKind); found && d.Pause != nil {
		if err := d.Pause(ctx, j, c.UserID); err != nil {
			_, _ = s.store.RequestControl(context.WithoutCancel(ctx), j.ID, Continue, nil)
			return err
		}
	}
	s.event(ctx, j.ID, Event{Kind: EventControl, Message: "Pause requested", ActorID: c.UserID})
	return nil
}

func (s *Service) resume(ctx context.Context, c Caller, j *Job) error {
	if j.Status != StatusPaused {
		return invalid(fmt.Sprintf("Only a paused task can be resumed; this one is %s.", j.Status))
	}
	d, _ := LookupDriver(j.RunKind)
	if d.Resume == nil {
		return invalid("This task can't be resumed. Stop it and retry instead.")
	}
	cp, ok, err := s.store.ClaimResume(ctx, j.ID, c.UserID)
	if err != nil {
		return err
	}
	if !ok {
		return invalid("This task is already resuming.")
	}
	j.Checkpoint, j.Status = cp, StatusRunning
	if err := d.Resume(ctx, j, c.UserID); err != nil {
		msg := "Couldn't resume: " + err.Error()
		_, _ = s.store.SetStatus(context.WithoutCancel(ctx), j.ID, Change{To: StatusFailed, From: []string{StatusRunning}, Error: msg, Message: msg})
		return err
	}
	return nil
}

func (s *Service) stop(ctx context.Context, c Caller, j *Job) error {
	if !IsActive(j.Status) {
		return invalid(fmt.Sprintf("This task has already %s.", finishedWord(j.Status)))
	}
	if !j.CanStop {
		return invalid("This task can't be stopped.")
	}
	ok, err := s.store.SetStatus(ctx, j.ID, Change{To: StatusStopped, From: ActiveStatuses, By: c.UserID, Message: "Stopped"})
	if err != nil {
		return err
	}
	if !ok {
		return invalid("This task has already finished.")
	}
	if j.UsageEventID != nil {
		usage.End(usage.Finish{ID: *j.UsageEventID, Status: usage.StatusCancelled, Error: "stopped by a user"})
	}
	if d, found := LookupDriver(j.RunKind); found && d.Stop != nil {
		// The job is stopped whatever happens here; a result that arrives
		// later is ignored (SetStatus won't move a stopped job).
		if err := d.Stop(context.WithoutCancel(ctx), j, c.UserID); err != nil {
			s.logger.Warn("jobs: stopping the work failed; the task is marked stopped",
				zap.String("job_id", j.ID.String()), zap.String("kind", j.RunKind), zap.Error(err))
			s.event(ctx, j.ID, Event{Kind: EventControl, Message: "The worker could not be reached; its result will be ignored"})
		}
	}
	return nil
}

func (s *Service) retry(ctx context.Context, c Caller, j *Job) (*Job, error) {
	if j.Status != StatusFailed && j.Status != StatusStopped {
		return nil, invalid("Only a failed or stopped task can be retried.")
	}
	d, _ := LookupDriver(j.RunKind)
	if d.Retry == nil {
		return nil, invalid("This task can't be retried from here.")
	}
	by := uuid.Nil
	if c.UserID != nil {
		by = *c.UserID
	} else if j.UserID != nil {
		by = *j.UserID
	}
	newID, err := d.Retry(WithRetryOf(ctx, j.ID), j, by)
	if err != nil {
		return nil, err
	}
	s.event(ctx, j.ID, Event{Kind: EventControl, Message: "Retried as a new task", ActorID: c.UserID})
	s.tracker.Flush()
	nj, err := s.store.Get(ctx, newID)
	if err != nil {
		// The retry started; its job row is still on its way.
		return nil, nil
	}
	return s.decorate(c, nj), nil
}

func (s *Service) delete(ctx context.Context, c Caller, j *Job) error {
	if IsActive(j.Status) && j.CanStop {
		if err := s.stop(ctx, c, j); err != nil && !IsInvalid(err) {
			return err
		}
	}
	return s.store.SoftDelete(ctx, j.ID, c.UserID)
}

func (s *Service) event(ctx context.Context, id uuid.UUID, ev Event) {
	if err := s.store.AddEvent(context.WithoutCancel(ctx), id, ev); err != nil {
		s.logger.Debug("jobs: event write failed", zap.Error(err))
	}
}

func finishedWord(status string) string {
	switch status {
	case StatusCompleted:
		return "completed"
	case StatusFailed:
		return "failed"
	case StatusStopped:
		return "been stopped"
	}
	return "finished"
}
