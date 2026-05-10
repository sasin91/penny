package classifier

import (
	"context"
	"encoding/json"
	"github.com/sasin91/penny/metrics"
	"github.com/sasin91/penny/runtime"
	"github.com/sasin91/penny/types"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClassifyHintOverride(t *testing.T) {
	content := "@claude explain recursion"
	messages := []types.Message{{Role: "user", Content: types.MessageContent{String: &content}}}

	result := Classify(context.Background(), messages, "phi3:mini", nil, nil)

	if result.Provider != types.ProviderClaude {
		t.Fatalf("provider = %s, want %s", result.Provider, types.ProviderClaude)
	}
	if result.Confidence != 1.0 {
		t.Fatalf("confidence = %v, want 1.0", result.Confidence)
	}
	if got := *messages[0].Content.String; got != "explain recursion" {
		t.Fatalf("message = %q, want hint stripped", got)
	}
}

func TestClassifyOllamaModelHintOverride(t *testing.T) {
	content := "@qwen3:4b can you see the cwd?"
	messages := []types.Message{{Role: "user", Content: types.MessageContent{String: &content}}}

	result := Classify(context.Background(), messages, "phi3:mini", nil, nil)

	if result.Provider != types.ProviderOllama || result.Model != "qwen3:4b" {
		t.Fatalf("result = %+v, want ollama/qwen3:4b", result)
	}
	if result.Reason != HintOverrideReason || result.Confidence != 1.0 {
		t.Fatalf("result = %+v, want hint override confidence 1.0", result)
	}
	if got := *messages[0].Content.String; got != "can you see the cwd?" {
		t.Fatalf("message = %q, want hint stripped", got)
	}
}

func TestClassifyOllamaPrefixedModelHintOverride(t *testing.T) {
	content := "@ollama:qwen3:4b can you see the cwd?"
	messages := []types.Message{{Role: "user", Content: types.MessageContent{String: &content}}}

	result := Classify(context.Background(), messages, "phi3:mini", nil, nil)

	if result.Provider != types.ProviderOllama || result.Model != "qwen3:4b" {
		t.Fatalf("result = %+v, want ollama/qwen3:4b", result)
	}
	if got := *messages[0].Content.String; got != "can you see the cwd?" {
		t.Fatalf("message = %q, want hint stripped", got)
	}
}

func TestClassifyHintOverrideUsesLatestUserMessage(t *testing.T) {
	first := "@claude old request"
	second := "@codex implement this"
	messages := []types.Message{
		{Role: "user", Content: types.MessageContent{String: &first}},
		{Role: "assistant", Content: types.MessageContent{}},
		{Role: "user", Content: types.MessageContent{String: &second}},
	}

	result := Classify(context.Background(), messages, "phi3:mini", nil, nil)

	if result.Provider != types.ProviderCodex {
		t.Fatalf("provider = %s, want %s", result.Provider, types.ProviderCodex)
	}
	if got := *messages[0].Content.String; got != "@claude old request" {
		t.Fatalf("first message = %q, want unchanged", got)
	}
	if got := *messages[2].Content.String; got != "implement this" {
		t.Fatalf("latest message = %q, want hint stripped", got)
	}
}

func TestClassifyBareReviewUsesLatestUserMessage(t *testing.T) {
	first := "review"
	second := "@codex add feature"
	messages := []types.Message{
		{Role: "user", Content: types.MessageContent{String: &first}},
		{Role: "assistant", Content: types.MessageContent{}},
		{Role: "user", Content: types.MessageContent{String: &second}},
	}

	result := Classify(context.Background(), messages, "phi3:mini", nil, nil)

	if result.Provider != types.ProviderCodex || result.Reason != "@hint override" {
		t.Fatalf("result = %+v, want latest user hint override", result)
	}
}

func TestClassifyOllamaSuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if request["think"] != false {
			t.Fatalf("think = %v, want false", request["think"])
		}
		options, _ := request["options"].(map[string]interface{})
		if options["temperature"] != float64(0) || options["num_predict"] != float64(96) {
			t.Fatalf("options = %+v", options)
		}
		messages, _ := request["messages"].([]interface{})
		message, _ := messages[0].(map[string]interface{})
		prompt, _ := message["content"].(string)
		if !strings.Contains(prompt, "Task: write a binary search algorithm") {
			t.Fatalf("prompt = %q, want latest task text", prompt)
		}

		payload := types.ClassifierResult{
			Provider:   types.ProviderCodex,
			Complexity: types.ComplexityMedium,
			Reason:     "algo task",
			Confidence: 0.9,
		}
		content, _ := json.Marshal(payload)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"message": map[string]string{"content": string(content)},
		})
	}))
	defer server.Close()
	t.Setenv("OLLAMA_BASE_URL", server.URL)

	content := "write a binary search algorithm"
	result := Classify(context.Background(), []types.Message{{Role: "user", Content: types.MessageContent{String: &content}}}, "phi3:mini", nil, nil)

	if result.Provider != types.ProviderCodex || result.Complexity != types.ComplexityMedium || result.Reason != "algo task" {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestClassifyOllamaUsesLatestUserTask(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		messages, _ := request["messages"].([]interface{})
		message, _ := messages[0].(map[string]interface{})
		prompt, _ := message["content"].(string)
		if strings.Contains(prompt, "Task: review") {
			t.Fatalf("prompt = %q, should not classify first user task", prompt)
		}
		if !strings.Contains(prompt, "Task: add streaming tests") {
			t.Fatalf("prompt = %q, want latest user task", prompt)
		}

		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"message": map[string]string{"content": `{"provider":"codex","complexity":"medium","reason":"tests","confidence":0.9}`},
		})
	}))
	defer server.Close()
	t.Setenv("OLLAMA_BASE_URL", server.URL)

	first := "review"
	second := "add streaming tests"
	result := Classify(context.Background(), []types.Message{
		{Role: "user", Content: types.MessageContent{String: &first}},
		{Role: "assistant", Content: types.MessageContent{}},
		{Role: "user", Content: types.MessageContent{String: &second}},
	}, "phi3:mini", nil, nil)

	if result.Provider != types.ProviderCodex || result.Reason != "tests" {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestClassifyInvalidProviderFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"message": map[string]string{"content": `{"provider":"gpt4","complexity":"medium","reason":"x","confidence":0.8}`},
		})
	}))
	defer server.Close()
	t.Setenv("OLLAMA_BASE_URL", server.URL)

	content := "some task"
	result := Classify(context.Background(), []types.Message{{Role: "user", Content: types.MessageContent{String: &content}}}, "phi3:mini", nil, nil)

	if result.Provider != types.ProviderClaude || result.Reason != ClassifierUnavailableReason {
		t.Fatalf("expected fallback, got %+v", result)
	}
}

