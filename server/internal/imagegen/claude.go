package imagegen

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jobshout/server/internal/llm"
)

// ProviderClaude draws with Claude. Claude outputs text, not pixels, so it
// returns a drawing (shapes, arrows and text as JSON) that this package
// renders to PNG. It suits diagrams, charts and flat editorial covers, and
// letters any text exactly; it is not a photographic or painterly model.
const ProviderClaude = "claude"

// claudeDrawMaxTokens leaves room for thinking plus a detailed drawing.
const claudeDrawMaxTokens = 32000

// textGenerator is the part of an LLM client the Claude provider uses.
type textGenerator interface {
	Generate(ctx context.Context, req llm.GenerateRequest) (*llm.GenerateResponse, error)
}

// ClaudeDrawClient is the Claude image provider.
type ClaudeDrawClient struct {
	gen          textGenerator
	defaultModel string
	models       []string
}

// NewClaudeDrawClient draws with gen. defaultModel and models come from the
// Claude LLM configuration (CLAUDE_DEFAULT_MODEL, CLAUDE_MODELS): no model id
// is chosen here.
func NewClaudeDrawClient(gen textGenerator, defaultModel string, models []string) *ClaudeDrawClient {
	if defaultModel == "" {
		if n, ok := gen.(interface{ ModelName() string }); ok {
			defaultModel = n.ModelName()
		}
	}
	return &ClaudeDrawClient{gen: gen, defaultModel: defaultModel, models: models}
}

// Provider implements Client.
func (c *ClaudeDrawClient) Provider() string { return ProviderClaude }

// DefaultModel is the Claude model a request without one uses.
func (c *ClaudeDrawClient) DefaultModel() string { return c.defaultModel }

// ListModels implements Client: the configured Claude models, default first.
func (c *ClaudeDrawClient) ListModels(context.Context) ([]ModelInfo, error) {
	seen := map[string]bool{}
	var out []ModelInfo
	for _, m := range append([]string{c.defaultModel}, c.models...) {
		m = strings.TrimSpace(m)
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, ModelInfo{Name: m, Provider: ProviderClaude, Available: true})
	}
	return out, nil
}

