package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/model"
)

// Pause and Resume for article runs (the Tasks menu).
//
// A pause is taken between articles, never inside one. Pause only asks: it
// moves the row from running to pausing. The writer — on whichever replica
// holds it — checks the row before each article starts, and when it finds
// pausing it moves the row to paused itself and stops. The article in
// progress finishes and is stored first, so nothing written is thrown away.
//
// pausing is still the writer's: its heartbeat and article writes land as
// they do while running. paused is no one's: its heartbeat stops matching,
// settle will not write over it, and the reaper and shutdown leave it alone,
// so it survives a restart. A writer that disappears while pausing (deploy,
// reaper, budget) is recorded paused rather than failed: the pause was what
// was asked for, and its articles are intact.
//
// Resume of a paused run claims the next attempt once, as Retry does, and
// writes only the briefs that have no article yet. Resume of a run still
// pausing takes the pause back and the writer carries on.

// inFlight reports whether a writer may still hold a run in status.
func inFlight(status string) bool {
	switch status {
	case model.BlogRunStatusRunning, model.BlogRunStatusPending, model.BlogRunStatusPausing:
		return true
	}
	return false
}

// pausesInstead reports whether a writer stopped by cause, while a pause was
// pending, leaves the run paused rather than failed. Only causes that are not
// the run's own fault: a person cancelling still cancels.
func pausesInstead(cause error) bool {
	return errors.Is(cause, errRunInterrupted) || errors.Is(cause, errRunOrphaned) ||
		errors.Is(cause, errRunTimedOut) || errors.Is(cause, errRunStopping)
}

// writePaused moves run from pausing to paused with its trace held where it
// stopped. Callers hold finishMu (via settleWhen). Reports whether it moved:
// false when the row is no longer pausing on run's attempt.
func (s *blogService) writePaused(run *model.BlogRun, tracker *stepTracker, log *zap.Logger) bool {
	steps := append([]model.BlogStep(nil), tracker.steps...)
	for i := range steps {
		// Nothing is in progress while paused; the step resumes from here.
		if steps[i].Status == model.StepStatusRunning {
			steps[i].Status = model.StepStatusPending
			steps[i].CompletedAt = nil
		}
	}
	ok, err := s.repo.FinishPause(persistCtx(), run.ID, run.Attempt, steps)
	if err != nil {
		log.Error("blog_svc: failed to record pause", zap.Error(err))
		return false
	}
	if ok {
		tracker.steps = steps
		run.Steps = steps
		run.Status = model.BlogRunStatusPaused
	}
	return ok
}

// takePause is the writer's check before each article: if a pause has been
// asked for on its attempt, record the run paused and report true so the
// writer stops there.
func (s *blogService) takePause(run *model.BlogRun, tracker *stepTracker, log *zap.Logger) bool {
	took := false
	s.settleWhen(run, func(status string) bool { return status == model.BlogRunStatusPausing },
		func(current string) {
			if current == model.BlogRunStatusPausing {
				took = s.writePaused(run, tracker, log)
			}
		})
	return took
}

// cancelPaused ends a paused run as cancelled. No writer holds it, so this is
// only the row; the articles it wrote stay, and Retry can finish the rest.
func (s *blogService) cancelPaused(run *model.BlogRun) bool {
	return s.settleWhen(run, func(status string) bool { return status == model.BlogRunStatusPaused },
		func(string) {
			now := time.Now()
			msg := readableRunError(errRunCancelled)
			run.Status = model.BlogRunStatusCancelled
			run.ErrorMessage = &msg
			run.CompletedAt = &now
			if err := s.repo.Update(persistCtx(), run); err != nil {
				s.logger.Error("blog_svc: failed to cancel paused run",
					zap.String("blog_run_id", run.ID.String()), zap.Error(err))
			}
		})
}

// CanPause reports whether pausing run means anything: it must write more
// than one article, so there is a point between two to stop at.
func (s *blogService) CanPause(ctx context.Context, orgID, runID uuid.UUID) bool {
	run, err := s.repo.GetByID(ctx, runID)
	if err != nil || run == nil || run.OrgID != orgID {
		return false
	}
	return run.PlannedArticles() > 1
}

// Pause asks a running article run to stop before its next article. It
// returns once the request is recorded; the run reports paused when its
// writer has finished the article in progress and stopped.
func (s *blogService) Pause(ctx context.Context, orgID, runID uuid.UUID) error {
	run, err := s.repo.GetByID(ctx, runID)
	if err != nil {
		return err
	}
	if run == nil || run.OrgID != orgID {
		return fmt.Errorf("blog_svc: run does not belong to this organization")
	}
	switch run.Status {
	case model.BlogRunStatusPausing:
		return nil // already asked; a second click is not an error
	case model.BlogRunStatusPaused:
		return agentmodule.Refuse("This article run is already paused.")
	case model.BlogRunStatusRunning, model.BlogRunStatusPending:
	default:
		return agentmodule.Refuse(fmt.Sprintf("Only a running article run can be paused; this one is %s.", run.Status))
	}
	planned := run.PlannedArticles()
	if planned <= 1 {
		return agentmodule.Refuse("This run writes one article, so there is no point between articles to pause at. Stop it instead.")
	}
	if len(run.Articles) >= planned-1 {
		return agentmodule.Refuse("The last article is already being written; the run will finish without pausing.")
	}
	won, err := s.repo.RequestPause(ctx, run.ID, run.Attempt)
	if err != nil {
		return err
	}
	if !won {
		return agentmodule.Refuse("The run changed while pausing it (finished, stopped or restarted). Refresh and try again.")
	}
	s.logger.Info("blog: pause requested", zap.String("blog_run_id", run.ID.String()),
		zap.Int("articles", len(run.Articles)), zap.Int("planned", planned))
	return nil
}

