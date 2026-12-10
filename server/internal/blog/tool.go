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
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/jobshout/server/internal/integration/adapters/opsapi"
	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/research"
)

// The interactive blocks step (writer_blocks). After the plan and before the
// draft, the writer builds the article's blocks: each block the brief asks for
// (built, or the article says plainly why not), the website's own form the
// brief chose, and, when the writer's settings allow, blocks of its own where
// they help. A block is an OpsAPI form in the website's workspace, made of
// data (fields, formulas, result sentences) and never of HTML or script. The
// model designs its questions and sums; what it collects about the reader and
// where that goes are the pipeline's (block_rules.go).
//
// A block is checked before the article mentions it: every problem the
// pipeline can see is listed at once, OpsAPI refuses what does not add up,
// calculators and quizzes run worked examples on the server, and a block still
// failing after two repair rounds is thrown away. Writing then puts each
// block's [[opsapi-block:<key>]] line where it goes, and render swaps the line
// for the form's embed_html. Forms the writer made stay drafts; they go live
// with their post.
//
// The model designs by the opsapi-interactive-content skill, copied into
// interactive/.

// legacyToolMarker is the line of an article written before blocks, where its
// one calculator (keyed model.LegacyToolKey) goes.
const legacyToolMarker = "[[opsapi-tool]]"

// blockMarker is the line an article's markdown holds where a block goes.
func blockMarker(key string) string { return "[[opsapi-block:" + key + "]]" }

// markerPattern is any block line, the legacy one included; group 1 is a
// block's key.
var markerPattern = regexp.MustCompile(`\[\[opsapi-(?:block:([a-z0-9-]{1,40})|tool)\]\]`)

const (
	// maxToolTokens bounds one article's block designs: a few forms with their
	// fields, formulas and sentences, and their worked examples.
	maxToolTokens = 12000
	// maxToolTests caps the worked examples run per block per round.
	maxToolTests = 10
	// maxToolTolerance is the most a worked example may round by, relative.
	maxToolTolerance = 0.001
	// maxRepairRounds is how often a block's problems go back to the model.
	maxRepairRounds = 2
	// evaluateBudget is how many checks (evaluate) a run sends a minute:
	// under OpsAPI's 60 a minute per key, with room for a person testing.
	evaluateBudget = 50
	evaluateWindow = time.Minute
)

// FormsAuthor is the slice of the opsapi client the blocks step uses: the
// website the run's posts are filed on, so a block is in its post's
// workspace. Nil on GenerateRequest means no blocks.
type FormsAuthor interface {
	// CheckForms is nil when the key may read the website's forms.
	CheckForms(ctx context.Context) error
	// Capabilities is nil, nil on an OpsAPI older than capabilities.
	Capabilities(ctx context.Context) (*opsapi.FormCapabilities, error)
	CreateForm(ctx context.Context, body map[string]any) (*opsapi.Form, error)
	UpdateForm(ctx context.Context, formUUID string, body map[string]any) (*opsapi.Form, error)
	EvaluateForm(ctx context.Context, formUUID string, answers map[string]any) (*opsapi.Evaluation, error)
	GetForm(ctx context.Context, formUUID string) (*opsapi.Form, error)
	DuplicateForm(ctx context.Context, formUUID string) (*opsapi.Form, error)
	DeleteForm(ctx context.Context, formUUID string) error
}

// checkedForms is one run's FormsAuthor. The website's forms and what they
// can do are read once, before the first block is designed, and a refusal (of
// that read, or of a form being created or changed) is kept for the rest of
// the run, so a key without forms does not pay for a design call in every
// article. Its checks are spread to stay under OpsAPI's limit.
type checkedForms struct {
	FormsAuthor
	checked  bool
	refused  error
	capsRead bool
	caps     *opsapi.FormCapabilities
	// recent are the times of the run's checks in the last minute, oldest
	// first.
	recent []time.Time
	now    func() time.Time
	sleep  func(context.Context, time.Duration) error
}

func newCheckedForms(f FormsAuthor) *checkedForms {
	return &checkedForms{FormsAuthor: f, now: time.Now, sleep: func(ctx context.Context, d time.Duration) error {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			return nil
		}
	}}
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

// Capabilities reads what the website's forms can do, once a run. A read that
// fails is an older OpsAPI for the rest of the run: nothing newer than release
// 1.0.561 is used, which works on every server.
func (f *checkedForms) Capabilities(ctx context.Context) (*opsapi.FormCapabilities, error) {
	if f.capsRead {
		return f.caps, nil
	}
	f.capsRead = true
	caps, err := f.FormsAuthor.Capabilities(ctx)
	if err != nil {
		return nil, f.keep(err)
	}
	f.caps = caps
	return caps, nil
}

func (f *checkedForms) CreateForm(ctx context.Context, body map[string]any) (*opsapi.Form, error) {
	form, err := f.FormsAuthor.CreateForm(ctx, body)
	return form, f.keep(err)
}

func (f *checkedForms) UpdateForm(ctx context.Context, formUUID string, body map[string]any) (*opsapi.Form, error) {
	form, err := f.FormsAuthor.UpdateForm(ctx, formUUID, body)
	return form, f.keep(err)
}

func (f *checkedForms) DuplicateForm(ctx context.Context, formUUID string) (*opsapi.Form, error) {
	form, err := f.FormsAuthor.DuplicateForm(ctx, formUUID)
	return form, f.keep(err)
}

