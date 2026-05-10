package router

import (
	"fmt"
	"github.com/sasin91/penny/output"
	"github.com/sasin91/penny/runtime"
	"github.com/sasin91/penny/types"
	"strings"
)

func LogRoutingTable(selectedRuntime *runtime.LocalRuntimeStatus) {
	complexities := []types.Complexity{
		types.ComplexitySimple,
		types.ComplexityMedium,
		types.ComplexityComplex,
	}

	lines := make([]string, 0, len(complexities)+3)
	for _, complexity := range complexities {
		candidates := candidatesForComplexity(complexity, selectedRuntime)
		parts := make([]string, 0, len(candidates))
		for _, c := range candidates {
			parts = append(parts, fmt.Sprintf("%s/%s(w%.4g)", c.Provider, c.Model, c.Weight))
		}
		lines = append(lines, fmt.Sprintf("  %-8s %s", string(complexity)+":", strings.Join(parts, "  ")))
	}
	lines = append(lines, "  overrides:")
	lines = append(lines, "    confidence<0.6 → claude/claude-sonnet-4-6")
	lines = append(lines, "    context>50k    → claude/claude-opus-4-7")

	table := strings.Join(lines, "\n")
	output.EmitEvent("startup.routing_table", map[string]interface{}{
		"simple":  candidateSummary(types.ComplexitySimple, selectedRuntime),
		"medium":  candidateSummary(types.ComplexityMedium, selectedRuntime),
		"complex": candidateSummary(types.ComplexityComplex, selectedRuntime),
	}, "[router] routing table:\n%s", table)
}

func candidateSummary(complexity types.Complexity, selectedRuntime *runtime.LocalRuntimeStatus) []string {
	candidates := candidatesForComplexity(complexity, selectedRuntime)
	out := make([]string, 0, len(candidates))
	for _, c := range candidates {
		out = append(out, fmt.Sprintf("%s/%s", c.Provider, c.Model))
	}
	return out
}
