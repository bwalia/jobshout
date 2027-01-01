package blog

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/audience"
	"github.com/jobshout/server/internal/model"
)

func TestPlanSEO(t *testing.T) {
	desc := "Find out whether etcd or the API server limits your writes, with the four metrics to check and the fix for each."
	for _, c := range []struct {
		name, in string
		want     model.ArticleSEO
	}{
		{"kept", `{"phrase":"kubernetes write throughput","title":"Kubernetes Write Throughput: What Limits It","description":"` + desc + ` [2]"}`,
			model.ArticleSEO{Phrase: "kubernetes write throughput", Title: "Kubernetes Write Throughput: What Limits It", Description: desc}},
		{"title too long to show", `{"title":"` + strings.Repeat("Kubernetes ", 8) + `","description":"` + desc + `"}`, model.ArticleSEO{Description: desc}},
		{"description cut at a sentence", `{"description":"` + desc + ` ` + desc + `"}`, model.ArticleSEO{Description: desc}},
		{"description of one endless sentence", `{"description":"` + strings.Repeat("word ", 60) + `"}`, model.ArticleSEO{}},
		{"description too thin", `{"description":"All about etcd."}`, model.ArticleSEO{}},
		{"template copied back", `{"phrase":"...","title":"...","description":"..."}`, model.ArticleSEO{}},
		{"odd shape", `"kubernetes"`, model.ArticleSEO{}},
		{"list", `{"phrase":["etcd","writes"]}`, model.ArticleSEO{Phrase: "etcd, writes"}},
	} {
		var p writePlan
		if err := json.Unmarshal([]byte(`{"title":"T","seo":`+c.in+`}`), &p); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := planSEO(&p); got != c.want {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, got, c.want)
		}
	}
}

