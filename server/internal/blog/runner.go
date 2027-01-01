// Package blog implements JobShout's automated article pipeline:
// research → plan → draft → review → revise → render to HTML → post to the
// opsapi CMS as a draft.
//
// The writing itself is agentic: the Research Agent finds and verifies sources,
// the model chooses the article's title and structure from what that research
// found, and it then critiques and revises its own draft. What is *not* left to
// the model is the sequence. Research always happens, citations are always
// resolved against sources that were actually retrieved, and the CMS request is
// always built by this package — those are guarantees the pipeline makes about
// its output, and a guarantee a model can decide to skip is not one. So the
// model decides what to say and the pipeline decides what must be true of it.
//
// It is presented in the product as the built-in "Article Writer" agent, and
// commissions the built-in "Research Agent" for the sources it writes from.
//
// Generation and publishing are deliberately separate. Generation needs no
// opsapi credentials and never leaves this system, so an article can be written
// and reviewed in the UI before anyone decides to send it. Publishing creates
// drafts, never live posts — the CMS is where a human approves the thing.
package blog

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/audience"
	"github.com/jobshout/server/internal/imagegen"
	"github.com/jobshout/server/internal/integration/adapters/opsapi"
	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/research"
)

// Config captures what the Runner needs. Populated from *config.Config in main.go.
type Config struct {
	// ContentDir is the directory the markdown filename is recorded under. It
	// no longer maps to a checkout — it survives as the article's stable,
	// human-readable identity in the UI and in blog_articles.path.
	ContentDir string
	// AuthorName is the byline attached to posts created in the CMS.
	AuthorName string
	// PublicBaseURL is this ring's public origin (e.g. https://int.jobshout.co.uk).
	// Cover images are stored as relative /api/v1/images/file/… paths; opsapi's
	// Featured image field needs an absolute URL a browser can load, so Publish
	// prefixes relative covers with this base. Empty means covers are omitted
	// from the CMS payload rather than sending a path another host cannot resolve.
	PublicBaseURL string
	// CoverStyle is what an article's cover is: CoverStyleDiagram (the
	// default — the article's idea drawn as a diagram, no GPU) or
	// CoverStylePicture (a generated picture from the image service).
	CoverStyle string
	// CoverStylePreset replaces the built-in art style sentence of a picture
	// cover (COVER_STYLE_PRESET), e.g. "flat illustration, warm colours, soft
	// lighting, space on the left for a title". Empty keeps the house style.
	CoverStylePreset string
	// Model is the LLM used for writing — planning, drafting, reviewing,
	// revising and expanding. Empty means the provider's default.
	//
	// It is deliberately separate from the model research uses. Research makes
	// many short structured calls where speed compounds across a run; writing
	// makes a few long ones where prose quality and instruction-following
	// decide whether the article is worth publishing. A per-request Model on
	// GenerateRequest still overrides this.
	Model string

	// ProseModel and StructuredModel split Model along the line that measurement
	// found actually separates models, rather than along the pipeline's own
	// stage names.
	//
	// Benchmarking two local models over three runs each produced a clean
	// inversion: the better writer produced noticeably better prose — a concrete
	// opening, diagrams placed where they were discussed, a genuinely useful
	// section on trade-offs — while failing to return parseable JSON on two of
	// six structured calls, where the other model went six for six. Prose
	// quality and JSON reliability are simply not the same skill, and one
	// setting could not express that.
	//
	// Both default to Model, so leaving them unset keeps the previous behaviour
	// exactly. Diagrams are not a third setting because they are not a third
	// call: the draft writes prose and diagrams together, and splitting them
	// would break the requirement that a diagram agree with the text around it.
	ProseModel      string
	StructuredModel string

	// ProseNumCtx is the context window asked for on prose calls, in tokens.
	// Zero leaves it to the LLM client. See config.BlogProseNumCtx.
	ProseNumCtx int

	// Provider is the LLM provider the server was started with (LLM_PROVIDER).
	// Model, ProseModel and StructuredModel name models on that provider, so
	// they apply only while a run uses it; a run on another provider falls
	// back to that provider's own default model instead.
	Provider string
}

// CMSPublisher is the slice of the opsapi client this package uses. Declared
// here, where it is consumed, so tests can substitute a fake without reaching
// for the HTTP layer.
type CMSPublisher interface {
	CreatePost(ctx context.Context, req opsapi.CreatePostRequest) (*opsapi.Post, error)
	Namespace() string
}

