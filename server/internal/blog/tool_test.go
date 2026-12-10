package blog

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/integration/adapters/opsapi"
	"github.com/jobshout/server/internal/model"
)

// Prompt fragments that identify the blocks calls.
const (
	promptBlocks      = "You design the interactive blocks for an article"
	promptBlockRepair = "checking it found problems"
)

// embedFor is OpsAPI's embed for one of the fake's forms.
func embedFor(formUUID, title string) string {
	return fmt.Sprintf(`<div data-opsapi-form="https://forms.example.test/f/%s" data-title="%s"></div>`,
		publicIDFor(formUUID), title)
}

func publicIDFor(formUUID string) string { return "P" + strings.ReplaceAll(formUUID, "-", "") }

var toolEmbed = embedFor("form-1", "Rent calculator")

// calcBlock is a calculator as a model designs it, with everything a block in
// a post may not set: a closing date, a response cap, emails, a spam setting,
// a template flag, targets and a published status.
const calcBlock = `{"kind": "calculator", "request": 0, "form": {"title": "Rent calculator",
  "description": "What your rent lets you borrow.",
  "fields": [
    {"type": "number", "key": "rent", "label": "Monthly rent", "default": 950, "display": "slider",
     "validation": {"min": 300, "max": 5000}},
    {"type": "calculation", "key": "stress_rate", "label": "Stress rate (PRA, 9 Dec 2026)", "display": "hidden",
     "formula": "5.5"},
    {"type": "calculation", "key": "max_loan", "label": "Most you can borrow",
     "formula": "rent * 12 / 1.25 / (stress_rate / 100)"}],
  "settings": {"submit": true, "language": "en", "close_at": "2027-01-01T00:00:00Z", "max_submissions": 5,
   "notify_emails": ["someone@example.test"], "captcha": false, "template": true},
  "status": "published", "targets": [{"type": "crm_lead"}]},
 "tests": [
  {"name": "basic", "answers": {"rent": 1000}, "expect": {"max_loan": 174545.45}, "tolerance": 0.0001},
  {"name": "floor", "answers": {"rent": 300}, "expect": {"max_loan": 52363.64}, "tolerance": 0.0001},
  {"name": "default", "answers": {}, "expect": {"max_loan": 165818.18}, "tolerance": 0.0001}],
 "placement": "One", "intro": "Try it with your own rent."}`

// pollBlock answers the brief's first request (its number given as text).
const pollBlock = `{"kind": "poll", "request": "1", "form": {"title": "Would you buy abroad?",
  "fields": [{"type": "radio", "key": "abroad", "label": "Would you buy a home abroad?",
   "options": [{"value": "yes", "label": "Yes"}, {"value": "no", "label": "No"}]}]},
 "placement": "Two", "intro": "Tell us what you think."}`

// leadBlock is a callback form: the pipeline adds the contact details.
const leadBlock = `{"kind": "lead", "request": 1, "form": {"title": "Speak to a broker",
  "fields": [{"type": "long_text", "key": "message", "label": "What would you like to talk about?"}]},
 "placement": "Two", "intro": "A broker can call you back."}`

func blocksReply(blocks ...string) string { return `{"blocks": [` + strings.Join(blocks, ",") + `]}` }

// siteSettings is a website that may collect contact details.
var siteSettings = model.BlockSettings{Mode: model.BlocksHelpful, PrivacyURL: "https://acme.test/privacy"}

// fakeForms is the forms part of an OpsAPI: forms are made as form-1,
// form-2 …, and their values for some answers come from values(form,
// answers, version), version counting the form's updates (rentValues when
// nil). Capabilities answer "Form not found", an OpsAPI from before them,
// unless caps is set.
type fakeForms struct {
	mu        sync.Mutex
	created   []map[string]any
	updated   []map[string]any
	listed    int
	evaluated int
	copied    int
	deleted   []string
	forms     map[string]map[string]any // uuid → title, status, kind, template
	versions  map[string]int
	values    func(form string, answers map[string]any, version int) map[string]any
	caps      string // the capabilities' data, "" for an older OpsAPI
	// Refusals: non-zero statuses, or creates refused with these words.
	listStatus, createStatus, deleteStatus int
	createError                            string
	// noTurnstile is a website without its spam protection keys: creating a
	// form with the spam check on is refused.
	noTurnstile bool
}

// rentValues is the right sum for calcBlock.
func rentValues(_ string, answers map[string]any, _ int) map[string]any {
	rent := 950.0
	if v, ok := answers["rent"].(float64); ok {
		rent = v
	}
	return map[string]any{"rent": rent, "stress_rate": 5.5, "max_loan": rent * 12 / 1.25 / 0.055}
}

// client is an opsapi client for this fake, on a test server.
func (f *fakeForms) client(t *testing.T) *opsapi.Client {
	srv := httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(srv.Close)
	return opsapi.NewClient(opsapi.Config{BaseURL: srv.URL, APIKey: "test-key", Namespace: "acme"})
}

// form adds one of the website's own forms.
func (f *fakeForms) form(formUUID string, fields map[string]any) *fakeForms {
	if f.forms == nil {
		f.forms = map[string]map[string]any{}
	}
	f.forms[formUUID] = fields
	return f
}

func (f *fakeForms) present(id string) string {
	form := f.forms[id]
	b, _ := json.Marshal(map[string]any{"success": true, "data": map[string]any{
		"uuid": id, "public_id": publicIDFor(id), "title": form["title"], "status": form["status"],
		"kind": form["kind"], "template": form["template"] == true, "embed_html": embedFor(id, fmt.Sprint(form["title"])),
	}})
	return string(b)
}

