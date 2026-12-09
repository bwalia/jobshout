package blog

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"

	"go.uber.org/zap"

	"github.com/jobshout/server/internal/integration/adapters/opsapi"
	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/research"
)

// The calculator step (writer_interactive). After the plan and before the
// draft, the writer may design one calculator for the article: an OpsAPI form
// in the website's workspace, made of data (fields, formulas, result
// sentences) and never of HTML or script. It is proved before the article
// mentions it: worked examples run through the form on the server, and a form
// still failing them after one repair round is thrown away. Writing then puts
// the [[opsapi-tool]] line where it goes, and render swaps that line for the
// form's embed_html. The form stays a draft; it goes live with its post.
//
// The model designs it by the opsapi-interactive-content skill, copied into
// interactive/.

// toolMarker is the line an article's markdown holds where its calculator goes.
const toolMarker = "[[opsapi-tool]]"

const (
	// maxToolTokens bounds the calculator's design: a dozen fields with their
	// formulas and sentences, and the worked examples.
	maxToolTokens = 8000
	// maxToolTests caps the worked examples run per round (opsapi allows 60
	// checks a minute per key).
	maxToolTests = 10
	// maxToolTolerance is the most a worked example may round by, relative.
	maxToolTolerance = 0.001
)

// FormsAuthor is the slice of the opsapi client the calculator step uses: the
// website the run's posts are filed on, so the form is in the post's
// workspace. Nil on GenerateRequest means no calculators.
type FormsAuthor interface {
	// CheckForms is nil when the key may read the website's forms.
	CheckForms(ctx context.Context) error
	CreateForm(ctx context.Context, body map[string]any) (*opsapi.Form, error)
	UpdateForm(ctx context.Context, formUUID string, body map[string]any) (*opsapi.Form, error)
	EvaluateForm(ctx context.Context, formUUID string, answers map[string]any) (*opsapi.Evaluation, error)
	GetForm(ctx context.Context, formUUID string) (*opsapi.Form, error)
	DeleteForm(ctx context.Context, formUUID string) error
}

// checkedForms is one run's FormsAuthor. The website's forms are read once,
// before the first calculator is designed, and a refusal (of that read, or of
// a form being created or changed) is kept for the rest of the run, so a key
// without forms does not pay for a design call in every article.
type checkedForms struct {
	FormsAuthor
	checked bool
	refused error
}

// CheckForms reads the website's forms the first time; after that it is the
// run's refusal, if any.
func (f *checkedForms) CheckForms(ctx context.Context) error {
	if f.checked {
		return f.refused
	}
	f.checked = true
	return f.keep(f.FormsAuthor.CheckForms(ctx))
}

func (f *checkedForms) CreateForm(ctx context.Context, body map[string]any) (*opsapi.Form, error) {
	form, err := f.FormsAuthor.CreateForm(ctx, body)
	return form, f.keep(err)
}

func (f *checkedForms) UpdateForm(ctx context.Context, formUUID string, body map[string]any) (*opsapi.Form, error) {
	form, err := f.FormsAuthor.UpdateForm(ctx, formUUID, body)
	return form, f.keep(err)
}

// keep remembers a forms refusal. A refused delete is not one: the key a
// writer is meant to use may not delete, and still builds calculators.
func (f *checkedForms) keep(err error) error {
	if errors.Is(err, opsapi.ErrFormsUnavailable) {
		f.refused = err
	}
	return err
}

// noFormsNote is the run note for a website whose key may not use forms.
const noFormsNote = "No calculator in %s: the website's key needs forms read, create and update " +
	"(the \"Interactive website content\" preset)"

//go:embed interactive/SKILL.md interactive/form-fields.md interactive/formulas.md interactive/alerts-and-remember.md
var interactiveSkill embed.FS