// GenerateRequest is the user-facing input.
type GenerateRequest struct {
	// OrgID scopes the research the pipeline commissions, so a run is
	// attributed to the right organization's Research Agent.
	OrgID uuid.UUID
	// RunID is the run being written. Images drawn for its articles are
	// linked to it. Nil when the caller has no run.
	RunID       *uuid.UUID
	Briefs      []model.BlogBrief `json:"briefs"`
	Model       string            `json:"model,omitempty"`        // optional override for the LLM
	MaxArticles int               `json:"max_articles,omitempty"` // safety cap; 0 = no cap below hard limit

	// AgentProseModel and AgentStructuredModel are what the org configured on
	// the Article Writer agent itself, in the UI.
	//
	// They are filled in by the caller that knows about agents rather than read
	// here, because this package deliberately knows nothing about the agent
	// registry — it is handed a request and writes an article.
	//
	// These sit between the per-run override and the server's environment
	// settings: a model chosen for this one run beats the agent's standing
	// choice, and the agent's standing choice beats what the server was started
	// with. Until this existed the UI's model picker saved a value nothing ever
	// read, which is worse than not offering the control at all.
	AgentProseModel      string
	AgentStructuredModel string
	// AgentProvider is the LLM provider set on the agent ("gemini", "openai").
	// Empty or "auto" keeps the server's provider. The pipeline never calls a
	// provider directly: the choice rides on the context (llm.WithProvider)
	// to the routed client, research included.
	AgentProvider string

	// OnArticle is invoked after each brief is fully written (markdown, HTML,
	// optional cover) so the caller can persist it before the next brief
	// starts. A later failure then cannot throw away work already done.
	OnArticle func(GeneratedArticle) error

	// Paused, when set, is asked before each brief starts. True stops the
	// batch there: the articles already written are returned with ErrPaused
	// joined into the error, and the remaining briefs are left for a later
	// run. The article in progress always finishes first.
	Paused func() bool

	// Forms is the website the run files on, when its articles get
	// interactive blocks: each block is made there as a draft form. Nil
	// writes articles without them (a block a brief asks for is then listed
	// as not built, with why).
	Forms FormsAuthor
	// Blocks is how the writer puts interactive blocks in its posts, and
	// what a block may collect about the reader (writer settings).
	Blocks model.BlockSettings
	// CoverStyle is the writer's own cover style; empty is the ring's.
	CoverStyle string
	// TrustedSources are pages research reads first for every article.
	TrustedSources []string
}

// ErrPaused is in Generate's error when Paused stopped the batch between
// articles. It is not a failure: the briefs not yet written are still to do.
var ErrPaused = errors.New("blog: paused between articles")

// Researcher is the slice of service.ResearchService this package consumes.
// Declared here, where it is used, so blog does not import service — and so a
// test can supply a brief without a network or an LLM.
type Researcher interface {
	Research(ctx context.Context, orgID uuid.UUID, req research.Request, progress research.ProgressFunc) (*research.Brief, error)
}