// EvaluateForm waits, when the run has sent evaluateBudget checks in the last
// minute, until the oldest is a minute old.
//
// ponytail: the window is this run's; two runs filing on one website at once
// can still pass OpsAPI's limit between them (their checks then fail and the
// block is not built). A shared limiter per website if that happens.
func (f *checkedForms) EvaluateForm(ctx context.Context, formUUID string, answers map[string]any) (*opsapi.Evaluation, error) {
	now := f.now()
	for len(f.recent) > 0 && now.Sub(f.recent[0]) >= evaluateWindow {
		f.recent = f.recent[1:]
	}
	if len(f.recent) >= evaluateBudget {
		if err := f.sleep(ctx, evaluateWindow-now.Sub(f.recent[0])); err != nil {
			return nil, err
		}
		f.recent = f.recent[1:]
		now = f.now()
	}
	f.recent = append(f.recent, now)
	return f.FormsAuthor.EvaluateForm(ctx, formUUID, answers)
}

// keep remembers a forms refusal. A refused delete is not one: the key a
// writer is meant to use may not delete, and still builds blocks.
func (f *checkedForms) keep(err error) error {
	if errors.Is(err, opsapi.ErrFormsUnavailable) {
		f.refused = err
	}
	return err
}

// Why a block is not built, in words for the person reading the run.
const (
	noFormsReason = "the website's key needs forms read, create and update " +
		"(the \"Interactive website content\" preset)"
	noWebsiteReason = "this writer's website can't hold interactive blocks: they need an OpsAPI website"
	spamReason      = "the website needs its spam protection set up first (Turnstile keys, under Forms → " +
		"Spam protection) before a block can take answers"
	maxBlocksReason = "an article holds at most 10 interactive blocks"
)

// errNoSpamCheck is OpsAPI refusing a block that sends on a website without
// Turnstile keys: something only a person can set up.
var errNoSpamCheck = errors.New("blog: the website has no spam protection")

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

// articleBlock is a block of the article and, when it is placed, where the
// draft puts it.
type articleBlock struct {
	model.ArticleBlock
	// Intro is the sentence the article points to it with.
	Intro string
	// Placement is the section heading it follows ("" is where it fits).
	Placement string
	// values are the numbers its checks used and gave, and text the words the
	// reader reads in it (blockText), for the figures checklist.
	values []float64
	text   string
}

// placed reports whether the block is in the article: built or the website's
// own, with an embed.
func placed(b model.ArticleBlock) bool {
	return (b.Status == model.BlockBuilt || b.Status == model.BlockExisting) && b.EmbedHTML != ""
}

// blockDesign is one block as the model designs it. Decoded tolerantly: a
// number or a yes given as text must not cost the block.
type blockDesign struct {
	Kind flexibleString `json:"kind"`
	// Request is the brief's request it answers, from 1; 0 is the writer's own.
	Request flexibleInt `json:"request"`
	// Form is create_form's body: title, description, fields, settings.
	Form    json.RawMessage `json:"form"`
	Tests   []toolTest      `json:"tests,omitempty"`
	Collect flexibleBool    `json:"collect,omitempty"`
	// Placement is the section heading it follows; Intro the sentence that
	// points the reader to it.
	Placement flexibleString `json:"placement,omitempty"`
	Intro     flexibleString `json:"intro,omitempty"`
}

// form is the design's form, nil when it has none.
func (d blockDesign) form() map[string]any {
	var m map[string]any
	if json.Unmarshal(d.Form, &m) != nil {
		return nil
	}
	return m
}

// collects reports whether the block asks for the reader's contact details:
// always for a kind that exists to collect them, when the design asks for one
// where they are optional, never for a chart.
func (d blockDesign) collects(kind string) bool {
	switch blockKinds[kind].contact {
	case contactAlways:
		return true
	case contactOptional:
		return bool(d.Collect)
	}
	return false
}

// toolTest is one worked example, as the skill's test_form takes it.
type toolTest struct {
	Name       string            `json:"name,omitempty"`
	Answers    map[string]any    `json:"answers,omitempty"`
	Expect     map[string]any    `json:"expect,omitempty"`
	ExpectText map[string]string `json:"expect_text,omitempty"`
	Tolerance  float64           `json:"tolerance,omitempty"`
}

// flexibleInt is a number the model may give as text ("2").
type flexibleInt int

func (n *flexibleInt) UnmarshalJSON(b []byte) error {
	var v any
	_ = json.Unmarshal(b, &v)
	switch t := v.(type) {
	case float64:
		*n = flexibleInt(t)
	case string:
		i, _ := strconv.Atoi(strings.TrimSpace(t))
		*n = flexibleInt(i)
	}
	return nil
}

// flexibleBool is a yes the model may give as text ("true", "yes").
type flexibleBool bool

func (f *flexibleBool) UnmarshalJSON(b []byte) error {
	var v any
	_ = json.Unmarshal(b, &v)
	switch t := v.(type) {
	case bool:
		*f = flexibleBool(t)
	case string:
		s := strings.ToLower(strings.TrimSpace(t))
		*f = flexibleBool(s == "true" || s == "yes")
	}
	return nil
}

// declinedBlock is a request the model says it cannot build, and why.
type declinedBlock struct {
	Request flexibleInt    `json:"request"`
	Reason  flexibleString `json:"reason"`
}

