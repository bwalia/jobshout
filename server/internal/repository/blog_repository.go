package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jobshout/server/internal/model"
)

// BlogRepository persists blog_runs and their generated articles.
type BlogRepository interface {
	Create(ctx context.Context, run *model.BlogRun) error
	Update(ctx context.Context, run *model.BlogRun) error
	// UpdateSteps persists just the progress trace. Called on every step
	// transition, so it is deliberately narrow — a full Update would race with
	// the terminal write that happens at the end of a run.
	//
	// It, UpdateArticles, UpdateBriefs and Update only write while the row is
	// still on the given attempt, so a writer left over from a cancelled or
	// retried attempt changes nothing.
	UpdateSteps(ctx context.Context, runID uuid.UUID, attempt int, steps []model.BlogStep) error
	// UpdateBriefs persists what a run is writing about, for runs that did not
	// know at creation time.
	//
	// A trending run is created with no topics and discovers them once it
	// starts, and Update deliberately does not touch briefs — it is the
	// terminal write, and a run's subject is not something it should be able to
	// change on completion. So discovery gets its own narrow writer, for the
	// same reason UpdateSteps has one.
	UpdateBriefs(ctx context.Context, runID uuid.UUID, attempt int, briefs []model.BlogBrief, topics []string) error
	// BeginRetry moves a failed or cancelled run to running on its next
	// attempt, and reports whether this caller won. It is a compare-and-set on
	// attempt, so two replicas retrying the same run start one writer, not two.
	BeginRetry(ctx context.Context, runID uuid.UUID, attempt int) (bool, error)
	// RequestPause moves a running or pending run on attempt to pausing: its
	// writer stops before the next article. Reports whether it moved.
	RequestPause(ctx context.Context, runID uuid.UUID, attempt int) (bool, error)
	// FinishPause moves a pausing run on attempt to paused, with its trace.
	// Only from pausing, so it never writes over a cancel or a completion.
	FinishPause(ctx context.Context, runID uuid.UUID, attempt int, steps []model.BlogStep) (bool, error)
	// CancelPause takes back a pause not yet taken: pausing to running on the
	// same attempt, so the writer that is still going simply carries on.
	CancelPause(ctx context.Context, runID uuid.UUID, attempt int) (bool, error)
	// BeginResume moves a paused run to running on its next attempt, and
	// reports whether this caller won — BeginRetry's compare-and-set, from
	// paused.
	BeginResume(ctx context.Context, runID uuid.UUID, attempt int) (bool, error)
	GetByID(ctx context.Context, id uuid.UUID) (*model.BlogRun, error)
	ListByOrg(ctx context.Context, orgID uuid.UUID, params model.PaginationParams) (*model.PaginatedResponse[model.BlogRun], error)
	// ListByAgent lists the runs attributed to agentID. includeUnowned adds
	// runs with no agent, which predate attribution. A nil agentID with
	// includeUnowned lists only those.
	ListByAgent(ctx context.Context, orgID uuid.UUID, agentID *uuid.UUID, includeUnowned bool, params model.PaginationParams) (*model.PaginatedResponse[model.BlogRun], error)
	// Delete removes a run. Its articles go with it via ON DELETE CASCADE.
	Delete(ctx context.Context, id uuid.UUID) error

	CreateArticles(ctx context.Context, articles []model.BlogArticle) error
	ListArticlesByRun(ctx context.Context, runID uuid.UUID) ([]model.BlogArticle, error)
	GetArticle(ctx context.Context, id uuid.UUID) (*model.BlogArticle, error)
	// UpdateArticleCover writes a regenerated cover onto one article.
	UpdateArticleCover(ctx context.Context, articleID uuid.UUID, coverURL, prompt string, meta model.CoverImageMeta) error
	// UpdateArticleImageRedraw records what the article's last Redraw images did.
	UpdateArticleImageRedraw(ctx context.Context, articleID uuid.UUID, redraw model.ImageRedraw) error
	// UpdateArticleBody stores a redrawn article's markdown and the HTML it renders to.
	UpdateArticleBody(ctx context.Context, articleID uuid.UUID, markdown, html string) error
	// ClaimArticleResend marks a Resend to OpsAPI of the article as in flight.
	// False when another resend holds the claim and it is younger than
	// staleAfter (an older one was abandoned by a pod that died).
	ClaimArticleResend(ctx context.Context, articleID uuid.UUID, staleAfter time.Duration) (bool, error)
	// FinishArticleResend records a resend's outcome and releases the claim.
	// post, when set, is the CMS post the article now has.
	FinishArticleResend(ctx context.Context, articleID uuid.UUID, rec model.ArticleResend, post *model.BlogArticlePost) error
	// UpdateArticles writes the run's lightweight per-article summaries, so a
	// brief can be persisted without a full terminal Update racing the step
	// trace.
	UpdateArticles(ctx context.Context, runID uuid.UUID, attempt int, articles []model.BlogRunArticle) error
	// MarkArticlesPosted records where each article landed in the CMS, after a
	// publish has already succeeded.
	MarkArticlesPosted(ctx context.Context, posts []model.BlogArticlePost) error
	// MarkArticlesInInsights records which JobShout.com Insights item each
	// article was filed as, so a retry does not file it twice.
	MarkArticlesInInsights(ctx context.Context, items []model.BlogArticleInsights) error
	// DeleteArticlesByRun clears a run's articles so a retry cannot leave the
	// previous attempt's output alongside the new one.
	DeleteArticlesByRun(ctx context.Context, runID uuid.UUID) error

	// RecentTopics lists the topics this org has published articles about since
	// the given time, most recent first.
	//
	// It exists for topic discovery: a daily schedule that proposes whatever is
	// trending will keep proposing the same story for as long as it trends, and
	// this is how that gets filtered. Added with the schema it depends on
	// (migration 022 creates the supporting index) rather than left to the
	// feature that will consume it.
	// audience scopes the answer to one reader — "" is the default developer
	// profile. Two schedules writing for different readers are meant to cover
	// the same subject; without this they lock each other out for a fortnight.
	RecentTopics(ctx context.Context, orgID uuid.UUID, since time.Time, audience string) ([]string, error)
	// WriterTopics lists what one writer agent has covered since the given
	// time: the topics its runs chose and the titles its articles went out
	// under, most recent first, at most limit. A writer set up for one website
	// and run daily covers a handful of focus areas, so the org's fortnight
	// is not enough to stop it repeating itself on that site.
	WriterTopics(ctx context.Context, orgID, agentID uuid.UUID, since time.Time, limit int) ([]string, error)
	// TouchHeartbeat records that this process is still writing the run, so the
	// orphan reconciler does not fail a healthy long LLM call.
	//
	// It reports whether the run is still running (or pausing: finishing its
	// article) on the given attempt. False
	// means it was cancelled or retried — possibly from another replica — and
	// the caller no longer owns it.
	TouchHeartbeat(ctx context.Context, runID uuid.UUID, attempt int) (bool, error)
	// ListStaleRunning returns in-flight runs whose last heartbeat (or start)
	// is before before. The reconciler fails these; it does not restart them.
	ListStaleRunning(ctx context.Context, before time.Time) ([]*model.BlogRun, error)
	// SetNextPublish sets when a run's failed publish is tried again; nil for
	// never. Only while the row is still on attempt.
	SetNextPublish(ctx context.Context, runID uuid.UUID, attempt int, at *time.Time) error
	// ClaimPublishRetry takes one completed, unpublished run whose next publish
	// is due and that has had fewer than maxRetries, counting this try. It is
	// not offered again until lease has passed. Nil when none is due.
	ClaimPublishRetry(ctx context.Context, lease time.Duration, maxRetries int) (*model.BlogRun, error)
}

