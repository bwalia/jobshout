package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// OpenAIClient calls the OpenAI chat completions API (or any compatible
// endpoint such as LM Studio, vLLM, or Groq).
type OpenAIClient struct {
	// Name is the provider this client reports as (ProviderName); empty is
	// "openai". OpenAI-compatible providers — Mistral, xAI Grok — share this
	// client and are told apart by it in usage and benchmarks.
	Name         string
	BaseURL      string
	APIKey       string
	DefaultModel string
	httpClient   *http.Client
}

// NewOpenAIClient creates an OpenAIClient with a sensible HTTP timeout.
// baseURL should be the root URL, e.g. "https://api.openai.com".
func NewOpenAIClient(baseURL, apiKey, defaultModel string) *OpenAIClient {
	return &OpenAIClient{
		BaseURL:      baseURL,
		APIKey:       apiKey,
		DefaultModel: defaultModel,
		httpClient: &http.Client{
			Timeout: 120 * time.Second,
		},
	}
}

// NewOpenAICompatibleClient is an OpenAIClient for another provider serving the
// OpenAI chat-completions API, reporting itself as name.
func NewOpenAICompatibleClient(name, baseURL, apiKey, defaultModel string) *OpenAIClient {
	c := NewOpenAIClient(baseURL, apiKey, defaultModel)
	c.Name = name
	return c
}

func (c *OpenAIClient) ProviderName() string {
	if c.Name != "" {
		return c.Name
	}
	return "openai"
}

// ModelName is the model a call without an explicit Model will use.
func (c *OpenAIClient) ModelName() string { return c.DefaultModel }

// SupportsTools reports that this client can use native tool-calling
// (GenerateRequest.ToolDefs / GenerateResponse.ToolCalls).
func (c *OpenAIClient) SupportsTools() bool { return true }

// openAIChatRequest mirrors the OpenAI /v1/chat/completions request body.
type openAIChatRequest struct {
	Model     string          `json:"model"`
	Messages  []openAIMessage `json:"messages"`
	MaxTokens int             `json:"max_tokens,omitempty"`
	// MaxCompletionTokens replaces MaxTokens for models that refuse it
	// (OpenAI's reasoning models); it also bounds their reasoning.
	MaxCompletionTokens int          `json:"max_completion_tokens,omitempty"`
	Temperature         float64      `json:"temperature,omitempty"`
	Tools               []openAITool `json:"tools,omitempty"`
}

