package intent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/profause/kupapaybot/pkg/config"
	"github.com/profause/kupapaybot/pkg/httpclient"
)

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model          string          `json:"model"`
	Temperature    float64         `json:"temperature"`
	MaxTokens      int             `json:"max_tokens"`
	Messages       []chatMessage   `json:"messages"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
}

type responseFormat struct {
	Type       string      `json:"type"`
	JSONSchema *jsonSchema `json:"json_schema,omitempty"`
}

type jsonSchema struct {
	Name   string         `json:"name"`
	Strict bool           `json:"strict"`
	Schema map[string]any `json:"schema"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

type modelClient struct {
	http  *httpclient.Client
	model string
	// maxTokens is a hard ceiling: the classifier must never write an essay.
	maxTokens int
}

func newModelClient(cfg *config.Config) (*modelClient, error) {
	httpClient, err := httpclient.New(
		httpclient.WithBaseURL(strings.TrimRight(cfg.AI.BaseURL, "/")),
		httpclient.WithTimeout(time.Duration(cfg.AI.Timeout)*time.Second),
		httpclient.WithUserAgent("kupapaybot/1.0"),
	)
	if err != nil {
		return nil, fmt.Errorf("init intent model client: %w", err)
	}

	maxTokens := cfg.AI.MaxOutputTokens
	if maxTokens < 1 {
		maxTokens = 400
	}
	return &modelClient{http: httpClient, model: cfg.AI.Model, maxTokens: maxTokens}, nil
}

func (c *modelClient) classify(ctx context.Context, request Request, apiKey string) (*Classification, error) {
	body := chatRequest{
		Model:       c.model,
		Temperature: 0,
		MaxTokens:   c.maxTokens,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt(request)},
			{Role: "user", Content: userPrompt(request)},
		},
		ResponseFormat: &responseFormat{
			Type: "json_schema",
			JSONSchema: &jsonSchema{
				Name:   "kupapay_intent",
				Strict: true,
				Schema: classificationSchema(request.Allowed),
			},
		},
	}

	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode intent request: %w", err)
	}

	resp, err := c.http.Post(ctx, "/chat/completions",
		httpclient.Body(raw),
		httpclient.Header("Content-Type", "application/json"),
		httpclient.Header("Authorization", "Bearer "+apiKey),
	)
	if err != nil {
		return nil, fmt.Errorf("classify intent: %w", err)
	}
	if !resp.IsSuccess() {
		return nil, fmt.Errorf("classify intent: model returned status %d", resp.StatusCode)
	}

	var decoded chatResponse
	if err := resp.JSON(&decoded); err != nil {
		return nil, fmt.Errorf("decode intent response: %w", err)
	}
	if decoded.Error != nil {
		return nil, fmt.Errorf("classify intent: %s", decoded.Error.Message)
	}
	if len(decoded.Choices) == 0 {
		return nil, errors.New("classify intent: model returned no choices")
	}

	content := strings.TrimSpace(decoded.Choices[0].Message.Content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")

	var classification Classification
	if err := json.Unmarshal([]byte(strings.TrimSpace(content)), &classification); err != nil {
		return nil, fmt.Errorf("decode classification: %w", err)
	}
	return &classification, nil
}
