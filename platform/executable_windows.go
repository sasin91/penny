//go:build windows

package platform

import (
	"os"
	"path/filepath"
)

func executableCandidates(name string) []string {
	candidates := []string{name}

	home := os.Getenv("USERPROFILE")
	if home == "" {
		home = os.Getenv("HOME")
	}
	if home == "" {
		return candidates
	}

	localBin := filepath.Join(home, ".local", "bin")
	windowsNames := []string{name, name + ".exe", name + ".cmd", name + ".bat"}
	for _, candidate := range windowsNames {
		candidates = append(candidates, filepath.Join(localBin, candidate))
	}
	return dedupeStrings(candidates)
}
