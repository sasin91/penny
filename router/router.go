package router

import (
	"github.com/sasin91/penny/classifier"
	"github.com/sasin91/penny/metrics"
	"github.com/sasin91/penny/runtime"
	"github.com/sasin91/penny/types"
)

type Candidate struct {
	Provider types.Provider
	Model    string
	Weight   float64
}

var candidateTable = map[types.Provider]map[types.Complexity][]Candidate{
	types.ProviderOllama: {
		types.ComplexitySimple:  {{Provider: types.ProviderOllama, Model: "qwen3-coder:7b", Weight: 6}},
		types.ComplexityMedium:  {{Provider: types.ProviderOllama, Model: "qwen3-coder:32b", Weight: 4}},
		types.ComplexityComplex: {{Provider: types.ProviderOllama, Model: "llama3.3:70b", Weight: 2}},
	},
	types.ProviderClaude: {
		types.ComplexitySimple:  {{Provider: types.ProviderClaude, Model: "claude-haiku-4-5", Weight: 1}},
		types.ComplexityMedium:  {{Provider: types.ProviderClaude, Model: "claude-sonnet-4-6", Weight: 1}},
		types.ComplexityComplex: {{Provider: types.ProviderClaude, Model: "claude-opus-4-7", Weight: 1}},
	},
	types.ProviderCodex: {
		types.ComplexitySimple:  {{Provider: types.ProviderCodex, Model: "gpt-4o-mini", Weight: 2}},
		types.ComplexityMedium:  {{Provider: types.ProviderCodex, Model: "gpt-4o", Weight: 1.5}},
		types.ComplexityComplex: {{Provider: types.ProviderCodex, Model: "o3", Weight: 1}},
	},
	types.ProviderGemini: {
		types.ComplexitySimple:  {{Provider: types.ProviderGemini, Model: "gemini-3-flash-preview", Weight: 1.5}},
		types.ComplexityMedium:  {{Provider: types.ProviderGemini, Model: "gemini-3-flash-preview", Weight: 1}},
		types.ComplexityComplex: {{Provider: types.ProviderGemini, Model: "gemini-3.1-pro-preview", Weight: 1}},
	},
}

func Route(result types.ClassifierResult, contextTokens int, selectedRuntime *runtime.LocalRuntimeStatus) types.RoutingDecision {
	return RouteWithUsage(result, contextTokens, selectedRuntime, nil)
}

func RouteWithUsage(result types.ClassifierResult, contextTokens int, selectedRuntime *runtime.LocalRuntimeStatus, recentTokens map[string]int) types.RoutingDecision {
	provider := result.Provider
	complexity := result.Complexity

	if result.Reason == "classifier unavailable" && provider == types.ProviderOllama {
		if selectedRuntime != nil && selectedRuntime.FallbackModel != "" {
			return exactDecision(provider, selectedRuntime.FallbackModel, result.Reason)
		}
		complexity = types.ComplexitySimple
	}

	if result.Confidence < 0.6 && result.Reason != "classifier unavailable" {
		provider = types.ProviderClaude
		complexity = types.ComplexityMedium
		return exactDecisionForComplexity(provider, complexity, result.Reason, selectedRuntime)
	}
	if contextTokens > 50_000 {
		provider = types.ProviderClaude
		complexity = types.ComplexityComplex
		return exactDecisionForComplexity(provider, complexity, result.Reason, selectedRuntime)
	}
	if result.Reason == classifier.HintOverrideReason {
		if result.Model != "" {
			return exactDecision(provider, result.Model, result.Reason)
		}
		return exactDecisionForComplexity(provider, complexity, result.Reason, selectedRuntime)
	}

	if _, ok := candidateTable[provider]; !ok {
		provider = types.ProviderClaude
	}
	if !validComplexity(complexity) {
		complexity = types.ComplexityMedium
	}

	candidates := candidatesForComplexity(complexity, selectedRuntime)
	if len(candidates) == 0 {
		return exactDecisionForComplexity(provider, complexity, result.Reason, selectedRuntime)
	}
	return chooseLeastUsed(candidates, provider, recentTokens, result.Reason)
}