// readBlocks reads a design reply: {"blocks": [...], "declined": [...]}, or
// one block on its own (the first version's shape). A block that cannot be
// read is left out; its request is then not built.
func readBlocks(raw json.RawMessage) ([]blockDesign, []declinedBlock) {
	var reply struct {
		Blocks   json.RawMessage `json:"blocks"`
		Declined json.RawMessage `json:"declined"`
		Form     json.RawMessage `json:"form"`
	}
	if json.Unmarshal(raw, &reply) != nil {
		return nil, nil
	}
	items := rawList(reply.Blocks)
	if len(items) == 0 && isObject(reply.Form) {
		items = []json.RawMessage{raw}
	}
	var designs []blockDesign
	for _, item := range items {
		var d blockDesign
		if json.Unmarshal(item, &d) == nil && d.form() != nil {
			designs = append(designs, d)
		}
	}
	var declined []declinedBlock
	for _, item := range rawList(reply.Declined) {
		var d declinedBlock
		if json.Unmarshal(item, &d) == nil {
			declined = append(declined, d)
		}
	}
	return designs, declined
}

// rawList is a JSON list's items, or a lone object as a list of one.
func rawList(raw json.RawMessage) []json.RawMessage {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	if isObject(raw) {
		return []json.RawMessage{raw}
	}
	return nil
}

func isObject(raw json.RawMessage) bool {
	var m map[string]any
	return json.Unmarshal(raw, &m) == nil && m != nil
}

// buildBlocks builds the article's blocks: the website's form the brief chose,
// each block the brief asks for, and, when the writer's settings allow, blocks
// of its own. It returns every block placed in the article and every request
// that was not built, with why. Nothing here fails the article.
func (r *Runner) buildBlocks(
	ctx context.Context, req GenerateRequest, brief model.BlogBrief,
	rb *research.Brief, plan *writePlan, progress ProgressFunc,
) []articleBlock {
	note := func(format string, args ...any) {
		report(progress, model.BlogStepOutlining, fmt.Sprintf(format, args...), model.AgentNameArticleWriter)
	}
	mode := req.Blocks.Mode
	if mode == "" {
		mode = model.BlocksHelpful
	}
	requests := brief.Blocks
	if len(requests) == 0 && brief.FormUUID == "" && (mode == model.BlocksOff || req.Forms == nil) {
		return nil
	}

	var out []articleBlock
	keys := map[string]int{}
	add := func(b articleBlock) {
		b.Key = nextBlockKey(keys, b.Kind)
		out = append(out, b)
		if b.Status == model.BlockNotBuilt {
			note("Not built in %s: %s (%s)", plan.Title, b.Title, b.Reason)
		}
	}
	notBuilt := func(kind, title, reason string) {
		add(articleBlock{ArticleBlock: model.ArticleBlock{
			Kind: kind, Title: truncateRunes(title, 200), Status: model.BlockNotBuilt, Reason: reason,
		}})
	}
	// requested flags every request (and the chosen form) as not built.
	requested := func(reason string) []articleBlock {
		if brief.FormUUID != "" {
			notBuilt("other", "The website's form you chose", reason)
		}
		for _, q := range requests {
			notBuilt(requestKind(q), q, reason)
		}
		return out
	}

	if req.Forms == nil {
		return requested(noWebsiteReason)
	}
	if err := req.Forms.CheckForms(ctx); errors.Is(err, opsapi.ErrFormsUnavailable) {
		r.logger.Warn("blog: no blocks, the website's forms are unavailable", zap.Error(err))
		note("No interactive blocks in %s: %s", plan.Title, noFormsReason)
		return requested(noFormsReason)
	} else if err != nil {
		r.logger.Warn("blog: could not read the website's forms, designing anyway", zap.Error(err))
	}
	caps, err := req.Forms.Capabilities(ctx)
	if errors.Is(err, opsapi.ErrFormsUnavailable) {
		note("No interactive blocks in %s: %s", plan.Title, noFormsReason)
		return requested(noFormsReason)
	} else if err != nil {
		r.logger.Warn("blog: could not read what the website's forms can do, building for an older OpsAPI", zap.Error(err))
	}

	var existing *articleBlock
	if brief.FormUUID != "" {
		b := r.existingBlock(ctx, req.Forms, brief.FormUUID)
		add(b)
		if placed(b.ArticleBlock) {
			existing = &b
		}
	}
	// "At least one per post" is met by the website's own form.
	own := mode != model.BlocksOff
	if mode == model.BlocksAlways && existing != nil {
		mode = model.BlocksHelpful
	}
	if len(requests) == 0 && !own {
		return out
	}

	note("Designing the interactive blocks for %s", plan.Title)
	ctx = llm.WithStage(ctx, "tool")
	modelName := r.structuredModel(req)
	var raw json.RawMessage
	prompt := r.blocksPrompt(brief, rb, plan, req.Blocks, mode, caps, existing)
	if err := r.toolJSON(ctx, modelName, prompt, &raw); err != nil {
		r.logger.Warn("blog: designing blocks failed", zap.String("title", plan.Title), zap.Error(err))
		if len(requests) == 0 {
			note("No interactive blocks in %s: designing them failed", plan.Title)
		}
		for _, q := range requests {
			notBuilt(requestKind(q), q, "designing it failed: the writer's model gave no usable design")
		}
		return out
	}
	designs, declined := readBlocks(raw)

	// Which design answers which request: the number it gives, else the
	// first unanswered request of its kind.
	answers := make([]int, len(designs))
	taken := map[int]bool{}
	for i, d := range designs {
		if n := int(d.Request); n >= 1 && n <= len(requests) && !taken[n] {
			answers[i], taken[n] = n, true
		}
	}
	for i, d := range designs {
		for n, q := range requests {
			if answers[i] == 0 && !taken[n+1] && requestKind(q) == blockKindOf(d.Kind.String()) {
				answers[i], taken[n+1] = n+1, true
			}
		}
	}
	why := map[int]string{}
	for _, d := range declined {
		if n := int(d.Request); why[n] == "" && strings.TrimSpace(d.Reason.String()) != "" {
			why[n] = "the writer declined it: " + truncateRunes(d.Reason.String(), 200)
		}
	}

	done := map[int]bool{}
	ownBuilt, ownFailure := 0, ""
	for i, d := range designs {
		n, kind := answers[i], blockKindOf(d.Kind.String())
		if n == 0 && (!own || !kindAllowed(req.Blocks.Kinds, kind)) {
			r.logger.Info("blog: leaving out a block the writer may not add", zap.String("kind", kind))
			continue
		}
		if placedCount(out) >= model.MaxArticleBlocks {
			if n > 0 {
				why[n] = maxBlocksReason
			}
			continue
		}
		// The client's "No email" stands, whatever the design says.
		if n > 0 && noEmailPattern.MatchString(requests[n-1]) {
			d.Collect = false
		}
		b, reason := r.buildBlock(ctx, req, plan.Title, d, kind, caps, note)
		if b == nil {
			r.logger.Warn("blog: block not built", zap.String("title", plan.Title),
				zap.String("kind", kind), zap.String("reason", reason))
			if n > 0 {
				why[n] = reason
			} else {
				note("No %s in %s: %s", kind, plan.Title, reason)
				ownFailure = reason
				// Its draft stays on the website: list it, so the reviewer
				// knows it is there to delete.
				if strings.Contains(reason, draftLeft) {
					notBuilt(kind, "The writer's own "+kind, reason)
				}
			}
			continue
		}
		note("Built and checked a %s for %s: %s", kind, plan.Title, b.Title)
		add(*b)
		if n > 0 {
			done[n] = true
		} else {
			ownBuilt++
		}
	}
	// Every request is in the article, or listed with why it is not.
	for n, q := range requests {
		if !done[n+1] {
			notBuilt(requestKind(q), q, firstNonBlank(why[n+1], "the writer did not design it"))
		}
	}
	if mode == model.BlocksAlways && len(requests) == 0 && ownBuilt == 0 {
		notBuilt("other", "An interactive block (the writer's settings ask for at least one in every post)",
			firstNonBlank(ownFailure, "the writer found nothing in the research to build one from"))
	}
	return out
}

