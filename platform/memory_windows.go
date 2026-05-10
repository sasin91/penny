//go:build windows

package platform

import (
	"os/exec"
	"strconv"
	"strings"
)

func DetectMemoryGB() int {
	output, err := exec.Command("powershell", "-NoProfile", "-Command", "(Get-CimInstance Win32_ComputerSystem).TotalPhysicalMemory").Output()
	if err != nil {
		return 0
	}
	bytes, err := strconv.ParseInt(strings.TrimSpace(string(output)), 10, 64)
	if err != nil {
		return 0
	}
	return RoundUpGB(int(bytes))
}