// toolSkill is the skill text the design prompts carry, SKILL.md first.
var toolSkill = func() string {
	var b strings.Builder
	for _, name := range []string{"SKILL.md", "form-fields.md", "formulas.md", "alerts-and-remember.md"} {
		data, _ := interactiveSkill.ReadFile("interactive/" + name) // embedded: cannot fail
		b.Write(data)
		b.WriteString("\n\n")
	}
	return b.String()
}()

// articleTool is a proved calculator and where the draft puts it.
type articleTool struct {
	model.ArticleTool
	// Intro is the sentence the article points to it with.
	Intro string
	// Placement is the section heading it follows.
	Placement string
}

// toolDesign is the model's calculator for one article.
type toolDesign struct {
	// Form is create_form's body: title, description, fields, settings.
	// Anything but an object (null, false) is "this article needs none".
	Form      json.RawMessage `json:"form"`
	Tests     []toolTest      `json:"tests,omitempty"`
	Placement string          `json:"placement,omitempty"`
	Intro     string          `json:"intro,omitempty"`
}

// form is the design's form, nil when it has none.
func (d toolDesign) form() map[string]any {
	var m map[string]any
	if json.Unmarshal(d.Form, &m) != nil {
		return nil
	}
	return m
}

// toolTest is one worked example, as the skill's test_form takes it.
type toolTest struct {
	Name       string            `json:"name,omitempty"`
	Answers    map[string]any    `json:"answers,omitempty"`
	Expect     map[string]any    `json:"expect,omitempty"`
	ExpectText map[string]string `json:"expect_text,omitempty"`
	Tolerance  float64           `json:"tolerance,omitempty"`
}

// buildTool designs, creates and proves the article's calculator. Nil when
// the article is better without one or the calculator could not be proved;
// the run note says why. Nothing here fails the article.
func (r *Runner) buildTool(
	ctx context.Context, req GenerateRequest, brief model.BlogBrief,
	rb *research.Brief, plan *writePlan, progress ProgressFunc,
) *articleTool {
	note := func(format string, args ...any) {
		report(progress, model.BlogStepOutlining, fmt.Sprintf(format, args...), model.AgentNameArticleWriter)
	}
	if err := req.Forms.CheckForms(ctx); errors.Is(err, opsapi.ErrFormsUnavailable) {
		r.logger.Warn("blog: no calculator, the website's forms are unavailable", zap.Error(err))
		note(noFormsNote, plan.Title)
		return nil
	} else if err != nil {
		r.logger.Warn("blog: could not read the website's forms, designing anyway", zap.Error(err))
	}
	note("Deciding whether %s needs a calculator", plan.Title)
	ctx = llm.WithStage(ctx, "tool")
	modelName := r.structuredModel(req)

	var d toolDesign
	if err := r.toolJSON(ctx, modelName, r.toolPrompt(brief, rb, plan), &d); err != nil {
		r.logger.Warn("blog: designing a calculator failed", zap.String("title", plan.Title), zap.Error(err))
		note("No calculator in %s: designing one failed", plan.Title)
		return nil
	}
	if d.form() == nil {
		note("No calculator in %s: it does not need one", plan.Title)
		return nil
	}

	var form *opsapi.Form
	var problems []string
	for round := 1; ; round++ {
		var err error
		form, problems, err = r.tryTool(ctx, req.Forms, form, d)
		if errors.Is(err, opsapi.ErrFormsUnavailable) {
			r.logger.Warn("blog: no calculator, the website's forms are unavailable", zap.Error(err))
			note(noFormsNote+"%s", plan.Title, r.dropTool(ctx, req.Forms, form))
			return nil
		}
		if len(problems) == 0 || round == 2 {
			break
		}
		// One repair round: the model gets the server's words back.
		note("Fixing the calculator for %s (%d problem(s))", plan.Title, len(problems))
		var fixed toolDesign
		if err := r.toolJSON(ctx, modelName, r.toolRepairPrompt(rb, d, problems), &fixed); err != nil || fixed.form() == nil {
			break
		}
		fixed.Placement = firstNonBlank(fixed.Placement, d.Placement)
		fixed.Intro = firstNonBlank(fixed.Intro, d.Intro)
		d = fixed
	}
	if len(problems) == 0 && form != nil {
		got, err := req.Forms.GetForm(ctx, form.UUID)
		switch {
		case err != nil:
			problems = []string{"reading it back: " + err.Error()}
		case !embedPattern.MatchString(got.EmbedHTML):
			problems = []string{"the website gave it no embed (is its public address set?)"}
		default:
			note("Built and checked a calculator for %s: %s", plan.Title, got.Title)
			return &articleTool{
				ArticleTool: model.ArticleTool{
					FormUUID: got.UUID, PublicID: got.PublicID, Title: got.Title, EmbedHTML: got.EmbedHTML,
				},
				Intro:     strings.TrimSpace(d.Intro),
				Placement: strings.TrimSpace(d.Placement),
			}
		}
	}
	reason := "it could not be checked"
	if len(problems) > 0 {
		reason = truncateRunes(problems[0], 200)
	}
	r.logger.Warn("blog: no calculator, it failed its checks",
		zap.String("title", plan.Title), zap.Strings("problems", problems))
	note("No calculator in %s: it failed its checks (%s)%s", plan.Title, reason, r.dropTool(ctx, req.Forms, form))
	return nil
}

