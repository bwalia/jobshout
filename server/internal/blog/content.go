package blog

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/audience"
	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/research"
)

// GeneratedArticle is one produced article: the markdown the LLM wrote, the
// HTML it renders to, and the fields the CMS needs alongside the body.
type GeneratedArticle struct {
	Topic string
	Slug  string
	// Path is the markdown filename this article is filed under. Nothing writes
	// it to disk any more; it stays as the article's stable label in the UI.
	Path     string
	Markdown string
	// Title is the headline the agent chose from its research. It becomes the
	// CMS post title, and falls back to the article's H1 or the topic for
	// articles loaded back from before titles were stored.
	Title string
	// References are the verified sources this article cites, in citation
	// order. Populated by resolveCitations from the markers the writer used.
	References []model.BlogReference
	// HTML is Markdown rendered for the CMS, populated by render().
	HTML string
	// Excerpt is the post summary, derived from HTML — so it is empty until
	// render() has run.
	Excerpt string
	// WordCount is a rough size indicator shown in the UI so a reader can spot
	// a truncated or runaway article without opening it.
	WordCount int

	// The cover image, empty on a run that drew none. The provider, model and
	// seed are carried alongside the URL because the seed is the only way to
	// reproduce a cover that came out well — regenerating without it gives a
	// different picture.
	CoverImageURL      string
	CoverImagePrompt   string
	CoverImageProvider string
	CoverImageModel    string
	CoverImageSeed     int64
	// CoverImageAlt is the cover's alt text (see describeCover).
	CoverImageAlt    string
	CoverImageWidth  int
	CoverImageHeight int

	// Cover brief from the plan step. CoverAngle is the article's one-sentence
	// angle; redrawing a cover derives its scene from it.
	CoverAngle  string
	CoverAccent string
	// CoverScene is the diagram a drawn cover shows (layout + labels). Empty
	// means derive one from the written piece.
	CoverScene coverScene
	// CoverStyle is the writer's own cover style; empty is the ring's.
	CoverStyle string
	// CoverNote says why a cover meant to be a picture is its diagram alone.
	CoverNote string

	// Audience and Industry are the reader this was written for, carried out of
	// the pipeline so the caller can store them on the article and the CMS
	// draft can be tagged without anyone re-deriving them from the run.
	Audience string
	Industry string

	// RunID is the run the article belongs to, when the caller knows it.
	// Images drawn for the article are linked to it.
	RunID *uuid.UUID

	// Blocks are the article's interactive blocks, and the ones the brief
	// asked for that were not built. render puts each placed block's embed
	// where the markdown has its [[opsapi-block:<key>]] line.
	Blocks []model.ArticleBlock
	// UncheckedFigures are figures in the prose, and in the blocks the writer
	// built, that no finding and no block's checked value supports, for a
	// person to check.
	UncheckedFigures []string

	// SEO is the article's search title, description and phrase (planSEO).
	SEO model.ArticleSEO
}

// render fills HTML and Excerpt from Markdown. Separate from generation so the
// conversion is its own reportable step, and so an article loaded back from the
// database can be rendered without calling the LLM again.
func (a *GeneratedArticle) render() error {
	rendered, err := renderHTML(a.Markdown)
	if err != nil {
		return fmt.Errorf("blog: article %q: %w", a.Topic, err)
	}
	a.HTML = placeEmbed(rendered, a.Blocks)
	a.Excerpt = articleExcerpt(a.HTML)
	if a.Title == "" {
		a.Title = articleTitle(a.Markdown, a.Topic)
	}
	return nil
}