// Model choice runs through one order of precedence, most specific first:
//
//  1. the model named on this run          — "use this, just now"
//  2. the model set on the agent in the UI  — "this is what this agent uses"
//  3. the matching environment setting      — how the server was started
//  4. BLOG_MODEL, then the provider default
//
// Each step is a narrower statement of intent than the one below it, so the
// more specific answer wins.
func firstNonBlank(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// proseModel is the model for calls that produce article text.
func (r *Runner) proseModel(req GenerateRequest) string {
	if !r.onServerProvider(req) {
		return firstNonBlank(req.Model, req.AgentProseModel)
	}
	return firstNonBlank(req.Model, req.AgentProseModel, r.cfg.ProseModel, r.cfg.Model)
}

// structuredModel is the model for calls that must return JSON.
func (r *Runner) structuredModel(req GenerateRequest) string {
	if !r.onServerProvider(req) {
		return firstNonBlank(req.Model, req.AgentStructuredModel)
	}
	return firstNonBlank(req.Model, req.AgentStructuredModel, r.cfg.StructuredModel, r.cfg.Model)
}

// onServerProvider reports whether the run uses the provider the environment
// models were chosen for. Sending BLOG_PROSE_MODEL (an Ollama tag) to Gemini
// would fail every call.
func (r *Runner) onServerProvider(req GenerateRequest) bool {
	p := llm.NormalizeProvider(req.AgentProvider)
	return p == "" || p == llm.NormalizeProvider(r.cfg.Provider)
}

// HardMaxArticles is the safety ceiling regardless of what the caller asks
// for. One batch of 25 articles is almost certainly a mistake.
const HardMaxArticles = 10

// articleTags is what the CMS draft is filed under: the reader's tags, plus
// the industry when the piece was framed for one.
//
// The industry is lowercased and nothing else — it is free text a person typed,
// and inventing a slugging rule here would only disagree with whatever the CMS
// does with it.
func articleTags(a GeneratedArticle) []string {
	reader := audience.For(a.Audience)
	tags := make([]string, 0, len(reader.Tags)+1)
	tags = append(tags, reader.Tags...)
	if sector := audience.NormalizeIndustry(a.Industry); sector != "" {
		tags = append(tags, strings.ToLower(sector))
	}
	return tags
}

// PostedArticle records where one article landed in the CMS.
type PostedArticle struct {
	// Slug is JobShout's slug for the article, used to match this result back
	// to the article it came from.
	Slug string `json:"slug"`
	// PostUUID is opsapi's identifier — what a user needs to open the draft.
	PostUUID string `json:"post_uuid"`
	// PostSlug is the slug opsapi settled on, which can differ from ours when
	// it had to de-duplicate within the namespace.
	PostSlug string `json:"post_slug"`
	// CoverImageURL is set when a cover was drawn during publish (backfill), so
	// the caller can write it back to the stored article. Empty otherwise.
	CoverImageURL string `json:"cover_image_url,omitempty"`
	Status        string `json:"status"`
}

// PublishResult is returned once articles have been posted to the CMS.
type PublishResult struct {
	Namespace   string          `json:"namespace"`
	Posts       []PostedArticle `json:"posts"`
	PublishedAt time.Time       `json:"published_at"`
}

// ProgressFunc is called as the pipeline moves between steps, so the caller can
// persist a live trace. It must not block for long — it runs inline.
//
// agent names which agent is doing the work, so the trace shows the handover
// between the Research Agent and the Article Writer rather than presenting a
// run as one anonymous process.
//
// A nil ProgressFunc is valid; use report to stay nil-safe.
type ProgressFunc func(stepKey, label, agent string)

func report(p ProgressFunc, stepKey, label, agent string) {
	if p != nil {
		p(stepKey, label, agent)
	}
}

// Runner orchestrates generation and publishing.
type Runner struct {
	cfg      Config
	llm      llm.Client
	cms      CMSPublisher
	research Researcher
	logger   *zap.Logger
	// images draws cover images and in-article illustrations. Nil, or present
	// but disabled, means a run produces text only — which is the default, and
	// a complete article either way.
	images Illustrator
	// covers is the image store covers are verified against before publishing
	// and fallback covers are written to (WithCoverStore).
	covers CoverStore
	// describer writes a cover's alt text from the picture (WithCoverDescriber).
	describer CoverDescriber
	// insights files articles in JobShout.com's Insights hub, a destination
	// beside the CMS. Nil means that destination is not configured.
	insights InsightsPublisher
	// liveInsights publishes straight to readers on jobshout.com — a client
	// for an agent jobshout.com trusts. Nil unless WithLiveInsights was called.
	liveInsights InsightsPublisher
	// clock lets tests inject a deterministic time.
	clock func() time.Time
}

// WithIllustrator enables image generation for runs.
//
// Separate from NewRunner because it is optional and arrived later: every
// existing caller builds a Runner that writes text, and adding a seventh
// positional argument to say "no images" would touch all of them to express a
// default.
func (r *Runner) WithIllustrator(images Illustrator) *Runner {
	r.images = images
	return r
}

// canIllustrate reports whether this run can draw covers or body figures.
func (r *Runner) canIllustrate() bool {
	return r.images != nil && r.images.Enabled()
}

// letteringIllustrator is implemented by the production adapter: whether a
// configured model letters that much text (imagegen.Letters). Test fakes omit
// it, and a working fake is taken to letter anything.
type letteringIllustrator interface {
	Letters(need imagegen.TextNeed) bool
}

// canLetter reports whether a configured image model letters need's text:
// TextLabels for a figure's table or flowchart, TextCaptions for a cover.
func (r *Runner) canLetter(need imagegen.TextNeed) bool {
	if !r.canIllustrate() {
		return false
	}
	if l, ok := r.images.(letteringIllustrator); ok {
		return l.Letters(need)
	}
	return true
}

// canLetterImages reports whether a configured image model can letter a
// figure's labels. Covers can use a model that only captions; comparison
// tables cannot.
func (r *Runner) canLetterImages() bool { return r.canLetter(imagegen.TextLabels) }

// canLetterFigures reports whether in-body labeled figures are worth asking
// for: an image model can letter them, or they can be drawn as vector
// diagrams into the image store, which needs no GPU or key.
func (r *Runner) canLetterFigures() bool {
	return r.canLetterImages() || r.covers != nil
}

// NewRunner wires the Runner with its dependencies. cms may be nil — generation
// still works, and only publishing is refused.
//
// researcher may not be nil. Every article this pipeline produces is written
// from verified sources, so a Runner with nowhere to get them cannot do its
// job — and failing at construction is better than discovering it per-article.
func NewRunner(cfg Config, llmClient llm.Client, cms CMSPublisher, researcher Researcher, logger *zap.Logger) *Runner {
	return &Runner{
		cfg:      cfg,
		llm:      llmClient,
		cms:      cms,
		research: researcher,
		logger:   logger,
		clock:    time.Now,
	}
}

// CanPublish reports whether this Runner can reach the CMS. The API surfaces
// this so the UI can disable the Publish action rather than letting a user
// press a button that is guaranteed to fail.
//
// The nil check is on the interface's dynamic value as well: main.go passes a
// possibly-nil *opsapi.Client, which is a non-nil interface holding a nil
// pointer and would sail past a bare `r.cms != nil`.
func (r *Runner) CanPublish() bool {
	if r == nil || r.cms == nil {
		return false
	}
	if c, ok := r.cms.(*opsapi.Client); ok {
		return c != nil
	}
	return true
}

// PublicBaseURL is this ring's public origin, used to absolutise cover paths
// for opsapi. Empty when covers cannot be shared outside JobShout.
func (r *Runner) PublicBaseURL() string {
	if r == nil {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(r.cfg.PublicBaseURL), "/")
}

// RingCMS is the ring's default CMS publisher (OPSAPI_*), or nil when unset.
// Named destinations from integrations are passed separately to PublishTo.
func (r *Runner) RingCMS() CMSPublisher {
	if r == nil {
		return nil
	}
	return r.cms
}

// CMSNamespace is the namespace publishing targets, or "" when the CMS is not
// configured. Callers use it to record where a run's drafts went.
func (r *Runner) CMSNamespace() string {
	if !r.CanPublish() {
		return ""
	}
	return r.cms.Namespace()
}

// Generate produces markdown for every requested topic, renders each to HTML,
// and returns both. It needs no CMS credentials.
//
// A brief that fails is skipped; remaining briefs still run. The returned
// error is a join of those failures. Zero successes is the only total failure
// (aside from cancel, which stops the rest immediately).
func (r *Runner) Generate(ctx context.Context, req GenerateRequest, progress ProgressFunc) ([]GeneratedArticle, error) {
	if r.llm == nil {
		return nil, fmt.Errorf("blog: llm client is nil")
	}
	if r.research == nil {
		return nil, fmt.Errorf("blog: research is not configured — articles are written from verified sources and there are none available")
	}
	if p := llm.NormalizeProvider(req.AgentProvider); p != "" {
		ctx = llm.WithProvider(ctx, p)
	}

	// Copied field by field rather than passed through, so a blank topic is
	// dropped and the rest is trimmed. Every field of the brief has to be
	// carried here: the reader and the sector decide how the piece is
	// researched, planned, written and reviewed, and dropping them at the door
	// would quietly turn every run back into a developer deep dive.
	briefs := make([]model.BlogBrief, 0, len(req.Briefs))
	for _, b := range req.Briefs {
		if s := strings.TrimSpace(b.Topic); s != "" {
			briefs = append(briefs, model.BlogBrief{
				Topic:    s,
				Context:  strings.TrimSpace(b.Context),
				Audience: strings.TrimSpace(b.Audience),
				Industry: strings.TrimSpace(b.Industry),
				// The writer's house style and content rules. Dropping them
				// here meant no writer_style ever reached a prompt.
				Style: strings.TrimSpace(b.Style),
				Rules: strings.TrimSpace(b.Rules),
				// A discovered topic's trending pages and the run's focus
				// areas keep research on the brief. Dropped here, research
				// started from the topic's wording alone and drifted.
				Seeds: b.Seeds,
				Focus: b.Focus,
				// The interactive blocks the client asked for, each one
				// required, and the website's own form they chose.
				Blocks:   b.Blocks,
				FormUUID: strings.TrimSpace(b.FormUUID),
			})
		}
	}
	if len(briefs) == 0 {
		return nil, fmt.Errorf("blog: at least one topic is required")
	}

	cap := req.MaxArticles
	if cap <= 0 || cap > HardMaxArticles {
		cap = HardMaxArticles
	}
	if len(briefs) > cap {
		r.logger.Warn("blog: truncating briefs to cap",
			zap.Int("requested", len(briefs)),
			zap.Int("cap", cap),
		)
		briefs = briefs[:cap]
	}

	if req.Forms != nil {
		req.Forms = newCheckedForms(req.Forms) // one forms check per run
	}
	articles, err := r.writeArticles(ctx, req, briefs, progress)
	if len(articles) > 0 {
		report(progress, model.BlogStepGenerated,
			fmt.Sprintf("Generated %d article(s)", len(articles)), model.AgentNameArticleWriter)
	}
	if len(articles) == 0 {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("blog: no articles produced")
	}
	return articles, err
}

// Publish creates one CMS post per article: a draft, unless the writer is set
// to publish live (model.PostSettings.Live), which a website opts into on
// purpose. Without it this pipeline decides what gets written, not what a
// public site shows.
//
// A failure part-way leaves the earlier drafts in place, and returns them in
// the result alongside the error. They are drafts, so
// nothing is visible to anyone, and deleting them to "clean up" would throw
// away work the user can simply publish again — the alternative, an
// all-or-nothing rollback, is not something the CMS API offers anyway.
func (r *Runner) Publish(ctx context.Context, orgID uuid.UUID, articles []GeneratedArticle, post model.PostSettings, progress ProgressFunc) (*PublishResult, error) {
	if !r.CanPublish() {
		return nil, fmt.Errorf("blog: publishing is not configured (set OPSAPI_BASE_URL, OPSAPI_API_KEY and OPSAPI_NAMESPACE)")
	}
	return r.PublishTo(ctx, orgID, r.cms, articles, post, progress)
}

// PublishTo files articles in cms rather than the ring's CMS. It is how a
// writer agent configured for its own website — a named opsapi integration —
// reaches that site instead of the one the ring was deployed with.
//
// post is how the writer files on that website — byline, categories, tags and
// whether its images are copied there. The zero value files as before.
func (r *Runner) PublishTo(ctx context.Context, orgID uuid.UUID, cms CMSPublisher, articles []GeneratedArticle, post model.PostSettings, progress ProgressFunc) (*PublishResult, error) {
	if cms == nil {
		return nil, fmt.Errorf("blog: no CMS to publish to")
	}
	if len(articles) == 0 {
		return nil, fmt.Errorf("blog: nothing to publish")
	}

	namespace := cms.Namespace()
	posts := make([]PostedArticle, 0, len(articles))

	// Resolved once, before anything is filed: a category the website does
	// not have fails the publish here rather than after half the drafts.
	categories, err := resolveCategories(ctx, cms, post.Categories)
	if err != nil {
		return nil, err
	}

	for i, a := range articles {
		report(progress, model.BlogStepPublishing,
			fmt.Sprintf("Posting %d/%d to %s — %s", i+1, len(articles), namespace, a.Topic),
			model.AgentNameArticleWriter)

		req, err := r.buildPost(ctx, orgID, cms, &a, post, categories, progress)
		if err != nil {
			return &PublishResult{Namespace: namespace, Posts: posts, PublishedAt: r.clock()},
				fmt.Errorf("blog: publish %d/%d: %w", i+1, len(articles), err)
		}

		created, err := cms.CreatePost(ctx, req)
		if err != nil {
			// The drafts posted before this one exist in the CMS. Return
			// them with the error so the caller can record them — otherwise
			// a retry posts them a second time.
			return &PublishResult{Namespace: namespace, Posts: posts, PublishedAt: r.clock()},
				fmt.Errorf("blog: publish %d/%d: %w", i+1, len(articles), err)
		}

		posts = append(posts, PostedArticle{
			Slug:     a.Slug,
			PostUUID: created.UUID,
			PostSlug: created.Slug,
			Status:   created.Status,
			// The article's cover, so the caller can persist a backfilled one.
			// A pre-existing cover is the same value already stored, so writing
			// it back is a no-op; empty leaves the stored row untouched.
			CoverImageURL: a.CoverImageURL,
		})
	}

	now := r.clock()
	r.logger.Info("blog: publish complete",
		zap.String("namespace", namespace),
		zap.Int("drafts", len(posts)),
	)

	report(progress, model.BlogStepPublished,
		fmt.Sprintf("Created %d draft(s) in %s", len(posts), namespace),
		model.AgentNameArticleWriter)

	return &PublishResult{
		Namespace:   namespace,
		Posts:       posts,
		PublishedAt: now,
	}, nil
}

// buildPost is the CMS post one article is filed as: what PublishTo creates
// and what Resend sends again. It may draw the article's cover (a.CoverImageURL
// is then set) and, with post.CMSImages, copy its images to the website.
func (r *Runner) buildPost(
	ctx context.Context, orgID uuid.UUID, cms CMSPublisher, a *GeneratedArticle,
	post model.PostSettings, categories []string, progress ProgressFunc,
) (opsapi.CreatePostRequest, error) {
	// Title and Excerpt are derived, not stored: an article loaded back from
	// blog_articles arrives with markdown and HTML and nothing else. Fill
	// them in here, or opsapi rejects the post outright for having no title.
	//
	// The stored HTML is kept as-is when present — it is what was reviewed
	// in the UI, so it is what should be sent. Only articles written before
	// the conversion step existed are rendered on the way out.
	if a.HTML == "" {
		if err := a.render(); err != nil {
			return opsapi.CreatePostRequest{}, err
		}
	} else {
		// Except checkboxes, which opsapi refuses: articles stored before
		// renderHTML replaced them still have them.
		a.HTML = checkboxesToText(a.HTML)
		if a.Title == "" {
			a.Title = articleTitle(a.Markdown, a.Topic)
		}
		if a.Excerpt == "" {
			a.Excerpt = articleExcerpt(a.HTML)
		}
	}

	a.CoverStyle = post.CoverStyle
	// Every post carries a featured image that is really in storage: the
	// article's cover, one drawn now, or the branded fallback. A post that
	// cannot have one is not filed — as a draft it is one click from a live
	// page with a broken picture.
	featured, err := r.ensureCover(ctx, orgID, a, progress)
	if err != nil {
		return opsapi.CreatePostRequest{}, err
	}

	body := a.HTML
	if post.CMSImages {
		report(progress, model.BlogStepPublishing,
			fmt.Sprintf("Copying images to %s — %s", cms.Namespace(), a.Topic), model.AgentNameArticleWriter)
		if body, featured, err = r.HostImages(ctx, cms, a.Title, body, featured); err != nil {
			return opsapi.CreatePostRequest{}, err
		}
	}

	return opsapi.CreatePostRequest{
		Title: a.Title,
		Slug:  a.Slug,
		// The listing card's text: a whole sentence when one was planned.
		Excerpt:     firstNonBlank(a.SEO.Description, a.Excerpt),
		ContentHTML: body,
		Status:      postStatus(post),
		// A live post takes its calculators and forms live with it, or it
		// would go out with blocks that render nothing.
		PublishEmbeds: post.Live,
		AuthorName:    r.postAuthor(post),
		// Cover → opsapi Featured image: absolute, and verified to exist.
		FeaturedImageURL: featured,
		// Tags say who the piece was written for, so an editor opening the
		// CMS can tell a developer deep dive from a plain-English briefing
		// without reading either — which is the whole point of running two
		// schedules into one namespace.
		// A writer with tags of its own replaces these.
		Tags:          postTags(*a, post),
		CategoryUUIDs: categories,
		// Planned for search when the article was written; the title and the
		// opening words (cut to the length a search page shows) otherwise.
		SEOTitle:       firstNonBlank(a.SEO.Title, a.Title),
		SEODescription: firstNonBlank(a.SEO.Description, a.Excerpt),
	}, nil
}

// postStatus is the status a new post is filed with: published for a writer
// set to publish live, otherwise a draft for a person to publish.
func postStatus(post model.PostSettings) string {
	if post.Live {
		return opsapi.StatusPublished
	}
	return opsapi.StatusDraft
}

// CMSPostUpdater rewrites an existing post in place. The opsapi client
// implements it; declared apart from CMSPublisher so fakes that only create
// drafts keep compiling.
type CMSPostUpdater interface {
	UpdatePost(ctx context.Context, postUUID string, req opsapi.UpdatePostRequest) (*opsapi.Post, error)
}

// Resend actions: what Resend did with the article's post.
const (
	ResendUpdated = "updated"
	ResendCreated = "created"
)

// ResendResult is where one resent article landed.
type ResendResult struct {
	PostedArticle
	Namespace string `json:"namespace"`
	// Action is ResendUpdated (the existing post was rewritten in place) or
	// ResendCreated (a new draft was filed: the article had no post, or the
	// CMS no longer had it).
	Action string `json:"action"`
}

// CMSPostFinder looks up a post a CMS already has. Declared apart from
// CMSPublisher so fakes that only create drafts keep compiling.
type CMSPostFinder interface {
	FindPost(ctx context.Context, slug, title string) (*opsapi.Post, error)
}

// FindFiled returns the post cms already has for a, or nil when it has none.
func (r *Runner) FindFiled(ctx context.Context, cms CMSPublisher, a GeneratedArticle) (*PostedArticle, error) {
	finder, ok := cms.(CMSPostFinder)
	if !ok {
		return nil, fmt.Errorf("blog: this CMS client cannot look posts up")
	}
	title := a.Title
	if title == "" {
		title = articleTitle(a.Markdown, a.Topic)
	}
	post, err := finder.FindPost(ctx, a.Slug, title)
	if err != nil || post == nil {
		return nil, err
	}
	return &PostedArticle{Slug: a.Slug, PostUUID: post.UUID, PostSlug: post.Slug,
		Status: post.Status, CoverImageURL: a.CoverImageURL}, nil
}

// Resend sends one stored article to cms again, as it is — nothing is
// rewritten. The payload is the one PublishTo builds.
//
// postUUID is the post the article was filed as, "" when it never was. That
// post is updated in place (content, title, excerpt, cover, tags, categories,
// SEO), keeping its status and slug: a post an editor already took live stays
// live at its URL. If the CMS no longer has it (deleted in its dashboard) the
// article is filed again as a new draft, exactly as Publish would.
func (r *Runner) Resend(
	ctx context.Context, orgID uuid.UUID, cms CMSPublisher, a GeneratedArticle, postUUID string, post model.PostSettings,
) (*ResendResult, error) {
	if cms == nil {
		return nil, fmt.Errorf("blog: no CMS to publish to")
	}
	categories, err := resolveCategories(ctx, cms, post.Categories)
	if err != nil {
		return nil, err
	}
	req, err := r.buildPost(ctx, orgID, cms, &a, post, categories, nil)
	if err != nil {
		return nil, err
	}
	out := &ResendResult{Namespace: cms.Namespace()}

	if postUUID = strings.TrimSpace(postUUID); postUUID != "" {
		updater, ok := cms.(CMSPostUpdater)
		if !ok {
			return nil, fmt.Errorf("blog: this CMS client cannot update an existing post")
		}
		updated, uerr := updater.UpdatePost(ctx, postUUID, opsapi.UpdatePostRequest{
			Title: req.Title, Excerpt: req.Excerpt, ContentHTML: req.ContentHTML,
			AuthorName: req.AuthorName, FeaturedImageURL: req.FeaturedImageURL,
			Tags: req.Tags, CategoryUUIDs: req.CategoryUUIDs,
			SEOTitle: req.SEOTitle, SEODescription: req.SEODescription,
		})
		switch {
		case uerr == nil:
			out.PostedArticle = PostedArticle{Slug: a.Slug, PostUUID: updated.UUID, PostSlug: updated.Slug,
				Status: updated.Status, CoverImageURL: a.CoverImageURL}
			if out.PostUUID == "" {
				out.PostUUID = postUUID
			}
			out.Action = ResendUpdated
			return out, nil
		case errors.Is(uerr, opsapi.ErrPostNotFound):
			r.logger.Warn("blog: resend found no post in the CMS, filing a new draft",
				zap.String("namespace", out.Namespace), zap.String("post_uuid", postUUID), zap.String("slug", a.Slug))
		default:
			return nil, uerr
		}
	}

	created, err := cms.CreatePost(ctx, req)
	if err != nil {
		return nil, err
	}
	out.PostedArticle = PostedArticle{Slug: a.Slug, PostUUID: created.UUID, PostSlug: created.Slug,
		Status: created.Status, CoverImageURL: a.CoverImageURL}
	out.Action = ResendCreated
	return out, nil
}