// tryTool creates the form (or updates it, on the repair round) and runs its
// worked examples. problems is what is wrong, in the server's words; err only
// says the website's forms cannot be used at all.
func (r *Runner) tryTool(ctx context.Context, forms FormsAuthor, form *opsapi.Form, d toolDesign) (*opsapi.Form, []string, error) {
	var saved *opsapi.Form
	var err error
	if form == nil {
		saved, err = forms.CreateForm(ctx, toolBody(d.form(), false))
	} else {
		saved, err = forms.UpdateForm(ctx, form.UUID, toolBody(d.form(), true))
	}
	if errors.Is(err, opsapi.ErrFormsUnavailable) {
		return form, nil, err
	}
	if err != nil {
		return form, []string{"the form was refused: " + err.Error()}, nil
	}
	if saved == nil || saved.UUID == "" {
		return form, []string{"the website did not return the form"}, nil
	}
	return saved, checkTool(ctx, forms, saved.UUID, d.Tests), nil
}

// toolSettings are the settings a calculator may take from the model.
var toolSettings = []string{"language", "remember"}

// toolBody is the model's form cut down to what a calculator in a post may
// set. The model wrote it from web pages, so nothing that sends readers'
// answers anywhere comes from it: no targets, notification emails, redirects
// or alerts. No closing date or response cap either (the post would show a
// closed tool), and never published: a person publishes it with its post. It
// takes no submissions, so it asks for nothing personal.
//
// Settings merge on update, so a repair clears what the first design set.
func toolBody(form map[string]any, update bool) map[string]any {
	body := map[string]any{}
	for _, k := range []string{"title", "description", "fields"} {
		if v, ok := form[k]; ok {
			body[k] = v
		}
	}
	if schema, ok := form["schema"].(map[string]any); ok && body["fields"] == nil {
		body["fields"] = schema["fields"]
	}
	settings := map[string]any{"submit": false}
	in, _ := form["settings"].(map[string]any)
	for _, k := range toolSettings {
		if v, ok := in[k]; ok {
			settings[k] = v
		} else if update {
			settings[k] = nil
		}
	}
	body["settings"] = settings
	return body
}

