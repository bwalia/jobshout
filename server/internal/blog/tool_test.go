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

	"github.com/jobshout/server/internal/integration/adapters/opsapi"
	"github.com/jobshout/server/internal/model"
)

// Prompt fragments that identify the calculator calls.
const (
	promptTool       = "You decide whether an article gets an interactive calculator"
	promptToolRepair = "checking it on the server found problems"
)

const toolEmbed = `<div data-opsapi-form="https://forms.example.test/f/Ab12Cd34" data-title="Rent calculator"></div>`

// toolDesignJSON is a calculator as a model designs it, with everything a
// calculator in a post may not set: a submission, a closing date, a response
// cap, emails, targets and a published status.
const toolDesignJSON = `{"form": {"title": "Rent calculator", "description": "What your rent lets you borrow.",
  "fields": [
    {"type": "number", "key": "rent", "label": "Monthly rent", "default": 950, "display": "slider",
     "validation": {"min": 300, "max": 5000}},
    {"type": "calculation", "key": "stress_rate", "label": "Stress rate (PRA, 9 Dec 2026)", "display": "hidden",
     "formula": "5.5"},
    {"type": "calculation", "key": "max_loan", "label": "Most you can borrow",
     "formula": "rent * 12 / 1.25 / (stress_rate / 100)"}],
  "settings": {"submit": true, "language": "en", "close_at": "2027-01-01T00:00:00Z", "max_submissions": 5,
   "notify_emails": ["someone@example.test"]},
  "status": "published", "targets": [{"type": "crm_lead"}]},
 "tests": [
  {"name": "basic", "answers": {"rent": 1000}, "expect": {"max_loan": 174545.45}, "tolerance": 0.0001},
  {"name": "floor", "answers": {"rent": 300}, "expect": {"max_loan": 52363.64}, "tolerance": 0.0001},
  {"name": "default", "answers": {}, "expect": {"max_loan": 165818.18}, "tolerance": 0.0001}],
 "placement": "One", "intro": "Try it with your own rent."}`

// fakeForms is the forms part of an OpsAPI, enough for the calculator step:
// one form, whose values for some answers come from values(answers, version),
// version counting its updates.
type fakeForms struct {
	mu           sync.Mutex
	created      []map[string]any
	updated      []map[string]any
	listed       int
	evaluated    int
	deleted      int
	values       func(answers map[string]any, version int) map[string]any
	listStatus   int // non-zero: reading the forms list is refused with it
	createStatus int // non-zero: creates are refused with it
	deleteStatus int // non-zero: deletes are refused with it
}

// rentValues is the right sum for toolDesignJSON.
func rentValues(answers map[string]any, _ int) map[string]any {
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

func (f *fakeForms) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	embed, _ := json.Marshal(toolEmbed)
	form := `{"success":true,"data":{"uuid":"form-1","public_id":"Ab12Cd34","title":"Rent calculator",` +
		`"status":"draft","embed_html":` + string(embed) + `}}`
	refuse := func(status int) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"success":false,"error":"Permission denied"}`))
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /api/v2/forms":
		f.listed++
		if f.listStatus != 0 {
			refuse(f.listStatus)
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"data":[],"meta":{}}`))
	case "POST /api/v2/forms":
		if f.createStatus != 0 {
			refuse(f.createStatus)
			return
		}
		f.created = append(f.created, body)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(form))
	case "PUT /api/v2/forms/form-1":
		f.updated = append(f.updated, body)
		_, _ = w.Write([]byte(form))
	case "GET /api/v2/forms/form-1":
		_, _ = w.Write([]byte(form))
	case "POST /api/v2/forms/form-1/evaluate":
		f.evaluated++
		answers, _ := body["answers"].(map[string]any)
		values, _ := json.Marshal(f.values(answers, len(f.updated)))
		_, _ = w.Write([]byte(`{"success":true,"data":{"values":` + string(values) + `,"texts":{},"errors":{}}}`))
	case "DELETE /api/v2/forms/form-1":
		f.deleted++
		if f.deleteStatus != 0 {
			refuse(f.deleteStatus)
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"data":{"deleted":true}}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// toolRun writes one article with calculators on, against forms, and returns
// it with the model's calls and the run notes.
func toolRun(t *testing.T, forms *fakeForms, extra ...scriptedResponse) (*GeneratedArticle, *stubLLM, []string) {
	t.Helper()
	arts, stub, notes := toolRunTopics(t, forms, []string{"Rent"}, extra...)
	return &arts[0], stub, notes
}