func TestClassifyNormalizesProviderAndComplexity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&map[string]interface{}{})
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"message": map[string]string{"content": `{"provider":"Olama","complexity":"Simple","reason":"x","confidence":0.8}`},
		})
	}))
	defer server.Close()
	t.Setenv("OLLAMA_BASE_URL", server.URL)

	content := "some task"
	result := Classify(context.Background(), []types.Message{{Role: "user", Content: types.MessageContent{String: &content}}}, "phi3:mini", nil, nil)

	if result.Provider != types.ProviderOllama || result.Complexity != types.ComplexitySimple {
		t.Fatalf("normalized result = %+v", result)
	}
}

func TestClassifyFallbackUsesSelectedLocalRuntime(t *testing.T) {
	t.Setenv("OLLAMA_BASE_URL", "http://127.0.0.1:1")

	selectedRuntime := &runtime.LocalRuntimeStatus{ID: "ollama", Running: true, SupportsChat: true}
	content := "some task"
	result := Classify(context.Background(), []types.Message{{Role: "user", Content: types.MessageContent{String: &content}}}, "phi3:mini", selectedRuntime, nil)

	if result.Provider != types.ProviderOllama || result.Reason != ClassifierUnavailableReason {
		t.Fatalf("expected local fallback, got %+v", result)
	}
}

