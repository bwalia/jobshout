package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/config"
	"github.com/jobshout/server/internal/entitlement"
	"github.com/jobshout/server/internal/handler"
	"github.com/jobshout/server/internal/imagegen"
	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/llmbench"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/orgroute"
)

// textAccess is orgroute's Options.Access: built-in text calls go through
// the entitlement check, and run on the org's own key when it chose that.
func textAccess(svc *entitlement.Service, decorate func(llm.Client) llm.Client) orgroute.AccessFunc {
	return func(ctx context.Context, orgID uuid.UUID, provider, modelName string) (llm.Client, string, error) {
		d, err := svc.Gate(ctx, orgID, entitlement.KindText, provider, modelName)
		if err != nil {
			// Refused: no fallback may answer it on the server's keys.
			return nil, "", llm.NoFallback(err)
		}
		if d.KeySource != entitlement.KeyCustomer {
			return nil, string(entitlement.KeyPlatform), nil
		}
		c, err := orgroute.BuildClient(model.LLMProviderConfig{
			ProviderType: provider, APIKey: d.APIKey, DefaultModel: modelName,
		})
		if err != nil {
			return nil, "", llm.NoFallback(llm.OnCustomerKey(fmt.Errorf("your %s key: %w", provider, err)))
		}
		return &keyedClient{Client: decorate(c), onErr: func(err error) {
			svc.KeyFailed(context.WithoutCancel(ctx), orgID, entitlement.KindText, provider, err)
		}}, string(entitlement.KeyCustomer), nil
	}
}

// keyedClient is a client on an org's own key: a rejected key is reported so
// it is marked invalid, and a failure is never retried on the server's keys.
type keyedClient struct {
	llm.Client
	onErr func(error)
}

func (c *keyedClient) Generate(ctx context.Context, req llm.GenerateRequest) (*llm.GenerateResponse, error) {
	resp, err := c.Client.Generate(llm.WithKeySource(ctx, "customer"), req)
	if err != nil {
		c.onErr(err)
		return resp, llm.NoFallback(llm.OnCustomerKey(err))
	}
	return resp, err
}

// imageAccess is service.ImageAccess over the entitlement check.
type imageAccess struct {
	svc    *entitlement.Service
	router *imagegen.Router
}

func (a imageAccess) Gate(ctx context.Context, orgID uuid.UUID, provider, modelName string) (imagegen.Client, string, error) {
	d, err := a.svc.Gate(ctx, orgID, entitlement.KindImage, provider, modelName)
	if err != nil {
		return nil, "", err
	}
	if provider == imagegen.ProviderClaudeArt {
		return a.claudeArt(ctx, orgID, d)
	}
	if d.KeySource != entitlement.KeyCustomer {
		return nil, string(entitlement.KeyPlatform), nil
	}
	c, err := a.router.KeyedClient(provider, d.APIKey)
	if err != nil {
		return nil, "", err
	}
	return a.marking(ctx, orgID, provider, c), string(entitlement.KeyCustomer), nil
}

// claudeArt builds Claude-directed art for one call. Claude directs on the
// key d chose; each renderer paints on the key its own provider's access
// allows (the org's, or the server's in subscription mode), and a renderer
// the org may not use is left out, so the picture never lands on a key the
// org did not choose.
func (a imageAccess) claudeArt(ctx context.Context, orgID uuid.UUID, d entitlement.Decision) (imagegen.Client, string, error) {
	var renderers []imagegen.Client
	var refused error
	for _, name := range a.router.ClaudeArtRenderers() {
		rd, err := a.svc.Gate(ctx, orgID, entitlement.KindImage, name, "")
		switch {
		case err != nil:
			if refused == nil {
				refused = err
			}
		case rd.KeySource == entitlement.KeyCustomer:
			if c, err := a.router.KeyedClient(name, rd.APIKey); err == nil {
				renderers = append(renderers, a.marking(ctx, orgID, name, c))
			}
		default:
			if c, ok := a.router.Client(name); ok {
				renderers = append(renderers, c)
			}
		}
	}
	if len(renderers) == 0 && refused != nil {
		return nil, "", refused
	}
	var director llm.Client
	source := string(entitlement.KeyPlatform)
	if d.KeySource == entitlement.KeyCustomer {
		director = &keyedClient{
			Client: llmbench.Lazy(llm.NewClaudeClient("", d.APIKey, a.router.OrgClaudeModel())),
			onErr: func(err error) {
				a.svc.KeyFailed(context.WithoutCancel(ctx), orgID, entitlement.KindText, "claude", err)
			},
		}
		source = string(entitlement.KeyCustomer)
	}
	c, err := a.router.ClaudeArt(director, a.router.OrgClaudeModel(), renderers)
	if err != nil {
		return nil, "", err
	}
	return c, source, nil
}