type openAIMessage struct {
	Role       string           `json:"role"`
	Content    string           `json:"content"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
}

// openAITool is a function definition in the /chat/completions "tools" array.
type openAITool struct {
	Type     string           `json:"type"`
	Function openAIToolSchema `json:"function"`
}

type openAIToolSchema struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

// openAIToolCall is one entry in an assistant message's tool_calls array (both
// on requests we echo back and on parsed responses).
type openAIToolCall struct {
	ID       string                 `json:"id"`
	Type     string                 `json:"type"`
	Function openAIToolCallFunction `json:"function"`
}

type openAIToolCallFunction struct {
	Name string `json:"name"`
	// Arguments is a JSON-encoded string per the OpenAI wire format.
	Arguments string `json:"arguments"`
}

type openAIChatResponse struct {
	// ID is OpenAI's ID for the completion; Model the model that served it.
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Message      openAIMessage `json:"message"`
		FinishReason string        `json:"finish_reason"`
	} `json:"choices"`
	// Pointers: a count the reply leaves out (or a missing usage object) is
	// unknown, not 0.
	Usage *struct {
		PromptTokens        *int `json:"prompt_tokens"`
		CompletionTokens    *int `json:"completion_tokens"`
		TotalTokens         *int `json:"total_tokens"`
		PromptTokensDetails *struct {
			CachedTokens *int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
		CompletionTokensDetails *struct {
			ReasoningTokens *int `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

func (c *OpenAIClient) Generate(ctx context.Context, req GenerateRequest) (*GenerateResponse, error) {
	model := req.Model
	if model == "" {
		model = c.DefaultModel
	}

	msgs := make([]openAIMessage, len(req.Messages))
	for i, m := range req.Messages {
		om := openAIMessage{Role: m.Role, Content: m.Content, ToolCallID: m.ToolCallID}
		for _, tc := range m.ToolCalls {
			args, _ := json.Marshal(tc.Arguments)
			om.ToolCalls = append(om.ToolCalls, openAIToolCall{
				ID:       tc.ID,
				Type:     "function",
				Function: openAIToolCallFunction{Name: tc.Name, Arguments: string(args)},
			})
		}
		msgs[i] = om
	}

	name := c.ProviderName()
	body := openAIChatRequest{Model: model, Messages: msgs}
	if req.MaxTokens > 0 {
		body.MaxTokens = req.MaxTokens
		if refused(name, model, "max_completion_tokens") {
			body.MaxTokens, body.MaxCompletionTokens = 0, max(req.MaxTokens, minThinkingTokens)
		}
	}
	if !refused(name, model, "temperature") {
		body.Temperature = resolvedTemperature(req)
	}

	// Native tool-calling: advertise function definitions when provided.
	for _, td := range req.ToolDefs {
		body.Tools = append(body.Tools, openAITool{
			Type: "function",
			Function: openAIToolSchema{
				Name:        td.Name,
				Description: td.Description,
				Parameters:  td.Parameters,
			},
		})
	}

	rawBody, err := c.post(ctx, &body)
	if err != nil {
		return nil, err
	}

	var chatResp openAIChatResponse
	if err := json.Unmarshal(rawBody, &chatResp); err != nil {
		return nil, fmt.Errorf("openai: decode response: %w", err)
	}
	usage := openAIUsage(chatResp)
	// Noted before the reply is judged, so an error reply still records what
	// it reported.
	noteReply(ctx, chatResp.Model, chatResp.ID, usage)

	if chatResp.Error != nil {
		return nil, fmt.Errorf("openai: API error (%s): %s", chatResp.Error.Type, chatResp.Error.Message)
	}

	if len(chatResp.Choices) == 0 {
		return nil, fmt.Errorf("openai: response contained no choices")
	}

	choice := chatResp.Choices[0]

	// Parse any native tool calls. Arguments arrive as a JSON-encoded string.
	var toolCalls []ToolCall
	for _, tc := range choice.Message.ToolCalls {
		args := map[string]any{}
		if tc.Function.Arguments != "" {
			_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
		}
		toolCalls = append(toolCalls, ToolCall{
			ID:        tc.ID,
			Name:      tc.Function.Name,
			Arguments: args,
		})
	}

	return &GenerateResponse{
		Content:       choice.Message.Content,
		FinishReason:  choice.FinishReason,
		Model:         model,
		InputTokens:   intOr(usage.InputTokens),
		OutputTokens:  intOr(usage.OutputTokens),
		ToolCalls:     toolCalls,
		ProviderModel: chatResp.Model,
		RequestID:     chatResp.ID,
		Usage:         usage,
	}, nil
}

// openAIUsage maps the reply's usage object as reported.
func openAIUsage(r openAIChatResponse) Usage {
	if r.Usage == nil {
		return Usage{}
	}
	u := Usage{
		InputTokens:  r.Usage.PromptTokens,
		OutputTokens: r.Usage.CompletionTokens,
		TotalTokens:  r.Usage.TotalTokens,
	}
	// OpenAI's prompt_tokens already include the cached ones.
	if d := r.Usage.PromptTokensDetails; d != nil {
		u.CachedInputTokens = d.CachedTokens
	}
	if d := r.Usage.CompletionTokensDetails; d != nil {
		u.ReasoningTokens = d.ReasoningTokens
	}
	return u
}

// post sends body, adjusting it to what the model accepts when a 400 names a
// parameter it refuses (see refusedParams). Each adjustment clears the field it
// fixes, so this sends at most three requests.
func (c *OpenAIClient) post(ctx context.Context, body *openAIChatRequest) ([]byte, error) {
	name := c.ProviderName()
	for {
		status, raw, err := c.send(ctx, body)
		switch {
		case err == nil:
			return raw, nil
		// The refusal of max_tokens names its replacement.
		case body.MaxTokens > 0 && refuses(name, body.Model, status, raw, "max_completion_tokens"):
			body.MaxTokens, body.MaxCompletionTokens = 0, max(body.MaxTokens, minThinkingTokens)
		case body.Temperature > 0 && refuses(name, body.Model, status, raw, "temperature"):
			body.Temperature = 0
		default:
			return nil, err
		}
	}
}

// send makes one chat-completions request. A non-200 is an error that still
// returns the status and body, for post to inspect.
func (c *OpenAIClient) send(ctx context.Context, body *openAIChatRequest) (int, []byte, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return 0, nil, fmt.Errorf("openai: marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return 0, nil, fmt.Errorf("openai: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.APIKey)
	}

	attempt := beginAttempt(ctx)
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		err = fmt.Errorf("openai: HTTP error: %w", err)
		attempt.end(err)
		return 0, nil, err
	}
	defer resp.Body.Close()
	attempt.response(resp)

	rawBody, err := io.ReadAll(resp.Body)
	if err != nil {
		err = fmt.Errorf("openai: read response body: %w", err)
		attempt.end(err)
		return resp.StatusCode, nil, err
	}

	if resp.StatusCode != http.StatusOK {
		// Classified like Claude and Gemini, so a rate limit, an exhausted
		// quota and a rejected key can each be told apart.
		msg := string(rawBody)
		if len(msg) > 500 {
			msg = msg[:500]
		}
		err := &ProviderError{Provider: c.ProviderName(), Kind: kindForStatus(resp.StatusCode),
			Status: resp.StatusCode, Message: msg, RetryAfter: retryAfterHeader(resp.Header)}
		attempt.end(err)
		return resp.StatusCode, rawBody, err
	}
	attempt.end(nil)
	return resp.StatusCode, rawBody, nil
}
