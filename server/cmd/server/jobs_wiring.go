package main

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/config"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/repository"
)

// jobsKit is the Tasks-menu machinery: every piece of work a user starts is
// a job, written through the tracker and kept in step with its run by the
// reconciler.
type jobsKit struct {
	repo    *repository.JobRepository
	tracker *jobs.Tracker
	svc     *jobs.Service
}

// setupJobs starts the job tracker and reconciler. Drivers are registered
// later, once the agent registry is filled (jobdrivers.RegisterAgents); the
// reconciler looks them up on every tick.
func setupJobs(ctx context.Context, pool *pgxpool.Pool, cfg *config.Config, logger *zap.Logger) *jobsKit {
	k := &jobsKit{repo: repository.NewJobRepository(pool)}
	k.tracker = jobs.NewTracker(k.repo, logger.Named("jobs"), jobs.Options{RecordInstant: cfg.JobsRecordInstant})
	jobs.SetDefault(k.tracker)
	k.svc = jobs.NewService(k.repo, k.tracker, logger.Named("jobs"))
	go jobs.NewReconciler(k.repo, logger.Named("jobs"), 4*time.Second, cfg.JobsStaleAfter).Run(ctx)
	return k
}
