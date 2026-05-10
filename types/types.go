package types

import (
	"bytes"
	"encoding/json"
	"fmt"
)

type Provider string

const (
	ProviderOllama Provider = "ollama"
	ProviderClaude Provider = "claude"
	ProviderCodex  Provider = "codex"
	ProviderGemini Provider = "gemini"
)

type Complexity string

const (
	ComplexitySimple  Complexity = "simple"
	ComplexityMedium  Complexity = "medium"
	ComplexityComplex Complexity = "complex"
)

type ClassifierResult struct {
	Provider   Provider   `json:"provider"`
	Model      string     `json:"model,omitempty"`
	Complexity Complexity `json:"complexity"`
	Reason     string     `json:"reason"`
	Confidence float64    `json:"confidence"`
}

type RoutingDecision struct {
	Provider       Provider
	Model          string
	Reason         string
	Weight         float64
	RecentTokens   int
	CandidateCount int
}

type TokenUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	TotalTokens  int `json:"total_tokens"`
}

type ContentPart struct {
	Type     string                 `json:"type"`
	Text     string                 `json:"text,omitempty"`
	ImageURL map[string]interface{} `json:"image_url,omitempty"`
}

type MessageContent struct {
	String *string
	Parts  []ContentPart
}

func (c *MessageContent) UnmarshalJSON(data []byte) error {
	if bytes.Equal(data, []byte("null")) {
		*c = MessageContent{}
		return nil
	}

	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		c.String = &s
		c.Parts = nil
		return nil
	}

	var parts []ContentPart
	if err := json.Unmarshal(data, &parts); err == nil {
		c.String = nil
		c.Parts = parts
		return nil
	}

	return fmt.Errorf("message content must be string, null, or array")
}

func (c MessageContent) MarshalJSON() ([]byte, error) {
	if c.String != nil {
		return json.Marshal(*c.String)
	}
	if c.Parts != nil {
		return json.Marshal(c.Parts)
	}
	return []byte("null"), nil
}

func (c MessageContent) Text() string {
	if c.String != nil {
		return *c.String
	}
	var out string
	for _, part := range c.Parts {
		if part.Type == "text" {
			out += part.Text
		}
	}
	return out
}

type Message struct {
	Role    string         `json:"role"`
	Content MessageContent `json:"content"`
}

type ChatCompletionRequest struct {
	Model       string          `json:"model"`
	Messages    []Message       `json:"messages"`
	Stream      *bool           `json:"stream,omitempty"`
	Temperature *float64        `json:"temperature,omitempty"`
	MaxTokens   *int            `json:"max_tokens,omitempty"`
	Tools       json.RawMessage `json:"tools,omitempty"`
	ToolChoice  json.RawMessage `json:"tool_choice,omitempty"`
	Stop        json.RawMessage `json:"stop,omitempty"`
}
