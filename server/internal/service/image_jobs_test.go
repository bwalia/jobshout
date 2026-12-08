package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/imagegen"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/jobs/jobstest"
	"github.com/jobshout/server/internal/model"
)

type imageJobsFixture struct {
	store   *jobstest.MemStore
	tracker *jobs.Tracker
	svc     *jobs.Service
}

func withImageJobs(t *testing.T) *imageJobsFixture {
	t.Helper()
	st := jobstest.NewMemStore()
	tr := jobs.NewTracker(st, nil, jobs.Options{})
	prev := jobs.Default()
	jobs.SetDefault(tr)
	t.Cleanup(func() {
		jobs.SetDefault(prev)
		tr.Close()
	})
	return &imageJobsFixture{store: st, tracker: tr, svc: jobs.NewService(st, tr, nil)}
}

func (f *imageJobsFixture) jobs(t *testing.T, org uuid.UUID) []jobs.Job {
	t.Helper()
	f.tracker.Flush()
	page, err := f.store.List(context.Background(), jobs.Filter{Scope: jobs.Scope{OrgID: org}})
	if err != nil {
		t.Fatal(err)
	}
	return page.Data
}

func (f *imageJobsFixture) only(t *testing.T, org uuid.UUID) jobs.Job {
	t.Helper()
	all := f.jobs(t, org)
	if len(all) != 1 {
		t.Fatalf("jobs = %d; want 1", len(all))
	}
	return all[0]
}

type urlStore struct{}

func (urlStore) Put(context.Context, uuid.UUID, []byte) (string, error) {
	return "/api/v1/images/file/x.png", nil
}
func (urlStore) PutFile(context.Context, uuid.UUID, []byte, string, string) (string, error) {
	return "", nil
}
func (urlStore) Get(context.Context, string) ([]byte, error) { return nil, nil }

// blockingClient draws only when released; it reports each start on started.
type blockingClient struct {
	name    string
	started chan struct{}
	release chan struct{}
	fail    error
}

func (c *blockingClient) Generate(ctx context.Context, _ imagegen.GenerateRequest) (*imagegen.GenerateResponse, error) {
	if c.fail != nil {
		return nil, c.fail
	}
	if c.started != nil {
		c.started <- struct{}{}
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.release:
		return &imagegen.GenerateResponse{PNG: []byte{1}, Provider: c.name}, nil
	}
}
func (c *blockingClient) ListModels(context.Context) ([]imagegen.ModelInfo, error) { return nil, nil }
func (c *blockingClient) Provider() string                                         { return c.name }

func TestGenerate_RecordsAJobWithTheImage(t *testing.T) {
	f := withImageJobs(t)
	client := &routedClient{name: imagegen.ProviderOpenAI}
	router := imagegen.NewTestRouter(imagegen.ProviderOpenAI, map[string]imagegen.Client{imagegen.ProviderOpenAI: client})
	svc := NewImageService(router, urlStore{}, nil, zap.NewNop())
	org, user := uuid.New(), uuid.New()

	if _, err := svc.Generate(context.Background(), GenerateImageRequest{
		OrgID: org, UserID: &user, Prompt: "a lighthouse at dusk", Source: model.ImageSourceBlogCover,
	}); err != nil {
		t.Fatal(err)
	}
	j := f.only(t, org)
	if j.Status != jobs.StatusCompleted || j.Type != jobs.TypeImage || j.Source != "Article Writer → cover" || j.Title != "Image: a lighthouse at dusk" {
		t.Fatalf("job = %s %s %q %q", j.Status, j.Type, j.Source, j.Title)
	}
	if !strings.Contains(string(j.Result), "/api/v1/images/file/x.png") {
		t.Fatalf("result = %s", j.Result)
	}
}

