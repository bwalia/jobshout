package blog

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/jobshout/server/internal/audience"
	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/research"
)

// writePlan is what the agent decides before drafting: what to call the piece
// and how to structure it.
type writePlan struct {
	// Title is chosen from what the research found, not from the topic string.
	// A topic is a subject; a title is a claim about what this particular
	// article says, and the agent is only in a position to make it after
	// reading the sources.
	Title string `json:"title"`
	// Angle is one sentence on what makes this piece worth reading, carried
	// into the draft prompt to keep a long article pointed the same way.
	Angle    string   `json:"angle"`
	Sections []string `json:"sections"`
	// CoverAccent is the cover's one accent colour (fallbackPalettes).
	CoverAccent string `json:"cover_accent"`
	// CoverScene is the diagram a drawn cover shows. Decoded tolerantly: an
	// odd shape leaves it empty and the cover derives one from the article.
	CoverScene coverScene `json:"cover_scene"`
	// SEO is what a search page shows for the article. Decoded tolerantly:
	// an odd shape costs the search fields, not the run.
	SEO planSearch `json:"seo"`
	// Figures are in-body informational images (flow, comparison, …), planned
	// only when this run can actually draw. Omitted or empty is fine.
	Figures []figureBrief `json:"figures"`

	// blocks are the article's interactive blocks, set by buildBlocks after
	// planning; the writing steps are told where they go (toolNote).
	blocks []articleBlock
}

// figureBrief is one planned in-body figure: a kind, the section it belongs
// under, and the facts the picture must show.
type figureBrief struct {
	Kind    string `json:"kind"`
	Section string `json:"section"`
	Content string `json:"content"`
}

// UnmarshalJSON decodes a planned figure tolerantly, as the redraw planner
// does (figureJSON): a model that gives content as a list must not fail the
// whole run at the plan step, as it did on prod on 2026-11-16.
func (f *figureBrief) UnmarshalJSON(b []byte) error {
	var j figureJSON
	if err := json.Unmarshal(b, &j); err != nil {
		return err
	}
	*f = figureBrief{Kind: string(j.Kind), Section: string(j.Section), Content: string(j.Content)}
	return nil
}

// flexibleString accepts whatever shape a model gives a cover hint: a string,
// an array of strings (["lighthouse","hull"]), or objects and arrays of
// objects ([{"name":"lighthouse"}]). Every string inside is kept, joined with
// commas. It is a styling hint, so an odd shape must not fail the whole run —
// that killed int runs on 17 and 20 Sep at the plan step.
type flexibleString string

func (s *flexibleString) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	var parts []string
	collectStrings(v, &parts)
	*s = flexibleString(strings.Join(parts, ", "))
	return nil
}

// collectStrings appends every non-blank string in v, walking object values
// in key order so the result is stable.
func collectStrings(v any, out *[]string) {
	switch t := v.(type) {
	case string:
		if t = strings.TrimSpace(t); t != "" {
			*out = append(*out, t)
		}
	case []any:
		for _, e := range t {
			collectStrings(e, out)
		}
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			collectStrings(t[k], out)
		}
	}
}

func (s flexibleString) String() string { return string(s) }