func (f *fakeForms) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.forms == nil {
		f.forms = map[string]map[string]any{}
	}
	if f.versions == nil {
		f.versions = map[string]int{}
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	refuse := func(status int, words string) {
		w.WriteHeader(status)
		b, _ := json.Marshal(map[string]any{"success": false, "error": words})
		_, _ = w.Write(b)
	}
	add := func(form map[string]any) string {
		id := fmt.Sprintf("form-%d", len(f.created)+f.copied)
		f.forms[id] = form
		return id
	}
	id, action, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/v2/forms/"), "/")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/v2/forms":
		f.listed++
		if f.listStatus != 0 {
			refuse(f.listStatus, "Permission denied")
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"data":[],"meta":{}}`))
	case r.Method == http.MethodGet && id == "capabilities":
		if f.caps == "" {
			refuse(http.StatusNotFound, "Form not found")
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"data":` + f.caps + `}`))
	case r.Method == http.MethodPost && r.URL.Path == "/api/v2/forms":
		settings, _ := body["settings"].(map[string]any)
		switch {
		case f.createStatus != 0:
			refuse(f.createStatus, "Permission denied")
			return
		case f.createError != "":
			refuse(http.StatusBadRequest, f.createError)
			return
		case f.noTurnstile && settings["captcha"] == true:
			refuse(http.StatusBadRequest, "captcha needs Turnstile keys first (Forms → Spam protection)")
			return
		}
		f.created = append(f.created, body)
		id := add(map[string]any{"title": body["title"], "status": "draft", "kind": settings["kind"]})
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(f.present(id)))
	case f.forms[id] == nil:
		refuse(http.StatusNotFound, "Form not found")
	case r.Method == http.MethodPut && action == "":
		f.updated = append(f.updated, body)
		f.versions[id]++
		if title, ok := body["title"]; ok {
			f.forms[id]["title"] = title
		}
		if settings, ok := body["settings"].(map[string]any); ok && settings["template"] == false {
			f.forms[id]["template"] = false
		}
		_, _ = w.Write([]byte(f.present(id)))
	case r.Method == http.MethodGet && action == "":
		_, _ = w.Write([]byte(f.present(id)))
	case r.Method == http.MethodPost && action == "evaluate":
		f.evaluated++
		answers, _ := body["answers"].(map[string]any)
		values := rentValues
		if f.values != nil {
			values = f.values
		}
		b, _ := json.Marshal(values(id, answers, f.versions[id]))
		_, _ = w.Write([]byte(`{"success":true,"data":{"values":` + string(b) + `,"texts":{},"errors":{}}}`))
	case r.Method == http.MethodPost && action == "duplicate":
		f.copied++
		src := f.forms[id]
		copyID := add(map[string]any{"title": "Copy of " + fmt.Sprint(src["title"]), "status": "draft",
			"kind": src["kind"], "template": src["template"]})
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(f.present(copyID)))
	case r.Method == http.MethodDelete:
		f.deleted = append(f.deleted, id)
		if f.deleteStatus != 0 {
			refuse(f.deleteStatus, "Permission denied")
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"data":{"deleted":true}}`))
	default:
		w.WriteHeader(http.StatusTeapot)
	}
}

const rentBody = "# Rent\n\n## One\n\nBody one [1].\n\n## Two\n\nBody two [2]."

// blockRun writes one article from brief (topic Rent unless it says) with
// the writer's block settings ws against forms, the model replying design to
// the blocks prompt. It returns the article, the model's calls and the run
// notes.
func blockRun(t *testing.T, forms *fakeForms, brief model.BlogBrief, ws model.BlockSettings, design string,
	extra ...scriptedResponse) (*GeneratedArticle, *stubLLM, []string) {
	t.Helper()
	if brief.Topic == "" {
		brief.Topic = "Rent"
	}
	arts, stub, notes := blockRunBriefs(t, forms, []model.BlogBrief{brief}, ws, design, extra...)
	return &arts[0], stub, notes
}

func blockRunBriefs(t *testing.T, forms *fakeForms, briefs []model.BlogBrief, ws model.BlockSettings, design string,
	extra ...scriptedResponse) ([]GeneratedArticle, *stubLLM, []string) {
	t.Helper()
	stub := &stubLLM{responses: append(append([]scriptedResponse{}, extra...),
		append(writeScript("Rent", rentBody), scriptedResponse{trigger: promptBlocks, content: design})...)}
	var notes []string
	arts, err := newRunnerWithStub(stub).Generate(context.Background(), GenerateRequest{
		Briefs: briefs, Forms: forms.client(t), Blocks: ws,
	}, func(_, label, _ string) { notes = append(notes, label) })
	if err != nil || len(arts) != len(briefs) {
		t.Fatalf("Generate: %v (%d articles)", err, len(arts))
	}
	return arts, stub, notes
}

func promptsWith(stub *stubLLM, fragment string) []string {
	var out []string
	for _, c := range stub.calls {
		if p := c.Messages[len(c.Messages)-1].Content; strings.Contains(p, fragment) {
			out = append(out, p)
		}
	}
	return out
}

func hasNote(notes []string, fragment string) bool {
	for _, n := range notes {
		if strings.Contains(n, fragment) {
			return true
		}
	}
	return false
}

func blockOf(blocks []model.ArticleBlock, kind string) *model.ArticleBlock {
	for i := range blocks {
		if blocks[i].Kind == kind {
			return &blocks[i]
		}
	}
	return nil
}

// The model's calculator is created on the website, proved with its worked
// examples, and embedded once where the article says, though the draft left
// the line out.
func TestBlocks_CalculatorCreatedCheckedAndEmbedded(t *testing.T) {
	forms := &fakeForms{}
	a, stub, notes := blockRun(t, forms, model.BlogBrief{}, siteSettings, blocksReply(calcBlock))

	b := blockOf(a.Blocks, "calculator")
	if len(a.Blocks) != 1 || b.Key != "calculator" || b.FormUUID != "form-1" || b.Status != model.BlockBuilt ||
		b.EmbedHTML != toolEmbed || b.PublicID != "Pform1" {
		t.Fatalf("Blocks = %+v", a.Blocks)
	}
	if forms.evaluated != 3 || len(forms.updated) != 0 || len(forms.deleted) != 0 {
		t.Errorf("evaluated %d, updated %d, deleted %v: want 3, 0, none", forms.evaluated, len(forms.updated), forms.deleted)
	}
	if strings.Count(a.Markdown, "[[opsapi-block:calculator]]") != 1 {
		t.Errorf("markdown should hold the line once:\n%s", a.Markdown)
	}
	if strings.Count(a.HTML, toolEmbed) != 1 || strings.Contains(a.HTML, "[[opsapi-") {
		t.Errorf("HTML should hold the embed once and no line:\n%s", a.HTML)
	}
	if one, embed, two := strings.Index(a.HTML, "Body one"), strings.Index(a.HTML, toolEmbed), strings.Index(a.HTML, "<h2>Two"); !(one < embed && embed < two) {
		t.Errorf("embed is not at the end of section One:\n%s", a.HTML)
	}
	drafts := promptsWith(stub, promptDraft)
	if len(drafts) != 1 || !strings.Contains(drafts[0], "[[opsapi-block:calculator]]") ||
		!strings.Contains(drafts[0], "Try it with your own rent.") {
		t.Error("the draft prompt should say where the block goes and what it is")
	}
	for _, step := range []string{promptReview} {
		if p := promptsWith(stub, step); len(p) != 1 || !strings.Contains(p[0], "[[opsapi-block:calculator]]") {
			t.Errorf("the %q prompt should be told about the block line", step)
		}
	}
	if !hasNote(notes, "Built and checked a calculator for Rent: Rent calculator") {
		t.Errorf("notes = %v", notes)
	}
	if len(a.UncheckedFigures) != 0 {
		t.Errorf("no figures to check in %q: %v", a.Markdown, a.UncheckedFigures)
	}
}

// What the model may not decide never reaches OpsAPI: no closing date,
// response cap, emails, targets, spam setting, template or publishing; a
// calculator that does not offer "email me" takes no submissions.
func TestBlocks_ModelCannotSetForbiddenFields(t *testing.T) {
	forms := &fakeForms{}
	blockRun(t, forms, model.BlogBrief{}, siteSettings, blocksReply(calcBlock))

	if len(forms.created) != 1 {
		t.Fatalf("created %d forms", len(forms.created))
	}
	body := forms.created[0]
	for _, k := range []string{"status", "targets"} {
		if _, ok := body[k]; ok {
			t.Errorf("%s was sent: %v", k, body)
		}
	}
	settings, _ := body["settings"].(map[string]any)
	if settings["submit"] != false || settings["language"] != "en" {
		t.Errorf("settings = %v, want submit false and the language kept", settings)
	}
	for _, k := range []string{"close_at", "max_submissions", "notify_emails", "captcha", "template", "kind",
		"auto_reply", "retention_days", "alerts", "redirect_url"} {
		if _, ok := settings[k]; ok {
			t.Errorf("setting %s was sent: %v", k, settings)
		}
	}
	if fields, _ := body["fields"].([]any); len(fields) != 3 {
		t.Errorf("fields = %v", body["fields"])
	}
}

// What the pre-check finds goes back to the model all at once, before any
// form is made; the fixed design is then made once.
func TestBlocks_PrecheckProblemsGoBackTogether(t *testing.T) {
	bad := strings.Replace(calcBlock, `"fields": [`, `"fields": [{"type": "email", "key": "email", "label": "Email"},`, 1)
	bad = strings.Replace(bad, `"answers": {"rent": 300}`, `"answers": {"rent": 300, "nope": 1}`, 1)
	forms := &fakeForms{}
	a, stub, _ := blockRun(t, forms, model.BlogBrief{}, siteSettings, blocksReply(bad),
		scriptedResponse{trigger: promptBlockRepair, content: calcBlock})

	repairs := promptsWith(stub, promptBlockRepair)
	if len(repairs) != 1 || !strings.Contains(repairs[0], "remove this email question") ||
		!strings.Contains(repairs[0], "floor answers 'nope'") {
		t.Fatalf("the repair prompt should list every problem: %v", repairs)
	}
	if len(forms.created) != 1 || len(forms.updated) != 0 || blockOf(a.Blocks, "calculator") == nil {
		t.Errorf("created %d, updated %d, blocks %+v", len(forms.created), len(forms.updated), a.Blocks)
	}
}

// A form that fails its examples on the server is repaired: the server's
// words go back to the model, the fixed form replaces the draft, and it is
// checked again.
func TestBlocks_RepairRound(t *testing.T) {
	forms := &fakeForms{values: func(id string, a map[string]any, version int) map[string]any {
		v := rentValues(id, a, version)
		if version == 0 {
			v["max_loan"] = v["max_loan"].(float64) * 2 // the first design's sum is wrong
		}
		return v
	}}
	repaired := strings.Replace(calcBlock, `"language": "en"`, `"remember": true`, 1)
	a, stub, _ := blockRun(t, forms, model.BlogBrief{}, siteSettings, blocksReply(calcBlock),
		scriptedResponse{trigger: promptBlockRepair, content: repaired})

	if blockOf(a.Blocks, "calculator") == nil {
		t.Fatal("the repaired calculator should be kept")
	}
	if len(forms.created) != 1 || len(forms.updated) != 1 || forms.evaluated != 6 {
		t.Fatalf("created %d, updated %d, evaluated %d: want 1, 1, 6", len(forms.created), len(forms.updated), forms.evaluated)
	}
	repairs := promptsWith(stub, promptBlockRepair)
	if len(repairs) != 1 || !strings.Contains(repairs[0], "max_loan is") {
		t.Fatal("the repair prompt should carry the failed examples")
	}
	settings, _ := forms.updated[0]["settings"].(map[string]any)
	if v, ok := settings["language"]; !ok || v != nil {
		t.Errorf("language should be cleared on update, settings = %v", settings)
	}
	if settings["remember"] != true || settings["submit"] != false {
		t.Errorf("settings = %v", settings)
	}
}

// Still failing after two repairs: the form is deleted, the article is
// written without it, and the run says why.
func TestBlocks_GiveUpAfterTwoRepairs(t *testing.T) {
	forms := &fakeForms{values: func(id string, a map[string]any, v int) map[string]any {
		out := rentValues(id, a, v)
		out["max_loan"] = 1.0
		return out
	}}
	a, stub, notes := blockRun(t, forms, model.BlogBrief{}, siteSettings, blocksReply(calcBlock),
		scriptedResponse{trigger: promptBlockRepair, content: calcBlock})

	if len(a.Blocks) != 0 || strings.Contains(a.Markdown, "[[opsapi-") || strings.Contains(a.HTML, "data-opsapi-form") {
		t.Fatalf("no block should be left in the article: %+v\n%s", a.Blocks, a.HTML)
	}
	if got := len(promptsWith(stub, promptBlockRepair)); got != maxRepairRounds {
		t.Errorf("repair rounds = %d, want %d", got, maxRepairRounds)
	}
	if len(forms.updated) != 2 || len(forms.deleted) != 1 {
		t.Errorf("updated %d, deleted %v: want 2, one", len(forms.updated), forms.deleted)
	}
	if !hasNote(notes, "No calculator in Rent: it failed its checks (basic: max_loan is 1, expected 174545.45)") {
		t.Errorf("notes = %v", notes)
	}
}

// The "Interactive website content" key may not delete: the failed draft is
// left (it is not on the site) and the reason names it.
func TestBlocks_GiveUpLeavesTheDraftWhenDeleteIsRefused(t *testing.T) {
	forms := &fakeForms{deleteStatus: http.StatusForbidden, values: func(id string, a map[string]any, v int) map[string]any {
		out := rentValues(id, a, v)
		out["max_loan"] = nil
		return out
	}}
	brief := model.BlogBrief{Blocks: []string{"A borrowing calculator"}}
	a, _, _ := blockRun(t, forms, brief, siteSettings, blocksReply(calcBlock),
		scriptedResponse{trigger: promptBlockRepair, content: `{"form": null}`})

	b := blockOf(a.Blocks, "calculator")
	if b == nil || b.Status != model.BlockNotBuilt || a.HTML == "" {
		t.Fatalf("the request should be listed as not built: %+v", a.Blocks)
	}
	if want := `it failed its checks (basic: max_loan is no value, expected 174545.45). ` +
		`Its draft "Rent calculator" is left in the website's Forms`; !strings.Contains(b.Reason, want) {
		t.Errorf("reason = %q, want it to say why and name the draft", b.Reason)
	}
}