// nextBlockKey is a block's key: its kind, then kind-2, kind-3 for more.
func nextBlockKey(keys map[string]int, kind string) string {
	keys[kind]++
	if n := keys[kind]; n > 1 {
		return fmt.Sprintf("%s-%d", kind, n)
	}
	return kind
}

func placedCount(blocks []articleBlock) int {
	n := 0
	for _, b := range blocks {
		if placed(b.ArticleBlock) {
			n++
		}
	}
	return n
}

// kindAllowed reports whether the writer may add a block of kind on its own:
// any kind when its settings name none.
func kindAllowed(kinds []string, kind string) bool {
	if len(kinds) == 0 {
		return true
	}
	for _, k := range kinds {
		if blockKindOf(k) == kind {
			return true
		}
	}
	return false
}

// existingBlock is the website's own form the brief chose. A template is
// copied for the post (the copy is a draft that goes live with it); any other
// form is put in the post as it is, and never changed or deleted.
func (r *Runner) existingBlock(ctx context.Context, forms FormsAuthor, formUUID string) articleBlock {
	notBuilt := func(kind, title, reason string) articleBlock {
		return articleBlock{ArticleBlock: model.ArticleBlock{
			Kind: kind, Title: firstNonBlank(title, "The website's form you chose"), Status: model.BlockNotBuilt, Reason: reason,
		}}
	}
	form, err := forms.GetForm(ctx, formUUID)
	if err != nil {
		r.logger.Warn("blog: could not read the chosen form", zap.String("form_uuid", formUUID), zap.Error(err))
		return notBuilt("other", "", "the website's form could not be read (was it deleted?)")
	}
	kind, status := blockKindOf(form.Kind), model.BlockExisting
	if form.Template {
		copied, err := forms.DuplicateForm(ctx, form.UUID)
		if err != nil || copied == nil || copied.UUID == "" {
			r.logger.Warn("blog: could not copy a template", zap.String("form_uuid", formUUID), zap.Error(err))
			return notBuilt(kind, form.Title, "copying the template failed")
		}
		// The copy is "Copy of …" and a template itself: give it the
		// template's name and make it the post's own form.
		renamed, err := forms.UpdateForm(ctx, copied.UUID, map[string]any{
			"title": form.Title, "settings": map[string]any{"template": false},
		})
		if err == nil && renamed != nil && renamed.UUID != "" {
			copied = renamed
		}
		form, status = copied, model.BlockBuilt
		if form.EmbedHTML == "" {
			if got, err := forms.GetForm(ctx, form.UUID); err == nil {
				form = got
			}
		}
	}
	if !embedPattern.MatchString(form.EmbedHTML) {
		reason := "the website gave it no embed (is its public address set?)"
		if status == model.BlockBuilt {
			reason += r.dropTool(ctx, forms, form)
		}
		return notBuilt(kind, form.Title, reason)
	}
	return articleBlock{ArticleBlock: model.ArticleBlock{
		Kind: kind, FormUUID: form.UUID, PublicID: form.PublicID, Title: form.Title,
		EmbedHTML: form.EmbedHTML, Status: status,
	}}
}

