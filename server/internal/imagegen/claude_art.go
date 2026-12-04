package imagegen

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jobshout/server/internal/llm"
)

// ProviderClaudeArt is Claude as an art director. Claude outputs text, not
// pixels, so it writes a detailed image prompt from the brief and a hosted
// image model (IMAGE_CLAUDE_ART_RENDERERS) paints it. The result is an
// AI-generated picture, unlike ProviderClaude's vector drawings.
const ProviderClaudeArt = "claude-art"

// claudeArtMaxTokens leaves room for thinking plus a long prompt.
const claudeArtMaxTokens = 8000

// ClaudeArtClient is the Claude-directed image provider.
type ClaudeArtClient struct {
	gen          textGenerator
	defaultModel string
	models       []string
	// renderers paint Claude's prompt, tried in order.
	renderers []Client
}

// NewClaudeArtClient directs with gen and paints with renderers. defaultModel
// and models come from the Claude LLM configuration; no model id is chosen
// here.
func NewClaudeArtClient(gen textGenerator, defaultModel string, models []string, renderers []Client) *ClaudeArtClient {
	if defaultModel == "" {
		if n, ok := gen.(interface{ ModelName() string }); ok {
			defaultModel = n.ModelName()
		}
	}
	return &ClaudeArtClient{gen: gen, defaultModel: defaultModel, models: models, renderers: renderers}
}

// Provider implements Client.
func (c *ClaudeArtClient) Provider() string { return ProviderClaudeArt }

// DefaultModel is the Claude model a request without one uses.
func (c *ClaudeArtClient) DefaultModel() string { return c.defaultModel }

// Letters reports whether any renderer letters need's text.
func (c *ClaudeArtClient) Letters(need TextNeed) bool {
	for _, r := range c.renderers {
		if clientLetters(r, need) {
			return true
		}
	}
	return false
}

// ListModels implements Client: the configured Claude models, default first.
func (c *ClaudeArtClient) ListModels(context.Context) ([]ModelInfo, error) {
	seen := map[string]bool{}
	var out []ModelInfo
	for _, m := range append([]string{c.defaultModel}, c.models...) {
		m = strings.TrimSpace(m)
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, ModelInfo{Name: m, Provider: ProviderClaudeArt, Available: len(c.renderers) > 0})
	}
	return out, nil
}

// Generate implements Client: Claude writes the prompt, a renderer paints it.
func (c *ClaudeArtClient) Generate(ctx context.Context, req GenerateRequest) (*GenerateResponse, error) {
	if len(c.renderers) == 0 {
		return nil, &ProviderError{Provider: ProviderClaudeArt,
			Msg: "no image model to paint with (set GEMINI_API_KEY, OPENAI_API_KEY or BFL_API_KEY)"}
	}
	start := time.Now()
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = c.defaultModel
	}

	resp, err := c.gen.Generate(ctx, llm.GenerateRequest{
		Model:     model,
		MaxTokens: claudeArtMaxTokens,
		Messages: []llm.Message{
			{Role: llm.RoleSystem, Content: claudeArtSystem},
			{Role: llm.RoleUser, Content: claudeArtBrief(req)},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("imagegen: claude art direction: %w", err)
	}
	prompt := cleanArtPrompt(resp.Content)
	if prompt == "" {
		return nil, fmt.Errorf("imagegen: claude art direction: empty prompt")
	}
	directed := model
	if resp.Model != "" {
		directed = resp.Model
	}

	paint := req
	paint.Prompt = prompt
	paint.Model = "" // the request's model is Claude's; each renderer uses its own default

	var errs []error
	for _, r := range c.orderFor(req.Text) {
		out, err := r.Generate(ctx, paint)
		if err == nil {
			out.Provider = ProviderClaudeArt
			out.Model = directed + " → " + r.Provider() + "/" + out.Model
			out.DurationMS = int(time.Since(start).Milliseconds())
			return out, nil
		}
		if ctx.Err() != nil {
			return nil, err
		}
		errs = append(errs, fmt.Errorf("%s: %w", r.Provider(), err))
	}
	return nil, fmt.Errorf("imagegen: claude art: every renderer failed: %w", errors.Join(errs...))
}

// orderFor puts the renderers that letter need first, keeping their order.
func (c *ClaudeArtClient) orderFor(need TextNeed) []Client {
	var yes, no []Client
	for _, r := range c.renderers {
		if clientLetters(r, need) {
			yes = append(yes, r)
		} else {
			no = append(no, r)
		}
	}
	return append(yes, no...)
}

const claudeArtSystem = `You are an art director writing the prompt for a text-to-image model. Turn the brief into one vivid, specific image prompt.

Describe: the subject and what it is doing, composition and camera (angle, framing, depth), setting, lighting, colour palette, mood, and the medium or style (for example editorial photograph, digital painting, 3D render, watercolour). Prefer concrete visual nouns over abstract ideas; show a concept through a scene.

Reply with the prompt only: plain prose, at most 150 words, no title, no quotes, no lists, no commentary.`

// claudeArtBrief is the user turn: the picture asked for and its limits.
func claudeArtBrief(req GenerateRequest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Brief:\n%s\n", strings.TrimSpace(req.Prompt))
	if req.Width > 0 && req.Height > 0 {
		shape := "landscape"
		switch {
		case req.Width == req.Height:
			shape = "square"
		case req.Height > req.Width:
			shape = "portrait"
		}
		fmt.Fprintf(&b, "\nFormat: %s, %d x %d.\n", shape, req.Width, req.Height)
	}
	if n := strings.TrimSpace(req.NegativePrompt); n != "" {
		fmt.Fprintf(&b, "\nAvoid: %s\n", n)
	}
	switch {
	case req.NoText:
		b.WriteString("\nThe picture must contain no words, letters or numbers; say so in the prompt.\n")
	case len(req.ExpectText) > 0:
		fmt.Fprintf(&b, "\nThe picture must show exactly this text, spelt as given, each once: %s. Quote each in the prompt and say where it appears.\n",
			strings.Join(quoteAll(req.ExpectText), ", "))
	}
	return b.String()
}

func quoteAll(ss []string) []string {
	out := make([]string, 0, len(ss))
	for _, s := range ss {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, `"`+s+`"`)
		}
	}
	return out
}

// cleanArtPrompt strips the fences, labels and quotes a model sometimes wraps
// a prompt in.
func cleanArtPrompt(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimSpace(s)
	for _, p := range []string{"Prompt:", "prompt:", "Image prompt:"} {
		s = strings.TrimSpace(strings.TrimPrefix(s, p))
	}
	return strings.Trim(s, "\"“” \n")
}

// Renderers are the clients that paint this client's prompts, in order.
func (c *ClaudeArtClient) Renderers() []Client { return c.renderers }