// toolRunTopics is toolRun for one run of several articles.
func toolRunTopics(t *testing.T, forms *fakeForms, topics []string, extra ...scriptedResponse) (
	[]GeneratedArticle, *stubLLM, []string,
) {
	t.Helper()
	body := "# Rent\n\n## One\n\nBody one [1].\n\n## Two\n\nBody two [2]."
	stub := &stubLLM{responses: append(append([]scriptedResponse{}, extra...),
		append(writeScript("Rent", body), scriptedResponse{trigger: promptTool, content: toolDesignJSON})...)}
	r := newRunnerWithStub(stub)
	var notes []string
	arts, err := r.Generate(context.Background(), GenerateRequest{
		Briefs: briefsFor(topics...),
		Forms:  forms.client(t),
	}, func(_, label, _ string) { notes = append(notes, label) })
	if err != nil || len(arts) != len(topics) {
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

// The model's calculator is created on the website, proved with its worked
// examples, and embedded once where the article says, though the draft left
// the line out.
func TestTool_CreatedCheckedAndEmbedded(t *testing.T) {
	forms := &fakeForms{values: rentValues}
	a, stub, notes := toolRun(t, forms)

	if a.Tool == nil || a.Tool.FormUUID != "form-1" || a.Tool.PublicID != "Ab12Cd34" || a.Tool.EmbedHTML != toolEmbed {
		t.Fatalf("Tool = %+v", a.Tool)
	}
	if forms.evaluated != 3 || len(forms.updated) != 0 || forms.deleted != 0 {
		t.Errorf("evaluated %d, updated %d, deleted %d: want 3, 0, 0", forms.evaluated, len(forms.updated), forms.deleted)
	}
	if strings.Count(a.Markdown, toolMarker) != 1 {
		t.Errorf("markdown should hold the line once:\n%s", a.Markdown)
	}
	if strings.Count(a.HTML, toolEmbed) != 1 || strings.Contains(a.HTML, toolMarker) {
		t.Errorf("HTML should hold the embed once and no marker:\n%s", a.HTML)
	}
	// At the end of section One, before Two.
	if one, embed, two := strings.Index(a.HTML, "Body one"), strings.Index(a.HTML, toolEmbed), strings.Index(a.HTML, "<h2>Two"); !(one < embed && embed < two) {
		t.Errorf("embed is not at the end of section One:\n%s", a.HTML)
	}
	drafts := promptsWith(stub, promptDraft)
	if len(drafts) != 1 || !strings.Contains(drafts[0], toolMarker) || !strings.Contains(drafts[0], "Try it with your own rent.") {
		t.Error("the draft prompt should say where the calculator goes and what it is")
	}
	if !hasNote(notes, "Built and checked a calculator") {
		t.Errorf("notes = %v", notes)
	}
}

// What the model may not decide never reaches OpsAPI: no submissions, closing
// date, response cap, emails, targets or publishing.
func TestTool_ModelCannotSetForbiddenFields(t *testing.T) {
	forms := &fakeForms{values: rentValues}
	toolRun(t, forms)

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
	for _, k := range []string{"close_at", "max_submissions", "notify_emails"} {
		if _, ok := settings[k]; ok {
			t.Errorf("setting %s was sent: %v", k, settings)
		}
	}
	if fields, _ := body["fields"].([]any); len(fields) != 3 {
		t.Errorf("fields = %v", body["fields"])
	}
}

// A form that fails its examples gets one repair round: the server's words go
// back to the model, the fixed form replaces the draft, and it is checked again.
func TestTool_RepairRound(t *testing.T) {
	forms := &fakeForms{values: func(a map[string]any, version int) map[string]any {
		v := rentValues(a, version)
		if version == 0 {
			v["max_loan"] = v["max_loan"].(float64) * 2 // the first design's sum is wrong
		}
		return v
	}}
	repaired := strings.Replace(toolDesignJSON, `"language": "en"`, `"remember": true`, 1)
	a, stub, _ := toolRun(t, forms, scriptedResponse{trigger: promptToolRepair, content: repaired})

	if a.Tool == nil {
		t.Fatal("the repaired calculator should be kept")
	}
	if len(forms.created) != 1 || len(forms.updated) != 1 || forms.evaluated != 6 {
		t.Fatalf("created %d, updated %d, evaluated %d: want 1, 1, 6", len(forms.created), len(forms.updated), forms.evaluated)
	}
	repairs := promptsWith(stub, promptToolRepair)
	if len(repairs) != 1 || !strings.Contains(repairs[0], "max_loan is") {
		t.Fatal("the repair prompt should carry the failed examples")
	}
	// Settings merge on update: what the repair dropped is cleared.
	settings, _ := forms.updated[0]["settings"].(map[string]any)
	if v, ok := settings["language"]; !ok || v != nil {
		t.Errorf("language should be cleared on update, settings = %v", settings)
	}
	if settings["remember"] != true || settings["submit"] != false {
		t.Errorf("settings = %v", settings)
	}
}

// Still failing after the repair: the form is deleted, the article is written
// without a calculator, and the run says so.
func TestTool_GiveUpDeletesTheForm(t *testing.T) {
	forms := &fakeForms{values: func(a map[string]any, v int) map[string]any {
		out := rentValues(a, v)
		out["max_loan"] = 1.0
		return out
	}}
	a, _, notes := toolRun(t, forms, scriptedResponse{trigger: promptToolRepair, content: toolDesignJSON})

	if a.Tool != nil || strings.Contains(a.Markdown, toolMarker) || strings.Contains(a.HTML, "data-opsapi-form") {
		t.Fatalf("no calculator should be left in the article: %+v\n%s", a.Tool, a.HTML)
	}
	if forms.deleted != 1 {
		t.Errorf("deleted %d forms, want 1", forms.deleted)
	}
	if !hasNote(notes, "failed its checks") {
		t.Errorf("notes = %v", notes)
	}
}

// The "Interactive website content" key may not delete: the failed draft is
// left (it is not on the site), the run names it, and the article is fine.
func TestTool_GiveUpLeavesTheDraftWhenDeleteIsRefused(t *testing.T) {
	forms := &fakeForms{deleteStatus: http.StatusForbidden, values: func(a map[string]any, v int) map[string]any {
		out := rentValues(a, v)
		out["max_loan"] = nil
		return out
	}}
	a, _, notes := toolRun(t, forms, scriptedResponse{trigger: promptToolRepair, content: `{"form": null}`})

	if a.Tool != nil || a.HTML == "" {
		t.Fatalf("article should be written without a calculator: %+v", a.Tool)
	}
	if forms.deleted != 1 {
		t.Errorf("delete tried %d times, want 1", forms.deleted)
	}
	if !hasNote(notes, `failed its checks (basic: max_loan is no value, expected 174545.45). `+
		`Its draft "Rent calculator" is left in the website's Forms`) {
		t.Errorf("one note should say why and name the draft it left: %v", notes)
	}
}

// A key without forms gets no calculators, a note naming the scope in every
// article, and no repair round. The website's forms are read once per run,
// before anything is designed, and a refusal is kept: a cms-only key costs no
// design call, and one that may read forms but not create them costs one.
func TestTool_SkippedWithoutFormsAccess(t *testing.T) {
	for _, tc := range []struct {
		name    string
		forms   *fakeForms
		designs int
	}{
		{"cms only", &fakeForms{listStatus: http.StatusForbidden, values: rentValues}, 0},
		{"read only", &fakeForms{createStatus: http.StatusForbidden, values: rentValues}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			arts, stub, notes := toolRunTopics(t, tc.forms, []string{"Rent", "Rent again"})

			for _, a := range arts {
				if a.Tool != nil || strings.Contains(a.Markdown, toolMarker) {
					t.Fatalf("no calculator expected: %+v", a.Tool)
				}
			}
			if got := len(promptsWith(stub, promptTool)); got != tc.designs {
				t.Errorf("design calls = %d, want %d", got, tc.designs)
			}
			if len(promptsWith(stub, promptToolRepair)) != 0 {
				t.Error("a missing scope is not something the model can repair")
			}
			if tc.forms.listed != 1 {
				t.Errorf("forms read %d times, want once per run", tc.forms.listed)
			}
			n := 0
			for _, note := range notes {
				if strings.Contains(note, "No calculator in Rent: the website's key needs forms read, create and update") {
					n++
				}
			}
			if n != 2 {
				t.Errorf("want the scope note once per article, got %d: %v", n, notes)
			}
		})
	}
}

// Most articles need no calculator, and then nothing is made.
func TestTool_NoneNeeded(t *testing.T) {
	for _, no := range []string{`{"form": null}`, `{"form": false}`, `{}`} {
		forms := &fakeForms{values: rentValues}
		a, _, notes := toolRun(t, forms, scriptedResponse{trigger: promptTool, content: no})
		if a.Tool != nil || len(forms.created) != 0 || !hasNote(notes, "does not need one") {
			t.Fatalf("%s: Tool = %+v, created %d, notes %v", no, a.Tool, len(forms.created), notes)
		}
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

func TestPlaceToolMarker(t *testing.T) {
	cases := []struct {
		name, in, section, want string
	}{
		{"kept where the writer put it, repeats dropped",
			"# T\n\n## One\n\nA.\n\n[[opsapi-tool]]\n\n## Two\n\nB [[opsapi-tool]] here.\n\n[[opsapi-tool]]",
			"Two",
			"# T\n\n## One\n\nA.\n\n[[opsapi-tool]]\n\n## Two\n\nB  here."},
		{"dropped: at the end of the named section",
			"# T\n\n## One\n\nA.\n\n### Detail\n\nD.\n\n## Two\n\nB.", "one",
			"# T\n\n## One\n\nA.\n\n### Detail\n\nD.\n\n[[opsapi-tool]]\n\n## Two\n\nB."},
		{"glued to a paragraph: given lines of its own",
			"# T\n\n## One\n\nUse it:\n[[opsapi-tool]]\nThen this.", "One",
			"# T\n\n## One\n\nUse it:\n\n[[opsapi-tool]]\n\nThen this."},
		{"unknown section: before the last one",
			"# T\n\n## One\n\nA.\n\n## Two\n\nB.", "Nowhere",
			"# T\n\n## One\n\nA.\n\n[[opsapi-tool]]\n\n## Two\n\nB."},
		{"a fence is left alone",
			"# T\n\n## One\n\n```text\n[[opsapi-tool]]\n## Not a heading\n```", "Missing",
			"# T\n\n[[opsapi-tool]]\n\n## One\n\n```text\n[[opsapi-tool]]\n## Not a heading\n```"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := placeToolMarker(c.in, c.section); got != c.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, c.want)
			}
		})
	}
}

