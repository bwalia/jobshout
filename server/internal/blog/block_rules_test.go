package blog

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jobshout/server/internal/integration/adapters/opsapi"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/research"
)

func designOf(t *testing.T, raw string) blockDesign {
	t.Helper()
	designs, _ := readBlocks(json.RawMessage(raw))
	if len(designs) != 1 {
		t.Fatalf("design %s: read %d", raw, len(designs))
	}
	return designs[0]
}

// fieldKeys are a body's field keys, in order.
func fieldKeys(body map[string]any) string {
	var keys []string
	fields, _ := body["fields"].([]any)
	for _, raw := range fields {
		f, _ := raw.(map[string]any)
		keys = append(keys, str(f["key"]))
	}
	return strings.Join(keys, " ")
}

func fieldByKey(body map[string]any, key string) map[string]any {
	fields, _ := body["fields"].([]any)
	for _, raw := range fields {
		if f, _ := raw.(map[string]any); str(f["key"]) == key {
			return f
		}
	}
	return nil
}

// The pipeline adds what a block collects, by kind and by the writer's
// settings: only the chosen contact details, one line on what they are for
// with the privacy notice, a separate marketing consent that is never ticked
// in advance, spam protection, retention and a reply email.
func TestBlockBody_ByKind(t *testing.T) {
	ws := model.BlockSettings{
		ConsentText: "Yes, send me Acme's news.", PrivacyURL: "https://acme.test/privacy", RetentionDays: 365,
		Disclaimer: "Guidance, not advice.", LeadFields: []string{"name", "phone", "contact_time"},
	}
	newCaps := &opsapi.FormCapabilities{Features: map[string]bool{"kind": true, "once": true}}
	lead := designOf(t, leadBlock)
	poll := designOf(t, pollBlock)
	calc := designOf(t, calcBlock)
	calc.Collect = true

	t.Run("calculator with email me", func(t *testing.T) {
		body := blockBody(calc, "calculator", ws, nil, false)
		if got, want := fieldKeys(body), "rent stress_rate max_loan disclaimer contact_heading contact_purpose "+
			"your_email marketing_consent"; got != want {
			t.Errorf("fields = %s, want %s", got, want)
		}
		if f := fieldByKey(body, "your_email"); f["required"] != true || f["type"] != "email" {
			t.Errorf("email = %v", f)
		}
		consent := fieldByKey(body, "marketing_consent")
		if _, ticked := consent["default"]; ticked || consent["type"] != "consent" || consent["maps_to"] != "marketing_consent" ||
			!strings.Contains(str(consent["text"]), "Yes, send me Acme's news.") ||
			!strings.Contains(str(consent["text"]), "https://acme.test/privacy") {
			t.Errorf("consent = %v", consent)
		}
		if purpose := str(fieldByKey(body, "contact_purpose")["text"]); !strings.Contains(purpose, "send you your numbers") ||
			!strings.Contains(purpose, "https://acme.test/privacy") {
			t.Errorf("purpose = %q", purpose)
		}
		s := body["settings"].(map[string]any)
		reply, _ := s["auto_reply"].(map[string]any)
		if s["submit"] != true || s["captcha"] != true || s["retention_days"] != 365 || reply["enabled"] != true ||
			!strings.Contains(str(reply["body"]), "Most you can borrow: {{max_loan}}") ||
			!strings.Contains(str(reply["body"]), "Guidance, not advice.") || strings.Contains(str(reply["body"]), "stress_rate") {
			t.Errorf("settings = %v", s)
		}
		if _, ok := s["kind"]; ok {
			t.Error("an older OpsAPI is never sent a kind")
		}
	})

	t.Run("lead with the writer's fields", func(t *testing.T) {
		body := blockBody(lead, "lead", ws, newCaps, false)
		if got, want := fieldKeys(body), "message disclaimer contact_heading contact_purpose your_name your_phone "+
			"contact_time marketing_consent"; got != want {
			t.Errorf("fields = %s, want %s", got, want)
		}
		if f := fieldByKey(body, "your_phone"); f["required"] != true || f["maps_to"] != "phone" {
			t.Errorf("the phone, the only way to reply, must be required: %v", f)
		}
		if s := body["settings"].(map[string]any); s["kind"] != "lead" || s["captcha"] != true || s["once"] != nil {
			t.Errorf("settings = %v", s)
		}
	})

	t.Run("lead with no fields chosen", func(t *testing.T) {
		body := blockBody(lead, "lead", model.BlockSettings{PrivacyURL: "https://acme.test/p"}, nil, false)
		if got := fieldKeys(body); got != "message contact_heading contact_purpose your_name your_email marketing_consent" {
			t.Errorf("fields = %s", got)
		}
		if s := body["settings"].(map[string]any); s["retention_days"] != model.DefaultRetentionDays {
			t.Errorf("retention = %v", s["retention_days"])
		}
		if text := str(fieldByKey(body, "marketing_consent")["text"]); !strings.HasPrefix(text, model.DefaultConsentText) {
			t.Errorf("consent wording = %q", text)
		}
	})

	t.Run("poll", func(t *testing.T) {
		body := blockBody(poll, "poll", model.BlockSettings{}, newCaps, false)
		s := body["settings"].(map[string]any)
		if got := fieldKeys(body); got != "abroad" {
			t.Errorf("fields = %s: a vote needs no contact details", got)
		}
		if s["submit"] != true || s["retention_days"] != model.DefaultRetentionDays || s["captcha"] != true ||
			s["once"] != "device" || s["kind"] != "poll" {
			t.Errorf("settings = %v", s)
		}
		if _, sent := blockBody(poll, "poll", model.BlockSettings{}, nil, false)["settings"].(map[string]any)["once"]; sent {
			t.Error("an older OpsAPI is never sent once")
		}
	})

	t.Run("poll with email me the results", func(t *testing.T) {
		p := poll
		p.Collect = true
		body := blockBody(p, "poll", ws, nil, false)
		if f := fieldByKey(body, "your_email"); f["required"] != false || f["label"] != "Your email (optional)" {
			t.Errorf("a vote counts without an email: %v", f)
		}
		if s := body["settings"].(map[string]any); s["captcha"] != true {
			t.Errorf("collecting contact details needs the spam check: %v", s)
		}
	})

	t.Run("newsletter and chart", func(t *testing.T) {
		news := designOf(t, `{"kind": "newsletter", "form": {"title": "News", "fields": []}}`)
		if got := fieldKeys(blockBody(news, "newsletter", model.BlockSettings{}, nil, false)); got != "contact_heading contact_purpose your_email marketing_consent" {
			t.Errorf("newsletter fields = %s", got)
		}
		chart := designOf(t, `{"kind": "chart", "collect": true, "form": {"title": "Rates", "fields": [
		  {"type": "bars", "key": "rates", "items": [{"key": "a"}, {"key": "b"}]}]}}`)
		body := blockBody(chart, "chart", ws, nil, false)
		s := body["settings"].(map[string]any)
		if fieldByKey(body, "your_email") != nil || s["submit"] != false || s["captcha"] != nil || s["retention_days"] != nil {
			t.Errorf("a chart collects nothing: %v %v", fieldKeys(body), s)
		}
	})

	t.Run("survey", func(t *testing.T) {
		survey := designOf(t, `{"kind": "survey", "form": {"title": "S", "fields": [{"type": "rating", "key": "useful", "label": "Useful?"}]}}`)
		if s := blockBody(survey, "survey", model.BlockSettings{}, newCaps, false)["settings"].(map[string]any); s["once"] != "device" {
			t.Errorf("one answer per device: %v", s)
		}
	})

	t.Run("quiz scored on the server", func(t *testing.T) {
		q := designOf(t, scoredQuiz)
		q.Collect = true
		body := blockBody(q, "quiz", ws, scoring, false)
		s := body["settings"].(map[string]any)
		if f := fieldByKey(body, "your_email"); s["submit"] != true || f["required"] != false {
			t.Errorf("the score shows once it's sent, with or without an email: %v %v", s, f)
		}
		if reply := str(s["auto_reply"].(map[string]any)["body"]); !strings.Contains(reply, "{{quiz_score}} out of {{quiz_max}}") {
			t.Errorf("the reply email has the score: %q", reply)
		}
		q.Collect = false
		if s := blockBody(q, "quiz", ws, scoring, false)["settings"].(map[string]any); s["submit"] != true {
			t.Errorf("a quiz scored on the server is sent to see its score: %v", s)
		}
		if s := blockBody(q, "quiz", ws, nil, false)["settings"].(map[string]any); s["submit"] != false {
			t.Errorf("an older OpsAPI's quiz is scored in the page: %v", s)
		}
	})

	t.Run("the look is the design's, colours are not", func(t *testing.T) {
		d := designOf(t, `{"kind": "calculator", "form": {"title": "C", "fields": [], "settings": {"theme": {
		  "look": "editorial", "eyebrow": "Calculator", "submit_label": "Email me my numbers",
		  "primary_color": "#ff0000", "logo_url": "https://elsewhere.test/logo.png"}}}}`)
		theme, _ := blockBody(d, "calculator", ws, nil, false)["settings"].(map[string]any)["theme"].(map[string]any)
		if len(theme) != 3 || theme["look"] != "editorial" || theme["eyebrow"] != "Calculator" ||
			theme["submit_label"] != "Email me my numbers" {
			t.Errorf("theme = %v", theme)
		}
	})

	t.Run("an update clears what no longer applies", func(t *testing.T) {
		s := blockBody(designOf(t, calcBlock), "calculator", ws, nil, true)["settings"].(map[string]any)
		for _, k := range []string{"captcha", "retention_days", "auto_reply", "remember", "theme"} {
			if v, ok := s[k]; !ok || v != nil {
				t.Errorf("%s should be cleared on update: %v", k, s)
			}
		}
	})
}