// marking wraps an image client on an org's key: a rejected key is marked
// invalid for its own provider.
func (a imageAccess) marking(ctx context.Context, orgID uuid.UUID, provider string, c imagegen.Client) imagegen.Client {
	return &markingImageClient{Client: c, onErr: func(err error) {
		a.svc.KeyFailed(context.WithoutCancel(ctx), orgID, entitlement.KindImage, provider, err)
	}}
}

type markingImageClient struct {
	imagegen.Client
	onErr func(error)
}

func (c *markingImageClient) Generate(ctx context.Context, req imagegen.GenerateRequest) (*imagegen.GenerateResponse, error) {
	resp, err := c.Client.Generate(ctx, req)
	if err != nil {
		c.onErr(err)
	}
	return resp, err
}

// DefaultModel and Letters forward what the router and Claude art ask of a
// client, which embedding the interface would hide.
func (c *markingImageClient) DefaultModel() string {
	if d, ok := c.Client.(interface{ DefaultModel() string }); ok {
		return d.DefaultModel()
	}
	return ""
}

func (c *markingImageClient) Letters(need imagegen.TextNeed) bool {
	if l, ok := c.Client.(interface{ Letters(imagegen.TextNeed) bool }); ok {
		return l.Letters(need)
	}
	return imagegen.Letters(c.Client.Provider(), c.DefaultModel(), need)
}

// Failed is a no-op: clients on an org's key mark their own key (marking).
func (a imageAccess) Failed(context.Context, uuid.UUID, string, error) {}

// FallbackOK reports whether a failed image call may be retried on
// provider's server client for this org.
func (a imageAccess) FallbackOK(ctx context.Context, orgID uuid.UUID, provider string) bool {
	return a.svc.PlatformFallbackOK(ctx, orgID, entitlement.KindImage, provider)
}

// keyTester makes one cheap call with an org's key: a 16-token prompt for the
// text providers, the credits endpoint for FLUX (BFL).
func keyTester(cfg *config.Config) func(ctx context.Context, account, apiKey, modelName string) error {
	defaults := map[string]string{
		"claude": nonBedrock(append([]string{cfg.ClaudeDefaultModel}, cfg.ClaudeModels...)),
		"openai": cfg.OpenAIDefaultModel,
		"gemini": cfg.GeminiDefaultModel,
		"grok":   cfg.GrokDefaultModel,
	}
	return func(ctx context.Context, account, apiKey, modelName string) error {
		if account == "flux" {
			return testBFLKey(ctx, apiKey)
		}
		if modelName == "" {
			modelName = defaults[account]
		}
		if modelName == "" && account != "claude" {
			return errors.New("no default model to test with: name one")
		}
		res := orgroute.Test(ctx, model.LLMProviderConfig{
			ProviderType: account, APIKey: apiKey, DefaultModel: modelName,
		}, "")
		if !res.OK {
			return errors.New(res.Error)
		}
		return nil
	}
}

// nonBedrock picks the first model id an Anthropic key can call ("" lets the
// Claude client use its default): prod's ids are Bedrock inference profiles.
func nonBedrock(models []string) string {
	for _, m := range models {
		if m = strings.TrimSpace(m); m != "" && !strings.Contains(m, "anthropic.") {
			return m
		}
	}
	return ""
}