func TestGenerate_FailureFailsTheJob(t *testing.T) {
	f := withImageJobs(t)
	client := &blockingClient{name: imagegen.ProviderOpenAI, fail: errors.New("imagegen: openai returned 500: boom")}
	router := imagegen.NewTestRouter(imagegen.ProviderOpenAI, map[string]imagegen.Client{imagegen.ProviderOpenAI: client})
	svc := NewImageService(router, nil, nil, zap.NewNop())
	org := uuid.New()

	if _, err := svc.Generate(context.Background(), GenerateImageRequest{OrgID: org, Prompt: "x"}); err == nil {
		t.Fatal("want the provider's error")
	}
	if j := f.only(t, org); j.Status != jobs.StatusFailed || !strings.Contains(j.ErrorMessage, "boom") || j.Source != "Images" {
		t.Fatalf("job = %s %q %q", j.Status, j.ErrorMessage, j.Source)
	}
}

func TestGenerate_StopWhileQueuedStopsWaiting(t *testing.T) {
	f := withImageJobs(t)
	client := &blockingClient{name: imagegen.ProviderMFlux, started: make(chan struct{}, 2), release: make(chan struct{})}
	router := imagegen.NewTestRouter(imagegen.ProviderMFlux, map[string]imagegen.Client{imagegen.ProviderMFlux: client})
	svc := NewImageService(router, nil, nil, zap.NewNop())
	org, user := uuid.New(), uuid.New()

	gen := func(prompt string) chan error {
		ch := make(chan error, 1)
		go func() {
			_, err := svc.Generate(context.Background(), GenerateImageRequest{OrgID: org, UserID: &user, Prompt: prompt})
			ch <- err
		}()
		return ch
	}
	first := gen("first")
	<-client.started
	second := gen("second")
	<-client.started

	var waiting jobs.Job
	for _, j := range f.jobs(t, org) {
		if j.Title == "Image: second" {
			waiting = j
		}
	}
	if svc.queue.ahead(waiting.ID) != 1 {
		t.Fatalf("second picture should be behind the first")
	}
	if got := latestMessage(t, f, waiting.ID); !strings.HasPrefix(got, "Waiting: 1 picture ahead") {
		t.Fatalf("queued message = %q", got)
	}

	if _, err := f.svc.Do(context.Background(), jobs.Caller{OrgID: org, UserID: &user, Role: "member"}, waiting.ID, jobs.ActionStop); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-second:
		if !errors.Is(err, jobs.ErrStopped) {
			t.Fatalf("err = %v; want stopped", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Stop should end the wait at once")
	}
	if svc.queue.ahead(waiting.ID) != -1 {
		t.Fatal("a stopped picture must leave the line")
	}

	close(client.release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	for _, j := range f.jobs(t, org) {
		want := jobs.StatusCompleted
		if j.ID == waiting.ID {
			want = jobs.StatusStopped
		}
		if j.Status != want {
			t.Fatalf("%s: status = %s; want %s", j.Title, j.Status, want)
		}
	}
}

func TestGenerate_ClosedRequestSaysSo(t *testing.T) {
	f := withImageJobs(t)
	client := &blockingClient{name: imagegen.ProviderOpenAI, started: make(chan struct{}, 1), release: make(chan struct{})}
	router := imagegen.NewTestRouter(imagegen.ProviderOpenAI, map[string]imagegen.Client{imagegen.ProviderOpenAI: client})
	svc := NewImageService(router, nil, nil, zap.NewNop())
	org := uuid.New()

	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, err := svc.Generate(ctx, GenerateImageRequest{OrgID: org, Prompt: "x"})
		errc <- err
	}()
	<-client.started
	cancel() // the page that asked was closed
	if err := <-errc; err == nil {
		t.Fatal("want an error")
	}
	j := f.only(t, org)
	if j.Status != jobs.StatusFailed || !strings.Contains(j.ErrorMessage, "closed before the picture was ready") {
		t.Fatalf("job = %s %q", j.Status, j.ErrorMessage)
	}
}

func latestMessage(t *testing.T, f *imageJobsFixture, id uuid.UUID) string {
	t.Helper()
	f.tracker.Flush()
	j, err := f.store.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return j.ProgressMessage
}
