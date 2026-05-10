package runtime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/sasin91/penny/hardware"
	"github.com/sasin91/penny/output"
	"github.com/sasin91/penny/platform"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

type LocalRuntimeStatus struct {
	ID                 string
	Name               string
	BaseURL            string
	Installed          bool
	Running            bool
	SupportsClassifier bool
	SupportsChat       bool
	ClassifierModel    string
	ClassifierReady    bool
	FallbackModel      string
	ChatModels         []string
	SelectedModel      string
	Err                error
	Hint               string
}

type LocalRuntimeAdapter interface {
	ID() string
	Detect(context.Context) LocalRuntimeStatus
}

func DetectLocalRuntimes(ctx context.Context) []LocalRuntimeStatus {
	adapters := []LocalRuntimeAdapter{
		ollamaRuntimeAdapter{},
		llamaCppRuntimeAdapter{},
	}

	statuses := make([]LocalRuntimeStatus, 0, len(adapters))
	for _, adapter := range adapters {
		statuses = append(statuses, adapter.Detect(ctx))
	}
	return statuses
}

func LogLocalRuntimeStatus(statuses []LocalRuntimeStatus) {
	for _, status := range statuses {
		if status.Running {
			state := "ok"
			badge := output.Colorize(output.ColorGreen, state)
			classifier := ""
			if status.SupportsClassifier {
				if status.ClassifierReady {
					classifier = fmt.Sprintf(", classifier=%s ready", status.ClassifierModel)
				} else {
					state = "warn"
					badge = output.Colorize(output.ColorYellow, state)
					classifier = fmt.Sprintf(", classifier=%s missing", status.ClassifierModel)
				}
			}
			selected := ""
			if status.SelectedModel != "" {
				selected = fmt.Sprintf(", model=%s", status.SelectedModel)
			}
			if selected == "" && status.FallbackModel != "" {
				selected = fmt.Sprintf(", fallback=%s", status.FallbackModel)
			}
			fields := runtimeFields(status, state)
			if status.Err != nil && status.Hint != "" {
				output.EmitEvent("startup.local_runtime", fields, "[%s] local runtime %s running at %s%s%s. %s", badge, status.ID, status.BaseURL, classifier, selected, status.Hint)
			} else {
				output.EmitEvent("startup.local_runtime", fields, "[%s] local runtime %s running at %s%s%s", badge, status.ID, status.BaseURL, classifier, selected)
			}
			continue
		}
		logRuntimeUnavailable(status)
	}
}

func logRuntimeUnavailable(status LocalRuntimeStatus) {
	fields := runtimeFields(status, "miss")
	badge := output.Colorize(output.ColorRed, "miss")
	if status.Hint != "" {
		output.EmitEvent("startup.local_runtime", fields, "[%s] local runtime %s unavailable: %s. %s", badge, status.ID, status.Err, status.Hint)
		return
	}
	output.EmitEvent("startup.local_runtime", fields, "[%s] local runtime %s unavailable: %v", badge, status.ID, status.Err)
}

func runtimeFields(status LocalRuntimeStatus, state string) map[string]interface{} {
	fields := map[string]interface{}{
		"status":              state,
		"runtime":             status.ID,
		"name":                status.Name,
		"base_url":            status.BaseURL,
		"installed":           status.Installed,
		"running":             status.Running,
		"supports_classifier": status.SupportsClassifier,
		"supports_chat":       status.SupportsChat,
		"classifier_model":    status.ClassifierModel,
		"classifier_ready":    status.ClassifierReady,
		"fallback_model":      status.FallbackModel,
		"selected_model":      status.SelectedModel,
		"chat_models":         status.ChatModels,
		"hint":                status.Hint,
	}
	if status.Err != nil {
		fields["error"] = status.Err.Error()
	}
	return fields
}

func ClassifierRuntimeReady(statuses []LocalRuntimeStatus) bool {
	for _, status := range statuses {
		if status.SupportsClassifier && status.Running && status.ClassifierReady {
			return true
		}
	}
	return false
}

type ollamaRuntimeAdapter struct{}

func (ollamaRuntimeAdapter) ID() string {
	return "ollama"
}

func (ollamaRuntimeAdapter) Detect(ctx context.Context) LocalRuntimeStatus {
	baseURL := strings.TrimRight(output.Env("OLLAMA_BASE_URL", "http://localhost:11434"), "/")
	classifier := hardware.ChooseOllamaClassifierModel(hardware.Detect())
	status := LocalRuntimeStatus{
		ID:                 "ollama",
		Name:               "Ollama",
		BaseURL:            baseURL,
		Installed:          platform.ExecutableAvailable("ollama"),
		SupportsClassifier: true,
		SupportsChat:       true,
		ClassifierModel:    classifier,
		FallbackModel:      classifier,
		Hint:               "Start ollama with `ollama serve`, or set OLLAMA_BASE_URL.",
	}

	models, err := fetchOllamaModels(ctx, baseURL)
	if err != nil {
		status.Err = err
		return status
	}

	status.Running = true
	status.ChatModels = models
	status.ClassifierReady = ContainsString(models, classifier)
	if !status.ClassifierReady {
		status.Err = fmt.Errorf("classifier model %q not listed", classifier)
		status.Hint = fmt.Sprintf("Run `ollama pull %s`.", classifier)
	}
	return status
}

