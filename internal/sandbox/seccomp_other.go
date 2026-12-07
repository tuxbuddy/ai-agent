//go:build !linux

package sandbox

// ApplySeccomp is a no-op on non-Linux platforms.
func ApplySeccomp(policy *SandboxPolicy) error {
	return nil
}
