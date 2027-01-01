package model

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/audience"
)

// BlogRunStatus values.
const (
	BlogRunStatusPending   = "pending"
	BlogRunStatusRunning   = "running"
	BlogRunStatusCompleted = "completed"
	BlogRunStatusFailed    = "failed"
	BlogRunStatusCancelled = "cancelled"
	// BlogRunStatusPausing is a pause asked for and not yet taken: the writer
	// is finishing the article in progress and stops before the next one.
	// The row is still owned by its attempt (heartbeat, articles) like running.
	BlogRunStatusPausing = "pausing"
	// BlogRunStatusPaused is a run stopped between articles keeping the ones
	// it wrote. No writer holds it; Resume continues it, Cancel ends it.
	BlogRunStatusPaused = "paused"
)

// Blog step keys. These name the phases of a run in order, and are what the
// agent board maps onto its columns — see BlogStepActivity.
const (
	BlogStepQueued = "queued"
	// BlogStepDiscovering runs only on a run that was not given a subject: it
	// finds what is trending and turns it into topics before any writing.
	BlogStepDiscovering = "discovering"
	// The writing phases, in order. Each is its own step so a reader watching a
	// run can see the agent research before it writes, and can tell a failure
	// to find sources apart from a failure to draft from them.
	BlogStepResearching = "researching"
	BlogStepOutlining   = "outlining"
	BlogStepGenerating  = "generating"
	BlogStepReviewing   = "reviewing"
	BlogStepRevising    = "revising"
	// BlogStepExpanding runs only when the finished draft came in under the
	// target length. Its own step so a short article that had to be filled out
	// is visible rather than hidden inside "writing".
	BlogStepExpanding = "expanding"
	// BlogStepIllustrating runs only when image generation is switched on. Its
	// own step because it is the slowest thing in the pipeline after the writing
	// itself — a cover costs tens of seconds on a shared GPU — and a run that
	// looks stalled inside "converting" for a minute is a run someone cancels.
	BlogStepIllustrating = "illustrating"
	BlogStepConverting   = "converting"
	BlogStepGenerated    = "generated"
	BlogStepPublishing   = "publishing"
	BlogStepPublished    = "published"
	// Filing in JobShout.com Insights: a second destination beside the CMS,
	// with its own steps so a run's trace shows which one did what.
	BlogStepInsightsSending = "insights_sending"
	BlogStepInsightsSent    = "insights_sent"
	// Publishing live: the CMS draft goes public and the article is published
	// on jobshout.com in the same action (JobShout.com Content Writer).
	BlogStepGoingLive = "going_live"
	BlogStepLive      = "live"
)

// Step statuses. A step is pending until it starts, running while it is the
// current step, then done or failed.
const (
	StepStatusPending = "pending"
	StepStatusRunning = "running"
	StepStatusDone    = "done"
	StepStatusFailed  = "failed"
	// StepStatusSkipped marks a step that was never needed. Revision is the
	// case: a draft the reviewer had no complaints about is never revised, and
	// leaving that step "pending" on a finished run reads as work that stalled
	// rather than work that turned out to be unnecessary.
	StepStatusSkipped = "skipped"
)

// Built-in agent display names, used to attribute each step of a run to
// whichever agent performs it. These are the names the agents are seeded under,
// kept as constants so the trace and the Agents page cannot drift apart.
const (
	AgentNameArticleWriter = "Article Writer"
	AgentNameResearcher    = "Research Agent"
)