func TestSentences(t *testing.T) {
	in := "Kubernetes 1.38 is out. It writes faster, e.g. 2.7 times [3]. Run `kubectl get. Pods` first! \"Really?\" Yes.[1] Dr. Smith agrees. 40 nodes."
	want := []string{"Kubernetes 1.38 is out.", "It writes faster, e.g. 2.7 times [3].", "Run `kubectl get. Pods` first!", "\"Really?\"", "Yes.[1]", "Dr. Smith agrees.", "40 nodes."}
	if got := sentences(in); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

const guideDraft = `# T

Answer first.

## In short

- One.

| A | B | C | D |
|---|---|---|---|
| 1 | 2 | 3 | 4 |

` + "```bash\nkubectl get --raw /metrics | grep apiserver_request_duration_seconds_bucket | sort | tail\n```" + `

In today's world this matters. It's not a limit, it's a choice.

Teams in banking, healthcare, education and retail all need it.

## Checklist

- Do it.
`

// Each thing a phone reader stumbles on is named once, and only for a reader
// whose profile asks for it.
func TestReadabilityIssues(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("Seven words make up this short sentence. ", 12))
	draft := guideDraft + "\n" + long + "\n"
	got := strings.Join(readabilityIssues(draft, audience.For(audience.GuideKey)), "\n")
	for _, want := range []string{"has 4 columns", "A code line is", `"In today's"`, "straw man", "lists industries", "is 84 words", "## Common questions"} {
		if !strings.Contains(got, want) {
			t.Errorf("no issue about %q in:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "\n") + 1; n != 7 {
		t.Errorf("%d issues, want 7:\n%s", n, got)
	}
	if other := readabilityIssues(draft, audience.For("")); other != nil {
		t.Errorf("the default reader got %v", other)
	}
}

// A long paragraph is split between sentences and loses nothing; everything
// that is not a paragraph is left alone.
func TestSplitLongParagraphs(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("Seven words make up this short sentence [2]. ", 30))
	code := "```\n" + strings.Repeat("word ", 90) + "\n```"
	list := "- " + strings.TrimSpace(strings.Repeat("An item. ", 50))
	out := splitLongParagraphs("## H\n\n" + long + "\n\n" + code + "\n\n" + list)
	if normalizeBlock(out) != normalizeBlock("## H\n\n"+long+"\n\n"+code+"\n\n"+list) {
		t.Error("splitting changed the words")
	}
	for _, b := range splitBlocks(out) {
		if isProse(b) && wordCount(b) > maxParagraphWords {
			t.Errorf("a paragraph is still %d words", wordCount(b))
		}
	}
	if !strings.Contains(out, code) || !strings.Contains(out, list) {
		t.Error("code or a list was split")
	}
}

// saw reports whether any prompt sent to the model contained text.
func saw(s *stubLLM, text string) bool {
	for _, c := range s.calls {
		if strings.Contains(c.Messages[len(c.Messages)-1].Content, text) {
			return true
		}
	}
	return false
}

// The draft's readability problems reach the revision even when the reviewer
// found nothing, and the planned search fields reach the article.
func TestGenerate_GuideRevisesForReadability(t *testing.T) {
	plan := `{"title":"T","sections":["A"],"seo":{"phrase":"write throughput","title":"Write Throughput","description":"Find out what limits your writes, with the metrics to check and the fix for each one of them."}}`
	stub := &stubLLM{responses: []scriptedResponse{
		{trigger: "planning a complete technical guide", content: plan}, {trigger: "reviewing a draft complete technical guide", content: `{"issues":[]}`},
		{trigger: "revising a complete technical guide", content: guideDraft}, {trigger: promptExpand, content: guideDraft}, {trigger: "writing a complete technical guide", content: guideDraft}}}
	r := NewRunner(Config{}, stub, nil, &fakeResearcher{}, zap.NewNop())
	arts, err := r.Generate(context.Background(), GenerateRequest{OrgID: uuid.New(), Briefs: []model.BlogBrief{{Topic: "x", Audience: audience.GuideKey}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if arts[0].SEO.Title != "Write Throughput" || arts[0].SEO.Description == "" {
		t.Errorf("SEO = %+v", arts[0].SEO)
	}
	if !saw(stub, "PROBLEMS TO FIX") || !saw(stub, "has 4 columns") {
		t.Error("the revision was not told about the wide table")
	}
	if !saw(stub, "SEARCH PHRASE: write throughput") {
		t.Error("the draft was not told the search phrase")
	}
}

// What was planned for search is what the CMS gets; without a plan the title
// and opening words are, as before.
func TestBuildPost_SearchFields(t *testing.T) {
	r := newTestRunner(&fakeCMS{})
	r.covers, r.cfg.PublicBaseURL = newMemCovers(), "https://jobshout.example"
	build := func(seo model.ArticleSEO) (title, description, excerpt string) {
		a := GeneratedArticle{Title: "Headline", Slug: "headline", Markdown: "# Headline\n\nOpening words.", SEO: seo}
		req, err := r.buildPost(context.Background(), uuid.New(), &fakeCMS{}, &a, model.PostSettings{}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return req.SEOTitle, req.SEODescription, req.Excerpt
	}
	if a, b, c := build(model.ArticleSEO{Title: "S", Description: "D."}); a != "S" || b != "D." || c != "D." {
		t.Errorf("planned: %q %q %q", a, b, c)
	}
	if a, b, c := build(model.ArticleSEO{}); a != "Headline" || b != "Opening words." || c != b {
		t.Errorf("unplanned: %q %q %q", a, b, c)
	}
}

// A writer's own cover style beats the ring's; an unknown one does not; and a
// scene a poster cannot show becomes the card.
func TestCoverStyle_PerWriter(t *testing.T) {
	scene := coverScene{Layout: layoutVersus, Labels: []string{"Fewer trips", "More risk"}}
	for _, c := range []struct {
		style, ring string
		scene       coverScene
		want        string
	}{
		{"poster", "picture", scene, "poster:signpost"},
		{"", "poster", scene, "poster:signpost"},
		{"", "picture", scene, "card"},
		{"nonsense", "card", scene, "card"},
		{"diagram", "card", scene, "scene:versus"},
	} {
		r := newTestRunner(nil)
		r.cfg.CoverStyle, r.covers = c.ring, newMemCovers()
		a := GeneratedArticle{Title: "T", Slug: "t", CoverStyle: c.style, CoverScene: c.scene}
		if err := r.drawCover(context.Background(), uuid.New(), &a); err != nil {
			t.Fatal(err)
		}
		if a.CoverImageModel != c.want {
			t.Errorf("writer %q on a %q ring drew %q, want %q", c.style, c.ring, a.CoverImageModel, c.want)
		}
	}
}

// Models write lists and code straight against a sentence, without a blank
// line. Each is measured as itself, and none of it is split.
func TestReadability_TextAgainstCodeAndLists(t *testing.T) {
	prose := "If this shows consistently high values, your disk may not be fast enough for the work."
	md := "Run this:\n```bash\ncurl localhost\n```\n" + prose + "\n- one\n- " + strings.TrimSpace(strings.Repeat("word ", 80)) +
		"\n\n## In short\n\n## Checklist\n\n## Common questions\n\n### Why?\n\nBecause.\n\n## References\n"
	if got := readabilityIssues(md, audience.For(audience.GuideKey)); len(got) != 0 {
		t.Errorf("issues in a clean draft: %q", got)
	}
	long := strings.TrimSpace(strings.Repeat("This is a short sentence. ", 30)) + "\n```bash\necho one. Two. Three.\n```"
	if got := splitLongParagraphs(long); got != long {
		t.Errorf("split a block with code in it:\n%s", got)
	}
}

func TestReadability_NothingAfterTheLastSection(t *testing.T) {
	md := "## In short\n\n## Checklist\n\n## Common questions\n\n## Summary\n\nAgain.\n\n## References\n"
	got := readabilityIssues(md, audience.For(audience.GuideKey))
	if len(got) != 1 || !strings.Contains(got[0], `"Summary"`) {
		t.Errorf("issues = %q", got)
	}
}

// A live draft told "Case study: A supermarket chain's Kubernetes cluster",
// which no source had.
func TestReadability_InventedCaseStudy(t *testing.T) {
	md := "## In short\n\n## Case study: A supermarket chain's cluster\n\n## Checklist\n\n## Common questions\n"
	got := readabilityIssues(md, audience.For(audience.GuideKey))
	if len(got) != 1 || !strings.Contains(got[0], "made-up example") {
		t.Errorf("issues = %q", got)
	}
}