// The writer's own block that fails, with its draft left behind, is listed
// too (10 Dec: a calculator no one asked for failed and its draft sat in the
// website's Forms with nothing on the article page to say so).
func TestBlocks_OwnBlockDraftLeftIsListed(t *testing.T) {
	forms := &fakeForms{deleteStatus: http.StatusForbidden, values: func(id string, a map[string]any, v int) map[string]any {
		out := rentValues(id, a, v)
		out["max_loan"] = nil
		return out
	}}
	a, _, _ := blockRun(t, forms, model.BlogBrief{}, siteSettings, blocksReply(calcBlock),
		scriptedResponse{trigger: promptBlockRepair, content: `{"form": null}`})

	b := blockOf(a.Blocks, "calculator")
	if b == nil || b.Status != model.BlockNotBuilt || !strings.Contains(b.Reason, `Its draft "Rent calculator" `+draftLeft) {
		t.Fatalf("the left draft should be listed: %+v", a.Blocks)
	}
	// Deleted, it is not listed: the writer's own idea is optional.
	deleted := &fakeForms{values: forms.values}
	a, _, _ = blockRun(t, deleted, model.BlogBrief{}, siteSettings, blocksReply(calcBlock),
		scriptedResponse{trigger: promptBlockRepair, content: `{"form": null}`})
	if len(a.Blocks) != 0 {
		t.Errorf("a deleted draft should not be listed: %+v", a.Blocks)
	}
}

