package platform

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
)

type GPUInfo struct {
	Name            string
	Vendor          string
	VRAMGB          int
	ComputeBackends []string
}

func ResolveExecutable(name string) (string, bool) {
	candidates := executableCandidates(name)
	for _, candidate := range candidates {
		if path, err := exec.LookPath(candidate); err == nil {
			return path, true
		}
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, true
		}
	}
	return "", false
}

func ExecutableAvailable(name string) bool {
	_, ok := ResolveExecutable(name)
	return ok
}

func DetectComputeBackends() []string {
	var backends []string
	if cudaAvailable() {
		backends = append(backends, "cuda")
	}
	if ExecutableAvailable("rocminfo") || ExecutableAvailable("hipinfo") {
		backends = append(backends, "rocm/hip")
	}
	if openCLAvailable() {
		backends = append(backends, "opencl")
	}
	return dedupeStrings(backends)
}

func cudaAvailable() bool {
	path, ok := ResolveExecutable("nvidia-smi")
	if !ok {
		return false
	}
	return exec.Command(path, "--query-gpu=name", "--format=csv,noheader").Run() == nil
}

func detectNvidiaGPUInfo() GPUInfo {
	path, ok := ResolveExecutable("nvidia-smi")
	if !ok {
		return GPUInfo{}
	}
	output, err := exec.Command(path, "--query-gpu=name,memory.total", "--format=csv,noheader,nounits").Output()
	if err != nil {
		return GPUInfo{}
	}
	best := GPUInfo{Vendor: "nvidia"}
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		parts := strings.Split(line, ",")
		if len(parts) < 2 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		mb, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil {
			continue
		}
		gb := RoundUpGB(mb * 1024 * 1024)
		if gb > best.VRAMGB {
			best.Name = name
			best.VRAMGB = gb
		}
	}
	best.ComputeBackends = DetectComputeBackends()
	return best
}

func openCLAvailable() bool {
	path, ok := ResolveExecutable("clinfo")
	if !ok {
		return false
	}
	output, err := exec.Command(path).CombinedOutput()
	return err == nil && strings.Contains(strings.ToLower(string(output)), "opencl")
}

func RoundUpGB(bytes int) int {
	const gb = 1024 * 1024 * 1024
	if bytes <= 0 {
		return 0
	}
	return (bytes + gb - 1) / gb
}

func dedupeStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	deduped := make([]string, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		deduped = append(deduped, value)
	}
	return deduped
}