func fetchOllamaModels(ctx context.Context, baseURL string) ([]string, error) {
	timeoutCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(timeoutCtx, http.MethodGet, baseURL+"/api/tags", nil)
	if err != nil {
		return nil, err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d from /api/tags", resp.StatusCode)
	}

	var payload struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}

	models := make([]string, 0, len(payload.Models))
	for _, model := range payload.Models {
		models = append(models, model.Name)
	}
	return models, nil
}

type llamaCppRuntimeAdapter struct{}

func (llamaCppRuntimeAdapter) ID() string {
	return "llama.cpp"
}

func (llamaCppRuntimeAdapter) Detect(ctx context.Context) LocalRuntimeStatus {
	baseURL := strings.TrimRight(output.Env("LLAMA_CPP_BASE_URL", ""), "/")
	status := LocalRuntimeStatus{
		ID:           "llama.cpp",
		Name:         "llama.cpp server",
		BaseURL:      baseURL,
		Installed:    platform.ExecutableAvailable("llama-server") || platform.ExecutableAvailable("llama.cpp"),
		SupportsChat: true,
		Hint:         "Set LLAMA_CPP_BASE_URL to an OpenAI-compatible llama.cpp server, for example http://localhost:8080/v1.",
	}
	if baseURL == "" {
		status.Err = fmt.Errorf("LLAMA_CPP_BASE_URL not set")
		return status
	}

	models, err := fetchOpenAICompatibleModels(ctx, baseURL)
	if err != nil {
		status.Err = err
		return status
	}

	status.Running = true
	status.ChatModels = models
	status.SelectedModel = output.Env("LLAMA_CPP_MODEL", "")
	if status.SelectedModel == "" && len(models) > 0 {
		status.SelectedModel = models[0]
	}
	return status
}

func fetchOpenAICompatibleModels(ctx context.Context, baseURL string) ([]string, error) {
	timeoutCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(timeoutCtx, http.MethodGet, baseURL+"/models", nil)
	if err != nil {
		return nil, err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d from /models", resp.StatusCode)
	}

	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}

	models := make([]string, 0, len(payload.Data))
	for _, model := range payload.Data {
		models = append(models, model.ID)
	}
	return models, nil
}

func ContainsString(values []string, needle string) bool {
	for _, value := range values {
		if value == needle {
			return true
		}
	}
	return false
}

func SelectLocalChatRuntime(statuses []LocalRuntimeStatus) *LocalRuntimeStatus {
	candidates := runningChatRuntimes(statuses)
	if len(candidates) == 0 {
		return nil
	}

	preferred := strings.TrimSpace(output.Env("ROUTER_LOCAL_RUNTIME", ""))
	if preferred != "" {
		for i := range candidates {
			if candidates[i].ID == preferred {
				return &candidates[i]
			}
		}
		fmt.Fprintf(os.Stderr, "%s ROUTER_LOCAL_RUNTIME=%q did not match a running local runtime; using %s\n",
			output.Colorize(output.ColorYellow, "warn"),
			preferred,
			candidates[0].ID,
		)
		return &candidates[0]
	}

	if len(candidates) == 1 || !output.IsInteractiveTerminal() || output.BoolEnv("ROUTER_NO_PROMPT") || output.AIFriendlyOutput() {
		return &candidates[0]
	}

	fmt.Fprintln(os.Stderr, output.Colorize(output.ColorCyan, "Multiple local chat runtimes detected. Choose one for @ollama/local routes:"))
	for i, candidate := range candidates {
		model := candidate.SelectedModel
		if model == "" && len(candidate.ChatModels) > 0 {
			model = candidate.ChatModels[0]
		}
		if model != "" {
			model = " " + output.Colorize(output.ColorDim, "("+model+")")
		}
		fmt.Fprintf(os.Stderr, "  %d) %s %s%s\n", i+1, candidate.ID, candidate.BaseURL, model)
	}
	fmt.Fprintf(os.Stderr, "Select runtime [1-%d, default 1]: ", len(candidates))

	input, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	input = strings.TrimSpace(input)
	if input == "" {
		return &candidates[0]
	}
	index, err := strconv.Atoi(input)
	if err != nil || index < 1 || index > len(candidates) {
		fmt.Fprintf(os.Stderr, "%s invalid selection %q; using %s\n", output.Colorize(output.ColorYellow, "warn"), input, candidates[0].ID)
		return &candidates[0]
	}
	return &candidates[index-1]
}