// writeArticles produces one article per brief, in order.
//
// A brief that fails is recorded and skipped; the rest of the batch still
// runs. Cancel (ctx.Err) stops remaining briefs immediately and returns
// whatever was already written. progress fires at each phase of each article.
func (r *Runner) writeArticles(
	ctx context.Context,
	req GenerateRequest,
	briefs []model.BlogBrief,
	progress ProgressFunc,
) ([]GeneratedArticle, error) {
	now := r.clock()
	out := make([]GeneratedArticle, 0, len(briefs))
	seenSlugs := map[string]int{}
	var errs []error

	for i, brief := range briefs {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		if req.Paused != nil && req.Paused() {
			return out, errors.Join(append(errs, ErrPaused)...)
		}
		label := fmt.Sprintf("%d/%d — %s", i+1, len(briefs), brief.Topic)

		article, err := r.writeOne(ctx, req, brief, label, progress)
		if err != nil {
			errs = append(errs, fmt.Errorf("blog: %q: %w", brief.Topic, err))
			continue
		}
		article.CoverStyle = req.CoverStyle

		// Slugs come from the agent's title rather than the topic now: the
		// title is what the article is actually about, and it is what a reader
		// following the URL expects to find.
		slug := slugify(article.Title)
		base := slug
		// De-dupe within a single run so two articles that slugify to the same
		// value don't clobber each other.
		if n := seenSlugs[base]; n > 0 {
			slug = fmt.Sprintf("%s-%d", base, n+1)
		}
		seenSlugs[base]++

		filename := fmt.Sprintf("%s-%s.md", now.Format("2006-01-02"), slug)
		article.Slug = slug
		article.Path = strings.TrimRight(r.cfg.ContentDir, "/") + "/" + filename

		if ferr := r.finalizeArticle(ctx, req, article, progress); ferr != nil {
			r.dropArticleBlocks(ctx, req, article.Blocks)
			errs = append(errs, fmt.Errorf("blog: %q: %w", brief.Topic, ferr))
			continue
		}

		if req.OnArticle != nil {
			if perr := req.OnArticle(*article); perr != nil {
				r.dropArticleBlocks(ctx, req, article.Blocks)
				errs = append(errs, fmt.Errorf("blog: store %q: %w", brief.Topic, perr))
				continue
			}
		}

		out = append(out, *article)
	}

	return out, errors.Join(errs...)
}

// finalizeArticle draws optional covers and converts markdown to HTML so a
// brief can be persisted as a finished article before the next one starts.
func (r *Runner) finalizeArticle(
	ctx context.Context,
	req GenerateRequest,
	article *GeneratedArticle,
	progress ProgressFunc,
) error {
	// Illustration cannot fail the article: a piece without a picture is
	// still complete; throwing it away because a GPU was busy is not.
	if r.canLetterFigures() {
		report(progress, model.BlogStepIllustrating,
			fmt.Sprintf("Illustrating %s", article.Title), model.AgentNameArticleWriter)

		article.RunID = req.RunID
		body, notes := r.illustrateBody(ctx, req.OrgID, req.RunID, article.Markdown)
		article.Markdown = body
		for _, note := range notes {
			r.logger.Info("blog: "+note, zap.String("title", article.Title))
		}

	}
	if r.canDrawCover(article) {
		article.RunID = req.RunID
		if err := r.drawCover(ctx, req.OrgID, article); err != nil {
			r.logger.Warn("blog: could not draw a cover image",
				zap.String("title", article.Title), zap.Error(err))
			report(progress, model.BlogStepIllustrating,
				fmt.Sprintf("No cover image for %q: %v", article.Title, err),
				model.AgentNameArticleWriter)
		}
	}

	article.Markdown = tidyMarkdown(article.Markdown, r.canLetterFigures())

	report(progress, model.BlogStepConverting,
		fmt.Sprintf("Converting %s to HTML", article.Title), model.AgentNameArticleWriter)
	return article.render()
}