func exactDecisionForComplexity(provider types.Provider, complexity types.Complexity, reason string, selectedRuntime *runtime.LocalRuntimeStatus) types.RoutingDecision {
	candidates := candidatesForProviderComplexity(provider, complexity, selectedRuntime)
	if len(candidates) == 0 && complexity != types.ComplexityMedium {
		candidates = candidatesForProviderComplexity(provider, types.ComplexityMedium, selectedRuntime)
	}
	if len(candidates) == 0 {
		candidates = candidatesForProviderComplexity(types.ProviderClaude, types.ComplexityMedium, selectedRuntime)
	}
	if len(candidates) == 0 {
		return exactDecision(types.ProviderClaude, "claude-sonnet-4-6", reason)
	}
	return exactDecision(candidates[0].Provider, candidates[0].Model, reason)
}

func exactDecision(provider types.Provider, model, reason string) types.RoutingDecision {
	return types.RoutingDecision{
		Provider:       provider,
		Model:          model,
		Reason:         reason,
		Weight:         1,
		CandidateCount: 1,
	}
}

func chooseLeastUsed(candidates []Candidate, preferred types.Provider, recentTokens map[string]int, reason string) types.RoutingDecision {
	bestIndex := 0
	bestScore := routeScore(candidates[0], recentTokens)
	for i := 1; i < len(candidates); i++ {
		score := routeScore(candidates[i], recentTokens)
		if score < bestScore {
			bestIndex = i
			bestScore = score
			continue
		}
		if score == bestScore && candidates[i].Provider == preferred && candidates[bestIndex].Provider != preferred {
			bestIndex = i
		}
	}
	selected := candidates[bestIndex]
	return types.RoutingDecision{
		Provider:       selected.Provider,
		Model:          selected.Model,
		Reason:         reason,
		Weight:         normalizedWeight(selected.Weight),
		RecentTokens:   recentTokens[metrics.Key(selected.Provider, selected.Model)],
		CandidateCount: len(candidates),
	}
}

func routeScore(candidate Candidate, recentTokens map[string]int) float64 {
	return float64(recentTokens[metrics.Key(candidate.Provider, candidate.Model)]) / normalizedWeight(candidate.Weight)
}

func candidatesForComplexity(complexity types.Complexity, selectedRuntime *runtime.LocalRuntimeStatus) []Candidate {
	providers := []types.Provider{types.ProviderOllama, types.ProviderClaude, types.ProviderCodex, types.ProviderGemini}
	var candidates []Candidate
	seen := make(map[string]bool)
	for _, provider := range providers {
		for _, candidate := range candidatesForProviderComplexity(provider, complexity, selectedRuntime) {
			key := metrics.Key(candidate.Provider, candidate.Model)
			if seen[key] {
				continue
			}
			seen[key] = true
			candidates = append(candidates, candidate)
		}
	}
	return candidates
}

func candidatesForProviderComplexity(provider types.Provider, complexity types.Complexity, selectedRuntime *runtime.LocalRuntimeStatus) []Candidate {
	byComplexity, ok := candidateTable[provider]
	if !ok {
		byComplexity = candidateTable[types.ProviderClaude]
	}
	candidates, ok := byComplexity[complexity]
	if !ok {
		candidates = byComplexity[types.ComplexityMedium]
	}
	out := make([]Candidate, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.Weight <= 0 {
			candidate.Weight = 1
		}
		if candidate.Provider == types.ProviderOllama {
			candidate.Model = availableOllamaModel(candidate.Model, selectedRuntime)
		}
		out = append(out, candidate)
	}
	return out
}

func normalizedWeight(weight float64) float64 {
	if weight <= 0 {
		return 1
	}
	return weight
}

func validComplexity(complexity types.Complexity) bool {
	switch complexity {
	case types.ComplexitySimple, types.ComplexityMedium, types.ComplexityComplex:
		return true
	default:
		return false
	}
}

func availableOllamaModel(model string, selectedRuntime *runtime.LocalRuntimeStatus) string {
	if selectedRuntime == nil || selectedRuntime.ID != "ollama" {
		return model
	}
	if runtime.ContainsString(selectedRuntime.ChatModels, model) {
		return model
	}
	if selectedRuntime.SelectedModel != "" {
		return selectedRuntime.SelectedModel
	}
	if selectedRuntime.FallbackModel != "" {
		return selectedRuntime.FallbackModel
	}
	for _, candidate := range selectedRuntime.ChatModels {
		if candidate != "" {
			return candidate
		}
	}
	return model
}