// checkTool runs the worked examples through the form's draft on the server
// and returns every mismatch, as the skill's test_form judges them.
func checkTool(ctx context.Context, forms FormsAuthor, formUUID string, tests []toolTest) []string {
	var problems []string
	if len(tests) < 3 {
		problems = append(problems, fmt.Sprintf("give at least 3 worked examples (there are %d)", len(tests)))
	}
	if len(tests) > maxToolTests {
		tests = tests[:maxToolTests]
	}
	for i, t := range tests {
		name := firstNonBlank(t.Name, fmt.Sprintf("example %d", i+1))
		if len(t.Expect) == 0 && len(t.ExpectText) == 0 {
			problems = append(problems, name+": it expects nothing; give the values it should produce")
			continue
		}
		ev, err := forms.EvaluateForm(ctx, formUUID, t.Answers)
		if err != nil {
			problems = append(problems, name+": "+err.Error())
			continue
		}
		tol := 1e-9
		if t.Tolerance > 0 {
			tol = math.Min(t.Tolerance, maxToolTolerance)
		}
		var bad []string
		for _, key := range sortedKeys(t.Expect) {
			if got, want := ev.Values[key], t.Expect[key]; !toolValueMatches(got, want, tol) {
				bad = append(bad, fmt.Sprintf("%s is %s, expected %s", key, showValue(got), showValue(want)))
			}
		}
		for _, key := range sortedKeys(t.ExpectText) {
			if got, want := ev.Texts[key], t.ExpectText[key]; !strings.Contains(got, want) {
				bad = append(bad, fmt.Sprintf("%s says %q, expected it to contain %q", key, got, want))
			}
		}
		if len(bad) == 0 {
			continue
		}
		if len(ev.Errors) > 0 {
			var in []string
			for _, key := range sortedKeys(ev.Errors) {
				in = append(in, key+": "+ev.Errors[key])
			}
			bad = append(bad, "input problems: "+strings.Join(in, "; "))
		}
		problems = append(problems, name+": "+strings.Join(bad, "; "))
	}
	return problems
}

// toolValueMatches is test_form's rule: null expects no value, numbers match
// within a relative tolerance, strings and booleans exactly.
func toolValueMatches(got, want any, tol float64) bool {
	switch w := want.(type) {
	case nil:
		return got == nil
	case float64:
		g, ok := got.(float64)
		return ok && (g == w || math.Abs(g-w) <= tol*math.Max(math.Abs(g), math.Abs(w)))
	case string, bool:
		return got == want
	}
	return false
}

