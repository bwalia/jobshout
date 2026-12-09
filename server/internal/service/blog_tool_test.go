package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/blog"
	"github.com/jobshout/server/internal/integration/adapters/opsapi"
	"github.com/jobshout/server/internal/model"
)

const toolEmbedHTML = `<div data-opsapi-form="https://forms.example.test/f/Ab12Cd34" data-title="Rent calculator"></div>`

// auto_publish files a post with interactive blocks as a draft, like every
// post: it and its blocks go live together, when a person says so. The stored
// blocks travel with the article, so a body rendered at filing still gets
// their embeds, and a block that was not built leaves no line behind.
func TestFileCompletedRun_CalculatorPostIsADraft(t *testing.T) {
	cms := &liveCMS{}
	svc, store, _, run := autoFileFixture(false, cms)
	store.storedArticles[0].Markdown = "# Edge inference\n\nBody.\n\n[[opsapi-block:calculator]]\n\n[[opsapi-block:poll]]"
	store.storedArticles[0].HTML = ""
	store.storedArticles[0].Blocks = []model.ArticleBlock{
		{Key: "calculator", Kind: "calculator", Status: model.BlockBuilt, FormUUID: "form-1", PublicID: "Ab12Cd34",
			EmbedHTML: toolEmbedHTML},
		{Key: "poll", Kind: "poll", Status: model.BlockNotBuilt, Title: "Poll: would you buy abroad?",
			Reason: "the writer declined it"},
	}

	svc.fileCompletedRun(run, model.GenerateBlogRequest{AutoPublish: true}, zap.NewNop())

	if len(cms.created) != 1 {
		t.Fatalf("CMS received %d posts, want 1", len(cms.created))
	}
	got := cms.created[0]
	if got.Status != opsapi.StatusDraft || got.PublishEmbeds {
		t.Errorf("filed %q with publish_embeds %v, want a plain draft", got.Status, got.PublishEmbeds)
	}
	if !strings.Contains(got.ContentHTML, toolEmbedHTML) || strings.Contains(got.ContentHTML, "[[opsapi-") {
		t.Errorf("body should carry the calculator's embed: %s", got.ContentHTML)
	}
}

// Blocks are made on the website the run files on; with none this ring can
// reach, the run writes without them.
func TestRunForms(t *testing.T) {
	run := aRun(uuid.New(), model.BlogRunStatusRunning, "t")

	none := &blogService{runner: publishingRunner(nil), logger: zap.NewNop()}
	if f := none.runForms(context.Background(), run, zap.NewNop()); f != nil {
		t.Errorf("no CMS: forms = %v, want nil", f)
	}

	var typedNil *opsapi.Client
	unset := &blogService{runner: publishingRunner(typedNil), logger: zap.NewNop()}
	if f := unset.runForms(context.Background(), run, zap.NewNop()); f != nil {
		t.Errorf("typed-nil ring client: forms = %v, want nil", f)
	}

	ring := opsapi.NewClient(opsapi.Config{BaseURL: "https://ops.example.test", APIKey: "test-key", Namespace: "acme"})
	svc := &blogService{runner: publishingRunner(ring), logger: zap.NewNop()}
	if f := svc.runForms(context.Background(), run, zap.NewNop()); f != blog.FormsAuthor(ring) {
		t.Errorf("ring CMS: forms = %v, want the ring's client", f)
	}
}

// A brief that asks for a block, or names a form, gets the run's website even
// when the writer adds no blocks of its own.
func TestBriefsWantBlocks(t *testing.T) {
	if briefsWantBlocks([]model.BlogBrief{{Topic: "a"}}) {
		t.Error("a plain brief wants no blocks")
	}
	if !briefsWantBlocks([]model.BlogBrief{{Topic: "a"}, {Topic: "b", Blocks: []string{"Poll: yes or no?"}}}) ||
		!briefsWantBlocks([]model.BlogBrief{{Topic: "a", FormUUID: "f-1"}}) {
		t.Error("a brief with a block or a form wants blocks")
	}
}

// "Use an existing form" lists the website's published forms, and its
// templates only on an OpsAPI that has them: an older one (capabilities 404)
// is never asked for templates.
func TestWebsiteForms(t *testing.T) {
	for _, tc := range []struct {
		name      string
		templates bool
		want      []string
	}{
		{"older OpsAPI", false, []string{"Book a call"}},
		{"with templates", true, []string{"Book a call", "Readiness quiz"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var asked []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked = append(asked, r.URL.RequestURI())
				switch {
				case r.URL.Path == "/api/v2/forms/capabilities" && !tc.templates:
					w.WriteHeader(http.StatusNotFound)
					_, _ = w.Write([]byte(`{"success":false,"error":"Form not found"}`))
				case r.URL.Path == "/api/v2/forms/capabilities":
					_, _ = w.Write([]byte(`{"success":true,"data":{"version":1,"features":{"kind":true,"template":true}}}`))
				case r.URL.Query().Get("template") == "1":
					_, _ = w.Write([]byte(`{"success":true,"data":[{"uuid":"t-1","title":"Readiness quiz",` +
						`"status":"draft","kind":"quiz","template":true}]}`))
				default:
					_, _ = w.Write([]byte(`{"success":true,"data":[{"uuid":"f-1","title":"Book a call",` +
						`"status":"published","kind":null}]}`))
				}
			}))
			defer srv.Close()
			ring := opsapi.NewClient(opsapi.Config{BaseURL: srv.URL, APIKey: "test-key", Namespace: "acme"})
			svc := &blogService{runner: publishingRunner(ring), logger: zap.NewNop()}

			list, err := svc.WebsiteForms(context.Background(), uuid.New(), "")
			if err != nil {
				t.Fatal(err)
			}
			var titles []string
			for _, f := range list {
				titles = append(titles, f.Title)
			}
			if strings.Join(titles, "|") != strings.Join(tc.want, "|") {
				t.Errorf("forms = %v, want %v", titles, tc.want)
			}
			if !strings.Contains(asked[0], "status=published") {
				t.Errorf("first read = %s, want the published forms", asked[0])
			}
			if tc.templates && !list[1].Template {
				t.Errorf("the template is not marked: %+v", list[1])
			}
			for _, q := range asked {
				if !tc.templates && strings.Contains(q, "template=") {
					t.Errorf("an older OpsAPI was asked for templates: %s", q)
				}
			}
		})
	}
}