// A key without forms gets no blocks, a request is listed with the scope it
// needs, and nothing goes to repair. The website's forms are read once per
// run, before anything is designed, and a refusal is kept: a cms-only key
// costs no design call, and one that may read forms but not create them
// costs one.
func TestBlocks_SkippedWithoutFormsAccess(t *testing.T) {
	for _, tc := range []struct {
		name    string
		forms   *fakeForms
		designs int
	}{
		{"cms only", &fakeForms{listStatus: http.StatusForbidden}, 0},
		{"read only", &fakeForms{createStatus: http.StatusForbidden}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			briefs := []model.BlogBrief{{Topic: "Rent", Blocks: []string{"A borrowing calculator"}}, {Topic: "Rent again"}}
			arts, stub, _ := blockRunBriefs(t, tc.forms, briefs, siteSettings,
				blocksReply(strings.Replace(calcBlock, `"request": 0`, `"request": 1`, 1)))

			if b := blockOf(arts[0].Blocks, "calculator"); b == nil || b.Status != model.BlockNotBuilt ||
				!strings.Contains(b.Reason, noFormsReason) {
				t.Errorf("the request should be listed with the scope it needs: %+v", arts[0].Blocks)
			}
			if len(arts[1].Blocks) != 0 || strings.Contains(arts[1].Markdown, "[[opsapi-") {
				t.Errorf("no block expected: %+v", arts[1].Blocks)
			}
			if got := len(promptsWith(stub, promptBlocks)); got != tc.designs {
				t.Errorf("design calls = %d, want %d", got, tc.designs)
			}
			if len(promptsWith(stub, promptBlockRepair)) != 0 {
				t.Error("a missing scope is not something the model can repair")
			}
			if tc.forms.listed != 1 {
				t.Errorf("forms read %d times, want once per run", tc.forms.listed)
			}
		})
	}
}

// When nothing helps the reader, nothing is made.
func TestBlocks_NoneNeeded(t *testing.T) {
	for _, no := range []string{`{"blocks": []}`, `{"form": null}`, `{}`} {
		forms := &fakeForms{}
		a, _, _ := blockRun(t, forms, model.BlogBrief{}, siteSettings, no)
		if len(a.Blocks) != 0 || len(forms.created) != 0 {
			t.Fatalf("%s: Blocks = %+v, created %d", no, a.Blocks, len(forms.created))
		}
	}
}