// writeOne runs the full agent loop for a single brief:
// research → plan → draft → review → revise → check diagrams → resolve citations.
//
// The sequence is fixed rather than being offered to the model as a set of
// choices. Research and citation resolution are guarantees this pipeline makes
// about its output, and a guarantee that the model can decide to skip is not
// one — the same reasoning that keeps the CMS contract out of the model's hands
// in this package's doc comment.
func (r *Runner) writeOne(
	ctx context.Context,
	req GenerateRequest,
	brief model.BlogBrief,
	label string,
	progress ProgressFunc,
) (_ *GeneratedArticle, err error) {
	// 1. Research. Everything downstream is written from what this returns.
	report(progress, model.BlogStepResearching, "Researching "+label, model.AgentNameResearcher)
	rb, err := r.research.Research(llm.WithStage(ctx, "research"), req.OrgID, research.Request{
		Topic: brief.Topic,
		// The reader goes to research as guidance rather than as a parameter,
		// because that is what it is: research returns facts, and who is
		// reading decides which facts are worth going and getting.
		Context: researchContext(brief),
		Model:   req.Model,
		// The writer's trusted sources are read first, for every article.
		Seeds: append(append([]string{}, req.TrustedSources...), brief.Seeds...),
		Focus: brief.Focus,
	}, func(_, detail string) {
		// The research agent's own phases are surfaced under the researching
		// step, so a reader watching a run sees it search and read rather than
		// watching one step sit still for a minute.
		report(progress, model.BlogStepResearching, detail, model.AgentNameResearcher)
	})
	if err != nil {
		return nil, fmt.Errorf("research: %w", err)
	}
	if !rb.IsUsable() {
		return nil, fmt.Errorf("research produced no verified findings to write from")
	}

	// 2. Plan — the title comes from what the research found.
	report(progress, model.BlogStepOutlining, "Planning "+label, model.AgentNameArticleWriter)
	plan, err := r.plan(llm.WithStage(ctx, "plan"), r.structuredModel(req), brief, rb)
	if err != nil {
		return nil, err
	}

	// 2b. The interactive blocks, made and checked before the draft so the
	// draft can introduce them. An article that is not kept takes the forms
	// made for it with it.
	plan.blocks = r.buildBlocks(ctx, req, brief, rb, plan, progress)
	if len(plan.blocks) > 0 {
		defer func() {
			if err != nil {
				r.dropArticleBlocks(ctx, req, plan.articleBlocks())
			}
		}()
	}

	// 3. Draft.
	report(progress, model.BlogStepGenerating, "Writing "+plan.Title, model.AgentNameArticleWriter)
	markdown, err := r.draft(llm.WithStage(ctx, "draft"), r.proseModel(req), brief, rb, plan)
	if err != nil {
		return nil, err
	}

	// 4. Review, then 5. revise — but only when there is something to fix.
	report(progress, model.BlogStepReviewing, "Reviewing "+plan.Title, model.AgentNameArticleWriter)
	c, err := r.review(llm.WithStage(ctx, "review"), r.structuredModel(req), brief, rb, plan, markdown)
	readIssues := readabilityIssues(markdown, audience.For(brief.Audience))
	if c != nil {
		c.Issues = append(c.Issues, readIssues...)
	}
	switch {
	case err != nil && ctx.Err() != nil:
		// Out of time or cancelled is not a critic being unavailable. Every
		// step after this would fail the same way, and what is left is an
		// unreviewed first draft — a live run stored one as a finished article.
		return nil, ctx.Err()
	case err != nil && len(readIssues) > 0:
		// The critic's reply was lost, not the checks made here.
		r.logger.Warn("blog: review failed, revising for readability only",
			zap.String("title", plan.Title), zap.Error(err))
		c = &critique{Issues: readIssues}
	case err != nil:
		// A failed review costs the revision pass, not the article. The draft
		// is already written from verified sources; discarding it because the
		// critic was unavailable would be a worse outcome than shipping it
		// unrevised.
		r.logger.Warn("blog: review failed, keeping the unrevised draft",
			zap.String("title", plan.Title), zap.Error(err))
	case len(c.Issues) == 0:
		r.logger.Info("blog: review found nothing to fix", zap.String("title", plan.Title))
	}
	if c != nil && len(c.Issues) > 0 {
		report(progress, model.BlogStepRevising,
			fmt.Sprintf("Revising %s (%d issue(s))", plan.Title, len(c.Issues)),
			model.AgentNameArticleWriter)
		revised, rerr := r.revise(llm.WithStage(ctx, "revise"), r.proseModel(req), brief, rb, plan, markdown, c)
		if rerr != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if rerr != nil {
			r.logger.Warn("blog: revision failed, keeping the reviewed draft",
				zap.String("title", plan.Title), zap.Error(rerr))
		} else {
			markdown = revised
		}
	}

	// 6. Expand if the piece came in short.
	//
	// Checked rather than trusted: the draft prompt asks for a word range and a
	// live run against a local model returned 382 words anyway. Revision can
	// also legitimately cut filler and take an already-brief article below the
	// floor, so the check belongs here, after revision, on whatever text
	// actually survived.
	//
	// The floor is the reader's rather than the pipeline's: 900 words is right
	// for a developer deep dive and wrong for a technote, which is finished
	// when the task is done.
	minWords := audience.For(brief.Audience).MinWords
	if words := wordCount(markdown); words < minWords {
		report(progress, model.BlogStepExpanding,
			fmt.Sprintf("Expanding %s (%d words, target %d)", plan.Title, words, minWords),
			model.AgentNameArticleWriter)

		expanded, eerr := r.expand(llm.WithStage(ctx, "expand"), r.proseModel(req), brief, rb, plan, markdown, words)
		switch {
		case eerr != nil && ctx.Err() != nil:
			return nil, ctx.Err()
		case eerr != nil:
			r.logger.Warn("blog: expansion failed, keeping the short article",
				zap.String("title", plan.Title), zap.Int("words", words), zap.Error(eerr))
		case wordCount(expanded) <= words:
			// A model that "expands" to something no longer than the original
			// has usually rewritten it shorter and blander. Keep what we had.
			r.logger.Warn("blog: expansion did not lengthen the article, keeping the original",
				zap.String("title", plan.Title),
				zap.Int("before", words), zap.Int("after", wordCount(expanded)))
		default:
			markdown = expanded
		}

		// One pass only. A second rarely adds substance, and each one costs a
		// full generation on a pipeline that already makes ten calls per
		// article. Still short is reported rather than retried into padding.
		if final := wordCount(markdown); final < minWords {
			r.logger.Warn("blog: article is below the target length",
				zap.String("title", plan.Title),
				zap.Int("words", final), zap.Int("target", minWords))
		}
	}

	// 7. Repair and check the diagrams. A diagram that will not parse reaches
	// the reader as a block of raw Mermaid source, so it is worth settling here
	// rather than in their browser.
	var diagramNotes []string
	markdown, diagramNotes = sanitiseDiagrams(markdown)
	for _, note := range diagramNotes {
		r.logger.Info("blog: "+note, zap.String("title", plan.Title))
	}

	// 8. Resolve citations into a reference list. This drops markers pointing
	// at sources that were never offered and renumbers what survives, so the
	// published article's references are exactly what it cites.
	// The model sometimes writes its own reference list — a dump of findings
	// with their quotes — and this step appends the real one after it.
	markdown = stripModelReferences(markdown)
	// Exactly one line per block, wherever the rewrites left it, and none
	// for a block that is not in the article.
	markdown = placeBlockMarkers(markdown, plan.blocks)
	// Figures a person checks: the numbers in the prose and in the blocks the
	// writer built that no finding and no block's checked value gives. Read
	// before the date stamp and the reference list, which are the pipeline's
	// own.
	unchecked := uncheckedFigures(markdown, rb, plan.blocks)
	if len(unchecked) > 0 {
		r.logger.Info("blog: figures to check", zap.String("title", plan.Title), zap.Strings("figures", unchecked))
		report(progress, model.BlogStepReviewing, fmt.Sprintf("%d figure(s) in %s to check before it goes live",
			len(unchecked), plan.Title), model.AgentNameArticleWriter)
	}
	if audience.For(brief.Audience).Phone {
		markdown = splitLongParagraphs(markdown)
	}
	markdown = appendDisclaimer(markdown, req.Blocks.Disclaimer)
	// The reader profile asks for a dated opener, but no prompt carries the
	// date, so the model guessed one from its training data. Write it here.
	markdown = stampLandscapeDate(markdown, r.clock())
	rawCitations := countCitations(markdown)
	markdown, refs := resolveCitations(markdown, rb)
	markdown = strings.TrimRight(markdown, "\n") + referencesMarkdown(refs)

	if len(refs) == 0 {
		// Worth saying out loud: research verified sources and the writer then
		// cited none of them, so the article is unsourced despite the pipeline
		// having done its part.
		r.logger.Warn("blog: article cites no sources",
			zap.String("title", plan.Title),
			zap.Int("citation_markers_written", rawCitations),
			zap.Int("sources_available", len(rb.Findings)))
	}

	if r.canLetterFigures() {
		markdown = ensureIllustrationFences(markdown, plan)
	}

	return &GeneratedArticle{
		Topic:       brief.Topic,
		Title:       plan.Title,
		Markdown:    markdown,
		References:  refs,
		WordCount:   len(strings.Fields(markdown)),
		CoverAngle:  plan.Angle,
		CoverAccent: plan.CoverAccent,
		CoverScene:  plan.CoverScene,
		SEO:         planSEO(plan),
		Audience:    brief.Audience,
		Industry:    brief.Industry,
		Blocks:      plan.articleBlocks(),

		UncheckedFigures: unchecked,
	}, nil
}

