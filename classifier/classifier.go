package classifier

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/sasin91/penny/hardware"
	"github.com/sasin91/penny/metrics"
	"github.com/sasin91/penny/output"
	"github.com/sasin91/penny/runtime"
	"github.com/sasin91/penny/types"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var (
	providerHintPattern = regexp.MustCompile(`(?i)^@(claude|codex|gemini|ollama)(?:\s+|$)`)
	modelHintPattern    = regexp.MustCompile(`(?i)^@((?:ollama:)?[a-z0-9][a-z0-9._/-]*(?::[a-z0-9][a-z0-9._/-]*)?)(?:\s+|$)`)
)

const ClassifierUnavailableReason = "classifier unavailable"
const HintOverrideReason = "@hint override"

func EstimateTokens(messages []types.Message) int {
	total := 0
	for _, msg := range messages {
		total += len(msg.Content.Text())
	}
	return total / 4
}

func SelectClassifierModel(statuses []runtime.LocalRuntimeStatus) string {
	for _, status := range statuses {
		if status.SupportsClassifier && status.Running {
			return status.ClassifierModel
		}
	}
	return hardware.ChooseOllamaClassifierModel(hardware.Detect())
}

func latestUserText(messages []types.Message) (string, bool) {
	for i := len(messages) - 1; i >= 0; i-- {
		msg := messages[i]
		if msg.Role == "user" {
			return msg.Content.Text(), true
		}
	}
	return "", false
}

func stripHintFromLatestUserMessage(messages []types.Message, tag string) {
	prefix := regexp.MustCompile(`(?i)^@` + regexp.QuoteMeta(tag) + `(?:\s+|$)`)
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != "user" {
			continue
		}
		if messages[i].Content.String != nil {
			cleaned := prefix.ReplaceAllString(*messages[i].Content.String, "")
			messages[i].Content.String = &cleaned
			return
		}
		for j := range messages[i].Content.Parts {
			if messages[i].Content.Parts[j].Type == "text" {
				messages[i].Content.Parts[j].Text = prefix.ReplaceAllString(messages[i].Content.Parts[j].Text, "")
			}
		}
		return
	}
}

func parseHint(text string) (types.ClassifierResult, string, bool) {
	if match := providerHintPattern.FindStringSubmatch(text); len(match) == 2 {
		provider := types.Provider(strings.ToLower(match[1]))
		return types.ClassifierResult{
			Provider:   provider,
			Complexity: types.ComplexityMedium,
			Reason:     HintOverrideReason,
			Confidence: 1.0,
		}, match[1], true
	}

	if match := modelHintPattern.FindStringSubmatch(text); len(match) == 2 {
		model := match[1]
		if strings.HasPrefix(strings.ToLower(model), "ollama:") {
			model = model[len("ollama:"):]
		}
		if model == "" {
			return types.ClassifierResult{}, "", false
		}
		return types.ClassifierResult{
			Provider:   types.ProviderOllama,
			Model:      model,
			Complexity: types.ComplexityMedium,
			Reason:     HintOverrideReason,
			Confidence: 1.0,
		}, match[1], true
	}

	return types.ClassifierResult{}, "", false
}

func formatUsageSummary(summaries []metrics.Summary) string {
	type stats struct{ requests, tokens int }
	byProvider := make(map[types.Provider]*stats)
	for _, s := range summaries {
		if s.Requests == 0 {
			continue
		}
		if byProvider[s.Provider] == nil {
			byProvider[s.Provider] = &stats{}
		}
		byProvider[s.Provider].requests += s.Requests
		byProvider[s.Provider].tokens += s.TotalTokens
	}
	if len(byProvider) == 0 {
		return ""
	}
	order := []types.Provider{types.ProviderOllama, types.ProviderClaude, types.ProviderCodex, types.ProviderGemini}
	window := output.Env("ROUTER_USAGE_WINDOW", "1h")
	lines := []string{fmt.Sprintf("Recent load (last %s):", window)}
	for _, p := range order {
		if s, ok := byProvider[p]; ok {
			lines = append(lines, fmt.Sprintf("- %s: %d req, %d tok", p, s.requests, s.tokens))
		}
	}
	return strings.Join(lines, "\n")
}

