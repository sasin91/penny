package output

import (
	"strings"
	"testing"
)

func TestDetectHarnessCodex(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "thread-123")
	t.Setenv("ROUTER_OUTPUT_FORMAT", "auto")

	harness := DetectHarness()

	if !harness.Detected || harness.Name != "codex" {
		t.Fatalf("harness = %+v, want codex", harness)
	}
	if OutputMode() != "jsonl" {
		t.Fatalf("outputMode = %s, want jsonl", OutputMode())
	}
}

func TestFormatPlainEvent(t *testing.T) {
	line := FormatPlainEvent("router.test", map[string]interface{}{
		"status": "ok",
		"reason": "two words",
	})

	if !strings.Contains(line, "event=router.test") || !strings.Contains(line, `reason="two words"`) {
		t.Fatalf("plain event = %q", line)
	}
}