// researchContext is the guidance handed to the Research Agent: what the
// requester asked for, plus who will read the result.
//
// The reader is spelled out rather than assumed because research is where the
// difference starts. Asked about the same subject, a deep dive wants the
// specification and the benchmark, and a business briefing wants who has
// adopted it, what it cost them and what went wrong — and the agent only knows
// to go looking for the second kind if it is told who it is looking for.
func researchContext(brief model.BlogBrief) string {
	parts := make([]string, 0, 3)
	if g := strings.TrimSpace(brief.Context); g != "" {
		parts = append(parts, g)
	}
	reader := audience.For(brief.Audience)
	parts = append(parts, "This research will be written up as "+reader.IndefinitePiece()+
		" for "+reader.Reader+", so prioritise sources that serve that reader.")
	if sector := audience.NormalizeIndustry(brief.Industry); sector != "" {
		parts = append(parts, "The readers work in "+sector+
			"; sources about that sector specifically are worth more than general ones.")
	}
	return strings.Join(parts, "\n\n")
}

var slugRegex = regexp.MustCompile(`[^a-z0-9]+`)

// slugify is the same URL-slug helper most blogs use: lowercase, ASCII-ish,
// hyphen-separated, bounded to 60 chars to avoid filesystem surprises.
func slugify(s string) string {
	s = strings.ToLower(s)
	s = slugRegex.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 60 {
		// Cut between words: "…-need-event-str" in an address reads as broken.
		cut := s[:60]
		if i := strings.LastIndexByte(cut, '-'); s[60] != '-' && i > 0 {
			cut = cut[:i]
		}
		s = strings.TrimRight(cut, "-")
	}
	if s == "" {
		return "untitled"
	}
	return s
}

// stripOuterFence removes a ```…``` (or ```lang…```) wrapper if the LLM
// wrapped the entire response in one.
func stripOuterFence(s string) string {
	trimmed := strings.TrimSpace(s)
	if !strings.HasPrefix(trimmed, "```") {
		return s
	}
	// Drop the opening fence line.
	nl := strings.Index(trimmed, "\n")
	if nl < 0 {
		return s
	}
	inner := trimmed[nl+1:]
	// Drop the closing fence.
	if idx := strings.LastIndex(inner, "```"); idx >= 0 {
		inner = inner[:idx]
	}
	return strings.TrimSpace(inner)
}

// appendDisclaimer ends the article's text with the writer's disclaimer
// ("guidance, not advice"), before its references.
func appendDisclaimer(markdown, disclaimer string) string {
	if d := strings.TrimSpace(disclaimer); d != "" {
		return strings.TrimRight(markdown, "\n") + "\n\n" + d
	}
	return markdown
}