// A block the client asks for is built, or listed as not built with why:
// never dropped. With the writer's own blocks off, only the requests are made.
func TestBlocks_RequestsAreMandatory(t *testing.T) {
	brief := model.BlogBrief{Blocks: []string{"Calculator: how much can I borrow?", "Poll: would you buy abroad?",
		"Download: a buyer's checklist"}}
	own := `{"kind": "chart", "request": 0, "form": {"title": "Rates", "fields": [
	  {"type": "calculation", "key": "a", "label": "Rate (BoE, 9 Dec 2026)", "display": "hidden", "formula": "4.5"},
	  {"type": "calculation", "key": "b", "label": "Rate (BoE, 9 Dec 2025)", "display": "hidden", "formula": "5"},
	  {"type": "bars", "key": "bars", "items": [{"key": "a"}, {"key": "b"}]}]}}`
	design := `{"blocks": [` + strings.Replace(calcBlock, `"request": 0`, `"request": 1`, 1) + `, ` + own + `],
	  "declined": [{"request": 3, "reason": "it needs a file to download"}]}`
	forms := &fakeForms{}
	ws := siteSettings
	ws.Mode = model.BlocksOff
	a, stub, notes := blockRun(t, forms, brief, ws, design)

	if len(forms.created) != 1 {
		t.Errorf("created %d forms: with the writer's own blocks off, only the requests are made", len(forms.created))
	}
	if b := blockOf(a.Blocks, "calculator"); b == nil || b.Status != model.BlockBuilt {
		t.Errorf("calculator = %+v", b)
	}
	if b := blockOf(a.Blocks, "poll"); b == nil || b.Status != model.BlockNotBuilt ||
		b.Title != "Poll: would you buy abroad?" || b.Reason != "the writer did not design it" {
		t.Errorf("poll = %+v", b)
	}
	if b := blockOf(a.Blocks, "download"); b == nil || b.Status != model.BlockNotBuilt ||
		b.Reason != "the writer declined it: it needs a file to download" {
		t.Errorf("download = %+v", b)
	}
	if !hasNote(notes, "Not built in Rent: Poll: would you buy abroad? (the writer did not design it)") {
		t.Errorf("the run should say so: %v", notes)
	}
	prompt := promptsWith(stub, promptBlocks)[0]
	if !strings.Contains(prompt, "2. Poll: would you buy abroad?") || !strings.Contains(prompt, "Add none of your own.") {
		t.Error("the prompt should number the requests and say no own blocks")
	}
	if strings.Count(a.Markdown, "[[opsapi-") != 1 {
		t.Errorf("only the built block has a line:\n%s", a.Markdown)
	}
}

// Several blocks in one article, each embedded once where it goes.
func TestBlocks_SeveralInOneArticle(t *testing.T) {
	forms := &fakeForms{}
	brief := model.BlogBrief{Blocks: []string{"Poll: would you buy abroad?"}}
	a, _, _ := blockRun(t, forms, brief, siteSettings, blocksReply(calcBlock, pollBlock))

	if len(a.Blocks) != 2 || a.Blocks[0].Key != "calculator" || a.Blocks[1].Key != "poll" {
		t.Fatalf("Blocks = %+v", a.Blocks)
	}
	calc, poll := embedFor("form-1", "Rent calculator"), embedFor("form-2", "Would you buy abroad?")
	one, c, two, p := strings.Index(a.HTML, "Body one"), strings.Index(a.HTML, calc),
		strings.Index(a.HTML, "<h2>Two"), strings.Index(a.HTML, poll)
	if !(one < c && c < two && two < p) || strings.Count(a.HTML, "data-opsapi-form") != 2 {
		t.Errorf("each block should be once at the end of its section:\n%s", a.HTML)
	}
	// The poll keeps its votes, collects nothing about the reader, and has spam protection.
	if s := forms.created[1]["settings"].(map[string]any); s["submit"] != true || s["captcha"] != true {
		t.Errorf("poll settings = %v", s)
	}
}

// What the website's OpsAPI can do decides what is sent: an older one
// (capabilities 404) is never sent a kind or once; a newer one gets both, and
// the prompt tells the model about public results.
func TestBlocks_CapabilitiesDecideWhatIsSent(t *testing.T) {
	brief := model.BlogBrief{Blocks: []string{"Poll: would you buy abroad?"}}
	older := &fakeForms{}
	_, stub, _ := blockRun(t, older, brief, siteSettings, blocksReply(pollBlock))
	if s := older.created[0]["settings"].(map[string]any); s["kind"] != nil || s["once"] != nil {
		t.Errorf("older OpsAPI got %v", s)
	}
	// The skill describes every type; what this website has is the field
	// types line and the poll instruction.
	typesLine := func(p string) string {
		_, after, _ := strings.Cut(p, "FIELD TYPES THIS WEBSITE HAS:")
		line, _, _ := strings.Cut(after, "\n")
		return line
	}
	const pollTotals = `give its question "public_results": true`
	if p := promptsWith(stub, promptBlocks)[0]; strings.Contains(p, pollTotals) || strings.Contains(typesLine(p), "nps") {
		t.Error("an older OpsAPI's prompt offers only its own field types")
	}

	newer := &fakeForms{caps: `{"version":1,"field_types":["radio","poll_results","nps"],"kinds":["poll"],` +
		`"features":{"kind":true,"once":true,"public_results":true}}`}
	withResults := strings.Replace(pollBlock, `"label": "No"}]}]}`,
		`"label": "No"}], "public_results": true}, {"type": "poll_results", "key": "results", "field": "abroad"}]}`, 1)
	a, stub, _ := blockRun(t, newer, brief, siteSettings, blocksReply(withResults))
	if len(newer.created) != 1 {
		t.Fatalf("created %d: %+v", len(newer.created), a.Blocks)
	}
	if s := newer.created[0]["settings"].(map[string]any); s["kind"] != "poll" || s["once"] != "device" {
		t.Errorf("newer OpsAPI got %v", s)
	}
	if p := promptsWith(stub, promptBlocks)[0]; !strings.Contains(p, pollTotals) || !strings.Contains(typesLine(p), "nps") {
		t.Error("a newer OpsAPI's prompt offers its public results and field types")
	}
}