type blogRepository struct {
	pool *pgxpool.Pool
}

// NewBlogRepository creates a BlogRepository backed by pgxpool.
func NewBlogRepository(pool *pgxpool.Pool) BlogRepository {
	return &blogRepository{pool: pool}
}

// blogRunColumns is the shared SELECT list so the row scanners cannot drift.
const blogRunColumns = `
	id, org_id, agent_id, triggered_by, source, status, topics, briefs, model,
	cms_namespace, articles, steps, error_message,
	started_at, heartbeat_at, completed_at, published_at, created_at, options,
	insights_published_at, attempt, next_publish_at, publish_retries`

// scanBlogRun reads one row in blogRunColumns order.
func scanBlogRun(row pgx.Row) (*model.BlogRun, error) {
	run := &model.BlogRun{}
	var topicsRaw, briefsRaw, articlesRaw, stepsRaw, optionsRaw []byte
	err := row.Scan(
		&run.ID, &run.OrgID, &run.AgentID, &run.TriggeredBy, &run.Source, &run.Status,
		&topicsRaw, &briefsRaw, &run.Model, &run.CMSNamespace,
		&articlesRaw, &stepsRaw, &run.ErrorMessage,
		&run.StartedAt, &run.HeartbeatAt, &run.CompletedAt, &run.PublishedAt, &run.CreatedAt,
		&optionsRaw, &run.InsightsPublishedAt, &run.Attempt, &run.NextPublishAt, &run.PublishRetries,
	)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(topicsRaw, &run.Topics)
	_ = json.Unmarshal(briefsRaw, &run.Briefs)
	_ = json.Unmarshal(articlesRaw, &run.Articles)
	_ = json.Unmarshal(stepsRaw, &run.Steps)
	_ = json.Unmarshal(optionsRaw, &run.Options)

	// Migration 022 backfills briefs for rows that predate the column, but a
	// run created between that migration running and this code deploying — or
	// one written by an older instance during a rolling deploy — can still
	// arrive with topics and no briefs. Deriving them here means no caller ever
	// has to handle a run with an empty brief list.
	if len(run.Briefs) == 0 && len(run.Topics) > 0 {
		run.Briefs = make([]model.BlogBrief, 0, len(run.Topics))
		for _, t := range run.Topics {
			run.Briefs = append(run.Briefs, model.BlogBrief{Topic: t})
		}
	}
	return run, nil
}

