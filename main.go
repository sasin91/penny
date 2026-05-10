package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/sasin91/penny/classifier"
	"github.com/sasin91/penny/hardware"
	"github.com/sasin91/penny/metrics"
	"github.com/sasin91/penny/output"
	"github.com/sasin91/penny/router"
	"github.com/sasin91/penny/runtime"
	"github.com/sasin91/penny/stream"
	"github.com/sasin91/penny/types"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

func main() {
	loadDotEnv(".env")
	var verbose bool
	flag.BoolVar(&verbose, "verbose", output.BoolEnv("ROUTER_VERBOSE"), "print request, prompt, and backend routing debug logs")
	flag.Parse()
	output.Verbose = verbose

	hw := hardware.Detect()
	hardware.Log(hw)
	if err := hardware.Validate(hw); err != nil {
		if output.BoolEnv("ROUTER_ALLOW_MISSING_GPU_COMPUTE") {
			output.EmitEvent("startup.hardware", map[string]interface{}{
				"status": "warn",
				"reason": err.Error(),
			}, "[%s] %s", output.Colorize(output.ColorYellow, "warn"), err)
		} else {
			log.Fatal(err)
		}
	}

	localRuntimes := runtime.DetectLocalRuntimes(context.Background())
	localRuntimes = runtime.WarmupClassifierRuntimes(context.Background(), localRuntimes)
	runtime.LogLocalRuntimeStatus(localRuntimes)
	selectedLocalChatRuntime := runtime.SelectLocalChatRuntime(localRuntimes)
	if selectedLocalChatRuntime != nil {
		if !selectedLocalChatRuntime.SupportsClassifier {
			warmed := runtime.WarmupLocalRuntime(context.Background(), selectedLocalChatRuntime)
			selectedLocalChatRuntime = &warmed
			localRuntimes = replaceRuntimeStatus(localRuntimes, warmed)
		}
		model := selectedLocalChatRuntime.SelectedModel
		if model != "" {
			model = " model=" + model
		} else if selectedLocalChatRuntime.FallbackModel != "" {
			model = " fallback=" + selectedLocalChatRuntime.FallbackModel
		}
		output.EmitEvent("startup.local_runtime.selected", map[string]interface{}{
			"runtime":        selectedLocalChatRuntime.ID,
			"base_url":       selectedLocalChatRuntime.BaseURL,
			"selected_model": selectedLocalChatRuntime.SelectedModel,
			"fallback_model": selectedLocalChatRuntime.FallbackModel,
		}, "[%s] selected local chat runtime %s%s", output.Colorize(output.ColorCyan, "select"), selectedLocalChatRuntime.ID, model)
	}
	router.LogRoutingTable(selectedLocalChatRuntime)
	selectedClassifierModel := classifier.SelectClassifierModel(localRuntimes)
	if !runtime.ClassifierRuntimeReady(localRuntimes) {
		message := fmt.Sprintf("[%s] no local classifier runtime is ready; classifier requests will fall back to the selected local chat runtime when available, otherwise claude", output.Colorize(output.ColorYellow, "warn"))
		if output.BoolEnv("ROUTER_REQUIRE_OLLAMA") || output.BoolEnv("ROUTER_REQUIRE_LOCAL_CLASSIFIER") {
			log.Fatal(message)
		}
		output.EmitEvent("startup.local_classifier", map[string]interface{}{
			"status": "fallback",
			"reason": "no local classifier runtime is ready",
		}, "%s", message)
	}

	portRaw := output.Env("ROUTER_PORT", "3999")
	port, err := strconv.Atoi(portRaw)
	if err != nil || port < 1 || port > 65535 {
		log.Fatalf("Invalid ROUTER_PORT: %q", portRaw)
	}

	usageStore, usageBackend, usageErr := metrics.NewStore(output.Env("ROUTER_USAGE_DB", ".penny/usage.sqlite"), !usageSQLiteEnabled())
	if usageErr != nil {
		output.EmitEvent("startup.usage_store", map[string]interface{}{
			"backend": "memory",
			"reason":  usageErr.Error(),
		}, "[%s] usage store falling back to memory: %s", output.Colorize(output.ColorYellow, "warn"), usageErr)
	} else {
		output.EmitEvent("startup.usage_store", map[string]interface{}{
			"backend": usageBackend,
		}, "[%s] usage store backend=%s", output.Colorize(output.ColorCyan, "metrics"), usageBackend)
	}
	defer usageStore.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", withPoweredBy(handleModels))
	mux.HandleFunc("GET /v1/usage", withPoweredBy(func(w http.ResponseWriter, r *http.Request) {
		handleUsage(w, r, usageStore)
	}))
	mux.HandleFunc("POST /v1/chat/completions", withPoweredBy(func(w http.ResponseWriter, r *http.Request) {
		handleChatCompletions(w, r, selectedLocalChatRuntime, selectedClassifierModel, usageStore)
	}))

	addr := ":" + strconv.Itoa(port)
	output.EmitEvent("startup.server", map[string]interface{}{
		"status": "listening",
		"addr":   addr,
		"url":    "http://localhost:" + strconv.Itoa(port),
	}, "Penny listening on http://localhost:%d", port)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatal(err)
	}
}

