//go:build !linux && !windows

package platform

func DetectGPUInfo() GPUInfo {
	return GPUInfo{ComputeBackends: DetectComputeBackends()}
}