func TestClassifyGeminiHintOverride(t *testing.T) {
	content := "@gemini design a login page"
	messages := []types.Message{{Role: "user", Content: types.MessageContent{String: &content}}}

	result := Classify(context.Background(), messages, "phi3:mini", nil, nil)

	if result.Provider != types.ProviderGemini {
		t.Fatalf("provider = %s, want %s", result.Provider, types.ProviderGemini)
	}
	if result.Confidence != 1.0 {
		t.Fatalf("confidence = %v, want 1.0", result.Confidence)
	}
	if got := *messages[0].Content.String; got != "design a login page" {
		t.Fatalf("message = %q, want hint stripped", got)
	}
}

func TestClassifyFormatsUsageSummaryInPrompt(t *testing.T) {
	var capturedPrompt string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&req)
		messages := req["messages"].([]interface{})
		msg := messages[0].(map[string]interface{})
		capturedPrompt = msg["content"].(string)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"message": map[string]string{"content": `{"provider":"codex","complexity":"medium","reason":"algo","confidence":0.9}`},
		})
	}))
	defer server.Close()
	t.Setenv("OLLAMA_BASE_URL", server.URL)

	summaries := []metrics.Summary{
		{Provider: types.ProviderOllama, Model: "qwen3-coder:7b", TotalTokens: 2340, Requests: 45},
		{Provider: types.ProviderClaude, Model: "claude-sonnet-4-6", TotalTokens: 8100, Requests: 12},
	}
	content := "write a binary search algorithm"
	Classify(context.Background(), []types.Message{{Role: "user", Content: types.MessageContent{String: &content}}}, "phi3:mini", nil, summaries)

	if !strings.Contains(capturedPrompt, "Recent load") {
		t.Fatalf("prompt missing Recent load block:\n%s", capturedPrompt)
	}
	if !strings.Contains(capturedPrompt, "ollama: 45 req") {
		t.Fatalf("prompt missing ollama stats:\n%s", capturedPrompt)
	}
	if !strings.Contains(capturedPrompt, "claude: 12 req") {
		t.Fatalf("prompt missing claude stats:\n%s", capturedPrompt)
	}
	if strings.Index(capturedPrompt, "Recent load") > strings.Index(capturedPrompt, "Task:") {
		t.Fatalf("Recent load block must appear before Task: line:\n%s", capturedPrompt)
	}
}

func TestClassifyAggregatesMultiModelProviderInPrompt(t *testing.T) {
	var capturedPrompt string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&req)
		messages := req["messages"].([]interface{})
		msg := messages[0].(map[string]interface{})
		capturedPrompt = msg["content"].(string)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"message": map[string]string{"content": `{"provider":"ollama","complexity":"simple","reason":"quick","confidence":0.9}`},
		})
	}))
	defer server.Close()
	t.Setenv("OLLAMA_BASE_URL", server.URL)

	summaries := []metrics.Summary{
		{Provider: types.ProviderOllama, Model: "qwen3-coder:7b", TotalTokens: 500, Requests: 10},
		{Provider: types.ProviderOllama, Model: "qwen3-coder:32b", TotalTokens: 1200, Requests: 5},
	}
	content := "sort a list"
	Classify(context.Background(), []types.Message{{Role: "user", Content: types.MessageContent{String: &content}}}, "phi3:mini", nil, summaries)

	if !strings.Contains(capturedPrompt, "ollama: 15 req") {
		t.Fatalf("prompt should show aggregated ollama req count (10+5=15):\n%s", capturedPrompt)
	}
	if strings.Contains(capturedPrompt, "qwen3") {
		t.Fatalf("prompt should not expose model names, only provider:\n%s", capturedPrompt)
	}
}

func TestClassifyOmitsUsageBlockWhenEmpty(t *testing.T) {
	var capturedPrompt string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&req)
		messages := req["messages"].([]interface{})
		msg := messages[0].(map[string]interface{})
		capturedPrompt = msg["content"].(string)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"message": map[string]string{"content": `{"provider":"codex","complexity":"medium","reason":"algo","confidence":0.9}`},
		})
	}))
	defer server.Close()
	t.Setenv("OLLAMA_BASE_URL", server.URL)

	content := "write a binary search algorithm"
	Classify(context.Background(), []types.Message{{Role: "user", Content: types.MessageContent{String: &content}}}, "phi3:mini", nil, nil)

	if strings.Contains(capturedPrompt, "Recent load") {
		t.Fatalf("prompt should not contain Recent load block:\n%s", capturedPrompt)
	}
}
