package blog

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/imagegen"
)

// Two of prod's diagrams: a flowchart with a syntax slip ("E{Feasibility
// Check]", which mermaid.ink cannot render) and a sequence diagram.
const (
	prodFlowchart = "flowchart LR\n  A[\"Legacy App Inventory\"] --> B{\"End-of-Life?\"}\n  B -- Yes --> C[\"Evidence of Use\"]\n" +
		"  B -- No --> D[\"Defer\"]\n  C --> E{Feasibility Check]\n  E -- Pass --> F[\"Choose Treatment\"]"
	prodSequence = "sequenceDiagram\n  participant Writer as Writer Service\n  participant Bus as Event Bus\n" +
		"  Writer->>Bus: emit data changed event\n  Bus-->>Writer: ack"
	diagramArticle = "## Decide\n\nInventory first.\n\n```mermaid\n" + prodFlowchart + "\n```\n\n" +
		"## Invalidate\n\nEvents flow.\n\n```mermaid\n" + prodSequence + "\n```\n"
)

// With a model that letters (Gemini), each Mermaid diagram is drawn as a
// picture, with alt text from its own labels and its source kept so a redraw
// can draw it again.
func TestDrawDiagrams_GeminiDrawsEachMermaidDiagram(t *testing.T) {
	gemini := &fakeIllustrator{enabled: true}
	r := testRunner(gemini)
	r.cfg.PublicBaseURL = "https://jobshout.co.uk"
	out, notes := r.illustrateBody(context.Background(), uuid.New(), nil, diagramArticle)

	if len(gemini.calls) != 2 || len(notes) != 0 || strings.Contains(out, "```mermaid") {
		t.Fatalf("calls=%d notes=%v\n%s", len(gemini.calls), notes, out)
	}
	for i, src := range []string{prodFlowchart, prodSequence} {
		c := gemini.calls[i]
		if c.Text != imagegen.TextLabels || c.Source != "blog_inline" || !strings.Contains(c.Prompt, src) {
			t.Fatalf("diagram %d request: %+v", i, c)
		}
	}
	for _, want := range []string{
		"![Diagram: Legacy App Inventory, End-of-Life?, Evidence of Use, Defer, Feasibility Check, Choose Treatment](https://jobshout.co.uk/api/v1/images/file/img-1.png#mermaid=",
		"![Diagram: Writer Service, Event Bus](https://jobshout.co.uk/api/v1/images/file/img-2.png#mermaid=",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in\n%s", want, out)
		}
	}
	if got := len(figureImage.FindAllString(out, -1)); got != 2 {
		t.Fatalf("drawn diagrams are figures for the redraw: found %d", got)
	}

	// A redraw puts them back as the diagrams they were, before the figures
	// are stripped, so they are drawn again rather than lost.
	if back := figureImage.ReplaceAllString(restoreDiagrams(out), ""); back != diagramArticle {
		t.Fatalf("restored:\n%s\nwant:\n%s", back, diagramArticle)
	}
}

// A diagram whose picture fails stays a Mermaid diagram: an article must not
// lose a figure because the image model is down or out of quota.
func TestDrawDiagrams_KeepsTheDiagramWhenItCannotBeDrawn(t *testing.T) {
	r := testRunner(&fakeIllustrator{enabled: true, failAfter: -1})
	out, notes := r.illustrateBody(context.Background(), uuid.New(), nil, diagramArticle)
	if out != diagramArticle || len(notes) != 2 || !strings.Contains(notes[0], "kept a Mermaid diagram") {
		t.Fatalf("notes=%v\n%s", notes, out)
	}
}

// Without a model that letters labels (ERNIE alone), diagrams are left to
// Mermaid and no picture is asked for.
func TestDrawDiagrams_LeftAloneWithoutALetteringModel(t *testing.T) {
	ernie := &captionIllustrator{fakeIllustrator{enabled: true, provider: "mflux", model: "ernie-image-turbo"}}
	r := testRunner(ernie)
	if out, notes := r.illustrateBody(context.Background(), uuid.New(), nil, diagramArticle); out != diagramArticle || len(notes) != 0 || len(ernie.calls) != 0 {
		t.Fatalf("calls=%d notes=%v\n%s", len(ernie.calls), notes, out)
	}
}

// The source in a drawn diagram's fragment is not part of its stored key, so
// it is still copied to an external website.
func TestStoreKey_IgnoresTheDiagramFragment(t *testing.T) {
	r := testRunner(&fakeIllustrator{enabled: true})
	r.cfg.PublicBaseURL = "https://jobshout.co.uk"
	key, ok := r.storeKey("https://jobshout.co.uk/api/v1/images/file/org/2026/12/a.png#mermaid=Zmxvdw")
	if !ok || key != "org/2026/12/a.png" {
		t.Fatalf("key = %q, %v", key, ok)
	}
}

// When a redraw draws no figure, the old ones that do not fit the article are
// pruned; a drawn diagram is the writer's own and is kept.
func TestPruneMisfitFigures_KeepsDrawnDiagrams(t *testing.T) {
	diagram := "![Diagram: Wholly Unrelated Words](/api/v1/images/file/a.png#mermaid=Zmxvdw)\n"
	md := "Some prose.\n\n" + diagram
	if out, dropped := pruneMisfitFigures(md, "Some prose."); dropped != 0 || out != md {
		t.Fatalf("dropped %d:\n%s", dropped, out)
	}
}
