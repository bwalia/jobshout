package repository

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/database"
	"github.com/jobshout/server/internal/model"
)

// An article's search fields come back as stored, and an article without them
// (every one written before migration 106) reads as having none. Run as
// TestBlogPG_ClaimPublishRetry is.
func TestBlogPG_ArticleSEO(t *testing.T) {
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
	if err := database.RunMigrations(ctx, pool, "../../migrations", zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	org := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO organizations (id, name, slug) VALUES ($1, 'SEO test', $2)`, org, org.String()); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM organizations WHERE id = $1`, org) }()

	repo := NewBlogRepository(pool)
	run := &model.BlogRun{ID: uuid.New(), OrgID: org, Source: "api", Status: model.BlogRunStatusCompleted}
	if err := repo.Create(ctx, run); err != nil {
		t.Fatal(err)
	}
	seo := model.ArticleSEO{Phrase: "write throughput", Title: "Write Throughput", Description: "What limits it."}
	with := model.BlogArticle{ID: uuid.New(), RunID: run.ID, OrgID: org, Topic: "a", Title: "A", Slug: "a", Path: "a.md", SEO: seo}
	without := model.BlogArticle{ID: uuid.New(), RunID: run.ID, OrgID: org, Topic: "b", Title: "B", Slug: "b", Path: "b.md"}
	if err := repo.CreateArticles(ctx, []model.BlogArticle{with, without}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[uuid.UUID]model.ArticleSEO{with.ID: seo, without.ID: {}} {
		got, err := repo.GetArticle(ctx, id)
		if err != nil || got.SEO != want {
			t.Errorf("got %+v, %v; want %+v", got.SEO, err, want)
		}
	}
	var null bool
	if err := pool.QueryRow(ctx, `SELECT seo IS NULL FROM blog_articles WHERE id = $1`, without.ID).Scan(&null); err != nil || !null {
		t.Errorf("an article without search fields stored them (null=%v, %v)", null, err)
	}
}