// A block that exists to collect contact details (a lead, booking, newsletter
// or download) needs the website's privacy page and its spam protection;
// without them it is not built, and the run says what to set up. Neither is
// something the model can repair.
func TestBlocks_CollectingNeedsPrivacyPageAndSpamProtection(t *testing.T) {
	brief := model.BlogBrief{Blocks: []string{"Callback form with name, email and phone"}}

	forms := &fakeForms{}
	noPrivacy := siteSettings
	noPrivacy.PrivacyURL = ""
	a, _, _ := blockRun(t, forms, brief, noPrivacy, blocksReply(leadBlock))
	if b := blockOf(a.Blocks, "lead"); b == nil || b.Status != model.BlockNotBuilt || !strings.Contains(b.Reason, "privacy page") {
		t.Errorf("no privacy page: %+v", a.Blocks)
	}
	if len(forms.created) != 0 {
		t.Error("nothing should be made without a privacy page")
	}

	forms = &fakeForms{createError: "captcha needs Turnstile keys first (Forms → Spam protection)"}
	a, stub, _ := blockRun(t, forms, brief, siteSettings, blocksReply(leadBlock))
	if b := blockOf(a.Blocks, "lead"); b == nil || b.Status != model.BlockNotBuilt || b.Reason != spamReason {
		t.Errorf("no spam protection: %+v", a.Blocks)
	}
	if len(promptsWith(stub, promptBlockRepair)) != 0 {
		t.Error("spam protection is set up by a person, not repaired by the model")
	}
}

// quizValues scores scoredQuiz, as an OpsAPI that scores quizzes does.
func quizValues(_ string, a map[string]any, _ int) map[string]any {
	score := 0.0
	if a["cover"] == "125" {
		score++
	}
	if changes, _ := a["changes"].([]any); len(changes) == 1 && changes[0] == "rent" {
		score++
	}
	return map[string]any{"quiz_score": score, "quiz_max": 2.0}
}

// "Email me" is an extra on a quiz: without the website's privacy page the
// quiz is built without it, and the run says what to set up. A quiz still
// sends its answers, so without spam protection it isn't built at all. The
// client's "No email" turns it off whatever the design says, and a repair
// never turns it back on.
func TestBlocks_EmailMeIsAnExtra(t *testing.T) {
	quiz := strings.Replace(scoredQuiz, `{"form":`, `{"kind": "quiz", "request": 1, "collect": true, "form":`, 1)
	const request = "Quiz: are you ready to be a landlord? 5 questions, scored when the reader sends, showing the score."
	run := func(t *testing.T, forms *fakeForms, request string, ws model.BlockSettings,
		extra ...scriptedResponse) (*stubLLM, []string) {
		t.Helper()
		forms.caps = `{"version":1,"features":{"quiz_scoring":true}}`
		if forms.values == nil {
			forms.values = quizValues
		}
		a, stub, notes := blockRun(t, forms, model.BlogBrief{Blocks: []string{request}}, ws, blocksReply(quiz), extra...)
		if b := blockOf(a.Blocks, "quiz"); b == nil || b.Status != model.BlockBuilt {
			t.Fatalf("the quiz should be built: %+v", a.Blocks)
		}
		for _, body := range append(append([]map[string]any{}, forms.created...), forms.updated...) {
			s := body["settings"].(map[string]any)
			if fieldByKey(body, "your_email") != nil || fieldByKey(body, "contact_heading") != nil ||
				s["captcha"] != true || s["auto_reply"] != nil || s["submit"] != true {
				t.Errorf("sent with contact details: %s, %v", fieldKeys(body), s)
			}
		}
		return stub, notes
	}

	t.Run("no privacy page", func(t *testing.T) {
		ws := siteSettings
		ws.PrivacyURL = ""
		_, notes := run(t, &fakeForms{}, request, ws)
		if !hasNote(notes, `Building the quiz for Rent without "email me": add the website's privacy page`) {
			t.Errorf("notes = %v", notes)
		}
	})

	t.Run("no spam protection", func(t *testing.T) {
		// A scored quiz sends its answers with or without "email me": it needs spam protection either way.
		forms := &fakeForms{noTurnstile: true, caps: `{"version":1,"features":{"quiz_scoring":true}}`, values: quizValues}
		a, stub, notes := blockRun(t, forms, model.BlogBrief{Blocks: []string{request}}, siteSettings, blocksReply(quiz))
		if b := blockOf(a.Blocks, "quiz"); b == nil || b.Status != model.BlockNotBuilt || b.Reason != spamReason {
			t.Errorf("no spam protection: %+v", a.Blocks)
		}
		if len(forms.created) != 0 || len(promptsWith(stub, promptBlockRepair)) != 0 || hasNote(notes, `without "email me"`) {
			t.Errorf("created %d, notes %v: nothing is made, and a person sets it up", len(forms.created), notes)
		}
	})

	t.Run("no spam protection, calculator", func(t *testing.T) {
		// Without "email me" a calculator sends nothing, so it is built without it.
		calc := strings.Replace(calcBlock, `"request": 0,`, `"request": 0, "collect": true,`, 1)
		forms := &fakeForms{noTurnstile: true}
		a, _, notes := blockRun(t, forms, model.BlogBrief{}, siteSettings, blocksReply(calc))
		if b := blockOf(a.Blocks, "calculator"); b == nil || b.Status != model.BlockBuilt {
			t.Fatalf("the calculator should be built: %+v", a.Blocks)
		}
		if !hasNote(notes, `without "email me": set up the website's spam protection`) {
			t.Errorf("notes = %v", notes)
		}
		if s := forms.created[0]["settings"].(map[string]any); s["submit"] != false || s["captcha"] != nil {
			t.Errorf("calculator settings = %v", s)
		}
	})

	t.Run("the client said no email", func(t *testing.T) {
		// The first design's sum is wrong; the repair asks to collect again.
		forms := &fakeForms{values: func(id string, a map[string]any, version int) map[string]any {
			v := quizValues(id, a, version)
			if version == 0 {
				v["quiz_max"] = 3.0
			}
			return v
		}}
		stub, notes := run(t, forms, request+" No email.", siteSettings,
			scriptedResponse{trigger: promptBlockRepair, content: quiz})
		if len(forms.updated) != 1 || hasNote(notes, `without "email me"`) {
			t.Errorf("updated %d, notes %v: the repaired quiz still asks for no email, and the client's "+
				"choice needs no note", len(forms.updated), notes)
		}
		if !strings.Contains(promptsWith(stub, promptBlocks)[0], "collect is false") {
			t.Error("the design prompt should say no email means collect is false")
		}
	})
}

