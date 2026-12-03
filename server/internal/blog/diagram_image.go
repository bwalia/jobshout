package blog

import (
	"context"
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/imagegen"
)

// An article's Mermaid diagrams are drawn as pictures by the model that
// letters its figures (Gemini), so every image in it comes from that model.
// mermaid.ink's render is plain, and a diagram with a syntax slip ("E{Check]"
// on prod) renders as a broken image.
//
// A diagram whose picture cannot be drawn stays a Mermaid diagram: replacing
// one with nothing is how an article once lost its only figure. A drawn one
// keeps its source in the picture's URL fragment, which no server receives,
// so Redraw images can put the diagram back and draw it again.

// diagramFragment opens a drawn diagram's URL fragment; its Mermaid source
// follows, base64url-encoded.
const diagramFragment = "#mermaid="

// drawnDiagram matches a drawn diagram's image line; group 1 is its source.
var drawnDiagram = regexp.MustCompile(`(?m)^!\[[^\]\n]*\]\([^\s)#]*` +
	regexp.QuoteMeta(diagramFragment) + `([A-Za-z0-9_-]+)\)[ \t]*$`)

// drawDiagrams replaces each Mermaid diagram in markdown with a picture of it
// from a model that letters labels, and returns a note for each it kept.
// Without such a model it changes nothing.
func (r *Runner) drawDiagrams(ctx context.Context, orgID uuid.UUID, runID *uuid.UUID, markdown string) (string, []string) {
	if !r.canLetterImages() || !mermaidFence.MatchString(markdown) {
		return markdown, nil
	}
	// The same diagram twice is padding (tidyMarkdown drops it); drawing it
	// twice would also pay for it twice.
	markdown = dropRepeatedDiagrams(markdown)
	var notes []string
	drawn := 0
	out := mermaidFence.ReplaceAllStringFunc(markdown, func(fence string) string {
		source := strings.TrimSpace(mermaidFence.FindStringSubmatch(fence)[1])
		if source == "" {
			return fence
		}
		if drawn >= maxInlineIllustrations {
			notes = append(notes, fmt.Sprintf("kept a Mermaid diagram as it was: at most %d are drawn", maxInlineIllustrations))
			return fence
		}
		img, err := r.images.Generate(ctx, IllustrationRequest{
			OrgID:  orgID,
			Prompt: diagramImagePrompt(source),
			Width:  inlineWidth,
			Height: inlineHeight,
			Source: "blog_inline",
			RunID:  runID,
			Text:   imagegen.TextLabels,
		})
		switch {
		case err != nil || img == nil || img.URL == "":
			notes = append(notes, "kept a Mermaid diagram as it was: it could not be drawn: "+truncateRunes(fmt.Sprint(err), 200))
			return fence
		case !imageRendersLabels(img.Provider, img.Model):
			notes = append(notes, "kept a Mermaid diagram as it was: its picture came from a model that cannot letter labels")
			return fence
		}
		drawn++
		url := img.URL
		// Absolute, for the same reason as a figure's: the CMS posts this
		// HTML to another site.
		if abs := publicImageURL(r.PublicBaseURL(), url); abs != "" {
			url = abs
		}
		return fmt.Sprintf("![%s](%s%s%s)", escapeAlt(diagramAlt(source)), url, diagramFragment,
			base64.RawURLEncoding.EncodeToString([]byte(source)))
	})
	return out, notes
}

// restoreDiagrams puts each drawn diagram in markdown back as the Mermaid
// diagram it was drawn from, so a redraw draws it again rather than losing it
// with the figures it replans.
func restoreDiagrams(markdown string) string {
	return drawnDiagram.ReplaceAllStringFunc(markdown, func(line string) string {
		src, err := base64.RawURLEncoding.DecodeString(drawnDiagram.FindStringSubmatch(line)[1])
		if err != nil || strings.TrimSpace(string(src)) == "" {
			return line
		}
		return "```mermaid\n" + strings.TrimSpace(string(src)) + "\n```"
	})
}

// diagramImagePrompt asks for a picture of one Mermaid diagram, in the house
// style of the article's figures.
func diagramImagePrompt(source string) string {
	return "Draw this Mermaid diagram as an informational figure for a technical article. " +
		"Keep every node, connection and label it defines, in the same order and direction, and add none. " +
		"Letter the text inside the brackets, braces and quotes exactly as written; the short node IDs " +
		"before them (A, B, C1) are not labels and are not drawn. Label the arrows only where the diagram " +
		"labels them (such as Yes / No). A sequence diagram is its participants as labelled columns and its " +
		"messages as labelled arrows, top to bottom in order.\n\n" +
		"```mermaid\n" + source + "\n```\n\n" +
		"Style: " + figurePromptStyle + ". No title beyond what the diagram names, no logos, watermarks, " +
		"people, photographs or UI chrome."
}

// diagramNodeLabel is a flowchart node's text: A["x"], B{x}, C((x)), D>x].
// The opening and closing marks need not match, as in prod's "E{Check]".
var diagramNodeLabel = regexp.MustCompile(`[A-Za-z0-9_]+[\[\(\{>]+"?([^"\[\]\(\)\{\}\n]+?)"?[\]\)\}]+`)

// diagramParticipant is a sequence diagram's participant or actor, and its
// alias when it has one.
var diagramParticipant = regexp.MustCompile(`(?m)^\s*(?:participant|actor)\s+(\S+)(?:\s+as\s+(.+?))?\s*$`)

// maxDiagramAltLabels bounds how many labels a drawn diagram's alt text lists.
const maxDiagramAltLabels = 8

// diagramAlt is a drawn diagram's alt text: "Diagram: " and the things it
// shows, from its own labels.
func diagramAlt(source string) string {
	var labels []string
	seen := map[string]bool{}
	add := func(l string) {
		l = strings.TrimSpace(l)
		if k := strings.ToLower(l); l != "" && !seen[k] && len(labels) < maxDiagramAltLabels {
			seen[k] = true
			labels = append(labels, l)
		}
	}
	for _, m := range diagramParticipant.FindAllStringSubmatch(source, -1) {
		if m[2] != "" {
			add(m[2])
		} else {
			add(m[1])
		}
	}
	for _, m := range diagramNodeLabel.FindAllStringSubmatch(source, -1) {
		add(m[1])
	}
	if len(labels) == 0 {
		return "Diagram"
	}
	return truncateRunes("Diagram: "+strings.Join(labels, ", "), maxAltRunes)
}