// A collecting block needs the privacy page; a download only comes as the
// website's own form.
func TestBlockUnavailable(t *testing.T) {
	if why := blockUnavailable("lead", true, model.BlockSettings{}); !strings.Contains(why, "privacy page") {
		t.Errorf("lead without a privacy page: %q", why)
	}
	if why := blockUnavailable("calculator", false, model.BlockSettings{}); why != "" {
		t.Errorf("a calculator that collects nothing needs no privacy page: %q", why)
	}
	if why := blockUnavailable("download", true, siteSettings); !strings.Contains(why, "Use an existing form") {
		t.Errorf("download: %q", why)
	}
}

// The pre-check lists every problem it can see at once, so one repair round
// can fix them all.
func TestPrecheckBlock_ListsEveryProblem(t *testing.T) {
	d := designOf(t, `{"kind": "calculator", "form": {"title": "Bad", "fields": [
	  {"type": "calculation", "key": "total", "label": "Total", "formula": "rent * 2"},
	  {"type": "number", "key": "rent", "label": "Rent", "display": "slider"},
	  {"type": "short_text", "key": "notes", "label": "Notes"},
	  {"type": "calculation", "key": "twice", "label": "Twice", "formula": "notes * 2"},
	  {"type": "email", "key": "email", "label": "Your email"},
	  {"type": "date", "key": "dob", "label": "Your date of birth"},
	  {"type": "radio", "key": "faith", "label": "Your religion", "options": ["A", "B"]},
	  {"type": "calculation", "key": "rate", "label": "Stress rate", "formula": "5.5"},
	  {"type": "result", "key": "verdict", "text": "You can borrow {{missing}}"},
	  {"type": "nps", "key": "score", "label": "Score"},
	  {"type": "file_upload", "key": "payslip", "label": "Payslip"},
	  {"type": "number", "key": "rent", "label": "Rent again"}]},
	 "tests": [{"name": "one", "answers": {"nope": 1}, "expect": {}}]}`)
	problems := precheckBlock(d, "calculator", nil)
	for _, want := range []string{
		"field 'Total': 'rent' must be the key of a question or calculation above it",
		"field 'Rent': a slider needs validation.min and validation.max",
		"field 'Twice': 'notes' can't be used here",
		"field 'Your email': remove this email question",
		"field 'Your date of birth' asks for a date of birth",
		"field 'Your religion' asks for special-category data",
		"field 'Stress rate': label the constant with its source and the date",
		"'missing' must be the key of a question or calculation above it",
		`field 'Score': this website has no "nps" fields`,
		"field 'Payslip': remove this file_upload question",
		"field 'Rent again': the key 'rent' is used twice",
		"give at least 3 worked examples (there are 1)",
		"one: it expects nothing",
		"one answers 'nope', which is not a question of the form",
	} {
		if !strings.Contains(strings.Join(problems, "\n"), want) {
			t.Errorf("missing problem %q in:\n%s", want, strings.Join(problems, "\n"))
		}
	}
	if got := precheckBlock(designOf(t, calcBlock), "calculator", nil); len(got) != 0 {
		t.Errorf("a good calculator has no problems: %v", got)
	}
	// What the website has decides: nps on a newer OpsAPI.
	caps := &opsapi.FormCapabilities{FieldTypes: append(append([]string{}, fieldTypes561...), "nps")}
	nps := designOf(t, `{"kind": "survey", "form": {"title": "How likely?", "fields": [
	  {"type": "nps", "key": "score", "label": "How likely are you to recommend us?"}]}}`)
	if got := precheckBlock(nps, "survey", caps); len(got) != 0 {
		t.Errorf("nps on a website that has it: %v", got)
	}
}