// BlogStep is one entry in a run's progress trace. The shape mirrors PlanStep
// in goal.go so the UI can render both with the same timeline treatment.
type BlogStep struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Agent names which agent performs this step. A run is a collaboration —
	// the Research Agent gathers and verifies sources, the Article Writer turns
	// them into a piece — and without this the trace reads as one opaque
	// process rather than showing the handover.
	//
	// Empty on runs written before this field existed; the UI omits it rather
	// than guessing.
	Agent string `json:"agent,omitempty"`
	// Status is one of StepStatusPending / Running / Done / Failed.
	Status      string     `json:"status"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	Error       *string    `json:"error,omitempty"`
}

// BlogBrief is one article's instructions: what to write about, and the
// guidance that shapes how.
//
// The topic is a subject, not a title — the agent researches the subject and
// derives a title from what it finds. Context is what makes two articles on the
// same topic different: who is reading, what angle to take, what to avoid.
type BlogBrief struct {
	Topic string `json:"topic"`
	// Seeds are URLs already known to be on this topic — for a discovered
	// brief, the trending pages discovery based it on. Research reads them
	// first, so the article starts from the pages that prompted the subject.
	Seeds []string `json:"seeds,omitempty"`
	// Focus is the subject areas the article must stay within, carried from a
	// trending run's focus list so research cannot drift out of them.
	Focus []string `json:"focus,omitempty"`
	// Context is free text and optional. It is passed to the research planner
	// and to the writer verbatim rather than being parsed into fields — the
	// useful guidance people actually give ("assume they know Kubernetes",
	// "don't compare vendors") does not decompose into a schema.
	Context string `json:"context,omitempty"`
	// Audience is the audience.Profile key this piece is written for. Empty
	// means the default developer profile, which is what every article written
	// before audiences existed was.
	//
	// It sits on the brief rather than only on the run so one request can write
	// the same story twice, once for each reader — which is the thing people
	// actually want when a subject matters to both.
	Audience string `json:"audience,omitempty"`
	// Industry frames the piece for one sector ("NHS trusts", "3PL logistics").
	// Free text, because the useful values are open-ended, and independent of
	// Audience: the same sector is briefed differently to an engineer and to a
	// manager.
	Industry string `json:"industry,omitempty"`
	// Style is the writing-style instructions of the agent that writes this
	// brief — tone, length, what to include. It rides on the brief so a retry
	// writes the same way, and is free text for the same reason Context is.
	Style string `json:"style,omitempty"`
	// Rules are the writing agent's non-negotiable content rules. Like Style
	// they ride on the brief, but the self-review also checks the draft
	// against them and the revision fixes every break.
	Rules string `json:"rules,omitempty"`
	// Blocks are the interactive blocks the client asked for in this article,
	// one request each ("Poll: would you buy abroad?", "Callback form with
	// name, email and phone"). Each is mandatory: the writer builds it, or the
	// article says plainly why not.
	Blocks []string `json:"blocks,omitempty"`
	// FormUUID is one of the website's own forms to put in the article as it
	// is (a template is copied first).
	FormUUID string `json:"form_uuid,omitempty"`
}

// MaxArticleBlocks is the most interactive blocks one article holds.
const MaxArticleBlocks = 10

// BlogRun records a single invocation of the article pipeline.
type BlogRun struct {
	ID          uuid.UUID  `json:"id"`
	OrgID       uuid.UUID  `json:"org_id"`
	AgentID     *uuid.UUID `json:"agent_id"`
	TriggeredBy *uuid.UUID `json:"triggered_by"`
	Source      string     `json:"source"` // api | schedule
	Status      string     `json:"status"`
	// Briefs is what the run was asked to write. Topics is kept in step with
	// it — same order, topics only — because runs created before briefs existed
	// have only that, and because it stays the cheapest way to ask "what has
	// this org written about".
	Briefs []BlogBrief `json:"briefs"`
	Topics []string    `json:"topics"`
	Model  *string     `json:"model"`
	// Options is how the run was asked to work beyond its subjects, kept so a
	// retry replays the same request. A trending run that fails while choosing
	// its topic has no briefs, and only this says it should discover again —
	// and with which focus areas.
	Options BlogRunOptions `json:"options"`
	// CMSNamespace is the opsapi namespace the run's drafts were created in.
	// Nil until the run is published.
	CMSNamespace *string `json:"cms_namespace"`
	// Articles is the lightweight per-article summary. The markdown body lives
	// in blog_articles and is fetched separately so listing runs stays cheap.
	Articles     []BlogRunArticle `json:"articles"`
	Steps        []BlogStep       `json:"steps"`
	ErrorMessage *string          `json:"error_message"`
	StartedAt    *time.Time       `json:"started_at"`
	// HeartbeatAt is refreshed while this process is still writing, so a
	// reconciler can fail a run whose writer died (deploy SIGKILL, OOM)
	// without false-positiving a healthy long Ollama call.
	HeartbeatAt *time.Time `json:"heartbeat_at,omitempty"`
	// Attempt counts how many times this run has been started: 1, then one
	// more per retry. Whoever is writing an attempt guards its writes with
	// this number, so a writer left over from an earlier attempt — possibly
	// on another replica — cannot write onto the current one.
	Attempt     int        `json:"attempt"`
	CompletedAt *time.Time `json:"completed_at"`
	PublishedAt *time.Time `json:"published_at"`
	// NextPublishAt is when a failed automatic publish is tried again; nil
	// when no try is due. PublishRetries counts the tries so far.
	NextPublishAt  *time.Time `json:"next_publish_at,omitempty"`
	PublishRetries int        `json:"publish_retries,omitempty"`
	// InsightsPublishedAt is when the run's articles were filed in JobShout.com
	// Insights. Independent of PublishedAt (the CMS): either, both or neither.
	InsightsPublishedAt *time.Time `json:"insights_published_at"`
	CreatedAt           time.Time  `json:"created_at"`
}

// BlogRunOptions is the part of a GenerateBlogRequest that is not the briefs
// or the model, persisted on the run.
type BlogRunOptions struct {
	Trending      bool     `json:"trending,omitempty"`
	TrendingCount int      `json:"trending_count,omitempty"`
	Focus         []string `json:"focus,omitempty"`
	MaxArticles   int      `json:"max_articles,omitempty"`
	AutoPublish   bool     `json:"auto_publish,omitempty"`
	// Audience and Industry are the run's defaults, recorded so a retry — and a
	// trending run, whose briefs do not exist until discovery has run — writes
	// for the same reader the second time.
	Audience string `json:"audience,omitempty"`
	Industry string `json:"industry,omitempty"`
	// Writer is the builtin the run belongs to, so a retry is attributed to the
	// same agent. Empty is the Article Writer.
	Writer string `json:"writer,omitempty"`
	// Style is the writing style the run was asked for, so a trending run's
	// discovered briefs — and a retry — are written the same way.
	Style string `json:"style,omitempty"`
	// Destination is the opsapi integration the run files to, by name — the
	// one picked at launch, else its agent's. Recorded so Publish and a retry
	// reach the site the articles were written for even if the agent is
	// repointed later. Empty is the ring's CMS.
	Destination string `json:"destination,omitempty"`
	// Rules are the content rules the run was asked to keep, so discovered
	// briefs — and a retry — are held to the same rules.
	Rules string `json:"rules,omitempty"`
	// Provider is the run's own LLM provider, so a retry uses it again.
	Provider string `json:"provider,omitempty"`
}

// RunOptions extracts what a run records about how it was asked to work.
func (r *GenerateBlogRequest) RunOptions() BlogRunOptions {
	return BlogRunOptions{
		Trending:      r.Trending,
		TrendingCount: r.TrendingCount,
		Focus:         r.Focus,
		MaxArticles:   r.MaxArticles,
		AutoPublish:   r.AutoPublish,
		Audience:      r.Audience,
		Industry:      r.Industry,
		Writer:        r.Writer,
		Style:         r.Style,
		Destination:   r.Destination,
		Rules:         r.Rules,
		Provider:      r.Provider,
	}
}

// PlannedArticles is how many articles the run sets out to write: its briefs,
// or for a trending run that has not chosen them yet the count it will
// discover, capped by MaxArticles.
func (r *BlogRun) PlannedArticles() int {
	n := len(r.Briefs)
	if n == 0 && r.Discovers() {
		n = r.Options.TrendingCount
		if n <= 0 {
			n = DefaultTrendingCount
		}
	}
	if r.Options.MaxArticles > 0 && n > r.Options.MaxArticles {
		n = r.Options.MaxArticles
	}
	return n
}

// Discovers reports whether the run finds its own topics.
//
// Runs created before options were stored have none recorded, so the trace is
// the fallback: only a trending run is seeded with the discovery step.
func (r *BlogRun) Discovers() bool {
	if r.Options.Trending {
		return true
	}
	for _, s := range r.Steps {
		if s.Key == BlogStepDiscovering {
			return true
		}
	}
	return false
}

// CurrentStep returns the step the run is on, or nil when nothing is running.
// The agent board uses this to label the agent's card.
func (r *BlogRun) CurrentStep() *BlogStep {
	for i := range r.Steps {
		if r.Steps[i].Status == StepStatusRunning {
			return &r.Steps[i]
		}
	}
	return nil
}

// BlogRunArticle is the per-article summary carried on the run itself.
type BlogRunArticle struct {
	ID    uuid.UUID `json:"id"`
	Topic string    `json:"topic"`
	// Title is what the agent called the piece, which is what a list should
	// show — the topic is what it was asked to write about.
	Title string `json:"title"`
	Slug  string `json:"slug"`
	Path  string `json:"path"`
	// WordCount lets the list view show article size without loading the body.
	WordCount int `json:"word_count"`
	// ReferenceCount surfaces how well-sourced an article is without loading
	// its references, so a thinly-sourced piece is visible in the list.
	ReferenceCount int `json:"reference_count"`
	// Excerpt and CoverImageURL are filled in when runs are listed (from
	// blog_articles), so a list card can show the opening and the cover
	// without loading every body. They aren't stored on the run.
	Excerpt       string `json:"excerpt,omitempty"`
	CoverImageURL string `json:"cover_image_url,omitempty"`
}

// BlogReference is one source an article was written from, carried alongside
// the article rather than buried in its markdown.
//
// Every reference here was retrieved and had at least one claim verified
// against it — these are not "further reading" suggestions, they are the
// sources the piece actually rests on.
type BlogReference struct {
	URL   string `json:"url"`
	Title string `json:"title"`
	Site  string `json:"site,omitempty"`
	// PublishedAt is nil when the source did not report one; an unknown date is
	// left unknown rather than defaulted.
	PublishedAt *time.Time `json:"published_at,omitempty"`
}

// BlogArticle is a generated article: the markdown, the HTML it was converted
// to, and where it ended up in the CMS once published.
type BlogArticle struct {
	ID    uuid.UUID `json:"id"`
	RunID uuid.UUID `json:"run_id"`
	OrgID uuid.UUID `json:"org_id"`
	Topic string    `json:"topic"`
	// Title is the headline the agent chose after researching the topic. It is
	// stored rather than re-derived from the markdown H1 on every read, so the
	// title the agent decided on is the title that gets published.
	Title string `json:"title"`
	Slug  string `json:"slug"`
	Path  string `json:"path"`
	// References are the verified sources behind this article.
	References []BlogReference `json:"references"`
	Markdown   string          `json:"markdown"`
	// HTML is what gets sent to the CMS. Stored so the exact published body can
	// be inspected without re-running the conversion.
	HTML string `json:"html"`
	// PostUUID identifies the CMS draft this article was posted as. Nil until
	// the run is published.
	PostUUID   *string    `json:"post_uuid"`
	PostStatus *string    `json:"post_status"`
	PostedAt   *time.Time `json:"posted_at"`
	// InsightsItemID identifies the JobShout.com Insights item this article
	// was filed as; InsightsSlug builds its URL. Nil until sent there.
	InsightsItemID   *string    `json:"insights_item_id"`
	InsightsSlug     *string    `json:"insights_slug"`
	InsightsStatus   *string    `json:"insights_status"`
	InsightsPostedAt *time.Time `json:"insights_posted_at"`
	WordCount        int        `json:"word_count"`
	CreatedAt        time.Time  `json:"created_at"`

	// Audience and Industry are the reader this piece was written for, stored
	// rather than re-derived from the run. They are what lets topic discovery
	// scope "already written about" to one reader — without them, a developer
	// schedule and a business schedule block each other's subjects, which
	// defeats the point of running both.
	Audience string `json:"audience,omitempty"`
	Industry string `json:"industry,omitempty"`

	// CoverImageURL is where the article's cover image is served from, empty
	// when the run generated none — cover images are opt-in per environment, and
	// a run that could not draw one still produces a publishable article.
	CoverImageURL string `json:"cover_image_url,omitempty"`
	// CoverImagePrompt is what the image was asked for, kept so a reader can see
	// why the picture looks the way it does and so it can be edited and redrawn.
	CoverImagePrompt string `json:"cover_image_prompt,omitempty"`
	// CoverImageMeta is the provider, model and seed behind the cover. The seed
	// is the part that matters: without it a cover that came out well can be
	// regenerated but never reproduced.
	CoverImageMeta CoverImageMeta `json:"cover_image_meta,omitempty"`
	// ImageRedraw is what the last Redraw images did. Kept because the page
	// stops waiting long before a redraw on the workstation ends.
	ImageRedraw *ImageRedraw `json:"image_redraw,omitempty"`
	// LastResend is the outcome of the last "Resend to OpsAPI".
	LastResend *ArticleResend `json:"last_resend,omitempty"`
	// Blocks are the article's interactive blocks, and the blocks it was asked
	// for that could not be built, with why. Empty when it has none.
	Blocks []ArticleBlock `json:"blocks,omitempty"`
	// UncheckedFigures are figures in the article that no verified finding and
	// no block's checked value supports. A person checks them before the post
	// goes live.
	UncheckedFigures []string `json:"unchecked_figures,omitempty"`
	// SEO is what the article's post tells search engines. Empty for an
	// article written before it was planned: its title and opening are used.
	SEO ArticleSEO `json:"seo,omitzero"`
}

// ArticleSEO is an article's search title and description, and the phrase it
// is written to be found for.
type ArticleSEO struct {
	Phrase      string `json:"phrase,omitempty"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
}

