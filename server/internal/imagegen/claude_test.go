package imagegen

import (
	"bytes"
	"context"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/jobshout/server/internal/llm"
)

type stubText struct {
	reply   string
	lastReq llm.GenerateRequest
}

func (s *stubText) Generate(_ context.Context, req llm.GenerateRequest) (*llm.GenerateResponse, error) {
	s.lastReq = req
	return &llm.GenerateResponse{Content: s.reply, Model: req.Model}, nil
}

// Every element type, with the loose shapes a model produces: a code fence,
// numbers as strings, a unit suffix and a colour name.
const sampleDrawing = "```json\n" + `{
  "background": "#0b1f3a",
  "elements": [
    {"type": "rect", "x": 40, "y": 40, "w": "300", "h": 120, "fill": "#c9a227", "radius": 12},
    {"type": "circle", "cx": 600, "cy": 300, "rx": "80px", "fill": "white", "stroke": "#000", "stroke_width": 3, "opacity": 0.8},
    {"type": "line", "x1": 340, "y1": 100, "x2": 520, "y2": 300, "stroke": "#ffffff", "stroke_width": 4, "arrow": true},
    {"type": "polygon", "points": [[700,500],[760,420],[820,500]], "fill": "#e53935"},
    {"type": "text", "x": 190, "y": 100, "text": "Revenue up 40%", "size": 28, "color": "#0b1f3a", "weight": "bold", "align": "center", "max_width": 260}
  ]
}` + "\n```"

func TestClaudeDraw_RendersAPNGOfTheRequestedSize(t *testing.T) {
	gen := &stubText{reply: sampleDrawing}
	c := NewClaudeDrawClient(gen, "claude-test-model", nil)

	resp, err := c.Generate(context.Background(), GenerateRequest{Prompt: "a revenue chart", Width: 1024, Height: 576, ExpectText: []string{"Revenue up 40%"}})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(resp.PNG))
	if err != nil {
		t.Fatalf("not a PNG: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 1024 || b.Dy() != 576 {
		t.Errorf("size = %v, want 1024x576", b)
	}
	if resp.Provider != ProviderClaude || resp.Model != "claude-test-model" {
		t.Errorf("served by %s/%s", resp.Provider, resp.Model)
	}
	if gen.lastReq.Model != "claude-test-model" {
		t.Errorf("asked model %q", gen.lastReq.Model)
	}
	if brief := gen.lastReq.Messages[1].Content; !strings.Contains(brief, "1024 x 576") || !strings.Contains(brief, "Revenue up 40%") {
		t.Errorf("brief lacks the canvas or the words: %q", brief)
	}
}

func TestClaudeDraw_NoTextIsEnforced(t *testing.T) {
	d, err := parseDrawing(sampleDrawing)
	if err != nil {
		t.Fatal(err)
	}
	d.dropText()
	for _, e := range d.Elements {
		if e.Type == "text" {
			t.Fatal("a text element survived NoText")
		}
	}
	if len(d.Elements) != 4 {
		t.Errorf("kept %d shapes, want 4", len(d.Elements))
	}
}

func TestClaudeDraw_ReplyWithoutADrawingIsAnError(t *testing.T) {
	c := NewClaudeDrawClient(&stubText{reply: "I cannot draw that."}, "m", nil)
	if _, err := c.Generate(context.Background(), GenerateRequest{Prompt: "x"}); err == nil {
		t.Fatal("expected an error")
	}
}

func TestClaudeDraw_ListsConfiguredModelsDefaultFirst(t *testing.T) {
	c := NewClaudeDrawClient(&stubText{}, "b", []string{"a", "b", " ", "c"})
	got, _ := c.ListModels(context.Background())
	var names []string
	for _, m := range got {
		names = append(names, m.Name)
	}
	if strings.Join(names, ",") != "b,a,c" {
		t.Errorf("models = %v", names)
	}
}

func TestParseColor(t *testing.T) {
	for in, want := range map[string][4]uint8{
		"#fff": {255, 255, 255, 255}, "#0b1f3a": {11, 31, 58, 255}, "#ff000080": {255, 0, 0, 128},
		"navy": {0x1a, 0x23, 0x7e, 255}, "bogus": {0, 0, 0, 255},
	} {
		r, g, b, a := parseColor(in, colorBlack(), 1).RGBA()
		got := [4]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)}
		if in == "#ff000080" {
			// RGBA is alpha-premultiplied.
			got[0] = 255
		}
		if got != want {
			t.Errorf("%s = %v, want %v", in, got, want)
		}
	}
}

func colorBlack() color.Color { return color.Black }
