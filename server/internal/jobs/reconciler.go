package jobs

import (
	"context"
	"time"

	"go.uber.org/zap"
)

// Reconciler keeps jobs in step with the work their drivers report on (an
// agent's run row, a remote render), and fails jobs whose work has gone
// quiet for too long.
type Reconciler struct {
	store    Store
	logger   *zap.Logger
	interval time.Duration
	// StaleAfter: a running or pending job with no update for this long is
	// failed as timed out. Zero turns the sweep off.
	StaleAfter time.Duration
	now        func() time.Time
}

// NewReconciler returns a Reconciler that ticks every interval.
func NewReconciler(store Store, logger *zap.Logger, interval, staleAfter time.Duration) *Reconciler {
	if logger == nil {
		logger = zap.NewNop()
	}
	if interval <= 0 {
		interval = 4 * time.Second
	}
	return &Reconciler{store: store, logger: logger, interval: interval, StaleAfter: staleAfter, now: time.Now}
}

// Run ticks until ctx ends.
func (r *Reconciler) Run(ctx context.Context) {
	t := time.NewTicker(r.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.Tick(ctx)
		}
	}
}

// Tick runs one pass.
func (r *Reconciler) Tick(ctx context.Context) {
	js, err := r.store.ActiveLinked(ctx, 200)
	if err != nil {
		r.logger.Debug("jobs: reconcile list failed", zap.Error(err))
	} else {
		for i := range js {
			r.sync(ctx, &js[i])
		}
	}
	r.sweepStale(ctx)
}

func (r *Reconciler) sync(ctx context.Context, j *Job) {
	d, ok := LookupDriver(j.RunKind)
	if !ok || d.Status == nil {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	st, err := d.Status(cctx, j)
	if err != nil || st == nil {
		return
	}
	if err := Apply(cctx, r.store, j, st); err != nil {
		r.logger.Debug("jobs: reconcile write failed", zap.String("job_id", j.ID.String()), zap.Error(err))
	}
}

// Apply copies a driver's state onto job j.
func Apply(ctx context.Context, store Store, j *Job, st *State) error {
	status := st.Status
	if !ValidStatus(status) {
		status = j.Status
	}
	progressChanged := st.Progress != nil && (j.Progress == nil || *j.Progress != clampProgress(*st.Progress))
	msgChanged := st.Message != "" && st.Message != j.ProgressMessage

	if status == StatusRunning {
		if j.Status == StatusPaused {
			// Resumed somewhere else (the board's own controls).
			if _, err := store.SetStatus(ctx, j.ID, Change{To: StatusRunning, From: []string{StatusPaused}, Message: "Resumed"}); err != nil {
				return err
			}
		}
		// Progress also moves a pending job to running.
		if progressChanged || msgChanged || j.Status != StatusRunning {
			var pct *int
			if st.Progress != nil {
				p := clampProgress(*st.Progress)
				pct = &p
			}
			return store.Progress(ctx, j.ID, pct, st.Message)
		}
		return nil
	}
	if status == j.Status {
		if progressChanged || msgChanged {
			var pct *int
			if st.Progress != nil {
				p := clampProgress(*st.Progress)
				pct = &p
			}
			return store.Progress(ctx, j.ID, pct, st.Message)
		}
		return nil
	}
	c := Change{To: status, From: ActiveStatuses, Message: st.Message, Progress: st.Progress}
	switch status {
	case StatusCompleted:
		hundred := 100
		c.Progress = &hundred
		c.Result = marshal(st.Result)
		if c.Message == "" {
			c.Message = "Completed"
		}
	case StatusFailed:
		c.Error = st.Error
		if c.Error == "" {
			c.Error = "The task failed"
		}
		c.Message = c.Error
	case StatusStopped:
		if c.Message == "" {
			c.Message = "Stopped"
		}
	case StatusPaused:
		c.From = []string{StatusRunning, StatusPending}
		if c.Message == "" {
			c.Message = "Paused"
		}
	}
	_, err := store.SetStatus(ctx, j.ID, c)
	return err
}

func (r *Reconciler) sweepStale(ctx context.Context) {
	if r.StaleAfter <= 0 {
		return
	}
	js, err := r.store.Stale(ctx, r.now().Add(-r.StaleAfter), 100)
	if err != nil {
		return
	}
	for i := range js {
		// Work a driver reports on is judged by its driver (a long render
		// or article can sit on one step for a while), not by the clock.
		if d, ok := LookupDriver(js[i].RunKind); ok && d.Status != nil {
			continue
		}
		msg := "Timed out: no progress for " + r.StaleAfter.Round(time.Minute).String()
		_, _ = r.store.SetStatus(ctx, js[i].ID, Change{To: StatusFailed, From: []string{StatusRunning, StatusPending}, Error: msg, Message: msg})
	}
}