var (
	// scoring and charts are websites whose OpsAPI (1.0.563) scores quizzes
	// and draws charts.
	scoring = &opsapi.FormCapabilities{Features: map[string]bool{"quiz_scoring": true}}
	charts  = &opsapi.FormCapabilities{
		FieldTypes: append(append([]string{}, fieldTypes561...), "chart", "image"),
		Features:   map[string]bool{"chart": true, "image": true},
	}
)

const (
	twoQuestions = `{"form": {"title": "Q", "fields": [
	  {"type": "radio", "key": "a", "label": "A", "options": ["x", "y"]},
	  {"type": "radio", "key": "b", "label": "B", "options": ["x", "y"]}]}}`
	markedQuestions = `{"form": {"title": "Q", "fields": [
	  {"type": "radio", "key": "cover", "label": "Cover", "options": [{"value": "100", "label": "100%"},
	    {"value": "125", "label": "125%", "correct": true}]},
	  {"type": "multi_select", "key": "changes", "label": "Changes", "options": [
	    {"value": "rent", "label": "The rent", "correct": true}, {"value": "door", "label": "The door"}]}]}}`
	// scoredQuiz is the skill's quiz: right answers marked, the score shown
	// once it's sent, and worked examples on the score.
	scoredQuiz = `{"form": {"title": "Q", "fields": [
	  {"type": "radio", "key": "cover", "label": "Cover", "options": [{"value": "100", "label": "100%"},
	    {"value": "125", "label": "125%", "correct": true}]},
	  {"type": "multi_select", "key": "changes", "label": "Changes", "options": [
	    {"value": "rent", "label": "The rent", "correct": true}, {"value": "door", "label": "The door"}]},
	  {"type": "result", "key": "score", "when": "after_submit", "text": "You scored {{quiz_score}} out of {{quiz_max}}.",
	   "logic": {"rules": [{"field": "quiz_score", "op": "gt", "value": 0}]}}]},
	 "tests": [
	  {"name": "all right", "answers": {"cover": "125", "changes": ["rent"]}, "expect": {"quiz_score": 2, "quiz_max": 2}},
	  {"name": "half right", "answers": {"cover": "100", "changes": ["rent"]}, "expect": {"quiz_score": 1}},
	  {"name": "all wrong", "answers": {"cover": "100", "changes": ["door"]}, "expect": {"quiz_score": 0}}]}`
)