// A built block's own words go to the figures checklist, under its title.
func TestBlocks_FiguresInABlockAreChecked(t *testing.T) {
	calc := strings.Replace(calcBlock, `"label": "Monthly rent",`,
		`"label": "Monthly rent", "help": "Lenders want the rent to cover 125% of the interest.",`, 1)
	a, _, _ := blockRun(t, &fakeForms{}, model.BlogBrief{}, siteSettings, blocksReply(calc))
	want := "125%: in the block “Rent calculator”: “Lenders want the rent to cover 125% of the interest.”"
	if len(a.UncheckedFigures) != 1 || a.UncheckedFigures[0] != want {
		t.Errorf("UncheckedFigures = %q, want %q", a.UncheckedFigures, want)
	}
}

// The website's own form is put in the article as it is; a template is
// copied for the article, given its name back and made the post's own. With
// no request and the writer's own blocks off, nothing is designed.
func TestBlocks_ExistingFormAndTemplate(t *testing.T) {
	ws := siteSettings
	ws.Mode = model.BlocksOff

	forms := (&fakeForms{}).form("site-1", map[string]any{"title": "Book a call", "status": "published", "kind": "lead"})
	a, stub, _ := blockRun(t, forms, model.BlogBrief{FormUUID: "site-1"}, ws, `{}`)
	b := blockOf(a.Blocks, "lead")
	if b == nil || b.Status != model.BlockExisting || b.FormUUID != "site-1" || b.Key != "lead" {
		t.Fatalf("Blocks = %+v", a.Blocks)
	}
	if !strings.Contains(a.HTML, embedFor("site-1", "Book a call")) || len(promptsWith(stub, promptBlocks)) != 0 {
		t.Errorf("the form should be embedded with no design call:\n%s", a.HTML)
	}
	if forms.copied != 0 || len(forms.updated) != 0 {
		t.Error("the website's own form is never changed")
	}

	forms = (&fakeForms{}).form("tpl-1", map[string]any{"title": "Readiness quiz", "status": "draft", "kind": "quiz",
		"template": true})
	a, _, _ = blockRun(t, forms, model.BlogBrief{FormUUID: "tpl-1"}, ws, `{}`)
	b = blockOf(a.Blocks, "quiz")
	if b == nil || b.Status != model.BlockBuilt || b.FormUUID == "tpl-1" || b.Title != "Readiness quiz" {
		t.Fatalf("Blocks = %+v", a.Blocks)
	}
	if forms.copied != 1 || len(forms.updated) != 1 || forms.forms[b.FormUUID]["template"] != false {
		t.Errorf("copied %d, updated %v: the copy is the post's own, named as the template", forms.copied, forms.updated)
	}
}

// A brief naming a form the website no longer has lists it as not built.
func TestBlocks_MissingExistingForm(t *testing.T) {
	ws := siteSettings
	ws.Mode = model.BlocksOff
	a, _, _ := blockRun(t, &fakeForms{}, model.BlogBrief{FormUUID: "gone"}, ws, `{}`)
	if len(a.Blocks) != 1 || a.Blocks[0].Status != model.BlockNotBuilt || !strings.Contains(a.Blocks[0].Reason, "deleted") {
		t.Errorf("Blocks = %+v", a.Blocks)
	}
}

// "At least one per post": when the writer adds none, the run says so.
func TestBlocks_AtLeastOneFlagsAnArticleWithout(t *testing.T) {
	ws := siteSettings
	ws.Mode = model.BlocksAlways
	a, stub, _ := blockRun(t, &fakeForms{}, model.BlogBrief{}, ws, `{"blocks": []}`)
	if len(a.Blocks) != 1 || a.Blocks[0].Status != model.BlockNotBuilt {
		t.Errorf("Blocks = %+v", a.Blocks)
	}
	if !strings.Contains(promptsWith(stub, promptBlocks)[0], "add at least one of your own") {
		t.Error("the prompt should ask for at least one")
	}
}

// An article that is not written takes the forms made for it with it.
func TestBlocks_FailedArticleDeletesItsForms(t *testing.T) {
	forms := &fakeForms{}
	stub := &stubLLM{failOn: promptDraft, responses: append(writeScript("Rent", "# Rent"),
		scriptedResponse{trigger: promptBlocks, content: blocksReply(calcBlock)})}
	arts, err := newRunnerWithStub(stub).Generate(context.Background(), GenerateRequest{
		Briefs: briefsFor("Rent"), Forms: forms.client(t), Blocks: siteSettings,
	}, nil)
	if err == nil || len(arts) != 0 {
		t.Fatalf("the article should fail: %v, %d", err, len(arts))
	}
	if strings.Join(forms.deleted, ",") != "form-1" {
		t.Errorf("deleted %v, want the calculator", forms.deleted)
	}
}

