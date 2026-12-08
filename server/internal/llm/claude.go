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

// ClaudeClient calls the Anthropic Messages API.
type ClaudeClient struct {
	BaseURL      string
	APIKey       string
	DefaultModel string
	httpClient   *http.Client
	// name is the provider this client is registered as ("claude", or
	// "bedrock" for Claude on AWS Bedrock). Empty means "claude".
	name string
}

// NewClaudeClient creates a ClaudeClient with a sensible HTTP timeout.
func NewClaudeClient(baseURL, apiKey, defaultModel string) *ClaudeClient {
	if baseURL == "" {
		baseURL = "https://api.anthropic.com"
	}
	if defaultModel == "" {
		defaultModel = "claude-sonnet-5-5"
	}
	return &ClaudeClient{
		BaseURL:      baseURL,
		APIKey:       apiKey,
		DefaultModel: defaultModel,
		httpClient: &http.Client{
			Timeout: 180 * time.Second,
		},
	}
}

func (c *ClaudeClient) ProviderName() string {
	if c.name != "" {
		return c.name
	}
	return "claude"
}

// WithName registers the client under another provider name, so access
// rules, limits and usage see it as its own provider (Claude on Bedrock).
func (c *ClaudeClient) WithName(name string) *ClaudeClient {
	c.name = name
	return c
}

// ModelName is the model a call without an explicit Model will use.
func (c *ClaudeClient) ModelName() string { return c.DefaultModel }

// SupportsTools reports that this client can use native tool-calling
// (GenerateRequest.ToolDefs / GenerateResponse.ToolCalls).
func (c *ClaudeClient) SupportsTools() bool { return true }

// claudeRequest mirrors the Anthropic /v1/messages request body.
type claudeRequest struct {
	Model       string          `json:"model"`
	MaxTokens   int             `json:"max_tokens"`
	Temperature *float64        `json:"temperature,omitempty"`
	System      string          `json:"system,omitempty"`
	Messages    []claudeMessage `json:"messages"`
	Tools       []claudeTool    `json:"tools,omitempty"`
}

// claudeMessage's Content is either a plain string or an array of content
// blocks (text / tool_use / tool_result) — hence the any type.
type claudeMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

// claudeTool is a function definition in the Anthropic "tools" array.
type claudeTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema"`
}

