//go:build freebsd || netbsd || openbsd || dragonfly

package platform

import (
	"os/exec"
	"strconv"
	"strings"
)

func DetectMemoryGB() int {
	for _, key := range []string{"hw.physmem", "hw.realmem"} {
		output, err := exec.Command("sysctl", "-n", key).Output()
		if err != nil {
			continue
		}
		bytes, err := strconv.ParseInt(strings.TrimSpace(string(output)), 10, 64)
		if err == nil && bytes > 0 {
			return RoundUpGB(int(bytes))
		}
	}
	return 0
}