// The writer's disclaimer ends every article, and its trusted sources are
// read first for every article.
func TestGenerate_DisclaimerAndTrustedSources(t *testing.T) {
	researcher := &fakeResearcher{}
	stub := &stubLLM{responses: writeScript("Rent", rentBody)}
	r := NewRunner(Config{ContentDir: "content/blogs"}, stub, nil, researcher, zap.NewNop())
	brief := model.BlogBrief{Topic: "Rent", Seeds: []string{"https://trending.test/a"}}
	arts, err := r.Generate(context.Background(), GenerateRequest{
		Briefs: []model.BlogBrief{brief}, Blocks: model.BlockSettings{Disclaimer: "Guidance, not advice."},
		TrustedSources: []string{"https://www.gov.uk/stamp-duty"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if seeds := researcher.requests[0].Seeds; strings.Join(seeds, " ") != "https://www.gov.uk/stamp-duty https://trending.test/a" {
		t.Errorf("seeds = %v, want the trusted source first", seeds)
	}
	md := arts[0].Markdown
	if d, refs := strings.Index(md, "Guidance, not advice."), strings.Index(md, "## References"); d < 0 || (refs >= 0 && d > refs) {
		t.Errorf("the disclaimer should end the text, before the references:\n%s", md)
	}
}

func TestToolValueMatches(t *testing.T) {
	cases := []struct {
		got, want any
		tol       float64
		ok        bool
	}{
		{100.0, 100.0, 1e-9, true},
		{100.000001, 100.0, 1e-9, false},
		{174545.4545, 174545.45, 1e-4, true},
		{nil, nil, 1e-9, true},
		{0.0, nil, 1e-9, false},
		{"2", 2.0, 1e-9, false},
		{"yes", "yes", 0, true},
		{true, true, 0, true},
		{[]any{1.0}, []any{1.0}, 0, false}, // a list is never a match, and never a panic
	}
	for _, c := range cases {
		if got := toolValueMatches(c.got, c.want, c.tol); got != c.ok {
			t.Errorf("toolValueMatches(%v, %v, %g) = %v, want %v", c.got, c.want, c.tol, got, c.ok)
		}
	}
}

// render turns each block line into its embed, as goldmark renders it, and
// an article written before blocks keeps its calculator.
func TestRender_SwapsTheLinesForTheEmbeds(t *testing.T) {
	a := GeneratedArticle{Topic: "t", Markdown: "# T\n\nIntro.\n\n" + legacyToolMarker + "\n\nMore.",
		Blocks: []model.ArticleBlock{{Key: model.LegacyToolKey, Kind: "calculator", Status: model.BlockBuilt, EmbedHTML: toolEmbed}}}
	if err := a.render(); err != nil {
		t.Fatal(err)
	}
	if want := "<p>Intro.</p>\n" + toolEmbed + "\n<p>More.</p>"; a.HTML != want {
		t.Errorf("HTML = %q, want %q", a.HTML, want)
	}
	if a.Excerpt != "Intro. More." {
		t.Errorf("Excerpt = %q", a.Excerpt)
	}
}

// jobshout.com has no blocks: their lines go from what Insights gets.
func TestInsights_DropsTheBlocks(t *testing.T) {
	a := GeneratedArticle{Topic: "t", Title: "T",
		Markdown: "# T\n\n" + legacyToolMarker + "\n\nThe real opening.\n\n[[opsapi-block:poll]]\n\n## A\n\nText.",
		Blocks:   []model.ArticleBlock{{Key: "poll", Kind: "poll", Status: model.BlockBuilt, EmbedHTML: toolEmbed}}}
	req := insightFromArticle(a, "https://int.jobshout.co.uk")
	if strings.Contains(req.BodyMarkdown, "[[opsapi-") || strings.Contains(req.Summary, "[[opsapi-") {
		t.Fatalf("a block line reached Insights: %q / %q", req.Summary, req.BodyMarkdown)
	}
	if req.Summary != "The real opening." {
		t.Errorf("Summary = %q", req.Summary)
	}
}

// A post with blocks is filed as a draft like any other: it and its blocks go
// live together, when a person says so.
func TestPublish_PostWithBlocksIsADraft(t *testing.T) {
	cms := &fakeCMS{}
	r := newTestRunner(cms)
	a := GeneratedArticle{Topic: "t", Title: "T", Slug: "t", Markdown: "# T\n\nA.\n\n[[opsapi-block:calculator]]",
		Blocks: []model.ArticleBlock{{Key: "calculator", Kind: "calculator", Status: model.BlockBuilt, FormUUID: "form-1",
			EmbedHTML: toolEmbed}}}
	if _, err := r.Publish(context.Background(), uuid.Nil, []GeneratedArticle{a}, model.PostSettings{}, nil); err != nil {
		t.Fatal(err)
	}
	got := cms.posts[0]
	if got.Status != opsapi.StatusDraft || got.PublishEmbeds || !strings.Contains(got.ContentHTML, toolEmbed) {
		t.Fatalf("filed %q (publish_embeds %v): %s", got.Status, got.PublishEmbeds, got.ContentHTML)
	}
}

// liveFallbackCMS can create posts but not update them, like a create-only key.
type liveFallbackCMS struct{ fakeCMS }

func (c *liveFallbackCMS) PublishPost(context.Context, string, string) (*opsapi.Post, error) {
	return nil, fmt.Errorf("%w: no cms:update", opsapi.ErrUpdateForbidden)
}

// Publishing live with a create-only key files a published copy, and its
// blocks go live with it.
func TestSetPostsLive_FallbackPublishesTheBlocks(t *testing.T) {
	cms := &liveFallbackCMS{}
	r := newTestRunner(cms)
	_, err := r.SetPostsLive(context.Background(), []LiveCMSPost{{UUID: "p-1", Article: GeneratedArticle{
		Topic: "t", Title: "T", Slug: "t", Markdown: "# T\n\nA.", HTML: "<p>A.</p>\n" + toolEmbed,
		Blocks: []model.ArticleBlock{{Key: "calculator", Kind: "calculator", Status: model.BlockBuilt, FormUUID: "form-1",
			EmbedHTML: toolEmbed}},
	}}}, "writer", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := cms.posts[0]; got.Status != opsapi.StatusPublished || !got.PublishEmbeds {
		t.Fatalf("filed %q with publish_embeds %v", got.Status, got.PublishEmbeds)
	}
}