// ArticleBlock is one interactive block in an article: an OpsAPI form in the
// website's workspace that goes live with the post. EmbedHTML is the form's
// embed_html, exactly as OpsAPI returned it; the article's HTML holds it where
// the markdown has the block's [[opsapi-block:<key>]] line. A block the brief
// asked for that could not be built is kept, with Status BlockNotBuilt and the
// Reason, so it is never dropped silently.
type ArticleBlock struct {
	Key       string `json:"key"`
	Kind      string `json:"kind"`
	FormUUID  string `json:"form_uuid,omitempty"`
	PublicID  string `json:"public_id,omitempty"`
	Title     string `json:"title"`
	EmbedHTML string `json:"embed_html,omitempty"`
	Status    string `json:"status"`
	Reason    string `json:"reason,omitempty"`
}

// LegacyToolKey is the key of the one calculator an article written before
// blocks has: its markdown marks the place with [[opsapi-tool]].
const LegacyToolKey = "tool"

// ArticleBlock statuses.
const (
	// BlockBuilt is a draft form the writer made and checked for the article.
	BlockBuilt = "built"
	// BlockExisting is one of the website's own forms, embedded as it is.
	BlockExisting = "existing"
	// BlockNotBuilt was asked for and is not in the article; Reason says why.
	BlockNotBuilt = "not_built"
)

