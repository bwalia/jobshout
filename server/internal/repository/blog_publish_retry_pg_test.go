package repository

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/database"
	"github.com/jobshout/server/internal/model"
)

// The claim is what stops two replicas sending the same article, so it is run
// against a real, empty pgvector database (every migration is applied, twice,
// as on a second boot):
//
//	BLOG_TEST_DATABASE_URL=postgres://postgres:pw@localhost:5432/postgres go test ./internal/repository -run BlogPG
func TestBlogPG_ClaimPublishRetry(t *testing.T) {
	dsn := os.Getenv("BLOG_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("BLOG_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for range 2 {
		if err := database.RunMigrations(ctx, pool, "../../migrations", zap.NewNop()); err != nil {
			t.Fatal(err)
		}
	}
	org := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO organizations (id, name, slug) VALUES ($1, 'Retry test', $2)`, org, org.String()); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM organizations WHERE id = $1`, org) }()

	repo := NewBlogRepository(pool)
	due := time.Now().Add(-time.Minute)
	add := func(status string, next *time.Time) *model.BlogRun {
		t.Helper()
		run := &model.BlogRun{ID: uuid.New(), OrgID: org, Source: "schedule", Status: status}
		if err := repo.Create(ctx, run); err != nil {
			t.Fatal(err)
		}
		if err := repo.SetNextPublish(ctx, run.ID, run.Attempt, next); err != nil {
			t.Fatal(err)
		}
		return run
	}
	later := time.Now().Add(time.Hour)
	add(model.BlogRunStatusCompleted, nil)
	add(model.BlogRunStatusCompleted, &later)
	add(model.BlogRunStatusFailed, &due)
	published := add(model.BlogRunStatusCompleted, &due)
	published.PublishedAt = &due
	if err := repo.Update(ctx, published); err != nil {
		t.Fatal(err)
	}
	want := add(model.BlogRunStatusCompleted, &due)

	// Ten replicas at once: exactly one gets the one run that is due.
	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		got []*model.BlogRun
	)
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			run, err := repo.ClaimPublishRetry(ctx, time.Hour, 2)
			if err != nil {
				t.Error(err)
			}
			if run != nil {
				mu.Lock()
				got = append(got, run)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(got) != 1 || got[0].ID != want.ID || got[0].PublishRetries != 1 {
		t.Fatalf("claimed %d runs, want only %s on its first retry", len(got), want.ID)
	}

	claim := func() *model.BlogRun {
		t.Helper()
		if err := repo.SetNextPublish(ctx, want.ID, want.Attempt, &due); err != nil {
			t.Fatal(err)
		}
		run, err := repo.ClaimPublishRetry(ctx, time.Hour, 2)
		if err != nil {
			t.Fatal(err)
		}
		return run
	}
	if run := claim(); run == nil || run.PublishRetries != 2 {
		t.Fatalf("second retry = %+v", run)
	}
	if run := claim(); run != nil {
		t.Fatal("claimed past the retry limit")
	}
}