// plan chooses a title and an outline from the research brief.
func (r *Runner) plan(ctx context.Context, modelName string, brief model.BlogBrief, rb *research.Brief) (*writePlan, error) {
	figureAsk, extraJSON := "", ""
	if r.canLetterFigures() {
		kinds, format := r.figureKinds()
		figureAsk = `
6. One or two in-article figures that would teach something. Each names a
   kind (` + kinds + `), the section
   it belongs under, and the facts to put on the figure — labels, rows or
   steps, not a decorative scene.
` + format
		extraJSON = `, "figures": [{"kind":"process","section":"...","content":"..."}]`
	}

	reader := audience.For(brief.Audience)

	prompt := fmt.Sprintf(`%s

TOPIC (a subject, not a title):
%s

GUIDANCE FROM THE REQUESTER:
%s
%s
WHAT THE RESEARCH FOUND:
%s

VERIFIED FINDINGS YOU MAY BUILD ON:
%s

Decide:
1. A title. Base it on what the research actually found — the specific, current
   thing worth saying about this topic — not on restating the topic.
   %s
2. One sentence on the angle: what a reader gets from this piece.
3. %s section headings that deliver that angle.
4. The cover's accent colour, one word that suits the subject: amber,
   emerald, ice, violet or copper.
5. A cover diagram: the one layout below that best pictures this article's
   argument (do not default to flow: use flow only when the point is a
   sequence of steps), with 2-6 labels of 1-3 words each in this article's own terms
   (section ideas, not sector names), a "stat" only when a finding states that
   exact figure (otherwise ""), an "eyebrow" of 1-3 words naming the field,
   %s, and %s.
%s
%s
%s
The title must be about the TOPIC given above; research that wandered off it is not a reason to change subject.

Respond with JSON only, in exactly this shape:
{"title": "...", "angle": "...", "sections": ["...", "..."], "cover_accent": "...", "cover_scene": {"layout": "...", "labels": ["...", "..."], "stat": "", "eyebrow": "...", "headline": "...", "dek": "...", "notes": ["...", "..."], "facts": [{"figure": "...", "label": "..."}], "trend": [], "trend_from": "", "trend_to": "", "picture": "..."}, "seo": {"phrase": "...", "title": "...", "description": "..."}%s}`,
		reader.PlanningLine(),
		brief.Topic,
		guidanceOrNone(brief.Context),
		industryBlock(brief),
		orNone(rb.Summary),
		formatFindings(rb.Findings),
		reader.TitleStyle,
		reader.Sections,
		coverCardAsk,
		coverPictureAsk,
		coverLayoutGuide,
		seoAsk,
		figureAsk,
		extraJSON,
	)

	return r.askPlan(ctx, modelName, prompt)
}

// planNoTitleRetry is added to the plan prompt when a reply parsed as JSON but
// carried no title.
const planNoTitleRetry = "\n\nYour previous reply had no \"title\". Reply with one JSON object " +
	"whose top-level keys are exactly the ones shown above, starting with \"title\"."

// askPlan asks for the plan and insists on a title.
//
// A reply can be valid JSON and still not be a plan: on int, qwen3.8 answered
// the outline with JSON that had no title, and the whole run failed at
// "Planning" with nothing to show for it. That is a reply to ask for again, as
// unparseable JSON already is. A plan nested one level down ({"plan": {...}})
// is taken as it is.
func (r *Runner) askPlan(ctx context.Context, modelName, prompt string) (*writePlan, error) {
	var reply string
	for attempt, p := range []string{prompt, prompt + planNoTitleRetry} {
		var plan writePlan
		var err error
		reply, err = r.generateJSONReply(ctx, modelName, "plan", p, maxPlanTokens, &plan)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(plan.Title) == "" {
			unwrapPlan(reply, &plan)
		}
		plan.Title = strings.TrimSpace(plan.Title)
		if plan.Title != "" {
			return &plan, nil
		}
		if attempt == 0 {
			r.logger.Warn("blog: the plan had no title, asking again",
				zap.String("model", modelName), zap.String("reply", replySnippet(reply, 300)))
		}
	}
	return nil, fmt.Errorf("plan: model returned no title (reply began: %s)", replySnippet(reply, 160))
}

