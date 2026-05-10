package metrics

import (
	"context"
	"github.com/sasin91/penny/types"
	"path/filepath"
	"testing"
	"time"
)

func TestMemoryStoreCompleteAndSummaries(t *testing.T) {
	store := NewMemoryStore()
	ctx := context.Background()

	id, err := store.Record(ctx, Usage{
		Provider:    types.ProviderCodex,
		Model:       "gpt-4o",
		InputTokens: 10,
		TotalTokens: 10,
		Source:      "reservation",
	})
	if err != nil {
		t.Fatalf("Record() error = %v", err)
	}
	if err := store.Complete(ctx, id, Usage{
		InputTokens:  10,
		OutputTokens: 5,
		TotalTokens:  15,
		Source:       "estimate",
		Success:      true,
	}); err != nil {
		t.Fatalf("Complete() error = %v", err)
	}

	summaries, err := store.RecentSummaries(ctx, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("RecentSummaries() error = %v", err)
	}
	if len(summaries) != 1 || summaries[0].TotalTokens != 15 {
		t.Fatalf("summaries = %+v, want 1 entry with 15 total tokens", summaries)
	}
	if summaries[0].Requests != 1 || summaries[0].OutputTokens != 5 {
		t.Fatalf("summaries = %+v, want completed usage", summaries)
	}
}

func TestSQLiteStorePersistsUsage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.sqlite")
	store, err := NewSQLiteStore(path)
	if err != nil {
		t.Fatalf("NewSQLiteStore() error = %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	if _, err := store.Record(ctx, Usage{
		Provider:     types.ProviderClaude,
		Model:        "claude-sonnet-4-6",
		InputTokens:  7,
		OutputTokens: 3,
		TotalTokens:  10,
		Source:       "stream",
		Success:      true,
	}); err != nil {
		t.Fatalf("Record() error = %v", err)
	}

	summaries, err := store.RecentSummaries(ctx, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("RecentSummaries() error = %v", err)
	}
	if len(summaries) != 1 || summaries[0].TotalTokens != 10 {
		t.Fatalf("summaries = %+v, want 1 entry with 10 total tokens", summaries)
	}
}

func TestSummariesToTotals(t *testing.T) {
	summaries := []Summary{
		{Provider: types.ProviderOllama, Model: "qwen3-coder:7b", TotalTokens: 100, Requests: 5},
		{Provider: types.ProviderClaude, Model: "claude-sonnet-4-6", TotalTokens: 800, Requests: 3},
		{Provider: types.ProviderOllama, Model: "qwen3-coder:32b", TotalTokens: 200, Requests: 2},
	}
	totals := SummariesToTotals(summaries)
	if got := totals[Key(types.ProviderOllama, "qwen3-coder:7b")]; got != 100 {
		t.Fatalf("ollama/7b = %d, want 100", got)
	}
	if got := totals[Key(types.ProviderClaude, "claude-sonnet-4-6")]; got != 800 {
		t.Fatalf("claude = %d, want 800", got)
	}
	if got := totals[Key(types.ProviderOllama, "qwen3-coder:32b")]; got != 200 {
		t.Fatalf("ollama/32b = %d, want 200", got)
	}
	if len(totals) != 3 {
		t.Fatalf("len = %d, want 3", len(totals))
	}
}

func TestSummariesToTotalsNil(t *testing.T) {
	if totals := SummariesToTotals(nil); totals != nil {
		t.Fatalf("want nil for nil input, got %v", totals)
	}
}