// Only OpsAPI's own placeholder is ever put into a post; anything else in its
// place is dropped with the marker.
func TestPlaceEmbed(t *testing.T) {
	html := "<p>A.</p>\n" + toolParagraph + "\n<p>B.</p>\n" + toolParagraph
	tool := &model.ArticleTool{EmbedHTML: toolEmbed}
	if got := placeEmbed(html, tool); strings.Count(got, toolEmbed) != 1 || strings.Contains(got, toolMarker) {
		t.Errorf("valid embed: %s", got)
	}
	for _, bad := range []string{
		`<div data-opsapi-form="https://x.test/f/Ab12" data-title="T"></div><script>alert(1)</script>`,
		`<div data-opsapi-form="http://x.test/f/Ab12" data-title="T"></div>`,
		`<div data-opsapi-form="https://x.test/f/Ab12" data-title="T" onclick="x()"></div>`,
		`<div data-opsapi-form="https://x.test/f/Ab-12" data-title="T"></div>`,
		`<iframe src="https://x.test/f/Ab12"></iframe>`,
		"",
	} {
		got := placeEmbed(html, &model.ArticleTool{EmbedHTML: bad})
		if strings.Contains(got, toolMarker) || strings.Contains(got, "data-opsapi-form") || strings.Contains(got, "iframe") {
			t.Errorf("%q was let in: %s", bad, got)
		}
	}
	if got := placeEmbed(html, nil); strings.Contains(got, toolMarker) {
		t.Errorf("no tool: marker left in %s", got)
	}
}

