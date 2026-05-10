package stream

import (
	"context"
	"github.com/sasin91/penny/types"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClaudeCLIArgsUseStdinForPrompt(t *testing.T) {
	args := claudeCLIArgs()
	joined := strings.Join(args, " ")

	if !strings.Contains(joined, "--input-format text") {
		t.Fatalf("claudeCLIArgs() = %v, want text stdin input", args)
	}
	if strings.Contains(joined, "Continue chat.") {
		t.Fatalf("claudeCLIArgs() = %v, should not include prompt text", args)
	}
}

func TestChatPromptIncludesWholeConversation(t *testing.T) {
	system := "You are concise."
	first := "Remember alpha.\n\nThis is still the same user message."
	assistant := "I will remember alpha."
	last := "What did I ask you to remember?"

	got := chatPrompt([]types.Message{
		{Role: "system", Content: types.MessageContent{String: &system}},
		{Role: "user", Content: types.MessageContent{String: &first}},
		{Role: "assistant", Content: types.MessageContent{String: &assistant}},
		{Role: "user", Content: types.MessageContent{String: &last}},
	})

	want := "Continue chat. Full history follows. Message blocks: <<<n:role>>> ... <<<END:n>>>.\n\n<<<1:system>>>\nYou are concise.\n<<<END:1>>>\n\n<<<2:user>>>\nRemember alpha.\n\nThis is still the same user message.\n<<<END:2>>>\n\n<<<3:assistant>>>\nI will remember alpha.\n<<<END:3>>>\n\n<<<4:user>>>\nWhat did I ask you to remember?\n<<<END:4>>>"
	if got != want {
		t.Fatalf("chatPrompt() = %q, want %q", got, want)
	}
}

func TestChatPromptSkipsEmptyMessages(t *testing.T) {
	first := "first"
	second := "second"

	got := chatPrompt([]types.Message{
		{Role: "user", Content: types.MessageContent{String: &first}},
		{Role: "assistant", Content: types.MessageContent{}},
		{Role: "", Content: types.MessageContent{String: &second}},
	})

	want := "Continue chat. Full history follows. Message blocks: <<<n:role>>> ... <<<END:n>>>.\n\n<<<1:user>>>\nfirst\n<<<END:1>>>\n\n<<<3:message>>>\nsecond\n<<<END:3>>>"
	if got != want {
		t.Fatalf("chatPrompt() = %q, want %q", got, want)
	}
}

func TestWriterExtractsOpenAICompatibleUsage(t *testing.T) {
	recorder := httptest.NewRecorder()
	writer := NewWriter(recorder)

	if err := writer.WriteRawData(`{"choices":[{"delta":{"content":"hello"}}],"usage":{"prompt_tokens":12,"completion_tokens":4,"total_tokens":16}}`); err != nil {
		t.Fatalf("WriteRawData() error = %v", err)
	}

	usage, source := writer.Usage(99)
	if source != "openai-compatible" {
		t.Fatalf("source = %s, want openai-compatible", source)
	}
	if usage.InputTokens != 12 || usage.OutputTokens != 4 || usage.TotalTokens != 16 {
		t.Fatalf("usage = %+v, want stream usage", usage)
	}
}

func TestWriterEstimatesUsageWhenMetadataMissing(t *testing.T) {
	recorder := httptest.NewRecorder()
	writer := NewWriter(recorder)

	if err := writer.WriteChunk("12345678"); err != nil {
		t.Fatalf("WriteChunk() error = %v", err)
	}

	usage, source := writer.Usage(10)
	if source != "estimate" {
		t.Fatalf("source = %s, want estimate", source)
	}
	if usage.InputTokens != 10 || usage.OutputTokens != 2 || usage.TotalTokens != 12 {
		t.Fatalf("usage = %+v, want estimated usage", usage)
	}
}

func TestStreamGeminiJSONParsesContentAndDone(t *testing.T) {
	// Field names match observed gemini --output-format stream-json output.
	// Update struct tags in streamGeminiJSON if actual format differs.
	input := strings.Join([]string{
		`{"type":"content","value":"Hello"}`,
		`{"type":"content","value":", world"}`,
		`{"type":"done","stats":{"inputTokenCount":10,"outputTokenCount":5}}`,
	}, "\n") + "\n"

	recorder := httptest.NewRecorder()
	writer := NewWriter(recorder)

	streamGeminiJSON(strings.NewReader(input), func() error { return nil }, writer)

	body := recorder.Body.String()
	if !strings.Contains(body, "Hello") || !strings.Contains(body, ", world") {
		t.Fatalf("body = %q, want both content chunks", body)
	}

	usage, source := writer.Usage(10)
	if source != "gemini" {
		t.Fatalf("source = %s, want gemini", source)
	}
	if usage.InputTokens != 10 || usage.OutputTokens != 5 {
		t.Fatalf("usage = %+v, want inputTokens=10 outputTokens=5", usage)
	}
}

func TestStreamOllamaAlwaysSendsDone(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{
			name: "HTTP error status",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusServiceUnavailable)
			},
		},
		{
			name: "connection error (server closes immediately)",
			handler: func(w http.ResponseWriter, r *http.Request) {
				// hijack and close without writing anything
				hj, ok := w.(http.Hijacker)
				if !ok {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				conn, _, _ := hj.Hijack()
				conn.Close()
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(tc.handler)
			defer srv.Close()

			t.Setenv("OLLAMA_BASE_URL", srv.URL)

			recorder := httptest.NewRecorder()
			writer := NewWriter(recorder)
			streamOllama(context.Background(), []types.Message{}, "test-model", writer)

			body := recorder.Body.String()
			if !strings.Contains(body, "[DONE]") {
				t.Fatalf("body = %q, want [DONE] sentinel", body)
			}
			if !writer.HadError() {
				t.Fatalf("HadError() = false, want true")
			}
		})
	}
}

func TestStreamOpenAICompatibleAlwaysSendsDone(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{
			name: "HTTP error status",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusBadGateway)
			},
		},
		{
			name: "connection error",
			handler: func(w http.ResponseWriter, r *http.Request) {
				hj, ok := w.(http.Hijacker)
				if !ok {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				conn, _, _ := hj.Hijack()
				conn.Close()
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(tc.handler)
			defer srv.Close()

			recorder := httptest.NewRecorder()
			writer := NewWriter(recorder)
			streamOpenAICompatibleChat(context.Background(), srv.URL, []types.Message{}, "test-model", writer)

			body := recorder.Body.String()
			if !strings.Contains(body, "[DONE]") {
				t.Fatalf("body = %q, want [DONE] sentinel", body)
			}
			if !writer.HadError() {
				t.Fatalf("HadError() = false, want true")
			}
		})
	}
}

func TestStreamGeminiJSONHandlesError(t *testing.T) {
	input := `{"type":"error","message":"model overloaded"}` + "\n"

	recorder := httptest.NewRecorder()
	writer := NewWriter(recorder)

	streamGeminiJSON(strings.NewReader(input), func() error { return nil }, writer)

	if !strings.Contains(recorder.Body.String(), "model overloaded") {
		t.Fatalf("body = %q, want error message", recorder.Body.String())
	}
}