func Classify(ctx context.Context, messages []types.Message, model string, selectedRuntime *runtime.LocalRuntimeStatus, recentSummaries []metrics.Summary) types.ClassifierResult {
	latestText, ok := latestUserText(messages)
	if ok {
		if result, tag, ok := parseHint(latestText); ok {
			output.EmitVerboseEvent("classifier.hint", map[string]interface{}{
				"provider":        result.Provider,
				"model":           result.Model,
				"original_prompt": latestText,
			})
			stripHintFromLatestUserMessage(messages, tag)
			return result
		}
	}

	contextTokens := EstimateTokens(messages)
	taskText := latestText
	if len(taskText) > 600 {
		taskText = taskText[:600]
	}

	usageBlock := ""
	if block := formatUsageSummary(recentSummaries); block != "" {
		usageBlock = block + "\n\n"
	}

	prompt := fmt.Sprintf(`You are a routing classifier for a coding assistant. Choose the best backend.

Providers:
- ollama: simple tasks, quick questions, code snippets, formatting - prefer for cost savings
- claude: multi-file reasoning, architecture, debugging, large context, unclear intent
- codex: precise code generation, algorithms, unit tests, refactoring scripts
- gemini: UI/UX design, frontend layout, CSS, component design, visual tasks

Rules:
- If context_tokens > 50000, always choose claude
- If confidence < 0.6, always choose claude
- Prefer ollama if confidence >= 0.8 AND complexity = simple
- Prefer a less-loaded provider when task fit is otherwise equal

%sTask: %s
Context tokens (estimate): %d

Respond with JSON only:
{"provider":"ollama|claude|codex|gemini","complexity":"simple|medium|complex","reason":"one sentence","confidence":0.85}`, usageBlock, taskText, contextTokens)

	reqBody, _ := json.Marshal(map[string]interface{}{
		"model":      model,
		"stream":     false,
		"format":     "json",
		"think":      false,
		"keep_alive": output.Env("OLLAMA_KEEP_ALIVE", "30m"),
		"options": map[string]interface{}{
			"num_predict": 96,
			"temperature": 0,
		},
		"messages": []map[string]string{
			{"role": "user", "content": prompt},
		},
	})

	timeoutCtx, cancel := context.WithTimeout(ctx, classifierTimeout())
	defer cancel()

	url := strings.TrimRight(output.Env("OLLAMA_BASE_URL", "http://localhost:11434"), "/") + "/api/chat"
	output.EmitVerboseEvent("classifier.request", map[string]interface{}{
		"provider": "ollama",
		"url":      url,
		"model":    model,
		"prompt":   prompt,
		"payload":  output.JSONPayloadForLog(reqBody),
		"timeout":  classifierTimeout().String(),
	})
	req, err := http.NewRequestWithContext(timeoutCtx, http.MethodPost, url, bytes.NewReader(reqBody))
	if err != nil {
		return classifierFallback(err, selectedRuntime)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return classifierFallback(err, selectedRuntime)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return classifierFallback(fmt.Errorf("ollama responded with HTTP %d", resp.StatusCode), selectedRuntime)
	}

	var data struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return classifierFallback(err, selectedRuntime)
	}
	output.EmitVerboseEvent("classifier.response", map[string]interface{}{
		"provider": "ollama",
		"url":      url,
		"model":    model,
		"content":  data.Message.Content,
	})

	var parsed types.ClassifierResult
	if err := json.Unmarshal([]byte(data.Message.Content), &parsed); err != nil {
		return classifierFallback(err, selectedRuntime)
	}
	parsed.Provider = normalizeProvider(parsed.Provider)
	parsed.Complexity = normalizeComplexity(parsed.Complexity)
	if !validProvider(parsed.Provider) || !validComplexity(parsed.Complexity) {
		return classifierFallback(fmt.Errorf("invalid classifier output: %+v", parsed), selectedRuntime)
	}

	return parsed
}

func normalizeProvider(provider types.Provider) types.Provider {
	value := strings.ToLower(strings.TrimSpace(string(provider)))
	switch value {
	case "olama":
		return types.ProviderOllama
	default:
		return types.Provider(value)
	}
}

func normalizeComplexity(complexity types.Complexity) types.Complexity {
	return types.Complexity(strings.ToLower(strings.TrimSpace(string(complexity))))
}

func classifierTimeout() time.Duration {
	raw := strings.TrimSpace(output.Env("OLLAMA_CLASSIFIER_TIMEOUT", "15s"))
	timeout, err := time.ParseDuration(raw)
	if err != nil || timeout <= 0 {
		return 15 * time.Second
	}
	return timeout
}

func classifierFallback(err error, selectedRuntime *runtime.LocalRuntimeStatus) types.ClassifierResult {
	log.Printf("[classifier] failed to classify request: %v", err)
	provider := types.ProviderClaude
	if selectedRuntime != nil && selectedRuntime.SupportsChat {
		provider = types.ProviderOllama
	}
	return types.ClassifierResult{
		Provider:   provider,
		Complexity: types.ComplexityMedium,
		Reason:     ClassifierUnavailableReason,
		Confidence: 0,
	}
}

func validProvider(provider types.Provider) bool {
	switch provider {
	case types.ProviderOllama, types.ProviderClaude, types.ProviderCodex, types.ProviderGemini:
		return true
	default:
		return false
	}
}

func validComplexity(complexity types.Complexity) bool {
	switch complexity {
	case types.ComplexitySimple, types.ComplexityMedium, types.ComplexityComplex:
		return true
	default:
		return false
	}
}
