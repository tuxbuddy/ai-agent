//go:build !linux

package sandbox

import "os/exec"

// BwrapBackend stub for non-Linux platforms.
type BwrapBackend struct{}

func NewBwrapBackend(bwrapPath string) *BwrapBackend { return &BwrapBackend{} }

// NewBwrapBackendWithSharedTmp 与 Linux 侧同名构造的非 Linux 桩：
// bubblewrap 仅存在于 Linux，非 Linux 平台永远不可用。
func NewBwrapBackendWithSharedTmp(bwrapPath, sharedTmpDir string) *BwrapBackend {
	return &BwrapBackend{}
}
func (b *BwrapBackend) Type() BackendType { return BackendBwrap }
func (b *BwrapBackend) Available() bool   { return false }
func (b *BwrapBackend) BwrapPath() string { return "" }
func (b *BwrapBackend) Capabilities() BackendCapabilities {
	return BackendCapabilities{}
}

func (b *BwrapBackend) WrapCommand(cmd *exec.Cmd, policy *SandboxPolicy) error {
	return nil
}
