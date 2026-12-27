//go:build linux && amd64

package sandbox

import (
	"syscall"
	"testing"
)

func TestBuildAllowedSyscalls_FSWriteLegacyAMD64(t *testing.T) {
	allowed := buildAllowedSyscalls(CapFSWrite)

	// File mutation syscalls should be present
	fsSyscalls := []uint32{
		syscall.SYS_RENAME, syscall.SYS_CHMOD, syscall.SYS_CHOWN,
		syscall.SYS_MKDIR, syscall.SYS_UNLINK, syscall.SYS_RMDIR,
	}
	for _, sc := range fsSyscalls {
		if !allowed[sc] {
			t.Errorf("file mutation syscall %d should be allowed with CapFSWrite", sc)
		}
	}
}
