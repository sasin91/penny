//go:build linux

package platform

import (
	"os/exec"
	"strings"
)

func DetectGPUInfo() GPUInfo {
	if gpu := detectNvidiaGPUInfo(); gpu.Name != "" {
		return gpu
	}

	output, err := exec.Command("sh", "-c", "lspci 2>/dev/null | grep -Ei 'vga|3d|display'").Output()
	if err != nil {
		return GPUInfo{ComputeBackends: DetectComputeBackends()}
	}

	best := GPUInfo{ComputeBackends: DetectComputeBackends()}
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		info := GPUInfo{
			Name:            name,
			Vendor:          gpuVendor(name),
			ComputeBackends: best.ComputeBackends,
		}
		if info.Vendor == "amd" {
			info.VRAMGB = detectAmdVRAMGB()
		}
		if info.VRAMGB > best.VRAMGB || best.Name == "" {
			best = info
		}
	}
	return best
}

func detectAmdVRAMGB() int {
	path, ok := ResolveExecutable("rocm-smi")
	if !ok {
		return 0
	}
	output, err := exec.Command(path, "--showmeminfo", "vram").CombinedOutput()
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(output))
	for i, field := range fields {
		if strings.EqualFold(field, "total") && i+1 < len(fields) {
			if gb := parseApproxGB(fields[i+1:]); gb > 0 {
				return gb
			}
		}
	}
	return 0
}

func parseApproxGB(fields []string) int {
	text := strings.ToLower(strings.Join(fields, " "))
	switch {
	case strings.Contains(text, "8192"), strings.Contains(text, "8 gb"):
		return 8
	case strings.Contains(text, "4096"), strings.Contains(text, "4 gb"):
		return 4
	default:
		return 0
	}
}

func gpuVendor(value string) string {
	value = strings.ToLower(value)
	switch {
	case strings.Contains(value, "amd") || strings.Contains(value, "advanced micro devices") || strings.Contains(value, "ati") || strings.Contains(value, "radeon"):
		return "amd"
	case strings.Contains(value, "nvidia"):
		return "nvidia"
	case strings.Contains(value, "intel"):
		return "intel"
	default:
		return "unknown"
	}
}
