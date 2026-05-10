package hardware

import (
	"fmt"
	"github.com/sasin91/penny/output"
	"github.com/sasin91/penny/platform"
	"os"
	"runtime"
	"strings"
)

type Inventory struct {
	CPUCores           int
	MemoryGB           int
	VRAMGB             int
	GPUName            string
	GPUVendor          string
	GPUComputeBackends []string
}

func Detect() Inventory {
	inv := Inventory{CPUCores: runtime.NumCPU()}
	inv.MemoryGB = platform.DetectMemoryGB()
	gpu := platform.DetectGPUInfo()
	inv.VRAMGB = gpu.VRAMGB
	inv.GPUName = gpu.Name
	inv.GPUVendor = gpu.Vendor
	inv.GPUComputeBackends = gpu.ComputeBackends
	return inv
}

func Log(inv Inventory) {
	output.EmitEvent("startup.hardware", map[string]interface{}{
		"cpu_cores":        inv.CPUCores,
		"memory_gb":        inv.MemoryGB,
		"vram_gb":          inv.VRAMGB,
		"gpu_name":         inv.GPUName,
		"gpu_vendor":       inv.GPUVendor,
		"compute_backends": inv.GPUComputeBackends,
	}, "[%s] hardware cpu=%d memory=%dGB vram=%dGB gpu=%s vendor=%s compute=%s",
		output.Colorize(output.ColorCyan, "hw"),
		inv.CPUCores, inv.MemoryGB, inv.VRAMGB,
		output.Fallback(inv.GPUName, "unknown"),
		output.Fallback(inv.GPUVendor, "unknown"),
		output.Fallback(strings.Join(inv.GPUComputeBackends, ","), "none"),
	)
}

func Validate(inv Inventory) error {
	if strings.EqualFold(inv.GPUVendor, "amd") && !hasAnyComputeBackend(inv.GPUComputeBackends, "rocm/hip", "opencl") {
		return fmt.Errorf("AMD GPU %q detected but neither ROCm/HIP nor OpenCL is available; install AMD compute drivers or set ROUTER_ALLOW_MISSING_GPU_COMPUTE=true to use CPU-only local inference", inv.GPUName)
	}
	if strings.EqualFold(inv.GPUVendor, "nvidia") && !hasAnyComputeBackend(inv.GPUComputeBackends, "cuda") {
		return fmt.Errorf("NVIDIA GPU %q detected but CUDA is not available; install the NVIDIA driver/CUDA runtime or set ROUTER_ALLOW_MISSING_GPU_COMPUTE=true to use CPU-only local inference", inv.GPUName)
	}
	return nil
}

func hasAnyComputeBackend(backends []string, expected ...string) bool {
	for _, backend := range backends {
		for _, item := range expected {
			if strings.EqualFold(backend, item) {
				return true
			}
		}
	}
	return false
}

func ChooseOllamaClassifierModel(inv Inventory) string {
	if model := strings.TrimSpace(os.Getenv("OLLAMA_CLASSIFIER_MODEL")); model != "" {
		return model
	}
	if inv.VRAMGB >= 12 {
		return "qwen3:8b"
	}
	if inv.VRAMGB >= 6 {
		return "qwen3:4b"
	}
	return "phi3:mini"
}
