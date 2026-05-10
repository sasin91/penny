package router

import (
	"github.com/sasin91/penny/classifier"
	"github.com/sasin91/penny/runtime"
	"github.com/sasin91/penny/types"
	"testing"
)

func TestRouteOverrides(t *testing.T) {
	lowConfidence := Route(types.ClassifierResult{
		Provider:   types.ProviderOllama,
		Complexity: types.ComplexitySimple,
		Reason:     "low",
		Confidence: 0.5,
	}, 10, nil)
	if lowConfidence.Provider != types.ProviderClaude || lowConfidence.Model != "claude-sonnet-4-6" {
		t.Fatalf("low confidence route = %+v", lowConfidence)
	}

	largeContext := Route(types.ClassifierResult{
		Provider:   types.ProviderCodex,
		Complexity: types.ComplexitySimple,
		Reason:     "large",
		Confidence: 0.9,
	}, 50_001, nil)
	if largeContext.Provider != types.ProviderClaude || largeContext.Model != "claude-opus-4-7" {
		t.Fatalf("large context route = %+v", largeContext)
	}

	classifierUnavailable := Route(types.ClassifierResult{
		Provider:   types.ProviderOllama,
		Complexity: types.ComplexityMedium,
		Reason:     classifier.ClassifierUnavailableReason,
		Confidence: 0,
	}, 10, nil)
	if classifierUnavailable.Provider != types.ProviderOllama || classifierUnavailable.Model != "qwen3-coder:7b" {
		t.Fatalf("classifier unavailable route = %+v", classifierUnavailable)
	}
}

func TestRouteOllamaFallsBackToAvailableModel(t *testing.T) {
	selectedRuntime := &runtime.LocalRuntimeStatus{
		ID:            "ollama",
		Running:       true,
		SupportsChat:  true,
		ChatModels:    []string{"phi3:mini"},
		FallbackModel: "phi3:mini",
	}

	decision := Route(types.ClassifierResult{
		Provider:   types.ProviderOllama,
		Complexity: types.ComplexitySimple,
		Reason:     "simple local",
		Confidence: 0.9,
	}, 10, selectedRuntime)

	if decision.Provider != types.ProviderOllama || decision.Model != "phi3:mini" {
		t.Fatalf("decision = %+v, want ollama/phi3:mini", decision)
	}
}

func TestRouteBalancesByWeightedLeastUsed(t *testing.T) {
	decision := RouteWithUsage(types.ClassifierResult{
		Provider:   types.ProviderCodex,
		Complexity: types.ComplexityMedium,
		Reason:     "code task",
		Confidence: 0.9,
	}, 10, nil, map[string]int{
		"ollama/qwen3-coder:32b":        20_000,
		"claude/claude-sonnet-4-6":      100,
		"codex/gpt-4o":                  10_000,
		"gemini/gemini-3-flash-preview": 5_000,
	})

	if decision.Provider != types.ProviderClaude || decision.Model != "claude-sonnet-4-6" {
		t.Fatalf("decision = %+v, want least-used claude candidate", decision)
	}
	if decision.CandidateCount != 4 {
		t.Fatalf("CandidateCount = %d, want 4", decision.CandidateCount)
	}
}

func TestRouteTieBreaksToClassifierProvider(t *testing.T) {
	decision := RouteWithUsage(types.ClassifierResult{
		Provider:   types.ProviderCodex,
		Complexity: types.ComplexitySimple,
		Reason:     "simple code task",
		Confidence: 0.9,
	}, 10, nil, nil)

	if decision.Provider != types.ProviderCodex || decision.Model != "gpt-4o-mini" {
		t.Fatalf("decision = %+v, want classifier provider on equal scores", decision)
	}
}

func TestRouteHintBypassesBalancing(t *testing.T) {
	decision := RouteWithUsage(types.ClassifierResult{
		Provider:   types.ProviderGemini,
		Complexity: types.ComplexityMedium,
		Reason:     classifier.HintOverrideReason,
		Confidence: 1,
	}, 10, nil, map[string]int{
		"gemini/gemini-3-flash-preview": 100_000,
	})

	if decision.Provider != types.ProviderGemini || decision.Model != "gemini-3-flash-preview" {
		t.Fatalf("decision = %+v, want hinted gemini route", decision)
	}
	if decision.CandidateCount != 1 {
		t.Fatalf("CandidateCount = %d, want hard route", decision.CandidateCount)
	}
}

func TestRouteModelHintUsesExactModel(t *testing.T) {
	selectedRuntime := &runtime.LocalRuntimeStatus{
		ID:            "ollama",
		Running:       true,
		SupportsChat:  true,
		ChatModels:    []string{"phi3:mini"},
		FallbackModel: "phi3:mini",
	}

	decision := RouteWithUsage(types.ClassifierResult{
		Provider:   types.ProviderOllama,
		Model:      "qwen3:4b",
		Complexity: types.ComplexityMedium,
		Reason:     classifier.HintOverrideReason,
		Confidence: 1,
	}, 10, selectedRuntime, map[string]int{
		"ollama/qwen3:4b": 100_000,
	})

	if decision.Provider != types.ProviderOllama || decision.Model != "qwen3:4b" {
		t.Fatalf("decision = %+v, want exact ollama/qwen3:4b", decision)
	}
	if decision.CandidateCount != 1 {
		t.Fatalf("CandidateCount = %d, want hard route", decision.CandidateCount)
	}
}