// Resume continues a paused run with the briefs that have no article yet, on
// its next attempt. A run still pausing has its pause taken back. A paused
// run with nothing left to write is completed.
func (s *blogService) Resume(ctx context.Context, orgID, runID uuid.UUID) error {
	if s.runner == nil {
		return fmt.Errorf("blog_svc: generator not configured")
	}
	// Twice at most: a pause taken back just as its writer took it leaves the
	// row paused, which the second pass resumes.
	for range 2 {
		run, err := s.repo.GetByID(ctx, runID)
		if err != nil {
			return err
		}
		if run == nil || run.OrgID != orgID {
			return fmt.Errorf("blog_svc: run does not belong to this organization")
		}
		switch run.Status {
		case model.BlogRunStatusPausing:
			won, err := s.repo.CancelPause(ctx, run.ID, run.Attempt)
			if err != nil {
				return err
			}
			if won {
				return nil
			}
			continue
		case model.BlogRunStatusPaused:
			return s.resumePaused(ctx, run)
		case model.BlogRunStatusRunning, model.BlogRunStatusPending:
			return agentmodule.Refuse("This article run is already running.")
		default:
			return agentmodule.Refuse(fmt.Sprintf("Only a paused article run can be resumed; this one is %s.", run.Status))
		}
	}
	return agentmodule.Refuse("The run changed while resuming it. Refresh and try again.")
}

func (s *blogService) resumePaused(ctx context.Context, run *model.BlogRun) error {
	if len(run.Briefs) == 0 {
		// Pauses are only taken once topics exist; nothing to continue from.
		return agentmodule.Refuse("This run has no topics to resume. Stop it and retry instead.")
	}
	missing, summaries, err := s.missingBriefs(ctx, run)
	if err != nil {
		return err
	}
	// Briefs past the run's article cap were never going to be written.
	if left := run.PlannedArticles() - len(summaries); len(missing) > left {
		missing = missing[:max(left, 0)]
	}
	if len(missing) == 0 {
		return s.completePaused(run, summaries)
	}

	agent, err := s.runAgent(ctx, run)
	if err != nil {
		return err
	}
	// One writer per resume: a double click, or the same request on the
	// other replica, loses here.
	won, err := s.repo.BeginResume(ctx, run.ID, run.Attempt)
	if err != nil {
		return fmt.Errorf("blog_svc: resume run: %w", err)
	}
	if !won {
		return agentmodule.Refuse("This article run is already resuming.")
	}
	run.Attempt++
	run.Status = model.BlogRunStatusRunning
	run.AgentID = &agent.ID
	run.Steps = attributeSteps(initialSteps(false), runWriterName(run))
	run.Articles = summaries
	run.ErrorMessage = nil
	run.CompletedAt = nil
	if err := s.repo.Update(ctx, run); err != nil {
		return fmt.Errorf("blog_svc: resume run: %w", err)
	}
	if err := s.repo.UpdateSteps(ctx, run.ID, run.Attempt, run.Steps); err != nil {
		return fmt.Errorf("blog_svc: resume run: %w", err)
	}
	s.logger.Info("blog: resuming paused run", zap.String("blog_run_id", run.ID.String()),
		zap.Int("stored", len(summaries)), zap.Int("to_write", len(missing)), zap.Int("attempt", run.Attempt))
	return s.restart(ctx, run, agent, replayRequest(run, missing))
}

// completePaused finishes a paused run that has every article it set out to
// write — the pause raced the last one. Completing it is what the writer
// would have done, filing included.
func (s *blogService) completePaused(run *model.BlogRun, summaries []model.BlogRunArticle) error {
	log := s.logger.With(zap.String("blog_run_id", run.ID.String()))
	if len(summaries) == 0 {
		return agentmodule.Refuse("This run has nothing left to write and no articles. Stop it and retry instead.")
	}
	tracker := s.newTracker(run)
	done := s.settleWhen(run, func(status string) bool { return status == model.BlogRunStatusPaused },
		func(string) {
			tracker.finish()
			now := time.Now()
			run.Steps = tracker.steps
			run.Articles = summaries
			run.Status = model.BlogRunStatusCompleted
			run.CompletedAt = &now
			run.ErrorMessage = nil
			if err := s.repo.Update(persistCtx(), run); err != nil {
				log.Error("blog_svc: failed to complete paused run", zap.Error(err))
			}
		})
	if !done {
		// Someone else moved it first (a second resume completed it, or it
		// was cancelled): nothing for this call to do.
		return nil
	}
	req := replayRequest(run, nil)
	req.TaskID = s.resolveLaunchTaskID(persistCtx(), nil, run.ID)
	title := run.ID.String()
	if run.Articles[0].Title != "" {
		title = run.Articles[0].Title
	}
	s.notifyBoard(req.TaskID, "Article ready: "+title+"\n\nOpen /articles/"+run.ID.String(), "done")
	if ferr := s.fileCompletedRun(run, req, log); ferr != nil {
		s.notifyBoard(req.TaskID, ferr.Error(), "")
	}
	return nil
}