func showValue(v any) string {
	if v == nil {
		return "no value"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// dropTool deletes a calculator the article will not use. Best effort: the
// "Interactive website content" key may not delete, and a draft form is not
// on the website anyway, so a refusal only leaves it in the website's Forms
// list. The return is the sentence a run note adds for that, else "".
func (r *Runner) dropTool(ctx context.Context, forms FormsAuthor, form *opsapi.Form) string {
	if forms == nil || form == nil || form.UUID == "" {
		return ""
	}
	if err := forms.DeleteForm(context.WithoutCancel(ctx), form.UUID); err != nil {
		r.logger.Warn("blog: could not delete an unused calculator, leaving the draft",
			zap.String("form_uuid", form.UUID), zap.Error(err))
		return fmt.Sprintf(". Its draft %q is left in the website's Forms: delete it there", form.Title)
	}
	return ""
}

// dropArticleTool deletes the calculator of an article that is not kept.
func (r *Runner) dropArticleTool(ctx context.Context, req GenerateRequest, tool *model.ArticleTool) {
	if tool != nil {
		r.dropTool(ctx, req.Forms, &opsapi.Form{UUID: tool.FormUUID, Title: tool.Title})
	}
}

// articleTool is the plan's calculator as the article keeps it.
func (p *writePlan) articleTool() *model.ArticleTool {
	if p == nil || p.tool == nil {
		return nil
	}
	t := p.tool.ArticleTool
	return &t
}

// toolJSON is generateJSON with the prose calls' context window: the skill
// alone is some 8,000 tokens, more than a default window holds beside the
// findings.
func (r *Runner) toolJSON(ctx context.Context, modelName, prompt string, v any) error {
	return llm.GenerateJSON(ctx, "tool", prompt, v,
		func(ctx context.Context, p string) (string, error) {
			resp, err := r.complete(ctx, modelName, p, maxToolTokens, r.cfg.ProseNumCtx, true)
			if err != nil {
				return "", err
			}
			return resp.Content, nil
		},
		func(_ string, err error) {
			r.logger.Warn("blog: could not parse the calculator JSON, asking again",
				zap.String("model", modelName), zap.Error(err))
		},
	)
}

// toolSkillPreamble tells the model how the skill's steps map onto this
// pipeline, which has no MCP tools.
const toolSkillPreamble = `THE SKILL YOU DESIGN BY (OpsAPI interactive content). You have no MCP tools: you
reply with JSON, and the pipeline creates the form from it, runs your worked
examples on the server and places the calculator in the article. The steps about
create_post, content_meta, reporting back and publishing are the pipeline's.`

// toolPrompt asks whether the article needs a calculator and, if so, for its
// design and worked examples.
func (r *Runner) toolPrompt(brief model.BlogBrief, rb *research.Brief, plan *writePlan) string {
	return fmt.Sprintf(`You decide whether an article gets an interactive calculator, and if it does you design one.

TITLE: %s
ANGLE: %s

SECTIONS:
%s
GUIDANCE FROM THE REQUESTER:
%s
%s
VERIFIED FINDINGS, the only place a figure may come from:
%s

%s

%s

Decide first. Most articles need no calculator. Make one only when the reader's own
numbers or situation change the answer, and every constant it needs is in a finding
above. Otherwise reply {"form": null}.

If it needs one:
- form: create_form's body (title, description, fields, settings). A calculator only:
  it shows its results and takes no submissions, so it asks for nothing personal (no
  name, email, phone, consent or alerts questions).
- Each constant is its own hidden calculation, labelled with its source and today's
  date, e.g. "Average 2-year fix (Moneyfacts, 9 Nov 2026)".
- tests: at least 3 worked examples from the findings, one of them an edge (a floor,
  a cap, a "no" path): {"name", "answers": {key: value}, "expect": {key: value}}.
  Work the expected numbers out in full; where a source rounded, add "tolerance"
  (relative, at most 0.001). null expects no value. "expect_text" ({key: words the
  result must contain}) is optional.
- placement: the section heading above, exactly as written, that the calculator follows.
- intro: one sentence the article points the reader to it with.

Respond with JSON only, in exactly this shape:
{"form": {"title": "...", "description": "...", "fields": [], "settings": {}}, "tests": [{"name": "...", "answers": {}, "expect": {}}], "placement": "...", "intro": "..."}`,
		plan.Title, plan.Angle, formatSections(plan.Sections),
		guidanceOrNone(brief.Context), industryBlock(brief), formatSources(rb),
		toolSkillPreamble, toolSkill)
}

// toolRepairPrompt hands the design back with what the server found wrong.
func (r *Runner) toolRepairPrompt(rb *research.Brief, d toolDesign, problems []string) string {
	design, _ := json.MarshalIndent(d, "", "  ")
	return fmt.Sprintf(`You designed this calculator for an article, and checking it on the server found problems.

YOUR DESIGN:
%s

PROBLEMS:
%s
VERIFIED FINDINGS, the only place a figure may come from:
%s

%s

%s

Fix every problem. When a worked example failed, decide from the findings which is
wrong, the form or your expected value; never change an expectation to whatever the
form gives. If it cannot be made right, reply {"form": null}.

Respond with JSON only: the whole design again, in the same shape (form, tests,
placement, intro).`,
		design, formatIssues(problems), formatSources(rb), toolSkillPreamble, toolSkill)
}

// toolNote is what a writing step is told about the article's calculator:
// the draft places it, the review leaves it alone, and every later rewrite
// keeps it. Empty when there is none.
func toolNote(plan *writePlan, step string) string {
	if plan == nil || plan.tool == nil {
		return ""
	}
	switch step {
	case "draft":
		return fmt.Sprintf(`
CALCULATOR: this article has a tested interactive calculator, %q. %s
Put this line exactly as written, on its own with a blank line before and after it,
at the end of the section %q:
%s
Point the reader to it in one sentence just before that line. Never write the
calculator, its figures or any HTML yourself.
`, plan.tool.Title, plan.tool.Intro, plan.tool.Placement, toolMarker)
	case "review":
		return "\nThe line " + toolMarker + " is where the article's calculator goes. It is not a problem.\n"
	}
	return "\nKeep the line " + toolMarker + " exactly as it is, on its own line, where it is: it is the article's calculator.\n"
}

// placeToolMarker leaves exactly one [[opsapi-tool]] line in the article: the
// first the writer put on a line of its own, else one at the end of the
// section named section, else before the last section. Any other mention
// goes. The writing steps are asked to keep the line, but a rewrite can drop
// or repeat it, and the reader must get the calculator once.
func placeToolMarker(markdown, section string) string {
	lines := strings.Split(markdown, "\n")
	out := make([]string, 0, len(lines)+3)
	kept, inFence := false, false
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") {
			inFence = !inFence
		}
		if inFence || !strings.Contains(line, toolMarker) {
			out = append(out, line)
			continue
		}
		if t == toolMarker && !kept {
			kept = true
			out = append(out, "", toolMarker, "")
			continue
		}
		if rest := strings.ReplaceAll(line, toolMarker, ""); strings.TrimSpace(rest) != "" {
			out = append(out, strings.TrimRight(rest, " "))
		}
	}
	if !kept {
		at := toolInsertAt(out, section)
		out = append(out[:at], append([]string{"", toolMarker, ""}, out[at:]...)...)
	}
	return strings.TrimSpace(collapseBlankRuns(strings.Join(out, "\n")))
}