// buildBlock makes one block on the website and checks it, with up to
// maxRepairRounds repairs. Nil and why when it is not built: a form made for
// it is deleted (or the reason names the draft left behind).
func (r *Runner) buildBlock(
	ctx context.Context, req GenerateRequest, title string, d blockDesign, kind string,
	caps *opsapi.FormCapabilities, note func(string, ...any),
) (*articleBlock, string) {
	// "Email me" is an extra on a kind that works without it: what the
	// website lacks for it costs the extra, never the block.
	dropEmailMe := func(setUp string) bool {
		if blockKinds[kind].contact != contactOptional || !bool(d.Collect) {
			return false
		}
		d.Collect = false
		note("Building the %s for %s without \"email me\": %s to offer it", kind, title, setUp)
		return true
	}
	if strings.TrimSpace(req.Blocks.PrivacyURL) == "" {
		dropEmailMe("add the website's privacy page in the writer's settings")
	}
	if why := blockUnavailable(kind, d.collects(kind), req.Blocks); why != "" {
		return nil, why
	}
	forms := req.Forms
	var form *opsapi.Form
	var problems []string
	var values []float64
	for round := 0; ; round++ {
		problems = precheckBlock(d, kind, caps)
		if len(problems) == 0 {
			var err error
			form, problems, values, err = tryBlock(ctx, forms, form, d, kind, req.Blocks, caps)
			// Without "email me" a calculator sends nothing, so it needs no
			// spam protection; a quiz, poll or survey still sends its answers.
			if errors.Is(err, errNoSpamCheck) && !kindRules(kind, caps).records &&
				dropEmailMe("set up the website's spam protection (Turnstile keys, under Forms → Spam protection)") {
				form, problems, values, err = tryBlock(ctx, forms, form, d, kind, req.Blocks, caps)
			}
			switch {
			case errors.Is(err, opsapi.ErrFormsUnavailable):
				return nil, noFormsReason + r.dropTool(ctx, forms, form)
			case errors.Is(err, errNoSpamCheck):
				return nil, spamReason + r.dropTool(ctx, forms, form)
			}
		}
		if len(problems) == 0 || round == maxRepairRounds {
			break
		}
		// The model gets every problem back at once: OpsAPI's words, its
		// worked examples' results, and what the pre-check found.
		note("Fixing the %s for %s (%d problem(s))", kind, title, len(problems))
		fixed, ok := r.repairBlock(ctx, req, d, problems)
		if !ok {
			break
		}
		d = fixed
	}
	if len(problems) == 0 && form != nil {
		got, err := forms.GetForm(ctx, form.UUID)
		switch {
		case err != nil:
			problems = []string{"reading it back: " + err.Error()}
		case !embedPattern.MatchString(got.EmbedHTML):
			problems = []string{"the website gave it no embed (is its public address set?)"}
		default:
			return &articleBlock{
				ArticleBlock: model.ArticleBlock{
					Kind: kind, FormUUID: got.UUID, PublicID: got.PublicID, Title: got.Title,
					EmbedHTML: got.EmbedHTML, Status: model.BlockBuilt,
				},
				Intro:     strings.TrimSpace(d.Intro.String()),
				Placement: strings.TrimSpace(d.Placement.String()),
				values:    values,
				text:      blockText(d.form()),
			}, ""
		}
	}
	reason := "it could not be checked"
	if len(problems) > 0 {
		reason = fmt.Sprintf("it failed its checks (%s)", truncateRunes(problems[0], 200))
	}
	r.logger.Warn("blog: block failed its checks", zap.String("title", title), zap.Strings("problems", problems))
	return nil, reason + r.dropTool(ctx, forms, form)
}

// tryBlock creates the block's form (or updates it, on a repair round) and
// runs its worked examples. problems is what is wrong, in the server's words;
// err only says the website cannot take the block at all.
func tryBlock(
	ctx context.Context, forms FormsAuthor, form *opsapi.Form, d blockDesign, kind string,
	ws model.BlockSettings, caps *opsapi.FormCapabilities,
) (*opsapi.Form, []string, []float64, error) {
	var saved *opsapi.Form
	var err error
	if form == nil {
		saved, err = forms.CreateForm(ctx, blockBody(d, kind, ws, caps, false))
	} else {
		saved, err = forms.UpdateForm(ctx, form.UUID, blockBody(d, kind, ws, caps, true))
	}
	switch {
	case errors.Is(err, opsapi.ErrFormsUnavailable):
		return form, nil, nil, err
	case err != nil && strings.Contains(err.Error(), "Turnstile"):
		return form, nil, nil, errNoSpamCheck
	case err != nil:
		return form, []string{"the form was refused: " + err.Error()}, nil, nil
	case saved == nil || saved.UUID == "":
		return form, []string{"the website did not return the form"}, nil, nil
	}
	problems, values := checkTool(ctx, forms, saved.UUID, d.Tests)
	return saved, problems, values, nil
}

