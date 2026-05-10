//go:build windows

package platform

import (
	"encoding/json"
	"os/exec"
	"strings"
)

type windowsVideoController struct {
	Name        string `json:"Name"`
	AdapterRAM  uint64 `json:"AdapterRAM"`
	PNPDeviceID string `json:"PNPDeviceID"`
}

func DetectGPUInfo() GPUInfo {
	output, err := exec.Command("powershell", "-NoProfile", "-Command", "Get-CimInstance Win32_VideoController | Select-Object Name,AdapterRAM,PNPDeviceID | ConvertTo-Json -Compress").Output()
	if err != nil {
		return detectNvidiaGPUInfo()
	}

	var controllers []windowsVideoController
	if err := json.Unmarshal(output, &controllers); err != nil {
		var single windowsVideoController
		if err := json.Unmarshal(output, &single); err != nil {
			return detectNvidiaGPUInfo()
		}
		controllers = []windowsVideoController{single}
	}

	best := GPUInfo{}
	for _, controller := range controllers {
		name := strings.TrimSpace(controller.Name)
		if name == "" {
			continue
		}
		info := GPUInfo{
			Name:            name,
			Vendor:          gpuVendor(name, controller.PNPDeviceID),
			VRAMGB:          RoundUpGB(int(controller.AdapterRAM)),
			ComputeBackends: DetectComputeBackends(),
		}
		if info.VRAMGB > best.VRAMGB || best.Name == "" {
			best = info
		}
	}
	if best.Name == "" {
		return detectNvidiaGPUInfo()
	}
	return best
}

func gpuVendor(name, pnpDeviceID string) string {
	value := strings.ToLower(name + " " + pnpDeviceID)
	switch {
	case strings.Contains(value, "amd") || strings.Contains(value, "radeon") || strings.Contains(value, "ven_1002"):
		return "amd"
	case strings.Contains(value, "nvidia") || strings.Contains(value, "ven_10de"):
		return "nvidia"
	case strings.Contains(value, "intel") || strings.Contains(value, "ven_8086"):
		return "intel"
	default:
		return "unknown"
	}
}