func runningChatRuntimes(statuses []LocalRuntimeStatus) []LocalRuntimeStatus {
	var candidates []LocalRuntimeStatus
	for _, status := range statuses {
		if status.Running && status.SupportsChat {
			candidates = append(candidates, status)
		}
	}
	return candidates
}

type localWarmupCommand struct {
	Runtime string
	Method  string
	URL     string
	Body    map[string]interface{}
	Timeout time.Duration
}

func WarmupLocalRuntime(ctx context.Context, status *LocalRuntimeStatus) LocalRuntimeStatus {
	if status == nil || !status.Running || output.BoolEnv("ROUTER_SKIP_WARMUP") {
		if status == nil {
			return LocalRuntimeStatus{}
		}
		return *status
	}

	switch status.ID {
	case "ollama":
		return warmupLocalModel(ctx, *status)
	case "llama.cpp":
		return warmupLocalModel(ctx, *status)
	default:
		return *status
	}
}

func WarmupClassifierRuntimes(ctx context.Context, statuses []LocalRuntimeStatus) []LocalRuntimeStatus {
	if output.BoolEnv("ROUTER_SKIP_WARMUP") {
		return statuses
	}
	for i := range statuses {
		status := &statuses[i]
		if !status.Running || !status.SupportsClassifier {
			continue
		}
		switch status.ID {
		case "ollama":
			warmed := warmupLocalModel(ctx, *status)
			statuses[i] = warmed
		}
	}
	return statuses
}

func warmupLocalModel(ctx context.Context, status LocalRuntimeStatus) LocalRuntimeStatus {
	model := localRuntimeModel(status)
	if model == "" {
		return status
	}

	if status.ID == "ollama" && !ContainsString(status.ChatModels, model) {
		if err := runLocalWarmupCommand(ctx, ollamaPullCommand(status.BaseURL, model)); err != nil {
			status.Err = err
			status.Hint = fmt.Sprintf("Run `ollama pull %s`.", model)
			return status
		}
		status.ChatModels = append(status.ChatModels, model)
		if model == status.ClassifierModel {
			status.ClassifierReady = true
		}
	}

	if err := runLocalWarmupCommand(ctx, localWarmupCommandFor(status, model)); err != nil {
		status.Err = err
		status.Hint = fmt.Sprintf("Model %s is installed but warmup failed.", model)
		return status
	}
	output.EmitEvent("startup.local_warmup", map[string]interface{}{
		"status":  "ok",
		"runtime": status.ID,
		"model":   model,
	}, "[%s] warmed %s model %s", output.Colorize(output.ColorGreen, "ok"), status.ID, model)
	return status
}

func localRuntimeModel(status LocalRuntimeStatus) string {
	if status.SelectedModel != "" {
		return status.SelectedModel
	}
	if status.ClassifierModel != "" {
		return status.ClassifierModel
	}
	if status.FallbackModel != "" {
		return status.FallbackModel
	}
	return ""
}

func ollamaPullCommand(baseURL, model string) localWarmupCommand {
	output.EmitEvent("startup.local_warmup", map[string]interface{}{
		"status":  "pulling",
		"runtime": "ollama",
		"model":   model,
	}, "[%s] pulling ollama model %s", output.Colorize(output.ColorCyan, "pull"), model)

	return localWarmupCommand{
		Runtime: "ollama",
		Method:  http.MethodPost,
		URL:     strings.TrimRight(baseURL, "/") + "/api/pull",
		Body:    map[string]interface{}{"name": model, "stream": false},
		Timeout: 30 * time.Minute,
	}
}

func localWarmupCommandFor(status LocalRuntimeStatus, model string) localWarmupCommand {
	switch status.ID {
	case "ollama":
		return localWarmupCommand{
			Runtime: status.ID,
			Method:  http.MethodPost,
			URL:     strings.TrimRight(status.BaseURL, "/") + "/api/generate",
			Body: map[string]interface{}{
				"model":      model,
				"prompt":     "OK",
				"stream":     false,
				"keep_alive": output.Env("OLLAMA_KEEP_ALIVE", "30m"),
				"options": map[string]interface{}{
					"num_predict": 1,
				},
			},
			Timeout: 2 * time.Minute,
		}
	default:
		return localWarmupCommand{
			Runtime: status.ID,
			Method:  http.MethodPost,
			URL:     strings.TrimRight(status.BaseURL, "/") + "/chat/completions",
			Body: map[string]interface{}{
				"model": model,
				"messages": []map[string]string{
					{"role": "user", "content": "OK"},
				},
				"stream":     false,
				"max_tokens": 1,
			},
			Timeout: 2 * time.Minute,
		}
	}
}

func runLocalWarmupCommand(ctx context.Context, command localWarmupCommand) error {
	body, _ := json.Marshal(command.Body)
	reqCtx, cancel := context.WithTimeout(ctx, command.Timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, command.Method, command.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%s command %s failed with HTTP %d", command.Runtime, command.URL, resp.StatusCode)
	}
	return nil
}