func replaceRuntimeStatus(statuses []runtime.LocalRuntimeStatus, updated runtime.LocalRuntimeStatus) []runtime.LocalRuntimeStatus {
	for i := range statuses {
		if statuses[i].ID == updated.ID {
			statuses[i] = updated
			return statuses
		}
	}
	return append(statuses, updated)
}

func withPoweredBy(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Powered-By", "penny")
		next(w, r)
	}
}

func handleModels(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"object": "list",
		"data": []map[string]interface{}{
			{"id": "auto", "object": "model", "created": 0, "owned_by": "router"},
		},
	})
}

const maxRequestBodyBytes = 32 << 20

func handleUsage(w http.ResponseWriter, r *http.Request, usageStore metrics.Store) {
	summaries, err := usageStore.RecentSummaries(r.Context(), time.Now().Add(-usageWindow()))
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "failed to read usage metrics")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"object":    "penny.usage",
		"window":    usageWindow().String(),
		"summaries": summaries,
	})
}

func handleChatCompletions(w http.ResponseWriter, r *http.Request, selectedRuntime *runtime.LocalRuntimeStatus, classifierModel string, usageStore metrics.Store) {
	defer r.Body.Close()
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)

	var body types.ChatCompletionRequest
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&body); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	if len(body.Messages) == 0 {
		writeOpenAIError(w, http.StatusBadRequest, "messages must be a non-empty array")
		return
	}
	output.EmitVerboseEvent("request.chat_completions", map[string]interface{}{
		"method":       r.Method,
		"path":         r.URL.Path,
		"remote_addr":  r.RemoteAddr,
		"model":        body.Model,
		"stream":       body.Stream,
		"messages":     body.Messages,
		"temperature":  body.Temperature,
		"max_tokens":   body.MaxTokens,
		"tools":        output.RawJSONForLog(body.Tools),
		"tool_choice":  output.RawJSONForLog(body.ToolChoice),
		"stop":         output.RawJSONForLog(body.Stop),
		"body_summary": output.ChatRequestSummary(body),
	})

	contextTokens := classifier.EstimateTokens(body.Messages)
	recentSummaries, err := usageStore.RecentSummaries(r.Context(), time.Now().Add(-usageWindow()))
	if err != nil {
		output.EmitEvent("router.usage_snapshot", map[string]interface{}{
			"status": "warn",
			"reason": err.Error(),
		}, "[%s] failed to load usage snapshot: %s", output.Colorize(output.ColorYellow, "warn"), err)
		recentSummaries = nil
	}
	classification := classifier.Classify(r.Context(), body.Messages, classifierModel, selectedRuntime, recentSummaries)
	decision := router.RouteWithUsage(classification, contextTokens, selectedRuntime, metrics.SummariesToTotals(recentSummaries))

	output.EmitEvent("router.decision", map[string]interface{}{
		"provider":        decision.Provider,
		"model":           decision.Model,
		"reason":          decision.Reason,
		"recent_tokens":   decision.RecentTokens,
		"weight":          decision.Weight,
		"candidate_count": decision.CandidateCount,
	}, "[router] %s/%s - %s", decision.Provider, decision.Model, decision.Reason)
	output.EmitVerboseEvent("router.route", map[string]interface{}{
		"provider":       decision.Provider,
		"model":          decision.Model,
		"reason":         decision.Reason,
		"context_tokens": contextTokens,
		"classification": classification,
		"recent_tokens":  decision.RecentTokens,
		"weight":         decision.Weight,
	})

	usageID, err := usageStore.Record(r.Context(), metrics.Usage{
		Provider:    decision.Provider,
		Model:       decision.Model,
		InputTokens: contextTokens,
		TotalTokens: contextTokens,
		Source:      "reservation",
		Success:     false,
		Reason:      decision.Reason,
	})
	if err != nil {
		output.EmitEvent("router.usage", map[string]interface{}{
			"status": "warn",
			"reason": err.Error(),
		}, "[%s] failed to reserve usage: %s", output.Colorize(output.ColorYellow, "warn"), err)
	}

	w.Header().Set("X-Routed-To", string(decision.Provider)+"/"+decision.Model)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	s := stream.NewWriter(w)
	switch decision.Provider {
	case types.ProviderOllama:
		stream.StreamLocalChat(r.Context(), body.Messages, decision.Model, s, selectedRuntime)
	case types.ProviderClaude:
		stream.StreamClaude(r.Context(), body.Messages, decision.Model, s)
	case types.ProviderCodex:
		stream.StreamCodex(r.Context(), body.Messages, decision.Model, s)
	case types.ProviderGemini:
		stream.StreamGemini(r.Context(), body.Messages, decision.Model, s)
	default:
		_ = s.WriteError("router", errors.New("unknown provider"))
		_ = s.Done()
	}

	usage, source := s.Usage(contextTokens)
	final := metrics.Usage{
		Provider:     decision.Provider,
		Model:        decision.Model,
		InputTokens:  usage.InputTokens,
		OutputTokens: usage.OutputTokens,
		TotalTokens:  usage.TotalTokens,
		Source:       source,
		Success:      !s.HadError(),
		Reason:       decision.Reason,
	}
	if usageID > 0 {
		err = usageStore.Complete(context.Background(), usageID, final)
	} else {
		_, err = usageStore.Record(context.Background(), final)
	}
	if err != nil {
		output.EmitEvent("router.usage", map[string]interface{}{
			"status": "warn",
			"reason": err.Error(),
		}, "[%s] failed to record usage: %s", output.Colorize(output.ColorYellow, "warn"), err)
	} else {
		output.EmitEvent("router.usage", map[string]interface{}{
			"provider":      final.Provider,
			"model":         final.Model,
			"input_tokens":  final.InputTokens,
			"output_tokens": final.OutputTokens,
			"total_tokens":  final.TotalTokens,
			"source":        final.Source,
			"success":       final.Success,
			"reason":        final.Reason,
		}, "[metrics] %s/%s input=%d output=%d total=%d source=%s", final.Provider, final.Model, final.InputTokens, final.OutputTokens, final.TotalTokens, final.Source)
	}
}

func writeJSON(w http.ResponseWriter, status int, value interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeOpenAIError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]interface{}{
		"error": map[string]string{
			"message": message,
			"type":    "invalid_request_error",
		},
	})
}

func loadDotEnv(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		if key != "" && os.Getenv(key) == "" {
			_ = os.Setenv(key, value)
		}
	}
}

func usageWindow() time.Duration {
	window, err := time.ParseDuration(output.Env("ROUTER_USAGE_WINDOW", "1h"))
	if err != nil || window <= 0 {
		return time.Hour
	}
	return window
}

func usageSQLiteEnabled() bool {
	value := strings.ToLower(strings.TrimSpace(output.Env("ROUTER_USAGE_SQLITE", "true")))
	switch value {
	case "0", "false", "no", "off":
		return false
	default:
		return true
	}
}