// Outcomes of a Resend to OpsAPI (ArticleResend.Result).
const (
	ResendResultUpdated = "updated"
	ResendResultCreated = "created"
	ResendResultFailed  = "failed"
)

// ArticleResend is the outcome of one Resend to OpsAPI: the stored article
// sent to its CMS again without being rewritten.
type ArticleResend struct {
	At time.Time `json:"at"`
	// Result is ResendResultUpdated (the existing post was rewritten in place),
	// ResendResultCreated (a new draft was filed) or ResendResultFailed.
	Result string `json:"result"`
	// Namespace is the CMS workspace the article was sent to.
	Namespace string `json:"namespace,omitempty"`
	// PostUUID and PostStatus are the CMS post after the resend.
	PostUUID   string `json:"post_uuid,omitempty"`
	PostStatus string `json:"post_status,omitempty"`
	Error      string `json:"error,omitempty"`
}

// ImageRedraw is the outcome of one Redraw images.
type ImageRedraw struct {
	At           time.Time `json:"at"`
	Notes        []string  `json:"notes"`
	FiguresDrawn int       `json:"figures_drawn"`
	CoverRedrawn bool      `json:"cover_redrawn"`
}

// BlogArticlePost is the result of posting one article, written back to
// blog_articles after a successful publish.
type BlogArticlePost struct {
	ArticleID uuid.UUID
	PostUUID  string
	Status    string
	// CoverImageURL, when non-empty, is a cover drawn at publish time to be
	// written back to the article. Empty leaves the stored cover unchanged.
	CoverImageURL string
}