// render turns the marker line into the embed, as goldmark renders it.
func TestRender_SwapsTheMarkerForTheEmbed(t *testing.T) {
	a := GeneratedArticle{Topic: "t", Markdown: "# T\n\nIntro.\n\n" + toolMarker + "\n\nMore.",
		Tool: &model.ArticleTool{EmbedHTML: toolEmbed}}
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

// jobshout.com has no calculators: the line goes from what Insights gets.
func TestInsights_DropsTheCalculator(t *testing.T) {
	a := GeneratedArticle{Topic: "t", Title: "T", Markdown: "# T\n\n" + toolMarker + "\n\nThe real opening.\n\n## A\n\nText.",
		Tool: &model.ArticleTool{EmbedHTML: toolEmbed}}
	req := insightFromArticle(a, "https://int.jobshout.co.uk")
	if strings.Contains(req.BodyMarkdown, toolMarker) || strings.Contains(req.Summary, toolMarker) {
		t.Fatalf("marker reached Insights: %q / %q", req.Summary, req.BodyMarkdown)
	}
	if req.Summary != "The real opening." {
		t.Errorf("Summary = %q", req.Summary)
	}
}

// A post with a calculator is filed as a draft like any other: it and its
// calculator go live together, when a person says so.
func TestPublish_PostWithCalculatorIsADraft(t *testing.T) {
	cms := &fakeCMS{}
	r := newTestRunner(cms)
	a := GeneratedArticle{Topic: "t", Title: "T", Slug: "t", Markdown: "# T\n\nA.\n\n" + toolMarker,
		Tool: &model.ArticleTool{FormUUID: "form-1", EmbedHTML: toolEmbed}}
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
// calculator goes live with it.
func TestSetPostsLive_FallbackPublishesTheCalculator(t *testing.T) {
	cms := &liveFallbackCMS{}
	r := newTestRunner(cms)
	_, err := r.SetPostsLive(context.Background(), []LiveCMSPost{{UUID: "p-1", Article: GeneratedArticle{
		Topic: "t", Title: "T", Slug: "t", Markdown: "# T\n\nA.", HTML: "<p>A.</p>\n" + toolEmbed,
		Tool: &model.ArticleTool{FormUUID: "form-1", EmbedHTML: toolEmbed},
	}}}, "writer", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := cms.posts[0]; got.Status != opsapi.StatusPublished || !got.PublishEmbeds {
		t.Fatalf("filed %q with publish_embeds %v", got.Status, got.PublishEmbeds)
	}
}

// An article that is not written takes its calculator with it.
func TestTool_FailedArticleDeletesItsCalculator(t *testing.T) {
	forms := &fakeForms{values: rentValues}
	stub := &stubLLM{failOn: promptDraft, responses: append(writeScript("Rent", "# Rent"),
		scriptedResponse{trigger: promptTool, content: toolDesignJSON})}
	arts, err := newRunnerWithStub(stub).Generate(context.Background(), GenerateRequest{
		Briefs: briefsFor("Rent"), Forms: forms.client(t),
	}, nil)
	if err == nil || len(arts) != 0 {
		t.Fatalf("want the article to fail, got %d articles, %v", len(arts), err)
	}
	if len(forms.created) != 1 || forms.deleted != 1 {
		t.Fatalf("created %d, deleted %d: want the calculator made and then deleted", len(forms.created), forms.deleted)
	}
}
