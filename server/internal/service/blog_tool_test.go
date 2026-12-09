package service

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/blog"
	"github.com/jobshout/server/internal/integration/adapters/opsapi"
	"github.com/jobshout/server/internal/model"
)

const toolEmbedHTML = `<div data-opsapi-form="https://forms.example.test/f/Ab12Cd34" data-title="Rent calculator"></div>`

// auto_publish files a post with a calculator as a draft, like every post: it
// and its calculator go live together, when a person says so. The stored
// calculator travels with the article, so a body rendered at filing still
// gets its embed.
func TestFileCompletedRun_CalculatorPostIsADraft(t *testing.T) {
	cms := &liveCMS{}
	svc, store, _, run := autoFileFixture(false, cms)
	store.storedArticles[0].Markdown = "# Edge inference\n\nBody.\n\n[[opsapi-tool]]"
	store.storedArticles[0].HTML = ""
	store.storedArticles[0].Tool = &model.ArticleTool{FormUUID: "form-1", PublicID: "Ab12Cd34", EmbedHTML: toolEmbedHTML}

	svc.fileCompletedRun(run, model.GenerateBlogRequest{AutoPublish: true}, zap.NewNop())

	if len(cms.created) != 1 {
		t.Fatalf("CMS received %d posts, want 1", len(cms.created))
	}
	got := cms.created[0]
	if got.Status != opsapi.StatusDraft || got.PublishEmbeds {
		t.Errorf("filed %q with publish_embeds %v, want a plain draft", got.Status, got.PublishEmbeds)
	}
	if !strings.Contains(got.ContentHTML, toolEmbedHTML) || strings.Contains(got.ContentHTML, "[[opsapi-tool]]") {
		t.Errorf("body should carry the calculator's embed: %s", got.ContentHTML)
	}
}

// Calculators are made on the website the run files on; with none this ring
// can reach, the run writes without them.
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