// Generate implements Client.
func (c *ClaudeDrawClient) Generate(ctx context.Context, req GenerateRequest) (*GenerateResponse, error) {
	start := time.Now()
	w, h := req.Width, req.Height
	if w <= 0 || h <= 0 {
		w, h = DefaultWidth, DefaultHeight
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = c.defaultModel
	}

	resp, err := c.gen.Generate(ctx, llm.GenerateRequest{
		Model:     model,
		MaxTokens: claudeDrawMaxTokens,
		Messages: []llm.Message{
			{Role: llm.RoleSystem, Content: claudeDrawSystem},
			{Role: llm.RoleUser, Content: claudeDrawBrief(req, w, h)},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("imagegen: claude drawing: %w", err)
	}
	d, err := parseDrawing(resp.Content)
	if err != nil {
		return nil, fmt.Errorf("imagegen: claude drawing: %w", err)
	}
	if req.NoText {
		d.dropText()
	}
	png, err := renderDrawing(d, w, h)
	if err != nil {
		return nil, err
	}
	served := model
	if resp.Model != "" {
		served = resp.Model
	}
	return &GenerateResponse{
		PNG: png, Provider: ProviderClaude, Model: served,
		Width: w, Height: h, DurationMS: int(time.Since(start).Milliseconds()),
	}, nil
}

const claudeDrawSystem = `You are an illustrator who draws with flat vector shapes. You never output pixels or SVG: you output one JSON object describing a drawing, which is rendered exactly as described.

Reply with the JSON object only, no prose and no code fence. Shape:
{
  "background": "#RRGGBB",
  "elements": [
    {"type": "rect", "x": 0, "y": 0, "w": 100, "h": 50, "fill": "#RRGGBB", "stroke": "#RRGGBB", "stroke_width": 2, "radius": 8, "opacity": 1},
    {"type": "ellipse", "cx": 50, "cy": 50, "rx": 40, "ry": 40, "fill": "#RRGGBB", "stroke": "#RRGGBB", "stroke_width": 0, "opacity": 1},
    {"type": "line", "x1": 0, "y1": 0, "x2": 100, "y2": 100, "stroke": "#RRGGBB", "stroke_width": 3, "arrow": false, "dash": false},
    {"type": "polygon", "points": [[0,0],[50,80],[100,0]], "fill": "#RRGGBB", "stroke": "#RRGGBB", "stroke_width": 0, "opacity": 1},
    {"type": "text", "x": 50, "y": 50, "text": "Label", "size": 28, "color": "#RRGGBB", "weight": "bold", "align": "center", "max_width": 300}
  ]
}

Rules:
- Coordinates are pixels on the canvas size given; (0,0) is top left. Keep everything inside the canvas.
- Elements are drawn in order: background shapes first, text last.
- Text "x","y" is the anchor of the text's centre line; "align" is left, center or right of x; "max_width" wraps; "weight" is bold or regular.
- Use a small, coherent palette (3 to 5 colours) with strong contrast for any text.
- Compose deliberately: clear focal point, generous margins, aligned spacing. Use at most 250 elements.
- Draw only what the brief describes. Put words in the image only when the brief allows text, and then spell them exactly as given.`

// claudeDrawBrief is the user turn: the picture asked for and its limits.
func claudeDrawBrief(req GenerateRequest, w, h int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Canvas: %d x %d pixels.\n\nPicture:\n%s\n", w, h, strings.TrimSpace(req.Prompt))
	if n := strings.TrimSpace(req.NegativePrompt); n != "" {
		fmt.Fprintf(&b, "\nAvoid: %s\n", n)
	}
	switch {
	case req.NoText:
		b.WriteString("\nNo text elements at all: no words, letters or numbers.\n")
	case len(req.ExpectText) > 0:
		b.WriteString("\nThe image must contain exactly these words, spelt as given:\n")
		for _, t := range req.ExpectText {
			fmt.Fprintf(&b, "- %s\n", t)
		}
	}
	return b.String()
}

// drawing is what Claude returns. Fields are decoded tolerantly: a model's
// JSON is loosely shaped, and one odd value must not lose the picture.
type drawing struct {
	Background string    `json:"background"`
	Elements   []element `json:"elements"`
}

type element struct {
	Type        string  `json:"type"`
	X           num     `json:"x"`
	Y           num     `json:"y"`
	W           num     `json:"w"`
	H           num     `json:"h"`
	CX          num     `json:"cx"`
	CY          num     `json:"cy"`
	RX          num     `json:"rx"`
	RY          num     `json:"ry"`
	X1          num     `json:"x1"`
	Y1          num     `json:"y1"`
	X2          num     `json:"x2"`
	Y2          num     `json:"y2"`
	Radius      num     `json:"radius"`
	Points      [][]num `json:"points"`
	Fill        string  `json:"fill"`
	Stroke      string  `json:"stroke"`
	StrokeWidth num     `json:"stroke_width"`
	Opacity     *num    `json:"opacity"`
	Arrow       bool    `json:"arrow"`
	Dash        bool    `json:"dash"`
	Text        string  `json:"text"`
	Size        num     `json:"size"`
	Color       string  `json:"color"`
	Weight      string  `json:"weight"`
	Align       string  `json:"align"`
	MaxWidth    num     `json:"max_width"`
}

// num accepts a JSON number or a numeric string.
type num float64

func (n *num) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	if s == "" || s == "null" {
		*n = 0
		return nil
	}
	var f float64
	if _, err := fmt.Sscan(strings.TrimSuffix(s, "px"), &f); err != nil {
		*n = 0 // an unreadable value draws as zero rather than failing the picture
		return nil
	}
	*n = num(f)
	return nil
}

// maxElements bounds the work one drawing can ask for.
const maxElements = 400

// parseDrawing finds the JSON object in a reply and decodes it.
func parseDrawing(reply string) (*drawing, error) {
	start := strings.Index(reply, "{")
	end := strings.LastIndex(reply, "}")
	if start < 0 || end <= start {
		return nil, errors.New("the reply held no drawing")
	}
	var d drawing
	if err := json.Unmarshal([]byte(reply[start:end+1]), &d); err != nil {
		return nil, fmt.Errorf("decode the drawing: %w", err)
	}
	if len(d.Elements) == 0 {
		return nil, errors.New("the drawing has no elements")
	}
	if len(d.Elements) > maxElements {
		d.Elements = d.Elements[:maxElements]
	}
	return &d, nil
}

func (d *drawing) dropText() {
	kept := d.Elements[:0]
	for _, e := range d.Elements {
		if !strings.EqualFold(e.Type, "text") {
			kept = append(kept, e)
		}
	}
	d.Elements = kept
}
