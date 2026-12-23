package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/blog"
	"github.com/jobshout/server/internal/model"
)

// publishRetryDelays is how long after each failure an automatic publish is
// tried again: four more tries over about nine hours, so a daily article still
// goes out that day after an outage.
var publishRetryDelays = []time.Duration{10 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour}

const (
	publishRetryInterval = time.Minute
	// publishRetryLease is how long a try may run before another replica may
	// assume its process died and take it over.
	publishRetryLease = 30 * time.Minute

	notPublishedPrefix = "Not published to the website: "
	notInsightsPrefix  = "Not filed in Insights: "
)

// schedulePublishRetry sets when a run's publish is tried next, given how many
// retries it has had. Nil when there are none left.
func (s *blogService) schedulePublishRetry(run *model.BlogRun, retries int, log *zap.Logger) *time.Time {
	var next *time.Time
	if retries < len(publishRetryDelays) {
		at := time.Now().Add(publishRetryDelays[retries])
		next = &at
	}
	if err := s.repo.SetNextPublish(persistCtx(), run.ID, run.Attempt, next); err != nil {
		log.Error("blog_svc: failed to schedule another publish", zap.Error(err))
		return nil
	}
	return next
}

// StartPublishRetrier tries failed automatic publishes again until ctx ends.
// Every replica runs one; the claim gives each try to a single replica.
func (s *blogService) StartPublishRetrier(ctx context.Context) {
	t := time.NewTicker(publishRetryInterval)
	defer t.Stop()
	for {
		if _, err := s.RetryDuePublishes(ctx); err != nil {
			s.logger.Warn("blog: checking for publishes to retry failed", zap.Error(err))
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// RetryDuePublishes runs every publish retry that is due, and reports how many.
func (s *blogService) RetryDuePublishes(ctx context.Context) (int, error) {
	if s.repo == nil || s.runner == nil {
		return 0, nil
	}
	n := 0
	for ctx.Err() == nil {
		run, err := s.repo.ClaimPublishRetry(ctx, publishRetryLease, len(publishRetryDelays))
		if err != nil || run == nil {
			return n, err
		}
		n++
		s.retryPublish(run)
	}
	return n, nil
}

func (s *blogService) retryPublish(run *model.BlogRun) {
	log := s.logger.With(zap.String("blog_run_id", run.ID.String()), zap.Int("retry", run.PublishRetries))

	// Publishing clears the run's message, which may also say that Insights
	// did not take the article. That is still true, so it is put back.
	var insights error
	if run.ErrorMessage != nil {
		if i := strings.Index(*run.ErrorMessage, notInsightsPrefix); i >= 0 {
			insights = errors.New((*run.ErrorMessage)[i:])
		}
	}

	err := s.adoptFiledPosts(persistCtx(), run)
	if err == nil {
		_, err = s.Publish(persistCtx(), run.OrgID, run.ID)
	}
	taskID := s.resolveLaunchTaskID(persistCtx(), nil, run.ID)

	if err == nil {
		log.Info("blog: published on a retry")
		s.recordFilingFailure(run.ID, insights, log)
		s.schedulePublishRetry(run, len(publishRetryDelays), log)
		s.notifyBoard(taskID, "Sent to the website on another try.", "")
		return
	}

	// Someone pressed Send while this try was starting.
	if cur, gerr := s.repo.GetByID(persistCtx(), run.ID); gerr == nil && cur != nil && cur.PublishedAt != nil {
		return
	}
	s.recordFilingFailure(run.ID, errors.Join(fmt.Errorf(notPublishedPrefix+"%w", err), insights), log)
	if next := s.schedulePublishRetry(run, run.PublishRetries, log); next != nil {
		log.Warn("blog: publish retry failed, trying again later", zap.Time("next", *next), zap.Error(err))
		return
	}
	log.Error("blog: publish failed on every retry, giving up", zap.Error(err))
	s.notifyBoard(taskID, "Still not published after "+fmt.Sprint(run.PublishRetries)+
		" more tries. Open /articles/"+run.ID.String()+" to send it.", "")
}

// adoptFiledPosts records posts the website already has for the run's articles.
//
// A publish can fail here and still have worked there: the reply is lost or
// times out after the post was saved. opsapi does not refuse a second post
// with the same slug, it files it under "<slug>-2", so sending the article
// again without looking would put it on the site twice. If the website cannot
// be asked, the try fails rather than risk that.
func (s *blogService) adoptFiledPosts(ctx context.Context, run *model.BlogRun) error {
	dest, err := s.destination(ctx, run)
	if err != nil {
		return err
	}
	if dest == nil {
		if !s.CanPublish() {
			return errors.New("publishing is not configured")
		}
		dest = s.runner.RingCMS()
	}
	stored, err := s.repo.ListArticlesByRun(ctx, run.ID)
	if err != nil {
		return err
	}
	ids := map[string]uuid.UUID{}
	var found []blog.PostedArticle
	for _, a := range stored {
		if a.PostUUID != nil && *a.PostUUID != "" {
			continue
		}
		post, err := s.runner.FindFiled(ctx, dest, blog.GeneratedArticle{
			Topic: a.Topic, Title: a.Title, Slug: a.Slug, Markdown: a.Markdown, CoverImageURL: a.CoverImageURL,
		})
		if err != nil {
			return fmt.Errorf("checking whether the post is already there: %w", err)
		}
		if post != nil {
			ids[a.Slug] = a.ID
			found = append(found, *post)
		}
	}
	s.markPosted(ctx, ids, found)
	if len(found) == 0 {
		return nil
	}
	// markPosted only logs a failed write. Publishing now would file the
	// posts just found a second time, so make sure they were recorded.
	stored, err = s.repo.ListArticlesByRun(ctx, run.ID)
	if err != nil {
		return err
	}
	for _, a := range stored {
		if _, ok := ids[a.Slug]; ok && (a.PostUUID == nil || *a.PostUUID == "") {
			return errors.New("the post is already on the website but could not be recorded here")
		}
	}
	return nil
}
