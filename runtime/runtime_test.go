package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOllamaAdapterDetectsClassifierModel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" {
			t.Fatalf("path = %s, want /api/tags", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"models": []map[string]string{{"name": "phi3:mini"}},
		})
	}))
	defer server.Close()
	t.Setenv("OLLAMA_BASE_URL", server.URL)
	t.Setenv("OLLAMA_CLASSIFIER_MODEL", "phi3:mini")

	result := ollamaRuntimeAdapter{}.Detect(context.Background())

	if !result.Running {
		t.Fatalf("Running = false, err = %v", result.Err)
	}
	if !result.ClassifierReady {
		t.Fatalf("ClassifierReady = false")
	}
}

func TestOllamaAdapterDetectsMissingClassifierModel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"models": []map[string]string{{"name": "qwen3-coder:7b"}},
		})
	}))
	defer server.Close()
	t.Setenv("OLLAMA_BASE_URL", server.URL)
	t.Setenv("OLLAMA_CLASSIFIER_MODEL", "phi3:mini")

	result := ollamaRuntimeAdapter{}.Detect(context.Background())

	if !result.Running {
		t.Fatalf("Running = false, err = %v", result.Err)
	}
	if result.ClassifierReady {
		t.Fatalf("ClassifierReady = true, want false")
	}
	if result.Err == nil {
		t.Fatalf("Err = nil, want missing model error")
	}
}

func TestSelectLocalChatRuntimeUsesEnvPreference(t *testing.T) {
	t.Setenv("ROUTER_LOCAL_RUNTIME", "llama.cpp")
	statuses := []LocalRuntimeStatus{
		{ID: "ollama", Running: true, SupportsChat: true, BaseURL: "http://localhost:11434"},
		{ID: "llama.cpp", Running: true, SupportsChat: true, BaseURL: "http://localhost:8080/v1", SelectedModel: "local-model"},
	}

	selected := SelectLocalChatRuntime(statuses)

	if selected == nil || selected.ID != "llama.cpp" {
		t.Fatalf("selected = %+v, want llama.cpp", selected)
	}
}

func TestSelectLocalChatRuntimeFallsBackToFirstInNonInteractive(t *testing.T) {
	t.Setenv("ROUTER_LOCAL_RUNTIME", "")
	statuses := []LocalRuntimeStatus{
		{ID: "ollama", Running: true, SupportsChat: true, BaseURL: "http://localhost:11434"},
		{ID: "llama.cpp", Running: true, SupportsChat: true, BaseURL: "http://localhost:8080/v1"},
	}

	selected := SelectLocalChatRuntime(statuses)

	if selected == nil || selected.ID != "ollama" {
		t.Fatalf("selected = %+v, want ollama", selected)
	}
}
