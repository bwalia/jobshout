package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/config"
	"github.com/jobshout/server/internal/entitlement"
	"github.com/jobshout/server/internal/imagegen"
	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/orgroute"
)

// textAccess is orgroute's Options.Access: built-in text calls go through
// the entitlement check, and run on the org's own key when it chose that.
func textAccess(svc *entitlement.Service, decorate func(llm.Client) llm.Client) orgroute.AccessFunc {
	return func(ctx context.Context, orgID uuid.UUID, provider, modelName string) (llm.Client, string, error) {
		d, err := svc.Gate(ctx, orgID, entitlement.KindText, provider, modelName)
		if err != nil {
			return nil, "", err
		}
		if d.KeySource != entitlement.KeyCustomer {
			return nil, string(entitlement.KeyPlatform), nil
		}
		c, err := orgroute.BuildClient(model.LLMProviderConfig{
			ProviderType: provider, APIKey: d.APIKey, DefaultModel: modelName,
		})
		if err != nil {
			return nil, "", fmt.Errorf("your %s key: %w", provider, err)
		}
		return &keyedClient{Client: decorate(c), onErr: func(err error) {
			svc.KeyFailed(context.WithoutCancel(ctx), orgID, entitlement.KindText, provider, err)
		}}, string(entitlement.KeyCustomer), nil
	}
}

// keyedClient is a client on an org's own key: a rejected key is reported so
// it is marked invalid.
type keyedClient struct {
	llm.Client
	onErr func(error)
}

func (c *keyedClient) Generate(ctx context.Context, req llm.GenerateRequest) (*llm.GenerateResponse, error) {
	resp, err := c.Client.Generate(ctx, req)
	if err != nil {
		c.onErr(err)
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
	if d.KeySource != entitlement.KeyCustomer {
		return nil, string(entitlement.KeyPlatform), nil
	}
	c, err := a.router.KeyedClient(provider, d.APIKey)
	if err != nil {
		return nil, "", err
	}
	return c, string(entitlement.KeyCustomer), nil
}

func (a imageAccess) Failed(ctx context.Context, orgID uuid.UUID, provider string, err error) {
	a.svc.KeyFailed(ctx, orgID, entitlement.KindImage, provider, err)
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