// Each kind's own rules.
func TestPrecheckBlock_KindRules(t *testing.T) {
	publicResults := &opsapi.FormCapabilities{
		FieldTypes: append(append([]string{}, fieldTypes561...), "poll_results"),
		Features:   map[string]bool{"public_results": true},
	}
	cases := []struct {
		kind, design, want string
		caps               *opsapi.FormCapabilities
	}{
		{"quiz", `{"form": {"title": "Q", "fields": [{"type": "radio", "key": "a", "label": "A", "options": ["x", "y"]}]}}`,
			"a quiz needs at least 2 questions with choices", nil},
		{"quiz", `{"form": {"title": "Q", "fields": [{"type": "radio", "key": "a", "label": "A", "options": ["x", "y"]}]}}`,
			"score the answers with a calculation", nil},
		{"poll", `{"form": {"title": "P", "fields": [{"type": "rating", "key": "a", "label": "A"}]}}`,
			"a poll needs one question with 2 to 10 options", nil},
		{"poll", pollBlock, `give the poll's question "public_results": true`, publicResults},
		{"poll", `{"form": {"title": "P", "fields": [{"type": "radio", "key": "a", "label": "A", "options": ["x", "y"]},
		  {"type": "poll_results", "key": "r", "field": "a"}]}}`, "'a' must be a poll question (public_results)", publicResults},
		{"chart", `{"form": {"title": "C", "fields": [{"type": "calculation", "key": "a", "label": "A (ONS, 2026)", "formula": "3"}]}}`,
			"a chart needs a bars field", nil},
		{"recommendation", `{"form": {"title": "R", "fields": [{"type": "radio", "key": "a", "label": "A", "options": ["x", "y"]},
		  {"type": "result", "key": "r", "text": "Go for it"}]}}`, "result sentences shown by logic", nil},
		{"calculator", `{"form": {"title": "C", "fields": [{"type": "number", "key": "a", "label": "A"},
		  {"type": "calculation", "key": "b", "label": "B", "display": "hidden", "formula": "a * 2"}]}}`,
			"show the reader a result", nil},
		{"survey", `{"form": {"title": "S", "fields": [{"type": "paragraph", "text": "Hi"}]}}`,
			"a survey needs at least one question", nil},
		{"quiz", twoQuestions, "mark each right answer", scoring},
		{"quiz", markedQuestions, `show the score with a result whose "when" is "after_submit"`, scoring},
		{"chart", `{"form": {"title": "C", "fields": [{"type": "calculation", "key": "a", "label": "A (ONS, 2026)", "formula": "3"}]}}`,
			"a chart needs a chart field", charts},
		{"chart", `{"form": {"title": "C", "fields": [{"type": "chart", "key": "c", "chart": "line",
		  "series": [{"label": "S", "key": "later"}]}]}}`, "'later' must be the key of a question or calculation above it", charts},
		{"other", `{"form": {"title": "O", "fields": [{"type": "image", "key": "pic", "alt": "A house"}]}}`,
			"remove this image question", charts},
	}
	for _, c := range cases {
		problems := precheckBlock(designOf(t, c.design), c.kind, c.caps)
		if !strings.Contains(strings.Join(problems, "\n"), c.want) {
			t.Errorf("%s: want %q in %v", c.kind, c.want, problems)
		}
	}
	withResults := `{"form": {"title": "P", "fields": [{"type": "radio", "key": "a", "label": "A", "options": ["x", "y"],
	  "public_results": true}, {"type": "poll_results", "key": "results", "field": "a"}]}}`
	if got := precheckBlock(designOf(t, withResults), "poll", publicResults); len(got) != 0 {
		t.Errorf("a poll with its totals: %v", got)
	}
	// What a lead or newsletter collects is the pipeline's: no fields is fine.
	if got := precheckBlock(designOf(t, `{"form": {"title": "News"}}`), "newsletter", nil); len(got) != 0 {
		t.Errorf("newsletter: %v", got)
	}
	// A quiz scored on the server: its after-submit result and its examples
	// read the score. An older OpsAPI can't score it, so there it needs its
	// own calculation.
	if got := precheckBlock(designOf(t, scoredQuiz), "quiz", scoring); len(got) != 0 {
		t.Errorf("a quiz scored on the server: %v", got)
	}
	if got := strings.Join(precheckBlock(designOf(t, scoredQuiz), "quiz", nil), "\n"); !strings.Contains(got,
		"score the answers with a calculation") || !strings.Contains(got, "'quiz_score' must be the key") {
		t.Errorf("a server-scored quiz on an older OpsAPI: %v", got)
	}
	// A chart of sourced figures, and a sweep of a calculation as the rent
	// changes.
	chart := `{"form": {"title": "Rates", "fields": [
	  {"type": "number", "key": "rent", "label": "Rent", "default": 950},
	  {"type": "calculation", "key": "max_loan", "label": "Most you can borrow", "formula": "rent * 12 / 1.25 / 0.055"},
	  {"type": "chart", "key": "sweep", "chart": "line", "sweep": {"input": "rent", "from": 500, "to": 2000, "step": 100},
	   "series": [{"label": "Most you can borrow", "key": "max_loan"}]},
	  {"type": "chart", "key": "history", "chart": "line", "series": [{"label": "Bank Rate",
	   "points": [{"x": "Aug 2024", "y": 5}, {"x": "Dec 2026", "y": 4}]}],
	   "source": {"title": "Bank Rate history", "url": "https://www.bankofengland.co.uk/", "checked_on": "2026-12-09"}}]}}`
	if got := precheckBlock(designOf(t, chart), "chart", charts); len(got) != 0 {
		t.Errorf("a chart: %v", got)
	}
}

