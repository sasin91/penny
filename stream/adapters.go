package stream

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sasin91/penny/ai"
	"github.com/sasin91/penny/output"
	"github.com/sasin91/penny/runtime"
	"github.com/sasin91/penny/types"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
)

var workingDirPattern = regexp.MustCompile(`(?m)Working directory:\s*(.+)`)

func workingDirFromMessages(messages []types.Message) string {
	for _, msg := range messages {
		if msg.Role != "system" {
			continue
		}
		if m := workingDirPattern.FindStringSubmatch(msg.Content.Text()); len(m) == 2 {
			return strings.TrimSpace(m[1])
		}
	}
	return ""
}

func StreamLocalChat(ctx context.Context, messages []types.Message, model string, stream *Writer, selectedRuntime *runtime.LocalRuntimeStatus) {
	if selectedRuntime == nil || selectedRuntime.ID == "ollama" {
		streamOllama(ctx, messages, model, stream)
		return
	}

	switch selectedRuntime.ID {
	case "llama.cpp":
		selectedModel := selectedRuntime.SelectedModel
		if selectedModel == "" {
			selectedModel = model
		}
		streamOpenAICompatibleChat(ctx, selectedRuntime.BaseURL, messages, selectedModel, stream)
	default:
		_ = stream.WriteError("local", fmt.Errorf("unsupported local runtime %s", selectedRuntime.ID))
		_ = stream.Done()
	}
}

