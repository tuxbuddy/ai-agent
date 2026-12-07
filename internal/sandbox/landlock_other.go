//go:build !linux

package sandbox

// LandlockBackend stub for non-Linux platforms.
type LandlockBackend struct{}

func NewLandlockBackend(abiVersion int) *LandlockBackend { return &LandlockBackend{} }
func (l *LandlockBackend) Type() BackendType             { return BackendLandlock }
func (l *LandlockBackend) Available() bool                { return false }
func (l *LandlockBackend) ABIVersion() int                { return 0 }
func (l *LandlockBackend) Capabilities() BackendCapabilities {
	return BackendCapabilities{}
}

// ApplyLandlock is a no-op on non-Linux.
func ApplyLandlock(policy *SandboxPolicy, abiVersion int) error {
	return nil
}