type claudeResponse struct {
	ID string `json:"id"`
	// Model is the model that served the call.
	Model   string `json:"model"`
	Type    string `json:"type"`
	Role    string `json:"role"`
	Content []struct {
		Type  string          `json:"type"`
		Text  string          `json:"text"`
		ID    string          `json:"id"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	} `json:"content"`
	StopReason string `json:"stop_reason"`
	// Pointers: a count the reply leaves out is unknown, not 0. Anthropic
	// reports no total.
	Usage *struct {
		InputTokens              *int `json:"input_tokens"`
		OutputTokens             *int `json:"output_tokens"`
		CacheReadInputTokens     *int `json:"cache_read_input_tokens"`
		CacheCreationInputTokens *int `json:"cache_creation_input_tokens"`
	} `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

func (c *ClaudeClient) Generate(ctx context.Context, req GenerateRequest) (*GenerateResponse, error) {
	model := req.Model
	if model == "" {
		model = c.DefaultModel
	}

	// Current Claude models think by default (some cannot be told not to), and
	// thinking spends from max_tokens.
	maxTokens := max(req.MaxTokens, minThinkingTokens)

	// Separate system message from conversation messages, translating any
	// native tool-calling fields into Anthropic content blocks.
	var systemPrompt string
	msgs := make([]claudeMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		switch {
		case m.Role == RoleSystem:
			systemPrompt = m.Content
		case m.Role == RoleTool:
			// A tool result becomes a user message with a tool_result block.
			msgs = append(msgs, claudeMessage{
				Role: RoleUser,
				Content: []any{map[string]any{
					"type":        "tool_result",
					"tool_use_id": m.ToolCallID,
					"content":     m.Content,
				}},
			})
		case len(m.ToolCalls) > 0:
			// An assistant turn that requested tools: optional text + tool_use blocks.
			blocks := make([]any, 0, len(m.ToolCalls)+1)
			if m.Content != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
			}
			for _, tc := range m.ToolCalls {
				input := tc.Arguments
				if input == nil {
					input = map[string]any{}
				}
				blocks = append(blocks, map[string]any{
					"type":  "tool_use",
					"id":    tc.ID,
					"name":  tc.Name,
					"input": input,
				})
			}
			msgs = append(msgs, claudeMessage{Role: m.Role, Content: blocks})
		default:
			msgs = append(msgs, claudeMessage{Role: m.Role, Content: m.Content})
		}
	}

	body := claudeRequest{
		Model:     model,
		MaxTokens: maxTokens,
		System:    systemPrompt,
		Messages:  msgs,
	}
	if t := resolvedTemperature(req); t > 0 && !refused("claude", model, "temperature") {
		body.Temperature = &t
	}

	// Native tool-calling: advertise function definitions when provided.
	for _, td := range req.ToolDefs {
		schema := td.Parameters
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		body.Tools = append(body.Tools, claudeTool{
			Name:        td.Name,
			Description: td.Description,
			InputSchema: schema,
		})
	}

	rawBody, err := c.post(ctx, &body)
	if err != nil {
		return nil, err
	}

	var chatResp claudeResponse
	if err := json.Unmarshal(rawBody, &chatResp); err != nil {
		return nil, fmt.Errorf("claude: decode response: %w", err)
	}
	var usage Usage
	if chatResp.Usage != nil {
		usage = claudeUsage(chatResp.Usage.InputTokens, chatResp.Usage.OutputTokens,
			chatResp.Usage.CacheReadInputTokens, chatResp.Usage.CacheCreationInputTokens)
	}
	// Noted before the reply is judged, so an error reply still records what
	// it reported.
	noteReply(ctx, chatResp.Model, chatResp.ID, usage)

	if chatResp.Error != nil {
		return nil, fmt.Errorf("claude: API error (%s): %s", chatResp.Error.Type, chatResp.Error.Message)
	}

	// Concatenate text blocks; collect any tool_use blocks as native tool calls.
	var content string
	var toolCalls []ToolCall
	for _, block := range chatResp.Content {
		switch block.Type {
		case "text":
			content += block.Text
		case "tool_use":
			args := map[string]any{}
			if len(block.Input) > 0 {
				_ = json.Unmarshal(block.Input, &args)
			}
			toolCalls = append(toolCalls, ToolCall{
				ID:        block.ID,
				Name:      block.Name,
				Arguments: args,
			})
		}
	}

	return &GenerateResponse{
		Content:       content,
		FinishReason:  chatResp.StopReason,
		Model:         model,
		InputTokens:   intOr(usage.InputTokens),
		OutputTokens:  intOr(usage.OutputTokens),
		ToolCalls:     toolCalls,
		ProviderModel: chatResp.Model,
		RequestID:     chatResp.ID,
		Usage:         usage,
	}, nil
}

// post sends body, once more without temperature if the model refuses one
// (see refusedParams).
func (c *ClaudeClient) post(ctx context.Context, body *claudeRequest) ([]byte, error) {
	for {
		status, raw, err := c.send(ctx, body)
		if err != nil && body.Temperature != nil && refuses("claude", body.Model, status, raw, "temperature") {
			body.Temperature = nil
			continue
		}
		return raw, err
	}
}

// send makes one /v1/messages request. A non-200 is an error that still
// returns the status and body, for post to inspect.
func (c *ClaudeClient) send(ctx context.Context, body *claudeRequest) (int, []byte, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return 0, nil, fmt.Errorf("claude: marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/messages", bytes.NewReader(payload))
	if err != nil {
		return 0, nil, fmt.Errorf("claude: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-api-key", c.APIKey)
	httpReq.Header.Set("anthropic-version", "2023-06-01")

	attempt := beginAttempt(ctx)
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		err = fmt.Errorf("claude: HTTP error: %w", err)
		attempt.end(err)
		return 0, nil, err
	}
	defer resp.Body.Close()
	attempt.response(resp)

	rawBody, err := io.ReadAll(resp.Body)
	if err != nil {
		err = fmt.Errorf("claude: read response body: %w", err)
		attempt.end(err)
		return resp.StatusCode, nil, err
	}

	if resp.StatusCode != http.StatusOK {
		// Classified, so a throttled or unavailable Claude (Bedrock throttles
		// often) falls back like the other hosted providers do.
		msg := string(rawBody)
		if len(msg) > 500 {
			msg = msg[:500]
		}
		err := &ProviderError{Provider: "claude", Kind: kindForStatus(resp.StatusCode), Status: resp.StatusCode,
			Message: msg, RetryAfter: retryAfterHeader(resp.Header)}
		attempt.end(err)
		return resp.StatusCode, rawBody, err
	}
	attempt.end(nil)
	return resp.StatusCode, rawBody, nil
}

// claudeUsage maps Anthropic's usage. Anthropic's input_tokens leave out the
// tokens read from or written to the prompt cache; Usage.InputTokens is the
// whole prompt, so those are added back in and also kept apart for pricing.
func claudeUsage(in, out, cacheRead, cacheWrite *int) Usage {
	u := Usage{OutputTokens: out, CachedInputTokens: cacheRead, CacheWriteTokens: cacheWrite}
	if in != nil {
		total := *in + intOr(cacheRead) + intOr(cacheWrite)
		u.InputTokens = &total
	}
	return u
}