// BlogArticleInsights is the result of filing one article in Insights,
// written back to blog_articles.
type BlogArticleInsights struct {
	ArticleID uuid.UUID
	ItemID    string
	Slug      string
	Status    string
}

// GenerateBlogRequest is the HTTP request body for POST /api/v1/blogs/generate.
//
// Briefs is the current shape. Topics is still accepted so existing callers,
// stored scheduled tasks and the retry path keep working — Normalize folds one
// into the other, and every consumer reads Briefs.
type GenerateBlogRequest struct {
	Briefs []BlogBrief `json:"briefs,omitempty"`
	// Topics is the legacy form: a bare list of subjects with no context.
	Topics []string `json:"topics,omitempty"`
	Model  string   `json:"model,omitempty"`
	// Provider is the LLM provider for this run, beating the agent's: a schedule
	// can write on Ollama while hand-started runs use the agent's Claude. Empty
	// or "auto" is the agent's provider. A provider other than the agent's drops
	// the agent's models too, which name that provider's models.
	Provider string `json:"provider,omitempty"`
	// Trending, when set, tells the pipeline to discover what to write about
	// instead of taking it from the request.
	//
	// Reserved here in Phase 1 and not yet honoured by the generator, so that
	// the API contract does not have to change a second time when topic
	// discovery lands. A request setting it today is rejected rather than
	// quietly ignored — see Validate.
	Trending bool `json:"trending,omitempty"`
	// TrendingCount is how many articles to write when Trending is set.
	TrendingCount int `json:"trending_count,omitempty"`
	// Focus narrows a trending run to particular subject areas. Meaningless
	// without Trending — a run given its topics outright is already focused —
	// and rejected in that combination rather than quietly ignored.
	Focus       []string `json:"focus,omitempty"`
	MaxArticles int      `json:"max_articles,omitempty"`
	// TaskID, when set, is the Task Manager board card this run belongs to.
	TaskID *uuid.UUID `json:"task_id,omitempty"`
	// AutoPublish files the finished articles in every configured destination
	// — the CMS and JobShout.com Insights — without waiting for someone to
	// press the button.
	//
	// It exists for scheduled runs, where there is nobody at the keyboard at
	// 2am. It creates drafts and review items, exactly as the manual actions
	// do — nothing goes live without a human approving it in the CMS or the
	// Insights review queue — so the worst case is a draft somebody deletes
	// rather than a bad article published to readers. The one exception is a
	// writer set to publish live (writer_publish_live), which a website opts
	// into on purpose: its CMS posts are filed as published.
	AutoPublish bool `json:"auto_publish,omitempty"`
	// Audience is the run's default audience.Profile key — who every brief in
	// this request is written for unless the brief names its own reader.
	//
	// It is a run-level default rather than brief-only because that is how it
	// is actually set: a schedule says "this one writes for managers", and the
	// briefs it discovers each night inherit that. Empty means the default
	// developer profile.
	Audience string `json:"audience,omitempty"`
	// Industry is the run's default sector framing, inherited the same way.
	Industry string `json:"industry,omitempty"`
	// Writer is which builtin agent the run belongs to — a key of BlogWriters.
	// Empty is the Article Writer. It decides whose tab the run appears on and
	// what happens after writing, so an unknown value is rejected rather than
	// quietly filed under the Article Writer.
	Writer string `json:"writer,omitempty"`
	// AgentID is the writer agent the run is written by and filed under. Empty
	// is the org's original agent for Writer. Naming one lets an org clone a
	// writer per website or project and configure each clone — model, style,
	// keywords, destination — without any of it being code.
	AgentID *uuid.UUID `json:"agent_id,omitempty"`
	// Style is free-text writing-style instructions for every brief in the run.
	// A run usually takes it from its agent's settings rather than naming it.
	Style string `json:"style,omitempty"`
	// Destination names the org's opsapi integration ("JobShout",
	// "Workstation Website") to file this run in, overriding the agent's
	// writer_destination. A name, never a key: the key stays sealed on the
	// integration. Empty is the agent's website, else the ring's CMS.
	Destination string `json:"destination,omitempty"`
	// Rules are content rules every brief in the run must keep. A run usually
	// takes them from its agent's writer_rules rather than naming them.
	Rules string `json:"rules,omitempty"`
}

