package main

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/boardsync"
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
	rec := jobs.NewReconciler(k.repo, logger.Named("jobs"), 4*time.Second, cfg.JobsStaleAfter)
	rec.OrphanAfter = cfg.JobsOrphanAfter
	go rec.Run(ctx)
	// Board cards follow their jobs: done, stalled or back to todo.
	sync := &boardsync.Sweeper{
		Store:      repository.NewBoardSyncRepository(pool),
		StaleAfter: cfg.TaskStaleAfter,
		Interval:   time.Minute,
		Logger:     logger.Named("boardsync"),
	}
	go sync.Run(ctx)
	return k
}

// quickActions are the one-off requests that do a piece of work, shown in
// Tasks while they run and afterwards (JOBS_RECORD_INSTANT). Edits and
// settings changes are not tasks; long work records its own task.
var quickActions = map[string]jobs.QuickAction{
	"POST /agents/{agentID}/clone":              {Title: "Clone an agent", Source: "Agents"},
	"POST /agents/import":                       {Title: "Import an agent", Source: "Agents", Type: jobs.TypeImport},
	"POST /agents/{agentID}/import/undo":        {Title: "Undo an agent import", Source: "Agents", Type: jobs.TypeImport},
	"POST /marketplace/{agentID}/import":        {Title: "Import an agent from the marketplace", Source: "Marketplace", Type: jobs.TypeImport},
	"POST /agents/{agentID}/knowledge":          {Title: "Upload knowledge for an agent", Source: "Agents", Type: jobs.TypeUpload},
	"POST /blogs/runs/{runID}/publish":          {Title: "Publish an article", Source: "Article Writer"},
	"POST /blogs/runs/{runID}/publish-insights": {Title: "Publish an article to Insights", Source: "Article Writer"},
	"POST /blogs/runs/{runID}/publish-live":     {Title: "Publish an article live", Source: "Article Writer"},
	"POST /blogs/articles/{articleID}/resend":   {Title: "Resend an article", Source: "Article Writer", Type: jobs.TypeEmail},
	"POST /images/upload":                       {Title: "Upload an image", Source: "Images", Type: jobs.TypeUpload},
	"POST /mail/sync":                           {Title: "Sync the inbox", Source: "Mail"},
	"POST /mail/threads/{id}/draft":             {Title: "Draft an email reply", Source: "Mail", Type: jobs.TypeEmail},
	"POST /mail/drafts/{id}/approve":            {Title: "Send an email", Source: "Mail", Type: jobs.TypeEmail},
	"POST /linkedin/posts/{postID}/publish":     {Title: "Publish a LinkedIn post", Source: "LinkedIn"},
	"POST /linkedin/posts/{postID}/redraft":     {Title: "Redraft a LinkedIn post", Source: "LinkedIn"},
	"POST /research":                            {Title: "Research a topic", Source: "Research", Type: jobs.TypeScraping},
}

// routeMatcher finds the pattern a request will be served by, before it is.
func routeMatcher(root chi.Routes) func(method, path string) string {
	return func(method, path string) string {
		rctx := chi.NewRouteContext()
		if !root.Match(rctx, method, path) {
			return ""
		}
		return rctx.RoutePattern()
	}
}

// checkQuickActions warns at boot about a listed route the router doesn't
// have (renamed or removed), which would silently stop being recorded.
func checkQuickActions(root chi.Routes, logger *zap.Logger) {
	have := map[string]bool{}
	_ = chi.Walk(root, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		r := strings.TrimPrefix(route, "/api/v1")
		r = strings.ReplaceAll(r, "/*/", "/")
		if len(r) > 1 {
			r = strings.TrimSuffix(r, "/")
		}
		have[method+" "+r] = true
		return nil
	})
	for key := range quickActions {
		if !have[key] {
			logger.Warn("jobs: quick action route not found; it won't show in Tasks", zap.String("route", key))
		}
	}
}
