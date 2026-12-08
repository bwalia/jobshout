// Package imagegen provides a provider-agnostic interface for turning a text
// prompt into a picture. Concrete implementations live alongside this file
// (mflux.go, openai.go), and Router selects between them at runtime — the same
// shape the llm package uses for language models, for the same reasons.
//
// The pictures themselves are not this package's problem beyond producing them:
// storing the bytes and handing out a URL belongs to the caller, so that a
// generated image and an uploaded one end up in the same place by the same
// route.
package imagegen

import (
	"context"
	"fmt"
	"strings"

	"github.com/jobshout/server/internal/llm"
)

// Provider names. These are the values that appear in configuration and in the
// API, so they are constants rather than loose strings.
const (
	// ProviderMFlux is the workstation image service (mflux on Apple MLX).
	ProviderMFlux = "mflux"
	// ProviderGemini is Google's hosted Gemini image API.
	ProviderGemini = "gemini"
	// ProviderOpenAI is OpenAI's hosted image API.
	ProviderOpenAI = "openai"
	// ProviderFlux is FLUX on Black Forest Labs' API or fal.ai (FLUX_HOST).
	ProviderFlux = "flux"
	// ProviderMidjourney is an optional, operator-configured Midjourney bridge.
	ProviderMidjourney = "midjourney"
)

// DefaultWidth and DefaultHeight produce a 16:9 image, which is the shape a
// cover image is displayed in. Generating square and cropping would throw away
// pixels the model was asked to spend effort on.
const (
	DefaultWidth  = 1024
	DefaultHeight = 576
)

// GenerateRequest is the input to a Generate call.
type GenerateRequest struct {
	// Prompt describes the image. Required.
	Prompt string
	// Model overrides the client's configured default.
	Model string
	// Width and Height are in pixels; zero means the package default.
	Width, Height int
	// Steps is the number of denoising steps. Zero means the provider default.
	// Ignored by providers that do not expose it.
	Steps int
	// Seed makes generation reproducible. Negative means "choose one", and the
	// chosen value comes back on the response — without that, an image that
	// came out well could never be reproduced.
	Seed int64
	// NegativePrompt describes what to avoid. Ignored by providers that have no
	// such concept rather than being faked with prompt text, which would change
	// the meaning of the prompt the caller wrote.
	NegativePrompt string
	// ExpectText is every word the picture must show, each label once. The
	// workstation reads its picture back and redraws one whose lettering is
	// wrong; a picture still wrong is an error. Hosted models ignore it.
	ExpectText []string
	// NoText asks for a picture with no words at all: the workstation reads it
	// back and redraws one that shows any, like a wrong ExpectText.
	NoText bool
	// Text is how much readable text the picture carries. After a Gemini
	// failure it falls back to the workstation only when the workstation's
	// model letters that much (see Letters).
	Text TextNeed
}

// TextNeed is how much readable text a picture carries, which decides the
// models that may draw it.
type TextNeed int

const (
	// TextNone is a picture with no words that matter.
	TextNone TextNeed = iota
	// TextCaptions is a few short words, such as a cover's diagram labels.
	TextCaptions
	// TextLabels is dense lettering, such as a table or a flowchart.
	TextLabels
)

// Letters reports whether model, served by provider, letters need's text
// legibly. The hosted models letter anything. On the workstation ERNIE-Image
// letters short captions, with the odd slip ("Kubernates" in a 7-word title on
// int); its tables came out with repeated boxes and misspellings, so dense
// labels stay hosted. z-image-turbo, FLUX and the rest letter neither.
func Letters(provider, model string, need TextNeed) bool {
	switch {
	case need == TextNone, provider == ProviderGemini, provider == ProviderOpenAI, provider == ProviderClaude:
		return true
	case provider == ProviderMFlux && need == TextCaptions:
		return strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "ernie-image")
	}
	return false
}

// GenerateResponse holds the produced image and what produced it.
type GenerateResponse struct {
	// PNG is the raw image data.
	PNG []byte
	// Provider and Model record what actually served the request, which is not
	// always what was asked for — an empty Model means "the provider's default"
	// and the response says which that was.
	Provider string
	Model    string
	// Seed is the seed actually used, including one the provider chose.
	Seed int64
	// Width, Height and Steps are what was actually generated.
	Width, Height, Steps int
	// DurationMS is how long the provider took. Recorded because image
	// generation is slow enough that a run's timing is worth explaining.
	DurationMS int
	// Usage is the token usage the provider's reply reported (OpenAI's
	// gpt-image and Gemini bill images by tokens); empty when it reported
	// none. Model is then the model the reply named, when it named one.
	Usage llm.Usage
}

// ModelInfo describes one model a provider can run.
type ModelInfo struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	// Repo identifies the upstream weights, where the provider has such a
	// notion. Empty for hosted APIs.
	Repo string `json:"repo,omitempty"`
	// Available reports whether this model can generate now. A local model
	// whose weights are not downloaded is known but not available, and calling
	// it triggers a multi-gigabyte download instead of an image — a difference
	// worth showing rather than hiding.
	Available bool `json:"available"`
	// Fast marks models that reach a usable image in a handful of steps.
	Fast bool `json:"fast"`
	// Unlisted marks a provider's configured default model offered because
	// the provider's own model list could not be read: it is what the
	// platform draws with, not a model the provider confirmed.
	Unlisted bool `json:"unlisted,omitempty"`
}

// Client is one image generation provider.
type Client interface {
	// Generate produces a single image.
	Generate(ctx context.Context, req GenerateRequest) (*GenerateResponse, error)
	// ListModels reports what this provider can run. A provider that cannot be
	// asked returns its static list rather than an error, so a picker still has
	// something to show when discovery is unavailable.
	ListModels(ctx context.Context) ([]ModelInfo, error)
	// Provider is the name this client is registered under.
	Provider() string
}

// Normalize fills in defaults and rejects requests that cannot be served.
//
// It runs before the provider is chosen so that every provider sees the same
// validated request, rather than each re-deriving what a zero width means.
func (r *GenerateRequest) Normalize() error {
	r.Prompt = strings.TrimSpace(r.Prompt)
	if r.Prompt == "" {
		return fmt.Errorf("imagegen: a prompt is required")
	}
	if r.Width <= 0 {
		r.Width = DefaultWidth
	}
	if r.Height <= 0 {
		r.Height = DefaultHeight
	}
	// Dimensions are rounded up to a multiple of 16 rather than rejected: the
	// VAE and transformer both downsample, so a size that is not a multiple is
	// resolved somewhere inside the model anyway. Deciding it here means the
	// response reports the size that was actually produced.
	r.Width = roundUpTo(r.Width, 16)
	r.Height = roundUpTo(r.Height, 16)
	if r.Seed < 0 {
		r.Seed = -1
	}
	r.Model = strings.TrimSpace(r.Model)
	r.NegativePrompt = strings.TrimSpace(r.NegativePrompt)
	return nil
}

func roundUpTo(v, multiple int) int {
	if v%multiple == 0 {
		return v
	}
	return v + (multiple - v%multiple)
}