// Normalize folds the legacy Topics field into Briefs and trims empties, so
// every consumer can read Briefs alone.
func (r *GenerateBlogRequest) Normalize() {
	// The run's reader and sector are settled first, so every brief below can
	// inherit them and no consumer has to know the precedence.
	r.Writer = strings.ToLower(strings.TrimSpace(r.Writer))
	r.Destination = strings.TrimSpace(r.Destination)
	if r.Writer == BuiltinArticleWriter {
		r.Writer = ""
	}
	r.Audience = audience.Normalize(r.Audience)
	// The Content Writer writes for one reader. A request that names no
	// audience — a schedule, a chat launch — gets that one rather than the
	// developer default, which would be the wrong piece for jobshout.com.
	if r.Writer == BuiltinJobShoutComWriter && r.Audience == "" {
		r.Audience = audience.InsightsKey
	}
	r.Industry = audience.NormalizeIndustry(r.Industry)
	r.Style = strings.TrimSpace(r.Style)
	r.Rules = strings.TrimSpace(r.Rules)

	briefs := make([]BlogBrief, 0, len(r.Briefs)+len(r.Topics))
	for _, b := range r.Briefs {
		topic := strings.TrimSpace(b.Topic)
		if topic == "" {
			continue
		}
		briefs = append(briefs, BlogBrief{
			Topic:    topic,
			Context:  strings.TrimSpace(b.Context),
			Audience: r.resolveAudience(b.Audience),
			Industry: r.resolveIndustry(b.Industry),
			Style:    firstNonEmpty(b.Style, r.Style),
			Rules:    firstNonEmpty(strings.TrimSpace(b.Rules), r.Rules),
			Seeds:    b.Seeds,
			Focus:    b.Focus,
			Blocks:   stringList(b.Blocks),
			FormUUID: strings.TrimSpace(b.FormUUID),
		})
	}
	// A legacy topic is folded in only when no brief already covers it.
	//
	// The check is what makes Normalize idempotent, which it has to be: it
	// writes Topics back from Briefs below, and it is called on the way in at
	// the handler and again on the retry path. Without this, a second pass
	// would append every brief's topic a second time and double the run.
	//
	// It also means a caller that sends the same subject in both fields gets
	// one article rather than two, which is the more useful reading of an
	// ambiguous request.
	covered := make(map[string]struct{}, len(briefs))
	for _, b := range briefs {
		covered[b.Topic] = struct{}{}
	}
	for _, t := range r.Topics {
		topic := strings.TrimSpace(t)
		if topic == "" {
			continue
		}
		if _, dup := covered[topic]; dup {
			continue
		}
		covered[topic] = struct{}{}
		briefs = append(briefs, BlogBrief{
			Topic:    topic,
			Audience: r.Audience,
			Industry: r.Industry,
			Style:    r.Style,
			Rules:    r.Rules,
		})
	}
	r.Briefs = briefs

	// Keep Topics in step so the column, the retry path and anything reading
	// the legacy field see the same list in the same order.
	topics := make([]string, 0, len(briefs))
	for _, b := range briefs {
		topics = append(topics, b.Topic)
	}
	r.Topics = topics

	// Focus areas arrive from a text box, so blanks and repeats are normal
	// input rather than caller error. Cleaning them here keeps Normalize
	// idempotent and means the discovery prompt never shows an empty bullet.
	if len(r.Focus) > 0 {
		seen := make(map[string]struct{}, len(r.Focus))
		focus := make([]string, 0, len(r.Focus))
		for _, f := range r.Focus {
			area := strings.TrimSpace(f)
			if area == "" {
				continue
			}
			key := strings.ToLower(area)
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			focus = append(focus, area)
		}
		r.Focus = focus
	}
}

