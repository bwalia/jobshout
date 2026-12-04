package imagegen

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// paintStub is a renderer that records the request it was asked to paint.
type paintStub struct {
	name, model string
	err         error
	got         GenerateRequest
	calls       int
}

func (p *paintStub) Provider() string     { return p.name }
func (p *paintStub) DefaultModel() string { return p.model }
func (p *paintStub) ListModels(context.Context) ([]ModelInfo, error) {
	return []ModelInfo{{Name: p.model, Provider: p.name, Available: true}}, nil
}
func (p *paintStub) Generate(_ context.Context, req GenerateRequest) (*GenerateResponse, error) {
	p.calls++
	p.got = req
	if p.err != nil {
		return nil, p.err
	}
	return &GenerateResponse{PNG: []byte("png"), Provider: p.name, Model: p.model, Width: req.Width, Height: req.Height}, nil
}

func TestClaudeArt_ClaudeWritesThePromptARendererPaintsIt(t *testing.T) {
	gen := &stubText{reply: "```\nPrompt: \"A lighthouse at dawn, oil painting, warm light\"\n```"}
	gem := &paintStub{name: ProviderGemini, model: "gemini-image-test"}
	c := NewClaudeArtClient(gen, "claude-test-model", []string{"claude-other"}, []Client{gem})

	req := GenerateRequest{Prompt: "Cover for an article about resilient systems", Model: "claude-other",
		Width: 1024, Height: 576, NoText: true}
	resp, err := c.Generate(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if gen.lastReq.Model != "claude-other" {
		t.Errorf("claude model = %q, want the requested one", gen.lastReq.Model)
	}
	if !strings.Contains(gen.lastReq.Messages[1].Content, "no words") {
		t.Errorf("brief does not pass on NoText: %q", gen.lastReq.Messages[1].Content)
	}
	if gem.got.Prompt != "A lighthouse at dawn, oil painting, warm light" {
		t.Errorf("renderer prompt = %q", gem.got.Prompt)
	}
	if gem.got.Model != "" {
		t.Errorf("renderer got Claude's model id %q", gem.got.Model)
	}
	if resp.Provider != ProviderClaudeArt || resp.Model != "claude-other → gemini/gemini-image-test" {
		t.Errorf("served by %q / %q", resp.Provider, resp.Model)
	}
}

func TestClaudeArt_FallsThroughRenderersAndPrefersOnesThatLetter(t *testing.T) {
	gen := &stubText{reply: "a poster"}
	local := &paintStub{name: ProviderMFlux, model: "z-image-turbo"}
	broken := &paintStub{name: ProviderOpenAI, model: "gpt-image-test", err: errors.New("429")}
	gem := &paintStub{name: ProviderGemini, model: "gemini-image-test"}
	c := NewClaudeArtClient(gen, "claude-test-model", nil, []Client{local, broken, gem})

	resp, err := c.Generate(context.Background(), GenerateRequest{Prompt: "x", Text: TextLabels})
	if err != nil {
		t.Fatal(err)
	}
	if local.calls != 0 {
		t.Error("a renderer that cannot letter was tried before ones that can")
	}
	if broken.calls != 1 || gem.calls != 1 || !strings.Contains(resp.Model, "gemini/") {
		t.Errorf("calls openai=%d gemini=%d model=%q", broken.calls, gem.calls, resp.Model)
	}
	if !c.Letters(TextLabels) {
		t.Error("Letters should be true with a lettering renderer")
	}
}

func TestClaudeArt_NoRendererIsAProviderError(t *testing.T) {
	c := NewClaudeArtClient(&stubText{reply: "x"}, "m", nil, nil)
	_, err := c.Generate(context.Background(), GenerateRequest{Prompt: "x"})
	var pe *ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v, want ProviderError", err)
	}
}
