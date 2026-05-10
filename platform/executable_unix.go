//go:build !windows

package platform

func executableCandidates(name string) []string {
	return []string{name}
}