// replySnippet is the start of a model reply on one line, for an error or log.
func replySnippet(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// unwrapPlan fills plan from the first object, one level down, that carries a
// title, for a model that wrapped its answer as {"plan": {...}}. It leaves plan
// unchanged when there is none.
func unwrapPlan(reply string, plan *writePlan) {
	var outer map[string]json.RawMessage
	if json.Unmarshal([]byte(llm.ExtractJSON(reply)), &outer) != nil {
		return
	}
	keys := make([]string, 0, len(outer))
	for k := range outer {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		var inner writePlan
		if json.Unmarshal(outer[k], &inner) == nil && strings.TrimSpace(inner.Title) != "" {
			*plan = inner
			return
		}
	}
}

// draft writes the article against the plan and the verified findings.
//
// The findings are numbered and the model is told to cite by number, rather
// than being asked to produce URLs itself. A model writing a URL from memory
// invents one that looks right; a model writing "[3]" can only be wrong about
// which source it meant, and that is a mistake the review pass can catch.
func (r *Runner) draft(
	ctx context.Context, modelName string, brief model.BlogBrief, rb *research.Brief, plan *writePlan,
) (string, error) {
	reader := audience.For(brief.Audience)

	prompt := fmt.Sprintf(`%s

TITLE: %s
ANGLE: %s

SECTIONS TO COVER:
%s
%s
GUIDANCE FROM THE REQUESTER:
%s
%s
SOURCES — these are the only facts you may present as established. Each is
numbered; cite one by putting its number in square brackets, like [2], at the
end of the sentence that relies on it.
%s

Requirements:
- Pure markdown. No code fence around the whole response, no HTML.
- Start with a single H1 line: # %s
- Use H2/H3 headings for the sections above.
%s
- When comparing options, versions or trade-offs, write a markdown table.
- Cite a source with [n] wherever you state a specific fact, version, number or
  quotation drawn from it. Do not cite a number that is not in the list above.
- Anything describing HOW A TECHNOLOGY WORKS is a factual claim and needs a
  citation — what runs where, what a component does, what replaces what. This
  holds even when it feels like common background knowledge. If no source above
  supports it, leave it out; a shorter accurate article beats a longer one with
  a confident mistake in it.
- You may explain, contextualise, draw connections and give opinions in your own
  voice. What you may not do is assert an unsupported mechanism as fact.
- Do NOT write a "Further Reading" or "References" section. The reference list
  is generated separately from the citations you use.

%s
%s
%s
Return only the markdown article — no preamble, no meta commentary.`,
		reader.WritingLine(),
		plan.Title,
		plan.Angle,
		formatSections(plan.Sections),
		searchNote(plan),
		guidanceOrNone(brief.Context),
		industryBlock(brief),
		formatSources(rb),
		plan.Title,
		reader.DraftRules(),
		r.visualRules(),
		r.plannedFiguresNote(plan),
		toolNote(plan, "draft"),
	)

	resp, err := r.generate(ctx, modelName, brief, prompt)
	if err != nil {
		return "", fmt.Errorf("draft: %w", err)
	}
	md := stripOuterFence(strings.TrimSpace(resp))
	if md == "" {
		return "", fmt.Errorf("draft: model returned an empty article")
	}
	return md, nil
}

// critique is the agent reading its own draft before anyone else does.
type critique struct {
	// Issues are concrete problems to fix. An empty list means the draft is
	// good enough to ship as-is, which is a real outcome and not a failure.
	Issues []string `json:"issues"`
}

// review asks the model what is wrong with the draft it just wrote.
//
// Separating review from revision matters more than it looks. Asking a model to
// "improve this" in one pass mostly produces a reworded version of the same
// article, because it has nothing to aim at. Making it first name specific
// defects, then fix those named defects, gives the second pass something
// concrete to act on — and gives us a record of what it thought was wrong.
func (r *Runner) review(
	ctx context.Context, modelName string, brief model.BlogBrief,
	rb *research.Brief, plan *writePlan, markdown string,
) (*critique, error) {
	reader := audience.For(brief.Audience)

	prompt := fmt.Sprintf(`%s

INTENDED TITLE: %s
INTENDED ANGLE: %s

AVAILABLE SOURCES (cited by number in the draft):
%s

DRAFT:
%s

Find concrete problems. Look specifically for:

- UNCITED TECHNICAL ASSERTIONS. This is the most important check. Any sentence
  explaining how something works — what runs where, what a component does, what
  happens to data, what a technology replaces — is a factual claim, even when it
  sounds like general background. If it has no [n] citation, flag it. Judge it
  on its own merits too: if such a sentence is technically WRONG, say so plainly
  and say what is actually true. Do not assume the writer got the basics right.
- Specific claims (versions, numbers, dates, capabilities) presented as fact with
  no [n] citation, or citing a number that is not in the source list.
- Claims that go further than the cited source actually supports.
- Filler: paragraphs that restate the heading, or that would survive being
  deleted without the reader losing anything.
- Sections that do not deliver the intended angle.
- Sections that are too thin to be useful — a heading with one short paragraph
  under it.
- Diagrams drawn as ASCII art instead of a mermaid fence — boxes made of dashes,
  arrows made of hyphens. Flag every one.
- Decision nodes in a diagram whose branches all lead to the same place, which
  makes the decision meaningless.
- A diagram that contradicts the prose around it, or that no sentence refers to.
- An illustration fence that describes a decorative scene, animation, or
  generic office instead of a labeled figure (flow, comparison, architecture,
  process, or annotated concept). Flag it so the revision can rewrite the
  fence as a specific kind with the facts to render.
%s%s
%s
List each problem as one specific, actionable sentence naming where it occurs.
If the draft has no real problems, return an empty list — do not invent work.

Respond with JSON only, in exactly this shape:
{"issues": ["...", "..."]}`,
		reader.ReviewLine(),
		plan.Title, plan.Angle, formatSources(rb), markdown,
		reader.ReviewExtras(), rulesCheck(brief), toolNote(plan, "review"))

	var c critique
	if err := r.generateJSON(ctx, modelName, "review", prompt, maxPlanTokens, &c); err != nil {
		return nil, err
	}

	out := make([]string, 0, len(c.Issues))
	for _, issue := range c.Issues {
		if s := strings.TrimSpace(issue); s != "" {
			out = append(out, s)
		}
	}
	c.Issues = out
	return &c, nil
}

// revise rewrites the draft to address the critique.
func (r *Runner) revise(
	ctx context.Context, modelName string, brief model.BlogBrief,
	rb *research.Brief, plan *writePlan, markdown string, c *critique,
) (string, error) {
	reader := audience.For(brief.Audience)

	prompt := fmt.Sprintf(`You are revising %s to fix specific problems a reviewer found.
It is written for %s, and every fix has to keep it that way.

TITLE: %s

AVAILABLE SOURCES (cite by number):
%s

PROBLEMS TO FIX:
%s
%s
CURRENT DRAFT:
%s

Rewrite the article addressing every problem listed.

For an uncited or incorrect technical claim you have exactly three options:
cite a source above that genuinely supports it, correct it to what is actually
true, or delete the sentence. Do not invent a citation number, and do not blur a
claim into vagueness to avoid having to support it — a sentence that survives by
saying nothing is worse than one that is gone.

Keep everything that was already working. Preserve the H1 title, the markdown
structure, the length, and any mermaid diagrams and illustration fences that
were fine. If a diagram was flagged, fix it in place — redraw it as a mermaid
fence if it was ASCII art, or delete it if it was not earning its space. Never
convert a mermaid fence back into text. If an illustration was flagged as
decorative, rewrite it as `+"```"+`illustration <kind> whose body lists the
article's actual labels, rows or steps. Do not add a "Further Reading" or
"References" section.
%s
Return only the revised markdown article — no preamble, no commentary on what
you changed.`,
		reader.IndefinitePiece(), reader.Reader,
		plan.Title, formatSources(rb), formatIssues(c.Issues), rulesBlock(brief), markdown, toolNote(plan, "revise"))

	resp, err := r.generate(ctx, modelName, brief, prompt)
	if err != nil {
		return "", fmt.Errorf("revise: %w", err)
	}
	md := stripOuterFence(strings.TrimSpace(resp))
	if md == "" {
		return "", fmt.Errorf("revise: model returned an empty article")
	}
	return md, nil
}

// diagramRules is appended to the drafting and revision prompts.
//
// Every rule here comes from watching the models actually try. Both were asked
// for six diagrams and both produced six that render, but what they are good at
// differs sharply, and the failures are specific rather than general:
//
//   - Sequence, state and entity-relationship diagrams come out well. Those
//     three have distinctive syntax that is hard to fake, and the models used
//     it correctly — real participants and aliases, real [*] terminals, real
//     cardinality markers.
//   - Class diagrams do not. Asked for one, both models produced a flowchart
//     instead, and one of them wired it into a meaningless ring: Agent to
//     Searcher to Fetcher to Document to Finding and back to Agent. So class
//     diagrams are steered away from entirely.
//   - Decision nodes are the reliable failure. Both models drew "TLS
//     terminate?" with the Yes branch and the No branch going to the same
//     node — a question whose answer changes nothing. Hence the explicit rule.
//
// The ban on ASCII art is the point of the whole feature: a diagram made of
// dashes and arrows in a code fence is worse than no diagram, because it
// survives review looking deliberate.
const diagramRules = `
DIAGRAMS:

Include one Mermaid diagram where a diagram genuinely explains something
faster than a paragraph — a request path, a protocol exchange, a lifecycle,
a data model. Do not add one to every section, and do not add one that
merely restates a list. A second visual idea belongs in an illustration
of the right kind, not another flowchart.

Write them as a mermaid code fence:

  ` + "```" + `mermaid
  sequenceDiagram
      participant C as Client
      participant S as Server
      C->>S: request
      S-->>C: response
  ` + "```" + `

Use whichever of these fits:
  sequenceDiagram    an exchange between parties over time
  stateDiagram-v2    a lifecycle, with [*] as the start and end
  erDiagram          a data model, with cardinality and typed attributes
  flowchart LR/TD    a path through a system

Rules:
- NEVER draw a diagram with ASCII art — no boxes made of dashes and pipes, no
  arrows made of hyphens and angle brackets. A mermaid fence or nothing.
- Do not use classDiagram. Model structure as a flowchart instead.
- Every decision node must have branches that lead somewhere DIFFERENT. If both
  answers go to the same place, it is not a decision — delete the node.
- Label nodes with short readable text: A[Load Balancer], not just LB.
- Keep it under about twelve nodes. A diagram nobody can read helps nobody.
- The diagram must agree with the surrounding prose and with the sources. It is
  a claim like any other, not decoration.
`

// illustrationRules is appended to the diagram rules only when the run can
// actually draw.
//
// Offering it unconditionally would be worse than not offering it: a model told
// it may request pictures will request them, illustrateBody would strip every
// block on a server with no image provider, and the article would arrive with
// paragraphs referring to figures that are not there.
//
// It is deliberately stingier than the diagram rules. A diagram costs the model
// a few hundred tokens; an illustration costs minutes of a single shared GPU,
// and one picture that explains the argument is enough.
//
// The body shapes are the planner's (figureKinds), because only those can be
// drawn as a diagram. These rules used to ask for "a sentence a screen-reader
// user would find useful": writers turned the planner's lists into prose and
// bare lists, and none of 7 planned figures on int and prod (2026-11-16/17)
// could be drawn.
func (r *Runner) illustrationRules() string {
	kinds, format := r.figureKinds()
	return fmt.Sprintf(`
ILLUSTRATIONS:

You may request up to %d generated figures, and should use 1–2 in a
long piece. Place each after the H2 it belongs to. The pipeline will add
1–2 if you forget.

These are informational figures — a reader should learn something by
looking at them. They are not decorative art, animations, or metaphorical
scenes of people in offices.

Keep mermaid for a precise sequence, state or ER diagram. Do not replace a
mermaid fence with an illustration.

Each fence names a kind (%s) and its body is the
figure's content: ONE line in one of the shapes below, nothing else — no
sentences, no "name: value" pairs, no plain list without arrows or a centre.
%s

The fence itself, with that unrelated example:

  `+"```"+`illustration process
  Mix dough → Proof → Shape loaves → Bake
  `+"```"+`

Rules:
- Every label names a real thing THIS article discusses, in its own words.
- Never request more than %d. The pipeline drops extras.
`, maxInlineIllustrations, kinds, format, maxInlineIllustrations)
}

// tableRules is always on: a comparison the reader can scan does not need
// an image generator, and goldmark already renders GFM tables.
const tableRules = `
TABLES:

When the article compares options, versions, or trade-offs, write a
GitHub-flavored markdown table in the prose — real columns the reader can
scan. A generated comparison figure can sit next to a table; it does not
replace one that has numbers.
`

// visualRules is the visual half of the drafting prompt: diagrams and
// tables always, plus illustrations when this run has a generator behind it.
func (r *Runner) visualRules() string {
	rules := diagramRules + tableRules
	if r.canLetterFigures() {
		rules += r.illustrationRules()
	}
	return rules
}

// plannedFiguresNote reminds the writer of figures the planner already
// chose, so the draft emits typed fences instead of inventing scenes.
func (r *Runner) plannedFiguresNote(plan *writePlan) string {
	if !r.canLetterFigures() || plan == nil || len(plan.Figures) == 0 {
		return ""
	}
	return "PLANNED FIGURES — emit an illustration fence for each under its section, with that kind and " +
		"its content copied exactly as the fence body (it is already in a shape that can be drawn):\n" +
		formatFigures(plan.Figures)
}

func formatFigures(figs []figureBrief) string {
	var b strings.Builder
	for _, f := range figs {
		kind := strings.TrimSpace(f.Kind)
		if kind == "" {
			kind = string(kindConcept)
		}
		fmt.Fprintf(&b, "- [%s] %s: %s\n", kind, orNone(f.Section), strings.TrimSpace(f.Content))
	}
	return b.String()
}

// Target article length for the default developer article. The draft prompt
// asks for this range, but asking is not getting: a live run against a local
// model produced 382 words against the same instruction. So the floor is
// checked rather than trusted, which is the same stance this package takes on
// citations.
//
// Every reader has its own range now — a technote that runs to 1400 words has
// stopped being a technote — so the pipeline checks audience.Profile.MinWords
// and these two survive as the developer profile's numbers, which is what
// callers outside this package (and the tests) mean when they ask.
const (
	MinArticleWords = 900
	MaxArticleWords = 1400
)

// industryBlock is the sector framing for a brief, as its own prompt block.
//
// It returns a trailing newline when there is one and the empty string when
// there is not, so the prompts splice it in without leaving a stray blank
// heading on the runs — the overwhelming majority — that name no industry.
func industryBlock(brief model.BlogBrief) string {
	s := audience.IndustryBrief(brief.Industry)
	if s != "" {
		s = "\n" + s + "\n"
	}
	return s + styleBlock(brief) + rulesBlock(brief)
}

// styleBlock is the writer agent's own style instructions, when it has any.
// It rides with the industry framing into every prompt that shapes the piece,
// and is told plainly that it cannot override the rules on sources: a style
// is how to write, never licence to assert what the research did not find.
func styleBlock(brief model.BlogBrief) string {
	style := strings.TrimSpace(brief.Style)
	if style == "" {
		return ""
	}
	return "\nHOUSE STYLE — this writer's own instructions. Follow them for tone, length,\n" +
		"structure and what to include; they never override the rules on sources and\n" +
		"citations:\n" + style + "\n"
}

// rulesBlock is the writer agent's content rules, when it has any. They are
// stricter than the style: the review checks the draft against them (see
// rulesCheck) and the revision has to fix every break.
func rulesBlock(brief model.BlogBrief) string {
	rules := strings.TrimSpace(brief.Rules)
	if rules == "" {
		return ""
	}
	return "\nCONTENT RULES — non-negotiable. Every sentence must keep these. Where a rule\n" +
		"and the angle or the house style disagree, the rule wins; leave the point out\n" +
		"rather than break a rule:\n" + rules + "\n"
}

// rulesCheck is the review's extra check for a writer with content rules.
func rulesCheck(brief model.BlogBrief) string {
	rules := strings.TrimSpace(brief.Rules)
	if rules == "" {
		return ""
	}
	// Starts on its own line: the audience's review checks before it end
	// without a newline.
	return "\n- BREAKS OF THE WRITER'S CONTENT RULES. Check every sentence against these\n" +
		"  rules and flag each one that breaks a rule, quoting it and naming the rule.\n" +
		"  A break is always a problem, however good the sentence is otherwise:\n" +
		indentLines(rules, "  ") + "\n"
}

// indentLines prefixes every line of s.
func indentLines(s, prefix string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n")
}

// expand fills out an article that came in under the target length.
//
// It is deliberately not "write more". A model told to lengthen a piece pads it
// — restating the heading, adding a paragraph of throat-clearing before each
// section — which makes the article longer and worse. So it is given the
// specific sections that are thin, told what material it still has available,
// and told which kinds of expansion actually carry weight.
func (r *Runner) expand(
	ctx context.Context, modelName string, brief model.BlogBrief, rb *research.Brief,
	plan *writePlan, markdown string, currentWords int,
) (string, error) {
	reader := audience.For(brief.Audience)

	prompt := fmt.Sprintf(`%s

TITLE: %s
ANGLE: %s

GUIDANCE FROM THE REQUESTER:
%s
%s
SOURCES you may draw on — cite by number, e.g. [2]:
%s

CURRENT ARTICLE:
%s

Expand it to at least %d words by adding substance, not padding. Specifically:
- Develop the sections that are thinnest. A section of one short paragraph is
  the first place to look.
%s
- Draw on sources you have not used yet, if any are relevant.

Do NOT:
- Restate the heading as the first sentence of a section.
- Add a preamble to each section explaining what the section will cover.
- Add filler like "in today's fast-moving landscape".
- Introduce facts no source supports. If you cannot support it, do not add it.
- Add a "Further Reading" or "References" section.

Keep the existing title, structure, every citation that is already there,
and any mermaid or illustration fences.%s
Return only the expanded markdown article — no preamble, no commentary.`,
		reader.ExpandLine(currentWords),
		plan.Title, plan.Angle,
		guidanceOrNone(brief.Context),
		industryBlock(brief),
		formatSources(rb),
		markdown,
		reader.MinWords,
		reader.ExpandRules(),
		toolNote(plan, "expand"),
	)

	resp, err := r.generate(ctx, modelName, brief, prompt)
	if err != nil {
		return "", fmt.Errorf("expand: %w", err)
	}
	md := stripOuterFence(strings.TrimSpace(resp))
	if md == "" {
		return "", fmt.Errorf("expand: model returned an empty article")
	}
	return md, nil
}

// wordCount counts words the way the UI reports them.
func wordCount(markdown string) int { return len(strings.Fields(markdown)) }

// Generation ceilings, in tokens. See the note in research/agent.go — these
// bound a runaway rather than shape the output.
//
// The article ceiling is deliberately roomy: a 1400-word piece is roughly 1900
// tokens of prose, and markdown structure and code blocks push it higher.
// Truncating a finished article mid-sentence would be a worse failure than the
// one this guards against.
const (
	// maxArticleTokens covers drafting, revising and expanding, for readers
	// whose longest piece fits in it. See articleTokens.
	maxArticleTokens = 4000
	// maxPlanTokens covers the outline and the review, both short JSON.
	maxPlanTokens = 2000
)

// articleTokens is the generation ceiling for one reader's article.
//
// A fixed 4000 was sized for 1400-word pieces. The Insights reader asks for up
// to 3400 words, and a live draft for it ran into the ceiling and stopped
// mid-sentence. Two tokens a word leaves room for tables, diagrams and code.
func articleTokens(brief model.BlogBrief) int {
	return max(maxArticleTokens, audience.For(brief.Audience).MaxWords*2)
}

// generate asks for article prose for brief's reader.
//
// A reply that stops at the token ceiling is cut back to its last complete
// block. The ceiling still bounds a runaway, but an article must not end
// half-way through a sentence.
func (r *Runner) generate(ctx context.Context, modelName string, brief model.BlogBrief, prompt string) (string, error) {
	limit := articleTokens(brief)
	resp, err := r.complete(ctx, modelName, prompt, limit, r.cfg.ProseNumCtx, false)
	if err != nil {
		return "", err
	}
	if resp.FinishReason != "length" {
		return resp.Content, nil
	}
	trimmed := trimIncompleteTail(resp.Content)
	r.logger.Warn("blog: the model ran into the token ceiling, dropped the unfinished ending",
		zap.String("model", modelName), zap.Int("max_tokens", limit),
		zap.Int("words_kept", wordCount(trimmed)), zap.Int("words_dropped", wordCount(resp.Content)-wordCount(trimmed)))
	if strings.TrimSpace(trimmed) == "" {
		return "", fmt.Errorf("the reply stopped at the %d-token ceiling before finishing a paragraph", limit)
	}
	return trimmed, nil
}

// generateJSON asks for a JSON reply and decodes it into v.
//
// The stages that ask for JSON used to fail the article outright on a reply
// they could not parse, which made the choice of model hostage to one fragile
// parse. Now a malformed reply is repaired where it can be and asked for again
// where it cannot.
func (r *Runner) generateJSON(
	ctx context.Context, modelName, stage, prompt string, maxTokens int, v any,
) error {
	_, err := r.generateJSONReply(ctx, modelName, stage, prompt, maxTokens, v)
	return err
}

// generateJSONReply is generateJSON that also returns the reply it decoded,
// for a caller that checks the result and needs to say what came back.
func (r *Runner) generateJSONReply(
	ctx context.Context, modelName, stage, prompt string, maxTokens int, v any,
) (string, error) {
	var last string
	err := llm.GenerateJSON(ctx, stage, prompt, v,
		func(ctx context.Context, p string) (string, error) {
			// JSON mode, as research and the course generator already ask
			// for. On the prompt alone, a reviewer handed a 2900-word draft
			// answered "Here is a harsh critique of the draft:" twice, and the
			// article went out unrevised.
			resp, err := r.complete(ctx, modelName, p, maxTokens, 0, true)
			if err != nil {
				return "", err
			}
			last = resp.Content
			return resp.Content, nil
		},
		func(reply string, err error) {
			r.logger.Warn("blog: could not parse the model's JSON, asking again",
				zap.String("stage", stage), zap.String("model", modelName), zap.Error(err))
		},
	)
	return last, err
}

// complete is the single point where the writer talks to the LLM. numCtx is
// the context window to ask for; zero leaves it to the client. jsonReply asks
// the provider to constrain the reply to JSON.
func (r *Runner) complete(ctx context.Context, modelName, prompt string, maxTokens, numCtx int, jsonReply bool) (*llm.GenerateResponse, error) {
	resp, err := r.llm.Generate(ctx, llm.GenerateRequest{
		Model:     modelName,
		MaxTokens: maxTokens,
		NumCtx:    numCtx,
		JSON:      jsonReply,
		Messages:  []llm.Message{{Role: llm.RoleUser, Content: asOf(time.Now()) + prompt}},
	})
	if err != nil {
		return nil, err
	}
	if resp == nil || strings.TrimSpace(resp.Content) == "" {
		return nil, fmt.Errorf("empty response from %s", r.llm.ProviderName())
	}
	return resp, nil
}

// asOf dates a prompt. Without it the model writes as of its training data:
// "Her Majesty's Revenue and Customs", last year's rates and tax year.
func asOf(now time.Time) string {
	return "Today is " + now.Format("2 January 2006") +
		". Write as of today: current names, office-holders, rates and tax years.\n\n"
}

// formatFindings numbers the verified claims for a prompt.
func formatFindings(findings []research.Finding) string {
	if len(findings) == 0 {
		return "(none)"
	}
	var b strings.Builder
	for i, f := range findings {
		fmt.Fprintf(&b, "[%d] %s\n    source: %s\n", i+1, f.Claim, f.SourceURL)
	}
	return b.String()
}

// formatSources numbers the sources exactly as the draft is told to cite them.
//
// The numbering is 1-based and shared by every prompt in this file, so the [n]
// a draft writes, the [n] the reviewer checks and the [n] the reference list is
// built from all refer to the same source.
func formatSources(rb *research.Brief) string {
	if rb == nil || len(rb.Findings) == 0 {
		return "(none)"
	}
	var b strings.Builder
	for i, f := range rb.Findings {
		fmt.Fprintf(&b, "[%d] %s\n    from: %s\n    supporting quote: %s\n",
			i+1, f.Claim, f.SourceURL, f.Quote)
	}
	return b.String()
}

func formatSections(sections []string) string {
	if len(sections) == 0 {
		return "(decide the structure yourself)"
	}
	var b strings.Builder
	for _, s := range sections {
		fmt.Fprintf(&b, "- %s\n", s)
	}
	return b.String()
}

func formatIssues(issues []string) string {
	var b strings.Builder
	for i, s := range issues {
		fmt.Fprintf(&b, "%d. %s\n", i+1, s)
	}
	return b.String()
}

func guidanceOrNone(s string) string {
	return orNone(strings.TrimSpace(s))
}

func orNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "(none given)"
	}
	return s
}