// blogArticleColumns pairs with scanBlogArticle, for the same reason
// blogRunColumns pairs with scanBlogRun.
const blogArticleColumns = `
	id, run_id, org_id, topic, title, slug, path, references_json, markdown, html,
	post_uuid, post_status, posted_at, word_count, created_at,
	cover_image_url, cover_image_prompt, cover_image_meta,
	insights_item_id, insights_slug, insights_status, insights_posted_at, audience, industry, image_redraw,
	last_resend, tool, blocks, unchecked_figures, seo`

// scanBlogArticle reads one row in blogArticleColumns order.
func scanBlogArticle(row pgx.Row) (*model.BlogArticle, error) {
	var a model.BlogArticle
	// title is nullable: articles written before it existed whose markdown had
	// no H1 for the backfill to find have none.
	var title *string
	var referencesRaw []byte
	// The cover columns are nullable: every article written before image
	// generation existed has none, and so does every run in an environment that
	// leaves cover images switched off.
	var coverURL, coverPrompt *string
	var coverMetaRaw []byte
	// audience/industry are nullable: every article written before readers
	// existed is a developer piece, which the audience package spells as empty.
	var aud, industry *string
	var redrawRaw, resendRaw, toolRaw, blocksRaw, figuresRaw, seoRaw []byte
	err := row.Scan(
		&a.ID, &a.RunID, &a.OrgID, &a.Topic, &title, &a.Slug, &a.Path, &referencesRaw,
		&a.Markdown, &a.HTML,
		&a.PostUUID, &a.PostStatus, &a.PostedAt, &a.WordCount, &a.CreatedAt,
		&coverURL, &coverPrompt, &coverMetaRaw,
		&a.InsightsItemID, &a.InsightsSlug, &a.InsightsStatus, &a.InsightsPostedAt, &aud, &industry, &redrawRaw,
		&resendRaw, &toolRaw, &blocksRaw, &figuresRaw, &seoRaw,
	)
	if err != nil {
		return nil, err
	}
	if aud != nil {
		a.Audience = *aud
	}
	if industry != nil {
		a.Industry = *industry
	}
	if title != nil {
		a.Title = *title
	}
	if coverURL != nil {
		a.CoverImageURL = *coverURL
	}
	if coverPrompt != nil {
		a.CoverImagePrompt = *coverPrompt
	}
	// Ignored on error, like references above: a malformed meta blob costs the
	// seed, not the article.
	_ = json.Unmarshal(coverMetaRaw, &a.CoverImageMeta)
	if len(redrawRaw) > 0 {
		var rd model.ImageRedraw
		if json.Unmarshal(redrawRaw, &rd) == nil {
			a.ImageRedraw = &rd
		}
	}
	if len(resendRaw) > 0 {
		var rs model.ArticleResend
		if json.Unmarshal(resendRaw, &rs) == nil {
			a.LastResend = &rs
		}
	}
	// Ignored on error, like the others: a malformed list costs the blocks'
	// listing, not the article (its HTML already holds their embeds).
	_ = json.Unmarshal(blocksRaw, &a.Blocks)
	_ = json.Unmarshal(figuresRaw, &a.UncheckedFigures)
	_ = json.Unmarshal(seoRaw, &a.SEO)
	// A calculator stored only as `tool` (a pod on the version before blocks
	// wrote it during a rollout) is the block the [[opsapi-tool]] line names.
	if len(a.Blocks) == 0 && len(toolRaw) > 0 {
		var b model.ArticleBlock
		if json.Unmarshal(toolRaw, &b) == nil && b.FormUUID != "" {
			b.Key, b.Kind, b.Status = model.LegacyToolKey, "calculator", model.BlockBuilt
			a.Blocks = []model.ArticleBlock{b}
		}
	}
	// Fall back to the topic so the UI always has something to show, matching
	// what articleTitle did when the title was derived on every read.
	if a.Title == "" {
		a.Title = a.Topic
	}
	_ = json.Unmarshal(referencesRaw, &a.References)
	if a.References == nil {
		a.References = []model.BlogReference{}
	}
	return &a, nil
}

func (r *blogRepository) Create(ctx context.Context, run *model.BlogRun) error {
	topicsJSON, _ := json.Marshal(run.Topics)
	briefsJSON, _ := json.Marshal(run.Briefs)
	articlesJSON, _ := json.Marshal(run.Articles)
	stepsJSON, _ := json.Marshal(run.Steps)
	optionsJSON, _ := json.Marshal(run.Options)

	const sql = `
		INSERT INTO blog_runs
		    (id, org_id, agent_id, triggered_by, source, status, topics, briefs, model, articles, steps, started_at, heartbeat_at, created_at, options)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$12, NOW(), $13)
		RETURNING created_at, attempt`

	return r.pool.QueryRow(ctx, sql,
		run.ID, run.OrgID, run.AgentID, run.TriggeredBy, run.Source, run.Status,
		topicsJSON, briefsJSON, run.Model, articlesJSON, stepsJSON, run.StartedAt, optionsJSON,
	).Scan(&run.CreatedAt, &run.Attempt)
}

