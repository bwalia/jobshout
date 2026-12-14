package boardsync

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDecide(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { v := now.Add(-d); return &v }
	changed := now.Add(-4 * 24 * time.Hour) // moved to in progress 4 days ago

	cases := []struct {
		name   string
		c      Candidate
		to     string
		reason string // substring
	}{
		{
			// The reported bug: the article is Ready, the card stuck in progress.
			name: "finished job moves a stuck card to done",
			c:    Candidate{Status: StatusInProgress, StatusChangedAt: changed, JobStatus: "completed", JobEndedAt: ago(4*24*time.Hour - time.Hour)},
			to:   StatusDone, reason: "finished",
		},
		{
			name: "failed job stalls the card with the error",
			c:    Candidate{Status: StatusInProgress, StatusChangedAt: changed, JobStatus: "failed", JobError: "Gemini quota exceeded", JobEndedAt: ago(time.Hour)},
			to:   StatusStalled, reason: "Gemini quota exceeded",
		},
		{
			name: "stopped job sends the card back to todo",
			c:    Candidate{Status: StatusInProgress, StatusChangedAt: changed, JobStatus: "stopped", JobEndedAt: ago(time.Hour)},
			to:   StatusTodo,
		},
		{
			name: "a retry moves a stalled card back to in progress",
			c:    Candidate{Status: StatusStalled, StatusChangedAt: changed, JobStatus: "running"},
			to:   StatusInProgress,
		},
		{
			name: "a stalled card whose job later completed is done",
			c:    Candidate{Status: StatusStalled, StatusChangedAt: changed, JobStatus: "completed", JobEndedAt: ago(time.Minute)},
			to:   StatusDone,
		},
		{
			name: "no job and quiet for longer than the limit: stalled",
			c:    Candidate{Status: StatusInProgress, StatusChangedAt: changed, LastActivity: now.Add(-3 * time.Hour)},
			to:   StatusStalled, reason: "3 hours",
		},
		{
			name: "no job but quiet for less than the limit: left alone",
			c:    Candidate{Status: StatusInProgress, StatusChangedAt: now.Add(-time.Hour), LastActivity: now.Add(-time.Hour)},
		},
		{
			name: "a run still going is never stalled",
			c:    Candidate{Status: StatusInProgress, StatusChangedAt: changed, LastActivity: now.Add(-5 * time.Hour), RunActive: true},
		},
		{
			name: "a running job is left alone",
			c:    Candidate{Status: StatusInProgress, StatusChangedAt: changed, LastActivity: now.Add(-5 * time.Hour), JobStatus: "running"},
		},
		{
			// Someone moved the card back by hand after the run failed: the
			// old failure must not stall it again.
			name: "an outcome older than the last status change is ignored",
			c:    Candidate{Status: StatusInProgress, StatusChangedAt: now.Add(-10 * time.Minute), LastActivity: now.Add(-10 * time.Minute), JobStatus: "failed", JobEndedAt: ago(time.Hour)},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.c.TaskID = uuid.New()
			m, ok := Decide(tc.c, now, 2*time.Hour)
			if tc.to == "" {
				if ok {
					t.Fatalf("want no move, got %+v", m)
				}
				return
			}
			if !ok || m.To != tc.to || m.TaskID != tc.c.TaskID {
				t.Fatalf("want move to %s, got %+v (ok=%v)", tc.to, m, ok)
			}
			if tc.reason != "" && !strings.Contains(m.Reason, tc.reason) {
				t.Fatalf("reason %q should mention %q", m.Reason, tc.reason)
			}
		})
	}

	// TASK_STALE_AFTER=0 turns stall detection off; finished runs still move cards.
	quiet := Candidate{Status: StatusInProgress, StatusChangedAt: changed, LastActivity: changed}
	if m, ok := Decide(quiet, now, 0); ok {
		t.Fatalf("stale detection off, got %+v", m)
	}
}

type fakeStore struct {
	cands []Candidate
	moves []Move
}

func (f *fakeStore) Candidates(context.Context, int) ([]Candidate, error) { return f.cands, nil }
func (f *fakeStore) Apply(_ context.Context, m Move) error {
	f.moves = append(f.moves, m)
	return nil
}

func TestSweepAppliesOnlyDueMoves(t *testing.T) {
	now := time.Now()
	ended := now.Add(-time.Minute)
	st := &fakeStore{cands: []Candidate{
		{TaskID: uuid.New(), Status: StatusInProgress, StatusChangedAt: now.Add(-time.Hour), JobStatus: "completed", JobEndedAt: &ended},
		{TaskID: uuid.New(), Status: StatusInProgress, StatusChangedAt: now.Add(-time.Hour), LastActivity: now, JobStatus: "running"},
	}}
	s := &Sweeper{Store: st, StaleAfter: 2 * time.Hour, Now: func() time.Time { return now }}
	if n := s.Sweep(context.Background()); n != 1 || len(st.moves) != 1 || st.moves[0].To != StatusDone {
		t.Fatalf("want one move to done, got %d: %+v", n, st.moves)
	}
}
