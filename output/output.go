package output

import (
	"encoding/json"
	"fmt"
	"github.com/sasin91/penny/types"
	"log"
	"os"
	"sort"
	"strings"
)

var Verbose bool

const (
	ColorReset  = "\033[0m"
	ColorGreen  = "\033[32m"
	ColorYellow = "\033[33m"
	ColorRed    = "\033[31m"
	ColorCyan   = "\033[36m"
	ColorDim    = "\033[2m"
)

type HarnessInfo struct {
	Detected bool
	Name     string
	Signals  []string
}

func DetectHarness() HarnessInfo {
	checks := []struct {
		name string
		envs []string
	}{
		{name: "codex", envs: []string{"CODEX_THREAD_ID", "CODEX_MANAGED_BY_NPM", "CODEX_SANDBOX"}},
		{name: "claude-code", envs: []string{"CLAUDE_CODE", "CLAUDECODE", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_ENTRYPOINT"}},
		{name: "opencode", envs: []string{"OPENCODE", "OPENCODE_SESSION", "OPENCODE_SERVER"}},
		{name: "cursor", envs: []string{"CURSOR_TRACE_ID", "CURSOR_AGENT", "CURSOR_WORKSPACE_ID"}},
		{name: "github-actions", envs: []string{"GITHUB_ACTIONS"}},
		{name: "ci", envs: []string{"CI"}},
	}

	for _, check := range checks {
		var signals []string
		for _, key := range check.envs {
			if os.Getenv(key) != "" {
				signals = append(signals, key)
			}
		}
		if len(signals) > 0 {
			return HarnessInfo{Detected: true, Name: check.name, Signals: signals}
		}
	}

	return HarnessInfo{}
}

func OutputMode() string {
	mode := strings.ToLower(strings.TrimSpace(Env("ROUTER_OUTPUT_FORMAT", "auto")))
	switch mode {
	case "pretty", "plain", "jsonl":
		return mode
	case "auto", "":
		if DetectHarness().Detected {
			return "jsonl"
		}
		return "pretty"
	default:
		return "pretty"
	}
}

func AIFriendlyOutput() bool {
	mode := OutputMode()
	return mode == "jsonl" || mode == "plain"
}

func Colorize(color, text string) string {
	if BoolEnv("NO_COLOR") || BoolEnv("ROUTER_NO_COLOR") || AIFriendlyOutput() {
		return text
	}
	return color + text + ColorReset
}

func IsInteractiveTerminal() bool {
	info, err := os.Stdin.Stat()
	return err == nil && (info.Mode()&os.ModeCharDevice) != 0
}

func EmitEvent(event string, fields map[string]interface{}, humanFormat string, args ...interface{}) {
	mode := OutputMode()
	switch mode {
	case "jsonl":
		payload := make(map[string]interface{}, len(fields)+1)
		payload["event"] = event
		for key, value := range fields {
			if value != "" && value != nil {
				payload[key] = value
			}
		}
		data, err := json.Marshal(payload)
		if err != nil {
			fmt.Fprintf(os.Stderr, `{"event":"router.output_error","error":%q}`+"\n", err.Error())
			return
		}
		fmt.Fprintln(os.Stderr, string(data))
	case "plain":
		fmt.Fprintln(os.Stderr, FormatPlainEvent(event, fields))
	default:
		log.Printf(humanFormat, args...)
	}
}

func FormatPlainEvent(event string, fields map[string]interface{}) string {
	keys := make([]string, 0, len(fields))
	for key, value := range fields {
		if value != "" && value != nil {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)

	parts := []string{"event=" + event}
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", key, QuotePlainValue(fields[key])))
	}
	return strings.Join(parts, " ")
}

func QuotePlainValue(value interface{}) string {
	text := fmt.Sprint(value)
	if text == "" {
		return `""`
	}
	if strings.ContainsAny(text, " \t\r\n\"") {
		return fmt.Sprintf("%q", text)
	}
	return text
}

func EmitVerboseEvent(event string, fields map[string]interface{}) {
	if !Verbose {
		return
	}
	payload := make(map[string]interface{}, len(fields)+1)
	payload["event"] = "verbose." + event
	for key, value := range fields {
		if value != "" && value != nil {
			payload[key] = value
		}
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "[verbose] %s: failed to encode payload: %v\n", event, err)
		return
	}
	fmt.Fprintln(os.Stderr, string(data))
}

func RawJSONForLog(value json.RawMessage) interface{} {
	if len(value) == 0 {
		return nil
	}
	var decoded interface{}
	if err := json.Unmarshal(value, &decoded); err == nil {
		return decoded
	}
	return string(value)
}

func JSONPayloadForLog(data []byte) interface{} {
	if len(data) == 0 {
		return nil
	}
	var decoded interface{}
	if err := json.Unmarshal(data, &decoded); err == nil {
		return decoded
	}
	return string(data)
}

func ChatRequestSummary(body types.ChatCompletionRequest) map[string]interface{} {
	return map[string]interface{}{
		"message_count": len(body.Messages),
		"text_chars":    RequestTextChars(body.Messages),
	}
}

func RequestTextChars(messages []types.Message) int {
	total := 0
	for _, message := range messages {
		total += len(message.Content.Text())
	}
	return total
}

func Env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func BoolEnv(key string) bool {
	value := strings.ToLower(strings.TrimSpace(Env(key, "")))
	switch value {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func Fallback(value, defaultValue string) string {
	if value != "" {
		return value
	}
	return defaultValue
}