func TestFormulaRefs(t *testing.T) {
	got := formulaRefs(`if(rent > 0 and not is_ltd, round(rent * 12 / (rate / 100), 0), "none") + 1.5e3 + pmt(r, n, -loan)`)
	if strings.Join(got, " ") != "rent is_ltd rent rate r n loan" {
		t.Errorf("refs = %v", got)
	}
}

// The model's reply is read tolerantly: a number or a yes given as text, one
// block on its own or in the first version's shape.
func TestReadBlocks(t *testing.T) {
	designs, declined := readBlocks(json.RawMessage(`{"blocks": {"kind": "poll", "request": "2", "collect": "yes",
	  "form": {"title": "P"}}, "declined": [{"request": 1, "reason": ["no", "figures"]}]}`))
	if len(designs) != 1 || designs[0].Request != 2 || !bool(designs[0].Collect) || designs[0].Kind != "poll" {
		t.Errorf("designs = %+v", designs)
	}
	if len(declined) != 1 || declined[0].Request != 1 || declined[0].Reason != "no, figures" {
		t.Errorf("declined = %+v", declined)
	}
	if designs, _ := readBlocks(json.RawMessage(`{"form": {"title": "Old shape"}, "placement": "One"}`)); len(designs) != 1 ||
		designs[0].Placement != "One" {
		t.Errorf("first version's shape: %+v", designs)
	}
	if designs, _ := readBlocks(json.RawMessage(`{"blocks": [{"kind": "poll", "form": null}, "junk"]}`)); len(designs) != 0 {
		t.Errorf("no form is no block: %+v", designs)
	}
}

