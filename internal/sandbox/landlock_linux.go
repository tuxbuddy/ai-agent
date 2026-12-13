//go:build linux

package sandbox

import (
	"fmt"
	"os/exec"
	"unsafe"

	"golang.org/x/sys/unix"
)

// LandlockBackend implements SandboxBackend using Landlock LSM.
type LandlockBackend struct {
	abiVersion int
}

// NewLandlockBackend creates a new Landlock backend.
func NewLandlockBackend(abiVersion int) *LandlockBackend {
	return &LandlockBackend{abiVersion: abiVersion}
}

func (l *LandlockBackend) Type() BackendType { return BackendLandlock }

func (l *LandlockBackend) Available() bool { return l.abiVersion > 0 }

func (l *LandlockBackend) Capabilities() BackendCapabilities {
	return BackendCapabilities{
		FSIsolation:  true,
		NetIsolation: l.abiVersion >= 4, // Landlock v4 adds network control
		PIDIsolation: false,
		SeccompPass:  false, // Landlock uses sandbox-apply subprocess
		Details: map[string]interface{}{
			"abi_version": l.abiVersion,
		},
	}
}

// ABIVersion returns the detected Landlock ABI version.
func (l *LandlockBackend) ABIVersion() int {
	return l.abiVersion
}

// landlock raw syscall wrappers (golang.org/x/sys v0.37 has struct types and
// constants but no wrapper functions)

func landlockCreateRuleset(attr *unix.LandlockRulesetAttr, flags uint32) (int, error) {
	var attrPtr unsafe.Pointer
	var attrSize uintptr
	if attr != nil {
		attrPtr = unsafe.Pointer(attr)
		attrSize = unsafe.Sizeof(*attr)
	}
	fd, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET,
		uintptr(attrPtr), attrSize, uintptr(flags))
	if errno != 0 {
		return 0, errno
	}
	return int(fd), nil
}

func landlockAddRule(rulesetFd int, ruleType int, ruleAttr unsafe.Pointer, flags uint32) error {
	_, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE,
		uintptr(rulesetFd), uintptr(ruleType), uintptr(ruleAttr),
		uintptr(flags), 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}

func landlockRestrictSelf(rulesetFd int, flags uint32) error {
	_, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF,
		uintptr(rulesetFd), uintptr(flags), 0)
	if errno != 0 {
		return errno
	}
	return nil
}

// ApplyLandlock applies Landlock rules in the current process.
// WARNING: Once applied, restrictions are IRREVERSIBLE.
// This should only be called in the sandbox-apply child process.
func ApplyLandlock(policy *SandboxPolicy, abiVersion int) error {
	if len(policy.PathRules) == 0 {
		return nil // No rules to apply
	}

	// 1. Build handled_access_fs mask
	var handledAccess uint64
	handledAccess = unix.LANDLOCK_ACCESS_FS_EXECUTE |
		unix.LANDLOCK_ACCESS_FS_READ_FILE |
		unix.LANDLOCK_ACCESS_FS_READ_DIR |
		unix.LANDLOCK_ACCESS_FS_WRITE_FILE |
		unix.LANDLOCK_ACCESS_FS_REMOVE_FILE |
		unix.LANDLOCK_ACCESS_FS_REMOVE_DIR |
		unix.LANDLOCK_ACCESS_FS_MAKE_CHAR |
		unix.LANDLOCK_ACCESS_FS_MAKE_DIR |
		unix.LANDLOCK_ACCESS_FS_MAKE_REG |
		unix.LANDLOCK_ACCESS_FS_MAKE_SOCK |
		unix.LANDLOCK_ACCESS_FS_MAKE_FIFO |
		unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK |
		unix.LANDLOCK_ACCESS_FS_MAKE_SYM

	if abiVersion >= 2 {
		handledAccess |= unix.LANDLOCK_ACCESS_FS_REFER
	}
	if abiVersion >= 3 {
		handledAccess |= unix.LANDLOCK_ACCESS_FS_TRUNCATE
	}

	// 2. Create ruleset
	rulesetFd, err := landlockCreateRuleset(
		&unix.LandlockRulesetAttr{Handled_access_fs: handledAccess},
		0,
	)
	if err != nil {
		return fmt.Errorf("create ruleset: %w", err)
	}
	defer unix.Close(rulesetFd)

	// 3. Add path rules
	for _, rule := range policy.PathRules {
		access := capToLandlockAccess(rule.Access, abiVersion)
		if access == 0 {
			continue
		}

		fd, err := unix.Open(rule.Path, unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			// Path doesn't exist — skip, don't block
			continue
		}

		pathBeneath := unix.LandlockPathBeneathAttr{
			Allowed_access: access,
			Parent_fd:      int32(fd),
		}
		err = landlockAddRule(rulesetFd, unix.LANDLOCK_RULE_PATH_BENEATH, unsafe.Pointer(&pathBeneath), 0)
		unix.Close(fd)
		if err != nil {
			return fmt.Errorf("add rule for %s: %w", rule.Path, err)
		}
	}

	// 4. Set NO_NEW_PRIVS (required before restrict_self)
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("set no_new_privs: %w", err)
	}

	// 5. Activate Landlock (IRREVERSIBLE)
	if err := landlockRestrictSelf(rulesetFd, 0); err != nil {
		return fmt.Errorf("restrict self: %w", err)
	}

	return nil
}

// capToLandlockAccess converts Capability flags to Landlock access bits.
func capToLandlockAccess(cap Capability, abiVersion int) uint64 {
	var access uint64

	if cap&CapFSRead != 0 {
		access |= unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_READ_DIR
	}
	if cap&CapFSWrite != 0 {
		access |= unix.LANDLOCK_ACCESS_FS_WRITE_FILE
		if abiVersion >= 3 {
			access |= unix.LANDLOCK_ACCESS_FS_TRUNCATE
		}
	}
	if cap&CapFSCreate != 0 {
		access |= unix.LANDLOCK_ACCESS_FS_MAKE_REG | unix.LANDLOCK_ACCESS_FS_MAKE_DIR |
			unix.LANDLOCK_ACCESS_FS_MAKE_SYM
	}
	if cap&CapFSDelete != 0 {
		access |= unix.LANDLOCK_ACCESS_FS_REMOVE_FILE | unix.LANDLOCK_ACCESS_FS_REMOVE_DIR
	}
	if cap&CapFSExecute != 0 {
		access |= unix.LANDLOCK_ACCESS_FS_EXECUTE
	}
	if cap&CapFSMakeDir != 0 {
		access |= unix.LANDLOCK_ACCESS_FS_MAKE_DIR
	}
	if cap&CapFSRemoveDir != 0 {
		access |= unix.LANDLOCK_ACCESS_FS_REMOVE_DIR
	}

	return access
}

// WrapCommandLandlock prepares a command for Landlock-based sandbox execution.
// For Landlock, this means using the sandbox-apply self-exec pattern.
func WrapCommandLandlock(cmd *exec.Cmd, policy *SandboxPolicy) error {
	// Landlock doesn't modify the command itself — it uses the sandbox-apply
	// subprocess pattern. This is handled in process.go.
	// This method exists for interface compatibility but is not used directly.
	return nil
}