// toolInsertAt is the line the marker goes before: the end of the section
// headed section (before the next heading at its level or above), else the
// last H2, else the end.
func toolInsertAt(lines []string, section string) int {
	want := strings.ToLower(strings.Join(strings.Fields(section), " "))
	start, level, lastH2, inFence := -1, 0, -1, false
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") {
			inFence = !inFence
		}
		if inFence || !strings.HasPrefix(t, "##") {
			continue
		}
		l := len(t) - len(strings.TrimLeft(t, "#"))
		if start >= 0 && l <= level {
			return i
		}
		if l == 2 {
			lastH2 = i
		}
		text := strings.ToLower(strings.Join(strings.Fields(strings.Trim(t, "# ")), " "))
		if start < 0 && want != "" && text != "" && (text == want || strings.Contains(text, want) || strings.Contains(want, text)) {
			start, level = i, l
		}
	}
	switch {
	case start >= 0:
		return len(lines)
	case lastH2 >= 0:
		return lastH2
	}
	return len(lines)
}

// embedPattern is the only embed an article's HTML may get: the placeholder
// exactly as OpsAPI writes it (FormQueries.embed_html).
var embedPattern = regexp.MustCompile(
	`^<div data-opsapi-form="https://[^"\s]+/f/[A-Za-z0-9]{1,16}" data-title="[^"<>]*"></div>$`)

// toolParagraph is the marker line as goldmark renders it.
const toolParagraph = "<p>" + toolMarker + "</p>"

// placeEmbed swaps the article's marker paragraph for its calculator's embed.
// The marker is dropped instead when there is no calculator, or its embed is
// not exactly OpsAPI's placeholder: the post's HTML is published as it is.
func placeEmbed(html string, tool *model.ArticleTool) string {
	if !strings.Contains(html, toolParagraph) {
		return html
	}
	embed := ""
	if tool != nil && embedPattern.MatchString(tool.EmbedHTML) {
		embed = tool.EmbedHTML
	}
	html = strings.Replace(html, toolParagraph, embed, 1)
	return strings.ReplaceAll(html, toolParagraph, "")
}

// dropToolMarker removes the marker, for a destination with no calculators.
func dropToolMarker(markdown string) string {
	if !strings.Contains(markdown, toolMarker) {
		return markdown
	}
	return collapseBlankRuns(strings.ReplaceAll(markdown, toolMarker, ""))
}