func TestRequestKind(t *testing.T) {
	for in, want := range map[string]string{
		"Poll: would you buy abroad?":              "poll",
		"Callback form with name, email and phone": "lead",
		"A stamp duty calculator":                  "calculator",
		"Download: our buyer's checklist":          "download",
		"Newsletter sign-up":                       "newsletter",
		"Are you ready to buy? quiz":               "quiz",
		"Something else entirely":                  "other",
	} {
		if got := requestKind(in); got != want {
			t.Errorf("requestKind(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPlaceMarker(t *testing.T) {
	const m = "[[opsapi-block:calculator]]"
	cases := []struct {
		name, in, section, want string
	}{
		{"kept where the writer put it, repeats dropped",
			"# T\n\n## One\n\nA.\n\n" + m + "\n\n## Two\n\nB " + m + " here.\n\n" + m,
			"Two",
			"# T\n\n## One\n\nA.\n\n" + m + "\n\n## Two\n\nB  here."},
		{"dropped: at the end of the named section",
			"# T\n\n## One\n\nA.\n\n### Detail\n\nD.\n\n## Two\n\nB.", "one",
			"# T\n\n## One\n\nA.\n\n### Detail\n\nD.\n\n" + m + "\n\n## Two\n\nB."},
		{"glued to a paragraph: given lines of its own",
			"# T\n\n## One\n\nUse it:\n" + m + "\nThen this.", "One",
			"# T\n\n## One\n\nUse it:\n\n" + m + "\n\nThen this."},
		{"unknown section: before the last one",
			"# T\n\n## One\n\nA.\n\n## Two\n\nB.", "Nowhere",
			"# T\n\n## One\n\nA.\n\n" + m + "\n\n## Two\n\nB."},
		{"a fence is left alone",
			"# T\n\n## One\n\n```text\n" + m + "\n## Not a heading\n```", "Missing",
			"# T\n\n" + m + "\n\n## One\n\n```text\n" + m + "\n## Not a heading\n```"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := placeMarker(c.in, m, c.section); got != c.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, c.want)
			}
		})
	}
}

