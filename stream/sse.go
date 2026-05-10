package stream

import (
	"encoding/json"
	"fmt"
	"github.com/sasin91/penny/types"
	"net/http"
)

type Writer struct {
	w           http.ResponseWriter
	flusher     http.Flusher
	outputChars int
	usage       types.TokenUsage
	usageSource string
	hadError    bool
}

func NewWriter(w http.ResponseWriter) *Writer {
	flusher, _ := w.(http.Flusher)
	return &Writer{w: w, flusher: flusher}
}

func (s *Writer) writeData(value interface{}) error {
	var payload []byte
	var err error
	if text, ok := value.(string); ok && text == "[DONE]" {
		payload = []byte("[DONE]")
	} else {
		payload, err = json.Marshal(value)
		if err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintf(s.w, "data: %s\n\n", payload); err != nil {
		return err
	}
	if s.flusher != nil {
		s.flusher.Flush()
	}
	return nil
}

func (s *Writer) WriteRawData(payload string) error {
	s.observeRawPayload(payload)
	if _, err := fmt.Fprintf(s.w, "data: %s\n\n", payload); err != nil {
		return err
	}
	if s.flusher != nil {
		s.flusher.Flush()
	}
	return nil
}

func (s *Writer) WriteChunk(content string) error {
	s.outputChars += len(content)
	return s.writeData(map[string]interface{}{
		"id":     "chatcmpl-penny",
		"object": "chat.completion.chunk",
		"choices": []map[string]interface{}{
			{"delta": map[string]string{"content": content}, "index": 0},
		},
	})
}

func (s *Writer) WriteError(provider string, err error) error {
	s.hadError = true
	return s.writeData(map[string]interface{}{
		"error": map[string]string{
			"message": fmt.Sprintf("%s stream error: %s", provider, err.Error()),
			"type":    "stream_error",
		},
	})
}

func (s *Writer) Fail(provider string, err error) {
	_ = s.WriteError(provider, err)
	_ = s.Done()
}

func (s *Writer) Done() error {
	return s.writeData("[DONE]")
}

func (s *Writer) ObserveUsage(usage types.TokenUsage, source string) {
	if usage.TotalTokens == 0 {
		usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	}
	if usage.TotalTokens == 0 {
		return
	}
	s.usage = usage
	s.usageSource = source
}

func (s *Writer) Usage(inputEstimate int) (types.TokenUsage, string) {
	if s.usage.TotalTokens > 0 {
		usage := s.usage
		if usage.InputTokens == 0 {
			usage.InputTokens = inputEstimate
		}
		if usage.TotalTokens == 0 {
			usage.TotalTokens = usage.InputTokens + usage.OutputTokens
		}
		return usage, stringFallback(s.usageSource, "stream")
	}

	outputEstimate := s.outputChars / 4
	if s.outputChars > 0 && outputEstimate == 0 {
		outputEstimate = 1
	}
	return types.TokenUsage{
		InputTokens:  inputEstimate,
		OutputTokens: outputEstimate,
		TotalTokens:  inputEstimate + outputEstimate,
	}, "estimate"
}

func (s *Writer) HadError() bool {
	return s.hadError
}

func (s *Writer) observeRawPayload(payload string) {
	var event map[string]interface{}
	if err := json.Unmarshal([]byte(payload), &event); err != nil {
		return
	}
	if usage, ok := tokenUsageFromMap(event); ok {
		s.ObserveUsage(usage, "openai-compatible")
	}
	s.outputChars += deltaContentChars(event)
}

func tokenUsageFromMap(event map[string]interface{}) (types.TokenUsage, bool) {
	rawUsage, ok := event["usage"].(map[string]interface{})
	if !ok {
		return types.TokenUsage{}, false
	}
	usage := types.TokenUsage{
		InputTokens:  intField(rawUsage, "prompt_tokens", "input_tokens"),
		OutputTokens: intField(rawUsage, "completion_tokens", "output_tokens"),
		TotalTokens:  intField(rawUsage, "total_tokens"),
	}
	if usage.TotalTokens == 0 {
		usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	}
	return usage, usage.TotalTokens > 0
}

func deltaContentChars(event map[string]interface{}) int {
	choices, ok := event["choices"].([]interface{})
	if !ok {
		return 0
	}
	total := 0
	for _, rawChoice := range choices {
		choice, _ := rawChoice.(map[string]interface{})
		delta, _ := choice["delta"].(map[string]interface{})
		if content, ok := delta["content"].(string); ok {
			total += len(content)
		}
	}
	return total
}

func intField(values map[string]interface{}, keys ...string) int {
	for _, key := range keys {
		switch value := values[key].(type) {
		case float64:
			return int(value)
		case int:
			return value
		case json.Number:
			n, _ := value.Int64()
			return int(n)
		}
	}
	return 0
}

func stringFallback(value, defaultValue string) string {
	if value != "" {
		return value
	}
	return defaultValue
}
