package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/jobshout/server/internal/integration/adapters/opsapi"
	"github.com/jobshout/server/internal/model"
)

// retryCMS is a website that can be down, or save a post and lose the reply.
type retryCMS struct {
	liveCMS
	down, loseReply, cannotSearch bool
	tries                         int
}

func (c *retryCMS) CreatePost(ctx context.Context, req opsapi.CreatePostRequest) (*opsapi.Post, error) {
	c.tries++
	if c.down {
		return nil, errors.New("502 bad gateway")
	}
	post, err := c.liveCMS.CreatePost(ctx, req)
	if c.loseReply {
		return nil, errors.New("timeout awaiting response headers")
	}
	return post, err
}

func (c *retryCMS) FindPost(_ context.Context, slug, title string) (*opsapi.Post, error) {
	if c.cannotSearch {
		return nil, errors.New("403 cms:read")
	}
	for _, p := range c.created {
		if p.Slug == slug && p.Title == title {
			return &opsapi.Post{UUID: "found-" + slug, Slug: slug, Title: title, Status: p.Status}, nil
		}
	}
	return nil, nil
}

// makeDue brings the run's next try forward to now.
func makeDue(t *testing.T, store *liveStore) {
	t.Helper()
	if store.run.NextPublishAt == nil {
		t.Fatal("no retry is scheduled")
	}
	now := time.Now().Add(-time.Second)
	if err := store.SetNextPublish(context.Background(), store.run.ID, store.run.Attempt, &now); err != nil {
		t.Fatal(err)
	}
}

func retryDue(t *testing.T, svc *blogService) int {
	t.Helper()
	n, err := svc.RetryDuePublishes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPublishRetry_PublishesOnceTheWebsiteIsBack(t *testing.T) {
	cms := &retryCMS{down: true}
	svc, store, _, run := autoFileFixture(true, cms)
	_ = svc.fileCompletedRun(run, model.GenerateBlogRequest{}, zap.NewNop())

	if n := retryDue(t, svc); n != 0 {
		t.Fatalf("%d retries ran before one was due", n)
	}
	cms.down = false
	makeDue(t, store)
	if n := retryDue(t, svc); n != 1 {
		t.Fatalf("%d retries ran, want 1", n)
	}
	if store.run.PublishedAt == nil || store.run.ErrorMessage != nil || store.run.NextPublishAt != nil {
		t.Errorf("after a good retry: published %v, message %v, next %v",
			store.run.PublishedAt, store.run.ErrorMessage, store.run.NextPublishAt)
	}
	if len(cms.created) != 1 {
		t.Errorf("website has %d posts, want 1", len(cms.created))
	}
}

func TestPublishRetry_GivesUpAfterTheLastTry(t *testing.T) {
	cms := &retryCMS{down: true}
	svc, store, _, run := autoFileFixture(true, cms)
	_ = svc.fileCompletedRun(run, model.GenerateBlogRequest{}, zap.NewNop())

	for range publishRetryDelays {
		makeDue(t, store)
		retryDue(t, svc)
	}
	if want := 1 + len(publishRetryDelays); cms.tries != want {
		t.Errorf("website was tried %d times, want %d", cms.tries, want)
	}
	if store.run.NextPublishAt != nil {
		t.Error("another try is scheduled after the last one")
	}
	if m := store.run.ErrorMessage; m == nil || !strings.HasPrefix(*m, notPublishedPrefix) {
		t.Errorf("message = %v, want why it was not published", m)
	}
	publishing := 0
	for _, st := range store.run.Steps {
		if st.Key == model.BlogStepPublishing {
			publishing++
		}
	}
	if publishing != 1 {
		t.Errorf("trace has %d publishing steps, want only the last try's", publishing)
	}
}

// The website saved the post but the reply was lost: opsapi would file a
// second send as "<slug>-2", so the retry must record the post, not send it.
func TestPublishRetry_DoesNotPostTwiceAfterALostReply(t *testing.T) {
	cms := &retryCMS{loseReply: true}
	svc, store, _, run := autoFileFixture(true, cms)
	_ = svc.fileCompletedRun(run, model.GenerateBlogRequest{}, zap.NewNop())
	cms.loseReply = false

	makeDue(t, store)
	retryDue(t, svc)

	if len(cms.created) != 1 {
		t.Fatalf("website has %d posts, want 1", len(cms.created))
	}
	if store.run.PublishedAt == nil {
		t.Error("run not marked published")
	}
	if id := store.storedArticles[0].PostUUID; id == nil || *id != "found-edge-inference" {
		t.Errorf("article's post = %v, want the one already there", id)
	}
}

func TestPublishRetry_DoesNotSendWhenItCannotCheck(t *testing.T) {
	cms := &retryCMS{down: true}
	svc, store, _, run := autoFileFixture(true, cms)
	_ = svc.fileCompletedRun(run, model.GenerateBlogRequest{}, zap.NewNop())
	cms.down, cms.cannotSearch = false, true

	makeDue(t, store)
	retryDue(t, svc)

	if len(cms.created) != 0 {
		t.Fatal("sent without knowing whether the post was already there")
	}
	if store.run.NextPublishAt == nil {
		t.Error("no further try scheduled")
	}
}

func TestPublishRetry_KeepsAnInsightsFailureOnTheRun(t *testing.T) {
	cms := &retryCMS{down: true}
	svc, store, js, run := autoFileFixture(true, cms)
	js.err = errors.New("insights is down")
	_ = svc.fileCompletedRun(run, model.GenerateBlogRequest{AutoPublish: true}, zap.NewNop())
	cms.down = false

	makeDue(t, store)
	retryDue(t, svc)

	if m := store.run.ErrorMessage; m == nil || !strings.HasPrefix(*m, notInsightsPrefix) {
		t.Errorf("message = %v, want only the Insights failure", m)
	}
}

func TestPublishRetry_SkipsARunPublishedByHand(t *testing.T) {
	cms := &retryCMS{down: true}
	svc, store, _, run := autoFileFixture(true, cms)
	_ = svc.fileCompletedRun(run, model.GenerateBlogRequest{}, zap.NewNop())
	cms.down = false
	if _, err := svc.Publish(context.Background(), run.OrgID, run.ID); err != nil {
		t.Fatal(err)
	}

	makeDue(t, store)
	if n := retryDue(t, svc); n != 0 || len(cms.created) != 1 {
		t.Errorf("%d retries ran and the website has %d posts, want 0 and 1", n, len(cms.created))
	}
}