func (r *blogRepository) Update(ctx context.Context, run *model.BlogRun) error {
	articlesJSON, _ := json.Marshal(run.Articles)
	stepsJSON, _ := json.Marshal(run.Steps)

	const sql = `
		UPDATE blog_runs SET
		    status        = $2,
		    cms_namespace = $3,
		    articles      = $4,
		    steps         = $5,
		    error_message = $6,
		    completed_at  = $7,
		    published_at  = $8,
		    insights_published_at = $9
		WHERE id = $1 AND attempt = $10`

	_, err := r.pool.Exec(ctx, sql,
		run.ID, run.Status, run.CMSNamespace,
		articlesJSON, stepsJSON, run.ErrorMessage, run.CompletedAt, run.PublishedAt,
		run.InsightsPublishedAt, run.Attempt,
	)
	if err != nil {
		return fmt.Errorf("blog_repo: update: %w", err)
	}
	return nil
}

func (r *blogRepository) UpdateArticles(ctx context.Context, runID uuid.UUID, attempt int, articles []model.BlogRunArticle) error {
	if articles == nil {
		articles = []model.BlogRunArticle{}
	}
	articlesJSON, err := json.Marshal(articles)
	if err != nil {
		return fmt.Errorf("blog_repo: marshal articles: %w", err)
	}
	_, err = r.pool.Exec(ctx, `UPDATE blog_runs SET articles = $2 WHERE id = $1 AND attempt = $3`, runID, articlesJSON, attempt)
	if err != nil {
		return fmt.Errorf("blog_repo: update articles: %w", err)
	}
	return nil
}

func (r *blogRepository) UpdateSteps(ctx context.Context, runID uuid.UUID, attempt int, steps []model.BlogStep) error {
	stepsJSON, _ := json.Marshal(steps)
	_, err := r.pool.Exec(ctx, `UPDATE blog_runs SET steps = $2 WHERE id = $1 AND attempt = $3`, runID, stepsJSON, attempt)
	if err != nil {
		return fmt.Errorf("blog_repo: update steps: %w", err)
	}
	return nil
}

func (r *blogRepository) UpdateBriefs(
	ctx context.Context, runID uuid.UUID, attempt int, briefs []model.BlogBrief, topics []string,
) error {
	briefsJSON, err := json.Marshal(briefs)
	if err != nil {
		return fmt.Errorf("blog_repo: marshal briefs: %w", err)
	}
	topicsJSON, err := json.Marshal(topics)
	if err != nil {
		return fmt.Errorf("blog_repo: marshal topics: %w", err)
	}

	// Both columns move together: topics is the topic-only projection of
	// briefs, and letting them disagree would give the legacy readers a
	// different answer than the current ones.
	const sql = `UPDATE blog_runs SET briefs = $2, topics = $3 WHERE id = $1 AND attempt = $4`
	if _, err := r.pool.Exec(ctx, sql, runID, briefsJSON, topicsJSON, attempt); err != nil {
		return fmt.Errorf("blog_repo: update briefs: %w", err)
	}
	return nil
}

func (r *blogRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.BlogRun, error) {
	sql := `SELECT ` + blogRunColumns + ` FROM blog_runs WHERE id = $1`
	run, err := scanBlogRun(r.pool.QueryRow(ctx, sql, id))
	if err != nil {
		return nil, fmt.Errorf("blog_repo: get: %w", err)
	}
	return run, nil
}