// checkTool runs the worked examples through the form's draft on the server
// and returns every mismatch, as the skill's test_form judges them, and the
// numbers the examples used and gave.
func checkTool(ctx context.Context, forms FormsAuthor, formUUID string, tests []toolTest) ([]string, []float64) {
	if len(tests) > maxToolTests {
		tests = tests[:maxToolTests]
	}
	var problems []string
	var values []float64
	for i, t := range tests {
		name := firstNonBlank(t.Name, fmt.Sprintf("example %d", i+1))
		ev, err := forms.EvaluateForm(ctx, formUUID, t.Answers)
		if err != nil {
			problems = append(problems, name+": "+err.Error())
			continue
		}
		values = append(append(values, numbersOf(t.Answers)...), numbersOf(ev.Values)...)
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
			// The server's text is the words alone; the reader sees **bold**,
			// and a model writes its expectation with the markers.
			if got, want := ev.Texts[key], t.ExpectText[key]; !strings.Contains(
				strings.ReplaceAll(got, "**", ""), strings.ReplaceAll(want, "**", "")) {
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
	return problems, values
}

// numbersOf are the numbers among a form's answers or values.
func numbersOf(m map[string]any) []float64 {
	var out []float64
	for _, v := range m {
		if f, ok := v.(float64); ok {
			out = append(out, f)
		}
	}
	return out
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

// draftLeft is in the reason of a block whose draft could not be deleted.
const draftLeft = "is left in the website's Forms"

// dropTool deletes a form the article will not use. Best effort: the
// "Interactive website content" key may not delete, and a draft form is not
// on the website anyway, so a refusal only leaves it in the website's Forms
// list. The return is the sentence a reason adds for that, else "".
func (r *Runner) dropTool(ctx context.Context, forms FormsAuthor, form *opsapi.Form) string {
	if forms == nil || form == nil || form.UUID == "" {
		return ""
	}
	if err := forms.DeleteForm(context.WithoutCancel(ctx), form.UUID); err != nil {
		r.logger.Warn("blog: could not delete an unused form, leaving the draft",
			zap.String("form_uuid", form.UUID), zap.Error(err))
		return fmt.Sprintf(". Its draft %q "+draftLeft+": delete it there", form.Title)
	}
	return ""
}

// dropArticleBlocks deletes the forms made for an article that is not kept.
// The website's own forms are never deleted.
func (r *Runner) dropArticleBlocks(ctx context.Context, req GenerateRequest, blocks []model.ArticleBlock) {
	for _, b := range blocks {
		if b.Status == model.BlockBuilt {
			r.dropTool(ctx, req.Forms, &opsapi.Form{UUID: b.FormUUID, Title: b.Title})
		}
	}
}

// articleBlocks are the plan's blocks as the article keeps them.
func (p *writePlan) articleBlocks() []model.ArticleBlock {
	if p == nil || len(p.blocks) == 0 {
		return nil
	}
	out := make([]model.ArticleBlock, len(p.blocks))
	for i, b := range p.blocks {
		out[i] = b.ArticleBlock
	}
	return out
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
			r.logger.Warn("blog: could not parse the blocks JSON, asking again",
				zap.String("model", modelName), zap.Error(err))
		},
	)
}

// repairBlock hands one block back with every problem found. ok is false when
// the model gives up or gives nothing usable. The block keeps its kind, the
// request it answers, whether it offers "email me" (a repair never turns it
// back on) and, unless the model moves them, its place.
func (r *Runner) repairBlock(ctx context.Context, req GenerateRequest, d blockDesign, problems []string) (blockDesign, bool) {
	var raw json.RawMessage
	if err := r.toolJSON(ctx, r.structuredModel(req), r.blockRepairPrompt(d, problems), &raw); err != nil {
		return d, false
	}
	designs, _ := readBlocks(raw)
	if len(designs) == 0 {
		return d, false
	}
	fixed := designs[0]
	fixed.Kind, fixed.Request, fixed.Collect = d.Kind, d.Request, d.Collect
	fixed.Placement = flexibleString(firstNonBlank(fixed.Placement.String(), d.Placement.String()))
	fixed.Intro = flexibleString(firstNonBlank(fixed.Intro.String(), d.Intro.String()))
	return fixed, true
}

// toolSkillPreamble tells the model how the skill's steps map onto this
// pipeline, which has no MCP tools.
const toolSkillPreamble = `THE SKILL YOU DESIGN BY (OpsAPI interactive content). You have no MCP tools: you
reply with JSON, and the pipeline creates each form from it, runs your worked
examples on the server and places the blocks in the article. The steps about
create_post, content_meta, reporting back and publishing are the pipeline's. Where
the skill says to add an email, a consent or alerts question, don't: the pipeline
adds the reader's contact details and consent itself. Where it says to ask the
person you work for (a file to download, a picture), you can't: leave it out. Its
links to examples and other files aren't open to you; what you need is below.`

// blocksPrompt asks for the article's blocks: every one the brief asks for,
// and the writer's own where its settings allow.
func (r *Runner) blocksPrompt(
	brief model.BlogBrief, rb *research.Brief, plan *writePlan, ws model.BlockSettings,
	mode string, caps *opsapi.FormCapabilities, existing *articleBlock,
) string {
	requests := "(none)\n"
	if len(brief.Blocks) > 0 {
		var b strings.Builder
		for i, q := range brief.Blocks {
			fmt.Fprintf(&b, "%d. %s\n", i+1, q)
		}
		requests = b.String()
	}
	var own string
	switch mode {
	case model.BlocksOff:
		own = "Add none of your own."
	case model.BlocksAlways:
		own = "If the client asked for none, add at least one of your own: the one that helps the reader most."
	default:
		own = "Add one of your own only where it really helps the reader: where their own numbers or situation " +
			"change the answer, or a question to them makes the article better. Most articles need none or one."
	}
	if mode != model.BlocksOff && len(ws.Kinds) > 0 {
		own += " Kinds you may add yourself: " + strings.Join(ws.Kinds, ", ") + "."
	}
	if existing != nil {
		own += fmt.Sprintf(" The article already has the website's form %q (%s): don't design another like it.",
			existing.Title, existing.Kind)
	}
	var kinds strings.Builder
	for _, k := range blockKindOrder {
		fmt.Fprintf(&kinds, "- %s: %s\n", k, kindRules(k, caps).about)
	}
	poll := ""
	if caps.Has("public_results") {
		poll = "\n- poll: give its question \"public_results\": true, and after it put " +
			"{\"type\": \"poll_results\", \"key\": \"results\", \"field\": \"<the question's key>\"} so readers see the totals."
	}
	return fmt.Sprintf(`You design the interactive blocks for an article: forms the reader uses inside the post.

TITLE: %s
ANGLE: %s

SECTIONS:
%s
GUIDANCE FROM THE REQUESTER:
%s
%s
THE CLIENT ASKED FOR THESE BLOCKS. Each one is required: design it, or decline it with
a plain reason (only when it can't be built from the field types below, or needs a
figure the findings don't give).
%s
YOUR OWN BLOCKS: %s

At most %d blocks in all.

KINDS (each block is one):
%s
FIELD TYPES THIS WEBSITE HAS: %s

WHAT THE PIPELINE ADDS, so you never do:
- the reader's contact details (name, email, phone, address, best time to call) and
  the marketing consent. Never add name, email, phone, address, consent, file_upload
  or hidden questions. A lead, booking, newsletter or download block always gets them;
  for a calculator, quiz, poll, survey, recommendation or other block, set
  "collect": true to offer the reader their numbers, result or a reply by email.
- where answers go, notification emails, redirects, webhooks, alerts, spam
  protection, how long answers are kept, the reply email and the site's disclaimer.
  Never set targets, notify_emails, redirect_url, alerts, captcha, retention_days,
  auto_reply, close_at or max_submissions.

NEVER ASK FOR: health, religion, ethnicity, sexuality, politics, union membership,
genetics, biometrics or criminal records; dates of birth; ID, passport or National
Insurance numbers; bank or card details.

VERIFIED FINDINGS, the only place a figure may come from:
%s

%s

%s

For each block:
- kind: one of the kinds above.
- request: the number of the client's request it answers, or 0 for one of your own.
- form: create_form's body (title, description, fields, settings). A field may only
  use fields above it. Each constant is its own hidden calculation, labelled with its
  source and today's date, e.g. "Average 2-year fix (Moneyfacts, 9 Nov 2026)".
- tests: worked examples run on the server. A calculator and a quiz need at least 3
  from the findings, one of them an edge (a floor, a cap, a "no" path):
  {"name", "answers": {key: value}, "expect": {key: value}}. Work the expected
  numbers out in full; where a source rounded, add "tolerance" (relative, at most
  0.001). null expects no value. "expect_text" ({result key: words it must contain})
  is optional. Other kinds may give none.
- collect: true to offer "email me" (see above). When the client's request says no
  email, collect is false.
- placement: the section heading above, exactly as written, that the block follows.
- intro: one sentence the article points the reader to it with.%s

Respond with JSON only, in exactly this shape:
{"blocks": [{"kind": "calculator", "request": 1, "form": {"title": "...", "description": "...", "fields": [], "settings": {}}, "tests": [], "collect": false, "placement": "...", "intro": "..."}], "declined": [{"request": 2, "reason": "..."}]}`,
		plan.Title, plan.Angle, formatSections(plan.Sections),
		guidanceOrNone(brief.Context), industryBlock(brief), requests, own, model.MaxArticleBlocks,
		kinds.String(), siteTypesForPrompt(caps), formatSources(rb),
		toolSkillPreamble, toolSkill, poll)
}

// blockRepairPrompt hands a block back with everything found wrong with it.
func (r *Runner) blockRepairPrompt(d blockDesign, problems []string) string {
	design, _ := json.MarshalIndent(d, "", "  ")
	return fmt.Sprintf(`You designed this interactive block for an article, and checking it found problems.

YOUR DESIGN:
%s

PROBLEMS (all of them, fix every one):
%s
%s

%s

When a worked example failed, decide from your sources which is wrong, the form or
your expected value; never change an expectation to whatever the form gives. Never
add name, email, phone, address, consent, file_upload or hidden questions: the
pipeline adds the reader's contact details. If it cannot be made right, reply
{"form": null}.

Respond with JSON only: the whole block again, in the same shape (kind, request, form,
tests, collect, placement, intro).`,
		design, formatIssues(problems), toolSkillPreamble, toolSkill)
}

// toolNote is what a writing step is told about the article's blocks: the
// draft places them, the review leaves them alone, and every later rewrite
// keeps them. Empty when there are none.
func toolNote(plan *writePlan, step string) string {
	if plan == nil {
		return ""
	}
	var lines []articleBlock
	for _, b := range plan.blocks {
		if placed(b.ArticleBlock) {
			lines = append(lines, b)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	switch step {
	case "draft":
		var b strings.Builder
		b.WriteString(`
INTERACTIVE BLOCKS: this article has these tested blocks. Put each one's line exactly
as written, on its own with a blank line before and after it, and point the reader to
it in one sentence just before its line. Never write a block, its figures or any HTML
yourself.
`)
		for _, bl := range lines {
			where := "where it fits best"
			if bl.Placement != "" {
				where = fmt.Sprintf("at the end of the section %q", bl.Placement)
			}
			fmt.Fprintf(&b, "- a %s, %q, %s. %s\n  %s\n", bl.Kind, bl.Title, where, bl.Intro, blockMarker(bl.Key))
		}
		return b.String()
	case "review":
		return "\nLines like " + blockMarker(lines[0].Key) + " are where the article's interactive blocks go. " +
			"They are not a problem.\n"
	}
	keep := make([]string, len(lines))
	for i, bl := range lines {
		keep[i] = blockMarker(bl.Key)
	}
	return "\nKeep each of these lines exactly as it is, on its own line, where it is: they are the article's " +
		"interactive blocks. " + strings.Join(keep, " ") + "\n"
}

// placeBlockMarkers leaves exactly one line for each block placed in the
// article and no other block line: a rewrite can drop or repeat a line, and
// the reader must get each block once.
func placeBlockMarkers(markdown string, blocks []articleBlock) string {
	keep := map[string]bool{}
	for _, b := range blocks {
		if placed(b.ArticleBlock) {
			keep[b.Key] = true
			markdown = placeMarker(markdown, blockMarker(b.Key), b.Placement)
		}
	}
	return dropBlockMarkers(markdown, keep)
}

// placeMarker leaves exactly one marker line in the article: the first the
// writer put on a line of its own, else one at the end of the section named
// section, else before the last section. Any other mention goes.
func placeMarker(markdown, marker, section string) string {
	lines := strings.Split(markdown, "\n")
	out := make([]string, 0, len(lines)+3)
	kept, inFence := false, false
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") {
			inFence = !inFence
		}
		if inFence || !strings.Contains(line, marker) {
			out = append(out, line)
			continue
		}
		if t == marker && !kept {
			kept = true
			out = append(out, "", marker, "")
			continue
		}
		if rest := strings.ReplaceAll(line, marker, ""); strings.TrimSpace(rest) != "" {
			out = append(out, strings.TrimRight(rest, " "))
		}
	}
	if !kept {
		at := toolInsertAt(out, section)
		out = append(out[:at], append([]string{"", marker, ""}, out[at:]...)...)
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

// dropBlockMarkers removes every block line but those whose keys are in keep
// (nil keeps none): a block that was not built, a key the writer made up,
// the legacy line, or every one for a destination with no blocks.
func dropBlockMarkers(markdown string, keep map[string]bool) string {
	if !strings.Contains(markdown, "[[opsapi-") {
		return markdown
	}
	return collapseBlankRuns(markerPattern.ReplaceAllStringFunc(markdown, func(m string) string {
		if key := markerPattern.FindStringSubmatch(m)[1]; key != "" && keep[key] {
			return m
		}
		return ""
	}))
}

// embedPattern is the only embed an article's HTML may get: the placeholder
// exactly as OpsAPI writes it (FormQueries.embed_html).
var embedPattern = regexp.MustCompile(
	`^<div data-opsapi-form="https://[^"\s]+/f/[A-Za-z0-9]{1,16}" data-title="[^"<>]*"></div>$`)

// markerParagraph is a block line as goldmark renders it.
var markerParagraph = regexp.MustCompile(`<p>\[\[opsapi-(?:block:([a-z0-9-]{1,40})|tool)\]\]</p>`)

// placeEmbed swaps each block line for its block's embed, once. A line is
// dropped instead when its block is not in the article, or the block's embed
// is not exactly OpsAPI's placeholder: the post's HTML is published as it is.
// An article written before blocks has [[opsapi-tool]], its block keyed
// model.LegacyToolKey.
func placeEmbed(html string, blocks []model.ArticleBlock) string {
	if !strings.Contains(html, "[[opsapi-") {
		return html
	}
	embeds := map[string]string{}
	for _, b := range blocks {
		if _, seen := embeds[b.Key]; !seen && placed(b) && embedPattern.MatchString(b.EmbedHTML) {
			embeds[b.Key] = b.EmbedHTML
		}
	}
	html = markerParagraph.ReplaceAllStringFunc(html, func(p string) string {
		key := firstNonBlank(markerParagraph.FindStringSubmatch(p)[1], model.LegacyToolKey)
		embed := embeds[key]
		delete(embeds, key) // once
		return embed
	})
	return markerPattern.ReplaceAllString(html, "")
}