func streamOllama(ctx context.Context, messages []types.Message, model string, stream *Writer) {
	resp, err := postLocalChat(ctx, strings.TrimRight(output.Env("OLLAMA_BASE_URL", "http://localhost:11434"), "/")+"/api/chat", messages, model, nil)
	if err != nil {
		output.EmitVerboseEvent("stream.error", map[string]interface{}{
			"provider": "ollama",
			"model":    model,
			"error":    err.Error(),
		})
		stream.Fail("ollama", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		output.EmitVerboseEvent("stream.error", map[string]interface{}{
			"provider": "ollama",
			"model":    model,
			"status":   resp.Status,
		})
		stream.Fail("ollama", fmt.Errorf("HTTP %d %s", resp.StatusCode, resp.Status))
		return
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var event struct {
			Done            bool `json:"done"`
			PromptEvalCount int  `json:"prompt_eval_count"`
			EvalCount       int  `json:"eval_count"`
			Message         struct {
				Content string `json:"content"`
			} `json:"message"`
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			continue
		}
		if event.Done {
			stream.ObserveUsage(types.TokenUsage{
				InputTokens:  event.PromptEvalCount,
				OutputTokens: event.EvalCount,
				TotalTokens:  event.PromptEvalCount + event.EvalCount,
			}, "ollama")
			_ = stream.Done()
			return
		}
		_ = stream.WriteChunk(event.Message.Content)
	}
	if err := scanner.Err(); err != nil {
		output.EmitVerboseEvent("stream.error", map[string]interface{}{
			"provider": "ollama",
			"model":    model,
			"error":    err.Error(),
		})
		stream.Fail("ollama", err)
		return
	}
	_ = stream.Done()
}

func streamOpenAICompatibleChat(ctx context.Context, baseURL string, messages []types.Message, model string, stream *Writer) {
	resp, err := postLocalChat(ctx, strings.TrimRight(baseURL, "/")+"/chat/completions", messages, model, nil)
	if err != nil {
		output.EmitVerboseEvent("stream.error", map[string]interface{}{
			"provider": "openai-compatible",
			"base_url": baseURL,
			"model":    model,
			"error":    err.Error(),
		})
		stream.Fail("openai-compatible", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		output.EmitVerboseEvent("stream.error", map[string]interface{}{
			"provider": "openai-compatible",
			"base_url": baseURL,
			"model":    model,
			"status":   resp.Status,
		})
		stream.Fail("openai-compatible", fmt.Errorf("HTTP %d %s", resp.StatusCode, resp.Status))
		return
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			_ = stream.Done()
			return
		}
		_ = stream.WriteRawData(payload)
	}
	if err := scanner.Err(); err != nil {
		output.EmitVerboseEvent("stream.error", map[string]interface{}{
			"provider": "openai-compatible",
			"base_url": baseURL,
			"model":    model,
			"error":    err.Error(),
		})
		stream.Fail("openai-compatible", err)
		return
	}
	_ = stream.Done()
}

func postLocalChat(ctx context.Context, url string, messages []types.Message, model string, extra map[string]interface{}) (*http.Response, error) {
	bodyMap := map[string]interface{}{
		"model":    model,
		"messages": messages,
		"stream":   true,
	}
	for key, value := range extra {
		bodyMap[key] = value
	}
	body, _ := json.Marshal(bodyMap)
	output.EmitVerboseEvent("runtime.request", map[string]interface{}{
		"url":     url,
		"model":   model,
		"payload": output.JSONPayloadForLog(body),
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return http.DefaultClient.Do(req)
}

func StreamClaude(ctx context.Context, messages []types.Message, _ string, stream *Writer) {
	prompt := chatPrompt(messages)
	workDir := workingDirFromMessages(messages)
	args := claudeCLIArgs()
	if system := firstSystemPrompt(messages); system != "" {
		args = append([]string{"--system-prompt", system}, args...)
	}
	output.EmitVerboseEvent("runtime.cli", map[string]interface{}{
		"provider":      "claude",
		"binary":        "claude",
		"args":          args,
		"prompt":        prompt,
		"system_prompt": firstSystemPrompt(messages),
		"work_dir":      workDir,
	})

	proc, err := ai.Spawn("claude", args...).
		Stdin(prompt).
		Env(map[string]string{"ANTHROPIC_API_KEY": os.Getenv("ANTHROPIC_API_KEY")}).
		WorkDir(workDir).
		Start(ctx)
	if err != nil {
		output.EmitVerboseEvent("stream.error", map[string]interface{}{
			"provider": "claude",
			"error":    err.Error(),
		})
		stream.Fail("claude", err)
		return
	}
	streamClaudeJSON(proc, stream)
}

func claudeCLIArgs() []string {
	return []string{"--print", "--input-format", "text", "--output-format", "stream-json", "--verbose", "--dangerously-skip-permissions"}
}

func StreamCodex(ctx context.Context, messages []types.Message, _ string, stream *Writer) {
	prompt := chatPrompt(messages)
	workDir := workingDirFromMessages(messages)
	output.EmitVerboseEvent("runtime.cli", map[string]interface{}{
		"provider": "codex",
		"binary":   "codex",
		"args":     []string{"exec", "-"},
		"prompt":   prompt,
		"work_dir": workDir,
	})
	proc, err := ai.Spawn("codex", "exec", "-").
		Stdin(prompt).
		Env(map[string]string{"CODEX_API_KEY": os.Getenv("OPENAI_API_KEY")}).
		WorkDir(workDir).
		Start(ctx)
	if err != nil {
		output.EmitVerboseEvent("stream.error", map[string]interface{}{
			"provider": "codex",
			"error":    err.Error(),
		})
		stream.Fail("codex", err)
		return
	}
	streamPlainLines(proc, stream, "codex")
}

func StreamGemini(ctx context.Context, messages []types.Message, model string, stream *Writer) {
	prompt := chatPrompt(messages)
	workDir := workingDirFromMessages(messages)
	// Prompt is passed via stdin to avoid Windows command-line length limits.
	// -p "" enables headless mode; the CLI appends its value to stdin, so empty = stdin only.
	args := []string{"--output-format", "stream-json", "-y", "-p", "", "-m", model}
	output.EmitVerboseEvent("runtime.cli", map[string]interface{}{
		"provider": "gemini",
		"binary":   "gemini",
		"args":     args,
		"prompt":   prompt,
		"work_dir": workDir,
	})
	proc, err := ai.Spawn("gemini", args...).
		Stdin(prompt).
		Env(map[string]string{"GEMINI_API_KEY": os.Getenv("GEMINI_API_KEY")}).
		WorkDir(workDir).
		Start(ctx)
	if err != nil {
		output.EmitVerboseEvent("stream.error", map[string]interface{}{
			"provider": "gemini",
			"error":    err.Error(),
		})
		stream.Fail("gemini", err)
		return
	}
	streamGeminiJSON(proc.Stdout, proc.Wait, stream)
}

func streamPlainLines(proc *ai.Process, stream *Writer, provider string) {
	scanner := bufio.NewScanner(proc.Stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		_ = stream.WriteChunk(scanner.Text() + "\n")
	}
	if err := scanner.Err(); err != nil {
		_ = stream.WriteError(provider, err)
	}
	if err := proc.Wait(); err != nil {
		_ = stream.WriteError(provider, err)
	}
	_ = stream.Done()
}

func streamGeminiJSON(body io.Reader, wait func() error, stream *Writer) {
	// Field names verified against: gemini --output-format stream-json -y -p "say hi"
	// If the format differs, adjust the struct tags below.
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var event struct {
			Type    string `json:"type"`
			Value   string `json:"value"`
			Message string `json:"message"`
			Stats   struct {
				InputTokenCount  int `json:"inputTokenCount"`
				OutputTokenCount int `json:"outputTokenCount"`
			} `json:"stats"`
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			continue
		}
		switch event.Type {
		case "content":
			_ = stream.WriteChunk(event.Value)
		case "done":
			stream.ObserveUsage(types.TokenUsage{
				InputTokens:  event.Stats.InputTokenCount,
				OutputTokens: event.Stats.OutputTokenCount,
				TotalTokens:  event.Stats.InputTokenCount + event.Stats.OutputTokenCount,
			}, "gemini")
			if err := wait(); err != nil {
				_ = stream.WriteError("gemini", err)
			}
			_ = stream.Done()
			return
		case "error":
			_ = stream.WriteError("gemini", errors.New(fallback(event.Message, "unknown error")))
			_ = wait()
			_ = stream.Done()
			return
		}
	}
	if err := scanner.Err(); err != nil {
		_ = stream.WriteError("gemini", err)
	}
	_ = wait()
	_ = stream.Done()
}

func streamClaudeJSON(proc *ai.Process, stream *Writer) {
	scanner := bufio.NewScanner(proc.Stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var event map[string]interface{}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			continue
		}
		if event["type"] == "stream_event" {
			nested, _ := event["event"].(map[string]interface{})
			if nested["type"] != "content_block_delta" {
				continue
			}
			delta, _ := nested["delta"].(map[string]interface{})
			if delta["type"] == "text_delta" {
				if text, ok := delta["text"].(string); ok && text != "" {
					_ = stream.WriteChunk(text)
				}
			}
			continue
		}
		if event["type"] == "assistant" {
			msg, _ := event["message"].(map[string]interface{})
			content, _ := msg["content"].([]interface{})
			for _, block := range content {
				bm, _ := block.(map[string]interface{})
				if bm["type"] == "text" {
					if text, ok := bm["text"].(string); ok && text != "" {
						_ = stream.WriteChunk(text)
					}
				}
			}
			continue
		}
		if event["type"] == "result" {
			if usage, ok := tokenUsageFromMap(event); ok {
				stream.ObserveUsage(usage, "claude")
			}
			if isErr, _ := event["is_error"].(bool); isErr {
				msg, _ := event["result"].(string)
				_ = stream.WriteError("claude", fmt.Errorf("%s", fallback(msg, "claude CLI error")))
			}
			_ = stream.Done()
			_ = proc.Wait()
			return
		}
	}
	if err := scanner.Err(); err != nil {
		_ = stream.WriteError("claude", err)
	}
	if err := proc.Wait(); err != nil {
		_ = stream.WriteError("claude", err)
	}
	_ = stream.Done()
}

func chatPrompt(messages []types.Message) string {
	var b strings.Builder
	b.WriteString("Continue chat. Full history follows. Message blocks: <<<n:role>>> ... <<<END:n>>>.")
	for i, msg := range messages {
		text := strings.TrimSpace(msg.Content.Text())
		if text == "" {
			continue
		}
		role := strings.ToLower(fallback(msg.Role, "message"))
		b.WriteString("\n\n<<<")
		b.WriteString(fmt.Sprintf("%d", i+1))
		b.WriteString(":")
		b.WriteString(role)
		b.WriteString(">>>\n")
		b.WriteString(text)
		b.WriteString("\n<<<END:")
		b.WriteString(fmt.Sprintf("%d", i+1))
		b.WriteString(">>>")
	}
	return b.String()
}

func firstSystemPrompt(messages []types.Message) string {
	for _, msg := range messages {
		if msg.Role == "system" {
			return msg.Content.Text()
		}
	}
	return ""
}

func fallback(value, defaultValue string) string {
	if value != "" {
		return value
	}
	return defaultValue
}