// Each placed block keeps exactly one line; a block that was not built, a
// key the writer made up and the legacy line leave none.
func TestPlaceBlockMarkers(t *testing.T) {
	blocks := []articleBlock{
		{ArticleBlock: model.ArticleBlock{Key: "calculator", Status: model.BlockBuilt, EmbedHTML: toolEmbed}, Placement: "One"},
		{ArticleBlock: model.ArticleBlock{Key: "poll", Status: model.BlockBuilt, EmbedHTML: toolEmbed}, Placement: "Two"},
		{ArticleBlock: model.ArticleBlock{Key: "lead", Status: model.BlockNotBuilt}},
	}
	in := "# T\n\n## One\n\nA.\n\n[[opsapi-block:lead]]\n\n[[opsapi-block:made-up]]\n\n## Two\n\nB.\n\n" +
		legacyToolMarker + "\n\n[[opsapi-block:calculator]]\n\n[[opsapi-block:calculator]]"
	want := "# T\n\n## One\n\nA.\n\n## Two\n\nB.\n\n[[opsapi-block:calculator]]\n\n[[opsapi-block:poll]]"
	if got := placeBlockMarkers(in, blocks); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// Only OpsAPI's own placeholder is ever put into a post, once per block;
// anything else in its place is dropped with the line.
func TestPlaceEmbed(t *testing.T) {
	poll := embedFor("form-2", "Poll")
	html := "<p>A.</p>\n<p>[[opsapi-block:calculator]]</p>\n<p>B [[opsapi-block:poll]] inline.</p>\n" +
		"<p>[[opsapi-block:poll]]</p>\n<p>[[opsapi-block:calculator]]</p>\n<p>[[opsapi-block:lead]]</p>\n<p>" +
		legacyToolMarker + "</p>"
	blocks := []model.ArticleBlock{
		{Key: "calculator", Status: model.BlockBuilt, EmbedHTML: toolEmbed},
		{Key: "poll", Status: model.BlockExisting, EmbedHTML: poll},
		{Key: "lead", Status: model.BlockNotBuilt},
	}
	got := placeEmbed(html, blocks)
	if strings.Count(got, toolEmbed) != 1 || strings.Count(got, poll) != 1 || strings.Contains(got, "[[opsapi-") {
		t.Errorf("each embed once, no line left: %s", got)
	}
	for _, bad := range []string{
		`<div data-opsapi-form="https://x.test/f/Ab12" data-title="T"></div><script>alert(1)</script>`,
		`<div data-opsapi-form="http://x.test/f/Ab12" data-title="T"></div>`,
		`<div data-opsapi-form="https://x.test/f/Ab12" data-title="T" onclick="x()"></div>`,
		`<div data-opsapi-form="https://x.test/f/Ab-12" data-title="T"></div>`,
		`<iframe src="https://x.test/f/Ab12"></iframe>`,
		"",
	} {
		got := placeEmbed(html, []model.ArticleBlock{{Key: "calculator", Status: model.BlockBuilt, EmbedHTML: bad}})
		if strings.Contains(got, "[[opsapi-") || strings.Contains(got, "data-opsapi-form") || strings.Contains(got, "iframe") {
			t.Errorf("%q was let in: %s", bad, got)
		}
	}
	if got := placeEmbed(html, nil); strings.Contains(got, "[[opsapi-") {
		t.Errorf("no blocks: line left in %s", got)
	}
}

// Checks are spread under OpsAPI's limit: the run never sends more than
// evaluateBudget in a minute, waiting for the oldest to age out.
func TestCheckedForms_SpreadsChecks(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	var slept []time.Duration
	f := newCheckedForms(&evaluateOnly{})
	f.now = func() time.Time { return now }
	f.sleep = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		now = now.Add(d)
		return nil
	}
	for i := 0; i < evaluateBudget; i++ {
		if _, err := f.EvaluateForm(context.Background(), "form-1", nil); err != nil {
			t.Fatal(err)
		}
		now = now.Add(100 * time.Millisecond)
	}
	if len(slept) != 0 {
		t.Fatalf("slept %v within the budget", slept)
	}
	if _, err := f.EvaluateForm(context.Background(), "form-1", nil); err != nil {
		t.Fatal(err)
	}
	if len(slept) != 1 || slept[0] != evaluateWindow-time.Duration(evaluateBudget)*100*time.Millisecond {
		t.Errorf("slept %v, want until the first check is a minute old", slept)
	}
	// Cancelled while waiting: the check is not sent.
	f.sleep = func(ctx context.Context, _ time.Duration) error { return context.Canceled }
	f.recent = append(f.recent[:0], make([]time.Time, evaluateBudget)...)
	for i := range f.recent {
		f.recent[i] = now
	}
	if _, err := f.EvaluateForm(context.Background(), "form-1", nil); err == nil {
		t.Error("a cancelled wait should not send the check")
	}
}

// A worked example's words match the server's text whether or not the model
// wrote them with **bold** (10 Dec: a quiz failed "You scored 5 out of 5."
// against "You scored **5 out of 5**."); other words still fail.
func TestCheckTool_ExpectTextIgnoresBold(t *testing.T) {
	forms := scoredText{text: "You scored 5 out of 5."}
	ok := []toolTest{{Name: "All correct", ExpectText: map[string]string{"score": "You scored **5 out of 5**."}}}
	if problems, _ := checkTool(context.Background(), forms, "form-1", ok); len(problems) != 0 {
		t.Errorf("bold markers failed the check: %v", problems)
	}
	bad := []toolTest{{Name: "All wrong", ExpectText: map[string]string{"score": "You scored **0 out of 5**."}}}
	if problems, _ := checkTool(context.Background(), forms, "form-1", bad); len(problems) != 1 {
		t.Errorf("different words passed the check: %v", problems)
	}
}

// scoredText answers every check with one result text.
type scoredText struct {
	FormsAuthor
	text string
}

func (s scoredText) EvaluateForm(context.Context, string, map[string]any) (*opsapi.Evaluation, error) {
	return &opsapi.Evaluation{Texts: map[string]string{"score": s.text}}, nil
}

// evaluateOnly answers checks; the blocks step's other calls are not used.
type evaluateOnly struct{ FormsAuthor }