// testBFLKey reads the account's credits: free, and a bad key answers 401/403.
func testBFLKey(ctx context.Context, apiKey string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.bfl.ai/v1/credits", nil)
	if err != nil {
		return err
	}
	req.Header.Set("x-key", apiKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("flux: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 == 2 {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
	return fmt.Errorf("flux: status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
}

// accessEmbedder puts embeddings (knowledge ingestion, long-term memory)
// through the model-access check: on the org's own OpenAI key when it chose
// that, refused when that key is missing or rejected, never silently on ours.
type accessEmbedder struct {
	llm.Embedder
	svc      *entitlement.Service
	provider string
}

func (e *accessEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	orgID, _ := orgroute.OrgFromContext(ctx)
	modelName := ""
	if oe, ok := e.Embedder.(*llm.OpenAIEmbedder); ok {
		modelName = oe.Model
	}
	d, err := e.svc.Gate(ctx, orgID, entitlement.KindText, e.provider, modelName)
	if err != nil {
		return nil, err
	}
	if d.KeySource != entitlement.KeyCustomer {
		return e.Embedder.Embed(ctx, texts)
	}
	oe, ok := e.Embedder.(*llm.OpenAIEmbedder)
	if !ok {
		return nil, fmt.Errorf("embeddings: %s cannot run on an organization's own key", e.provider)
	}
	// The same model, so vectors stay comparable with the ones already stored.
	own := llm.NewOpenAIEmbedder("", d.APIKey, oe.Model, oe.Dimensions())
	vecs, err := own.Embed(ctx, texts)
	if err != nil {
		e.svc.KeyFailed(context.WithoutCancel(ctx), orgID, entitlement.KindText, e.provider, err)
	}
	return vecs, err
}

// modelCatalog lists the models alternatives are chosen from: the text
// models of every registered provider (embedding-only models and providers
// whose list could not be read left out), and the image models that can run
// now.
func modelCatalog(text *llm.Router, images *imagegen.Router) handler.ModelCatalog {
	return func(ctx context.Context, kind entitlement.Kind) []handler.CatalogModel {
		var out []handler.CatalogModel
		if kind == entitlement.KindImage {
			for _, m := range images.ListModels(ctx) {
				if m.Available {
					out = append(out, handler.CatalogModel{Provider: m.Provider, Model: m.Name, PlatformKey: true})
				}
			}
			return out
		}
		providers := text.CachedModels()
		sort.SliceStable(providers, func(i, j int) bool { return providers[i].Provider < providers[j].Provider })
		for _, pm := range providers {
			if pm.Error != "" {
				continue
			}
			for _, m := range pm.Models {
				if m.IsEmbeddingOnly() {
					continue
				}
				out = append(out, handler.CatalogModel{Provider: pm.Provider, Model: m.Name,
					PlatformKey: text.HasPlatformKey(pm.Provider)})
			}
		}
		return out
	}
}

// gateChat puts the chat's own model (self-hosted by default) through the
// same access check as every other model: it is built outside the router, so
// the org resolver never sees it. Calls are tagged platform so they count
// toward the org's allowance.
func gateChat(inner llm.Client, svc *entitlement.Service) llm.Client {
	return &gatedClient{Client: inner, svc: svc}
}

type gatedClient struct {
	llm.Client
	svc *entitlement.Service
}

func (c *gatedClient) Generate(ctx context.Context, req llm.GenerateRequest) (*llm.GenerateResponse, error) {
	if orgID, ok := orgroute.OrgFromContext(ctx); ok {
		if _, err := c.svc.Gate(ctx, orgID, entitlement.KindText, c.Client.ProviderName(), req.Model); err != nil {
			return nil, llm.NoFallback(err)
		}
	}
	return c.Client.Generate(llm.WithKeySource(ctx, string(entitlement.KeyPlatform)), req)
}

func (c *gatedClient) SupportsTools() bool {
	tc, ok := c.Client.(llm.ToolCapableClient)
	return ok && tc.SupportsTools()
}

// imageTaskDefaults turns IMAGE_TASK_DEFAULTS into image routes.
func imageTaskDefaults(in map[string][2]string) map[string]model.ImageRoute {
	out := make(map[string]model.ImageRoute, len(in))
	for source, pm := range in {
		out[source] = model.ImageRoute{Provider: pm[0], Model: pm[1]}
	}
	return out
}