// resolveAudience is the brief's reader, or the run's when it names none.
//
// A brief that names an unknown profile falls back to the run's rather than to
// the global default: the run's is the nearer statement of intent, and silently
// writing a developer article for a schedule that asked for managers is the
// failure worth designing against. Validate rejects the unknown key before this
// runs on any request that came in over HTTP.
func (r *GenerateBlogRequest) resolveAudience(brief string) string {
	if b := audience.Normalize(brief); b != "" {
		return b
	}
	if strings.TrimSpace(brief) != "" {
		// The brief named the default profile outright, which normalizes to
		// empty. That is a choice, not silence, so it beats the run's.
		return ""
	}
	return r.Audience
}

func (r *GenerateBlogRequest) resolveIndustry(brief string) string {
	if b := audience.NormalizeIndustry(brief); b != "" {
		return b
	}
	return r.Industry
}

// Validate reports why a request cannot be run, after Normalize.
//
// It is a method rather than struct tags because the requirement is
// conditional: briefs are required unless the run is discovering its own
// topics, and `validate:"required"` cannot express that.
func (r *GenerateBlogRequest) Validate() error {
	if len(r.Destination) > maxDestinationName {
		return fmt.Errorf("destination name is longer than %d characters", maxDestinationName)
	}
	if r.Writer != "" {
		if _, ok := BlogWriters[r.Writer]; !ok {
			return fmt.Errorf("unknown writer %q", r.Writer)
		}
	}
	// Rejected rather than defaulted. A typo'd audience that quietly wrote a
	// developer article would look exactly like a schedule working correctly,
	// and nobody checks a nightly job that is producing articles.
	if !audience.Known(r.Audience) {
		return fmt.Errorf("unknown audience %q — one of: %s", r.Audience, audienceKeys())
	}
	for i, b := range r.Briefs {
		if !audience.Known(b.Audience) {
			return fmt.Errorf("brief %d: unknown audience %q — one of: %s", i+1, b.Audience, audienceKeys())
		}
		if len(b.Blocks) > MaxArticleBlocks {
			return fmt.Errorf("brief %d: an article holds at most %d interactive blocks", i+1, MaxArticleBlocks)
		}
	}
	if r.Trending {
		// The topics do not exist yet — discovery finds them when the run
		// starts — so there is nothing here to require.
		if r.TrendingCount < 0 {
			return fmt.Errorf("trending_count cannot be negative")
		}
		return nil
	}
	// Rejected rather than ignored: a focus area silently dropped would look
	// like it was applied, and the run would write about anything at all while
	// the caller believed it was steering.
	if len(r.Focus) > 0 {
		return fmt.Errorf("focus areas only apply to a trending run")
	}
	if len(r.Briefs) == 0 {
		return fmt.Errorf("at least one brief with a topic is required")
	}
	return nil
}

// maxDestinationName bounds a destination name; integration names are short.
const maxDestinationName = 200

// audienceKeys lists the accepted audience values for an error message.
func audienceKeys() string {
	opts := audience.Options()
	keys := make([]string, 0, len(opts))
	for _, o := range opts {
		keys = append(keys, o.Value)
	}
	return strings.Join(keys, ", ")
}

// DefaultTrendingCount is how many articles a trending run writes when the
// caller does not say. One, because a scheduled job that quietly produces five
// articles a day is a bigger surprise than one that produces too few.
const DefaultTrendingCount = 1

// ResolvedTrendingCount is how many articles this request should discover
// topics for, bounded by the same ceiling as an explicit batch.
func (r *GenerateBlogRequest) ResolvedTrendingCount(hardMax int) int {
	n := r.TrendingCount
	if n <= 0 {
		n = DefaultTrendingCount
	}
	if r.MaxArticles > 0 && n > r.MaxArticles {
		n = r.MaxArticles
	}
	if hardMax > 0 && n > hardMax {
		n = hardMax
	}
	return n
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}