func (evaluateOnly) EvaluateForm(context.Context, string, map[string]any) (*opsapi.Evaluation, error) {
	return &opsapi.Evaluation{}, nil
}

// The figures checklist lists every figure no finding and no block's checked
// value supports, with the words around it; figures from the findings
// (rounded as written), the block's numbers, years, small counts, citations,
// links, code and block lines are not listed.
func TestUncheckedFigures(t *testing.T) {
	rb := &research.Brief{Findings: []research.Finding{
		{Claim: "The average two-year fix was 4.97% in November 2026.", Quote: "average rate of 4.97%"},
		{Claim: "Prices rose to £1,362,000 on average in Kensington.", Quote: "an average of £1.362m"},
	}}
	md := "# Rates in 2026\n\nThe average fix is about 5% [1], and a home in Kensington costs £1.4m [2].\n\n" +
		"## Three tips\n\nA rent of £1,000 lets you borrow £174,545 (see below).\n\n[[opsapi-block:calculator]]\n\n" +
		"Lenders cut 300 products and the base rate fell to 3.75% on 6 November.\n\n" +
		"```text\n£999 in code\n```\n\nSee [the 2025 guide](https://example.test/guide-123456) and `v1.2.3`. " +
		"Fees rose 42% and 42% again."
	got := uncheckedFigures(md, rb, []articleBlock{{values: []float64{1000, 174545.45}}})
	want := []string{"300", "3.75%", "42%"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i, w := range want {
		if !strings.HasPrefix(got[i], w+": ") {
			t.Errorf("entry %d = %q, want %s first", i, got[i], w)
		}
	}
	if !strings.Contains(got[1], "the base rate fell to 3.75% on 6 November") {
		t.Errorf("an entry should carry the words around it: %q", got[1])
	}
	if got := uncheckedFigures("Nothing to see in 2026, only 3 tips.", nil, nil); len(got) != 0 {
		t.Errorf("no figures: %v", got)
	}
}

// A block's own words are checked like the prose: a figure in its title,
// description, labels, help, paragraphs, results or options that nothing
// supports is listed with the block's title, even when the prose has it too.
// The list stops at maxUncheckedFigures.
func TestUncheckedFigures_InBlocks(t *testing.T) {
	rb := &research.Brief{Findings: []research.Finding{{Claim: "The main rate of corporation tax is 25%."}}}
	d := designOf(t, `{"kind": "recommendation", "form": {"title": "Personal name or limited company?",
	  "description": "Two questions.", "fields": [
	  {"type": "radio", "key": "profit", "label": "Your yearly profit", "help": "Above it, the 25% main rate.",
	   "options": [{"value": "low", "label": "Under £50,000"}, "Over £250,000"]},
	  {"type": "result", "key": "ltd", "text": "A company may suit you: corporation tax rates (19% as of 10 December 2026).",
	   "logic": {"rules": [{"field": "profit", "op": "eq", "value": "Over £250,000"}]}}]}}`)
	const title = "Personal name or limited company?"
	blocks := []articleBlock{{ArticleBlock: model.ArticleBlock{Title: title}, text: blockText(d.form()),
		values: []float64{50000}}}

	got := uncheckedFigures("# Tax\n\nSmall profits pay 19%.", rb, blocks)
	want := []string{
		"19%: “Small profits pay 19%.”",
		"£250,000: in the block “" + title + "”: “Over £250,000”",
		"19%: in the block “" + title + "”: “A company may suit you: corporation tax rates (19% as of 10 December 2026).”",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	var many strings.Builder
	for i := 0; i < maxUncheckedFigures; i++ {
		many.WriteString("£" + strconv.Itoa(1000+i) + " ")
	}
	if got := uncheckedFigures(many.String(), rb, blocks); len(got) != maxUncheckedFigures {
		t.Errorf("listed %d, want at most %d", len(got), maxUncheckedFigures)
	}
}

// The client's "No email" is read from their request.
func TestNoEmailPattern(t *testing.T) {
	for in, want := range map[string]bool{
		"Quiz: are you ready to be a landlord? Scored when the reader sends, showing the score. No email.": true,
		"Poll: would you buy abroad? Without an email address":                                             true,
		"A survey; don’t ask for contact details":                                                          true,
		"Calculator (do not collect emails)":                                                               true,
		"Calculator: email me my numbers":                                                                  false,
		"Quiz: do you know your email rights?":                                                             false,
		"Callback form, no phone":                                                                          false,
	} {
		if got := noEmailPattern.MatchString(in); got != want {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}
