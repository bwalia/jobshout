// Package boardsync keeps agent-run board tasks in step with the work behind
// them. A launch moves its board task to in_progress and the feature is meant
// to move it on when the run ends, but that one-shot update can be lost (an
// error, a restart between saving the result and updating the card, a run
// started without a task id). Nothing put it right afterwards, so a task could
// sit "In progress" for days while its article showed Ready.
//
// The sweep is the backstop: from the task's latest job it moves the card to
// done, stalled or todo, and it marks a card stalled when its agent work has
// gone quiet for longer than StaleAfter.
package boardsync

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// Board statuses the sweep reads and writes.
const (
	StatusTodo       = "todo"
	StatusInProgress = "in_progress"
	StatusStalled    = "stalled"
	StatusDone       = "done"
)

// DefaultStaleAfter is TASK_STALE_AFTER's default.
const DefaultStaleAfter = 2 * time.Hour

// Candidate is an agent-run board task in progress or stalled, with its latest
// job (if any) and when anything last happened to it.
type Candidate struct {
	TaskID uuid.UUID
	Status string
	// StatusChangedAt is the card's last status change.
	StatusChangedAt time.Time
	// LastActivity is the latest of the card's update, its last status
	// change and its latest run's update.
	LastActivity time.Time
	// JobStatus is the latest job's status ("" when the task has no job);
	// JobEndedAt when that job finished (nil while it runs).
	JobStatus  string
	JobError   string
	JobEndedAt *time.Time
	// RunActive is true while the card's latest task run is still going.
	RunActive bool
}

// Move is what the sweep does to one card.
type Move struct {
	TaskID uuid.UUID
	To     string
	Reason string
}

// Decide returns the move for c, if any. Job outcomes are applied only when
// the job ended after the card last changed status, so a person moving a
// card back by hand is not overruled by an old result.
func Decide(c Candidate, now time.Time, staleAfter time.Duration) (Move, bool) {
	m := Move{TaskID: c.TaskID}
	ended := c.JobEndedAt != nil && !c.JobEndedAt.Before(c.StatusChangedAt)
	switch c.JobStatus {
	case "completed":
		if ended {
			m.To, m.Reason = StatusDone, "The agent finished."
			return m, true
		}
	case "failed":
		if ended && c.Status == StatusInProgress {
			m.To = StatusStalled
			m.Reason = "The run failed"
			if c.JobError != "" {
				m.Reason += ": " + c.JobError
			}
			return m, true
		}
	case "stopped":
		if ended {
			m.To, m.Reason = StatusTodo, "The run was stopped."
			return m, true
		}
	case "pending", "running", "paused":
		// A retry is under way: the card is in progress again.
		if c.Status == StatusStalled {
			m.To, m.Reason = StatusInProgress, "Retrying."
			return m, true
		}
		return m, false
	}
	if c.Status == StatusInProgress && !c.RunActive && staleAfter > 0 && now.Sub(c.LastActivity) >= staleAfter &&
		(c.JobStatus == "" || c.JobStatus == "completed" || c.JobStatus == "failed" || c.JobStatus == "stopped") {
		m.To = StatusStalled
		m.Reason = fmt.Sprintf("No agent activity for %s.", humanDuration(now.Sub(c.LastActivity)))
		return m, true
	}
	return m, false
}

func humanDuration(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%d days", int(d.Hours()/24))
	case d >= 2*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	case d >= time.Hour:
		return "an hour"
	default:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	}
}

// Store finds candidates and applies moves.
type Store interface {
	Candidates(ctx context.Context, limit int) ([]Candidate, error)
	// Apply moves the card (recording status history) and keeps the reason
	// on the task's metadata as board_note, shown on the card.
	Apply(ctx context.Context, m Move) error
}

// Sweeper runs the sweep on a ticker.
type Sweeper struct {
	Store      Store
	StaleAfter time.Duration
	Interval   time.Duration
	Logger     *zap.Logger
	Now        func() time.Time
}

// Run sweeps until ctx is cancelled, once straight away so a restart fixes
// stuck cards without waiting.
func (s *Sweeper) Run(ctx context.Context) {
	if s.Interval <= 0 {
		s.Interval = time.Minute
	}
	if s.Logger == nil {
		s.Logger = zap.NewNop()
	}
	s.Logger.Info("board sync started", zap.Duration("stale_after", s.StaleAfter))
	s.Sweep(ctx)
	t := time.NewTicker(s.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Sweep(ctx)
		}
	}
}

// Sweep applies every due move once and returns how many it made.
func (s *Sweeper) Sweep(ctx context.Context) int {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	cs, err := s.Store.Candidates(ctx, 500)
	if err != nil {
		s.log().Warn("board sync: candidates", zap.Error(err))
		return 0
	}
	n := 0
	for _, c := range cs {
		m, ok := Decide(c, now(), s.StaleAfter)
		if !ok {
			continue
		}
		if err := s.Store.Apply(ctx, m); err != nil {
			s.log().Warn("board sync: move", zap.String("task_id", m.TaskID.String()), zap.String("to", m.To), zap.Error(err))
			continue
		}
		s.log().Info("board sync: moved", zap.String("task_id", m.TaskID.String()), zap.String("to", m.To), zap.String("reason", m.Reason))
		n++
	}
	return n
}

func (s *Sweeper) log() *zap.Logger {
	if s.Logger == nil {
		return zap.NewNop()
	}
	return s.Logger
}
