//go:build !linux && !darwin && !windows && !freebsd && !netbsd && !openbsd && !dragonfly

package platform

import (
	"fmt"
	"os"
	"runtime"
)

func DetectMemoryGB() int {
	fmt.Fprintf(os.Stderr, "unsupported platform for hardware inventory: %s/%s\n", runtime.GOOS, runtime.GOARCH)
	os.Exit(1)
	return 0
}