func (r *blogRepository) Delete(ctx context.Context, id uuid.UUID) error {
	// blog_articles.run_id is ON DELETE CASCADE, so the bodies go with the run.
	tag, err := r.pool.Exec(ctx, `DELETE FROM blog_runs WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("blog_repo: delete run: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("blog_repo: run not found")
	}
	return nil
}

func (r *blogRepository) DeleteArticlesByRun(ctx context.Context, runID uuid.UUID) error {
	if _, err := r.pool.Exec(ctx, `DELETE FROM blog_articles WHERE run_id = $1`, runID); err != nil {
		return fmt.Errorf("blog_repo: delete articles: %w", err)
	}
	return nil
}

func (r *blogRepository) ListByOrg(ctx context.Context, orgID uuid.UUID, params model.PaginationParams) (*model.PaginatedResponse[model.BlogRun], error) {
	params.Normalize()

	var total int
	if err := r.pool.QueryRow(ctx, "SELECT COUNT(*) FROM blog_runs WHERE org_id = $1", orgID).Scan(&total); err != nil {
		return nil, fmt.Errorf("blog_repo: count: %w", err)
	}

	sql := `SELECT ` + blogRunColumns + `
		FROM blog_runs WHERE org_id = $1
		ORDER BY created_at DESC LIMIT $2 OFFSET $3`

	rows, err := r.pool.Query(ctx, sql, orgID, params.PerPage, params.Offset())
	if err != nil {
		return nil, fmt.Errorf("blog_repo: list: %w", err)
	}
	defer rows.Close()

	runs := make([]model.BlogRun, 0)
	for rows.Next() {
		run, err := scanBlogRun(rows)
		if err != nil {
			return nil, fmt.Errorf("blog_repo: scan: %w", err)
		}
		runs = append(runs, *run)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := r.fillArticleCards(ctx, runs); err != nil {
		return nil, err
	}
	totalPages := (total + params.PerPage - 1) / params.PerPage
	return &model.PaginatedResponse[model.BlogRun]{
		Data: runs, Total: total, Page: params.Page, PerPage: params.PerPage, TotalPages: totalPages,
	}, nil
}

// fillArticleCards adds each listed article's opening lines and cover, read
// from blog_articles in one query, so the Outputs cards aren't empty boxes.
func (r *blogRepository) fillArticleCards(ctx context.Context, runs []model.BlogRun) error {
	ids := []uuid.UUID{}
	for _, run := range runs {
		if len(run.Articles) > 0 {
			ids = append(ids, run.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := r.pool.Query(ctx, `SELECT id, COALESCE(cover_image_url, ''), left(markdown, 1500)
		FROM blog_articles WHERE run_id = ANY($1)`, ids)
	if err != nil {
		return fmt.Errorf("blog_repo: article cards: %w", err)
	}
	defer rows.Close()
	type card struct{ cover, excerpt string }
	cards := map[uuid.UUID]card{}
	for rows.Next() {
		var id uuid.UUID
		var cover, md string
		if err := rows.Scan(&id, &cover, &md); err != nil {
			return err
		}
		cards[id] = card{cover: cover, excerpt: markdownExcerpt(md, 220)}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range runs {
		for j := range runs[i].Articles {
			if c, ok := cards[runs[i].Articles[j].ID]; ok {
				runs[i].Articles[j].Excerpt = c.excerpt
				runs[i].Articles[j].CoverImageURL = c.cover
			}
		}
	}
	return nil
}

func (r *blogRepository) ListByAgent(ctx context.Context, orgID uuid.UUID, agentID *uuid.UUID, includeUnowned bool, params model.PaginationParams) (*model.PaginatedResponse[model.BlogRun], error) {
	params.Normalize()

	// $2 may be NULL: "agent_id = NULL" matches nothing, leaving the unowned
	// clause to decide.
	const where = `org_id = $1 AND (agent_id = $2 OR ($3 AND agent_id IS NULL))`

	var total int
	if err := r.pool.QueryRow(ctx, "SELECT COUNT(*) FROM blog_runs WHERE "+where,
		orgID, agentID, includeUnowned).Scan(&total); err != nil {
		return nil, fmt.Errorf("blog_repo: count by agent: %w", err)
	}

	rows, err := r.pool.Query(ctx, `SELECT `+blogRunColumns+`
		FROM blog_runs WHERE `+where+`
		ORDER BY created_at DESC LIMIT $4 OFFSET $5`,
		orgID, agentID, includeUnowned, params.PerPage, params.Offset())
	if err != nil {
		return nil, fmt.Errorf("blog_repo: list by agent: %w", err)
	}
	defer rows.Close()

	runs := make([]model.BlogRun, 0)
	for rows.Next() {
		run, err := scanBlogRun(rows)
		if err != nil {
			return nil, fmt.Errorf("blog_repo: scan: %w", err)
		}
		runs = append(runs, *run)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := r.fillArticleCards(ctx, runs); err != nil {
		return nil, err
	}
	totalPages := (total + params.PerPage - 1) / params.PerPage
	return &model.PaginatedResponse[model.BlogRun]{
		Data: runs, Total: total, Page: params.Page, PerPage: params.PerPage, TotalPages: totalPages,
	}, nil
}

func (r *blogRepository) CreateArticles(ctx context.Context, articles []model.BlogArticle) error {
	if len(articles) == 0 {
		return nil
	}

	batch := &pgx.Batch{}
	const sql = `
		INSERT INTO blog_articles
		    (id, run_id, org_id, topic, title, slug, path, references_json, markdown, html, word_count,
		     cover_image_url, cover_image_prompt, cover_image_meta, audience, industry, blocks, unchecked_figures, seo,
		     created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19, NOW())`
	for _, a := range articles {
		refsJSON, err := json.Marshal(a.References)
		if err != nil {
			return fmt.Errorf("blog_repo: marshal references for %q: %w", a.Slug, err)
		}
		coverJSON, err := json.Marshal(a.CoverImageMeta)
		if err != nil {
			return fmt.Errorf("blog_repo: marshal cover image meta for %q: %w", a.Slug, err)
		}
		// NULL, not JSON null, for an article without them.
		var blocksJSON, figuresJSON, seoJSON []byte
		if a.SEO != (model.ArticleSEO{}) {
			if seoJSON, err = json.Marshal(a.SEO); err != nil {
				return fmt.Errorf("blog_repo: marshal seo for %q: %w", a.Slug, err)
			}
		}
		if len(a.Blocks) > 0 {
			if blocksJSON, err = json.Marshal(a.Blocks); err != nil {
				return fmt.Errorf("blog_repo: marshal blocks for %q: %w", a.Slug, err)
			}
		}
		if len(a.UncheckedFigures) > 0 {
			if figuresJSON, err = json.Marshal(a.UncheckedFigures); err != nil {
				return fmt.Errorf("blog_repo: marshal figures for %q: %w", a.Slug, err)
			}
		}
		batch.Queue(sql, a.ID, a.RunID, a.OrgID, a.Topic, a.Title, a.Slug, a.Path,
			refsJSON, a.Markdown, a.HTML, a.WordCount,
			a.CoverImageURL, a.CoverImagePrompt, coverJSON, a.Audience, a.Industry, blocksJSON, figuresJSON, seoJSON)
	}

	br := r.pool.SendBatch(ctx, batch)
	defer br.Close()
	for range articles {
		if _, err := br.Exec(); err != nil {
			return fmt.Errorf("blog_repo: insert article: %w", err)
		}
	}
	return nil
}

func (r *blogRepository) ListArticlesByRun(ctx context.Context, runID uuid.UUID) ([]model.BlogArticle, error) {
	sql := `SELECT ` + blogArticleColumns + `
		FROM blog_articles WHERE run_id = $1 ORDER BY created_at ASC`

	rows, err := r.pool.Query(ctx, sql, runID)
	if err != nil {
		return nil, fmt.Errorf("blog_repo: list articles: %w", err)
	}
	defer rows.Close()

	articles := make([]model.BlogArticle, 0)
	for rows.Next() {
		a, err := scanBlogArticle(rows)
		if err != nil {
			return nil, fmt.Errorf("blog_repo: scan article: %w", err)
		}
		articles = append(articles, *a)
	}
	return articles, rows.Err()
}

func (r *blogRepository) GetArticle(ctx context.Context, id uuid.UUID) (*model.BlogArticle, error) {
	sql := `SELECT ` + blogArticleColumns + ` FROM blog_articles WHERE id = $1`

	a, err := scanBlogArticle(r.pool.QueryRow(ctx, sql, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("blog_repo: get article: %w", err)
	}
	return a, nil
}

func (r *blogRepository) UpdateArticleCover(ctx context.Context, articleID uuid.UUID, coverURL, prompt string, meta model.CoverImageMeta) error {
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("blog_repo: encode cover meta: %w", err)
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE blog_articles
		SET cover_image_url = $2, cover_image_prompt = $3, cover_image_meta = $4
		WHERE id = $1`, articleID, coverURL, prompt, metaJSON)
	if err != nil {
		return fmt.Errorf("blog_repo: update article cover: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("blog_repo: update article cover: article %s not found", articleID)
	}
	return nil
}

func (r *blogRepository) UpdateArticleImageRedraw(ctx context.Context, articleID uuid.UUID, redraw model.ImageRedraw) error {
	raw, err := json.Marshal(redraw)
	if err != nil {
		return fmt.Errorf("blog_repo: encode image redraw: %w", err)
	}
	if _, err := r.pool.Exec(ctx, `UPDATE blog_articles SET image_redraw = $2 WHERE id = $1`, articleID, raw); err != nil {
		return fmt.Errorf("blog_repo: update article image redraw: %w", err)
	}
	return nil
}

func (r *blogRepository) ClaimArticleResend(ctx context.Context, articleID uuid.UUID, staleAfter time.Duration) (bool, error) {
	// One conditional UPDATE is the lock: of two concurrent claims, Postgres
	// lets exactly one see the column NULL (or stale) and set it.
	tag, err := r.pool.Exec(ctx, `
		UPDATE blog_articles SET resend_started_at = NOW()
		WHERE id = $1
		  AND (resend_started_at IS NULL OR resend_started_at < NOW() - make_interval(secs => $2))`,
		articleID, staleAfter.Seconds())
	if err != nil {
		return false, fmt.Errorf("blog_repo: claim article resend: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (r *blogRepository) FinishArticleResend(
	ctx context.Context, articleID uuid.UUID, rec model.ArticleResend, post *model.BlogArticlePost,
) error {
	raw, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("blog_repo: encode article resend: %w", err)
	}
	var postUUID, postStatus, cover string
	if post != nil {
		postUUID, postStatus, cover = post.PostUUID, post.Status, post.CoverImageURL
	}
	// A new post (the article had none, or the CMS lost it) moves posted_at;
	// an update in place keeps the original filing time.
	_, err = r.pool.Exec(ctx, `
		UPDATE blog_articles SET
		    last_resend       = $2,
		    resend_started_at = NULL,
		    posted_at         = CASE WHEN $3 <> '' AND post_uuid IS DISTINCT FROM $3 THEN NOW() ELSE posted_at END,
		    post_uuid         = COALESCE(NULLIF($3, ''), post_uuid),
		    post_status       = COALESCE(NULLIF($4, ''), post_status),
		    cover_image_url   = COALESCE(NULLIF($5, ''), cover_image_url)
		WHERE id = $1`, articleID, raw, postUUID, postStatus, cover)
	if err != nil {
		return fmt.Errorf("blog_repo: finish article resend: %w", err)
	}
	return nil
}

func (r *blogRepository) UpdateArticleBody(ctx context.Context, articleID uuid.UUID, markdown, html string) error {
	tag, err := r.pool.Exec(ctx, `UPDATE blog_articles SET markdown = $2, html = $3 WHERE id = $1`, articleID, markdown, html)
	if err != nil {
		return fmt.Errorf("blog_repo: update article body: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("blog_repo: update article body: article %s not found", articleID)
	}
	return nil
}

func (r *blogRepository) RecentTopics(ctx context.Context, orgID uuid.UUID, since time.Time, audience string) ([]string, error) {
	// Two sources, unioned, because an article is written minutes after the
	// topic is chosen.
	//
	// blog_articles alone is what a finished piece looks like — but a run that
	// has picked a subject and is still writing it has no article yet, so a
	// second run starting in that window sees nothing and picks the same thing.
	// That is not hypothetical: two runs 44 seconds apart produced the same
	// article during testing. A claimed topic has to count as taken from the
	// moment it is claimed.
	//
	// Failed runs are excluded on purpose. Their subject was attempted and not
	// delivered, so it should be available again rather than locked out for a
	// fortnight by a run that produced nothing.
	//
	// DISTINCT ON collapses repeats of the same topic to its most recent
	// mention, so a subject seen three times contributes one row. The outer
	// ordering is what the caller asked for; the inner one is what DISTINCT ON
	// requires to pick which duplicate survives.
	//
	// Both halves are scoped to one audience. A developer deep dive and a
	// plain-English briefing on the same subject are two different articles and
	// an org running both schedules wants both — so what the developer schedule
	// wrote on Monday must not lock the business schedule out on Tuesday.
	// COALESCE against '' is what makes a pre-audience row read as the default
	// developer profile, which is what it is.
	const sql = `
		SELECT topic FROM (
		    SELECT DISTINCT ON (topic) topic, created_at FROM (
		        SELECT topic, created_at
		        FROM blog_articles
		        WHERE org_id = $1 AND created_at >= $2
		          AND COALESCE(audience, '') = $3

		        UNION ALL

		        SELECT b->>'topic' AS topic, r.created_at
		        FROM blog_runs r, jsonb_array_elements(r.briefs) b
		        WHERE r.org_id = $1
		          AND r.created_at >= $2
		          AND r.status <> 'failed'
		          AND COALESCE(b->>'topic', '') <> ''
		          AND COALESCE(b->>'audience', '') = $3
		    ) all_topics
		    ORDER BY topic, created_at DESC
		) t
		ORDER BY created_at DESC`

	rows, err := r.pool.Query(ctx, sql, orgID, since, audience)
	if err != nil {
		return nil, fmt.Errorf("blog_repo: recent topics: %w", err)
	}
	defer rows.Close()

	topics := make([]string, 0)
	for rows.Next() {
		var topic string
		if err := rows.Scan(&topic); err != nil {
			return nil, fmt.Errorf("blog_repo: scan recent topic: %w", err)
		}
		topics = append(topics, topic)
	}
	return topics, rows.Err()
}

func (r *blogRepository) WriterTopics(ctx context.Context, orgID, agentID uuid.UUID, since time.Time, limit int) ([]string, error) {
	// Failed runs are left out for the reason RecentTopics gives: their
	// subject was never delivered. Titles are included because the title is
	// what a reader of the site saw, and it often differs from the topic.
	const sql = `
		SELECT subject FROM (
		    SELECT DISTINCT ON (lower(subject)) subject, created_at FROM (
		        SELECT b->>'topic' AS subject, r.created_at
		        FROM blog_runs r, jsonb_array_elements(r.briefs) b
		        WHERE r.org_id = $1 AND r.agent_id = $2
		          AND r.created_at >= $3 AND r.status <> 'failed'

		        UNION ALL

		        SELECT a.title AS subject, a.created_at
		        FROM blog_articles a JOIN blog_runs r ON r.id = a.run_id
		        WHERE r.org_id = $1 AND r.agent_id = $2 AND a.created_at >= $3
		    ) s
		    WHERE COALESCE(subject, '') <> ''
		    ORDER BY lower(subject), created_at DESC
		) t
		ORDER BY created_at DESC
		LIMIT $4`

	rows, err := r.pool.Query(ctx, sql, orgID, agentID, since, limit)
	if err != nil {
		return nil, fmt.Errorf("blog_repo: writer topics: %w", err)
	}
	defer rows.Close()

	out := make([]string, 0)
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, fmt.Errorf("blog_repo: scan writer topic: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *blogRepository) TouchHeartbeat(ctx context.Context, runID uuid.UUID, attempt int) (bool, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE blog_runs SET heartbeat_at = NOW()
		 WHERE id = $1 AND attempt = $2 AND status IN ('running', 'pending', 'pausing')`,
		runID, attempt,
	)
	if err != nil {
		return false, fmt.Errorf("blog_repo: heartbeat: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (r *blogRepository) BeginRetry(ctx context.Context, runID uuid.UUID, attempt int) (bool, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE blog_runs SET
		    attempt       = attempt + 1,
		    status        = 'running',
		    started_at    = NOW(),
		    heartbeat_at  = NOW(),
		    completed_at  = NULL,
		    error_message = NULL
		 WHERE id = $1 AND attempt = $2 AND status IN ('failed', 'cancelled')`,
		runID, attempt,
	)
	if err != nil {
		return false, fmt.Errorf("blog_repo: begin retry: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (r *blogRepository) RequestPause(ctx context.Context, runID uuid.UUID, attempt int) (bool, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE blog_runs SET status = 'pausing'
		 WHERE id = $1 AND attempt = $2 AND status IN ('running', 'pending')`,
		runID, attempt,
	)
	if err != nil {
		return false, fmt.Errorf("blog_repo: request pause: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (r *blogRepository) FinishPause(ctx context.Context, runID uuid.UUID, attempt int, steps []model.BlogStep) (bool, error) {
	stepsJSON, _ := json.Marshal(steps)
	tag, err := r.pool.Exec(ctx,
		`UPDATE blog_runs SET status = 'paused', steps = $3, heartbeat_at = NOW()
		 WHERE id = $1 AND attempt = $2 AND status = 'pausing'`,
		runID, attempt, stepsJSON,
	)
	if err != nil {
		return false, fmt.Errorf("blog_repo: finish pause: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (r *blogRepository) CancelPause(ctx context.Context, runID uuid.UUID, attempt int) (bool, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE blog_runs SET status = 'running'
		 WHERE id = $1 AND attempt = $2 AND status = 'pausing'`,
		runID, attempt,
	)
	if err != nil {
		return false, fmt.Errorf("blog_repo: cancel pause: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (r *blogRepository) BeginResume(ctx context.Context, runID uuid.UUID, attempt int) (bool, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE blog_runs SET
		    attempt       = attempt + 1,
		    status        = 'running',
		    heartbeat_at  = NOW(),
		    completed_at  = NULL,
		    error_message = NULL
		 WHERE id = $1 AND attempt = $2 AND status = 'paused'`,
		runID, attempt,
	)
	if err != nil {
		return false, fmt.Errorf("blog_repo: begin resume: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (r *blogRepository) SetNextPublish(ctx context.Context, runID uuid.UUID, attempt int, at *time.Time) error {
	if _, err := r.pool.Exec(ctx,
		`UPDATE blog_runs SET next_publish_at = $3 WHERE id = $1 AND attempt = $2`, runID, attempt, at,
	); err != nil {
		return fmt.Errorf("blog_repo: set next publish: %w", err)
	}
	return nil
}

func (r *blogRepository) ClaimPublishRetry(ctx context.Context, lease time.Duration, maxRetries int) (*model.BlogRun, error) {
	// SKIP LOCKED: replicas ticking together take different runs, or none.
	sql := `UPDATE blog_runs SET
		    next_publish_at = NOW() + make_interval(secs => $1),
		    publish_retries = publish_retries + 1
		WHERE id = (
		    SELECT id FROM blog_runs
		    WHERE next_publish_at <= NOW() AND status = 'completed'
		      AND published_at IS NULL AND publish_retries < $2
		    ORDER BY next_publish_at LIMIT 1
		    FOR UPDATE SKIP LOCKED
		)
		RETURNING ` + blogRunColumns
	run, err := scanBlogRun(r.pool.QueryRow(ctx, sql, lease.Seconds(), maxRetries))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("blog_repo: claim publish retry: %w", err)
	}
	return run, nil
}

func (r *blogRepository) ListStaleRunning(ctx context.Context, before time.Time) ([]*model.BlogRun, error) {
	sql := `SELECT ` + blogRunColumns + `
		FROM blog_runs
		WHERE status IN ('running', 'pending', 'pausing')
		  AND COALESCE(heartbeat_at, started_at, created_at) < $1
		ORDER BY created_at
		LIMIT 50`
	rows, err := r.pool.Query(ctx, sql, before)
	if err != nil {
		return nil, fmt.Errorf("blog_repo: list stale running: %w", err)
	}
	defer rows.Close()

	out := make([]*model.BlogRun, 0)
	for rows.Next() {
		run, err := scanBlogRun(rows)
		if err != nil {
			return nil, fmt.Errorf("blog_repo: scan stale running: %w", err)
		}
		out = append(out, run)
	}
	return out, rows.Err()
}

func (r *blogRepository) MarkArticlesPosted(ctx context.Context, posts []model.BlogArticlePost) error {
	if len(posts) == 0 {
		return nil
	}

	batch := &pgx.Batch{}
	// cover_image_url is updated only when a non-empty one is supplied (a cover
	// backfilled at publish time); an empty value leaves the stored cover as is.
	const sql = `
		UPDATE blog_articles
		SET post_uuid = $2, post_status = $3, posted_at = NOW(),
		    cover_image_url = COALESCE(NULLIF($4, ''), cover_image_url)
		WHERE id = $1`
	for _, p := range posts {
		batch.Queue(sql, p.ArticleID, p.PostUUID, p.Status, p.CoverImageURL)
	}

	br := r.pool.SendBatch(ctx, batch)
	defer br.Close()
	for range posts {
		if _, err := br.Exec(); err != nil {
			return fmt.Errorf("blog_repo: mark article posted: %w", err)
		}
	}
	return nil
}

func (r *blogRepository) MarkArticlesInInsights(ctx context.Context, items []model.BlogArticleInsights) error {
	if len(items) == 0 {
		return nil
	}

	batch := &pgx.Batch{}
	const sql = `
		UPDATE blog_articles
		SET insights_item_id = $2, insights_slug = $3, insights_status = $4, insights_posted_at = NOW()
		WHERE id = $1`
	for _, it := range items {
		batch.Queue(sql, it.ArticleID, it.ItemID, it.Slug, it.Status)
	}

	br := r.pool.SendBatch(ctx, batch)
	defer br.Close()
	for range items {
		if _, err := br.Exec(); err != nil {
			return fmt.Errorf("blog_repo: mark article in insights: %w", err)
		}
	}
	return nil
}
