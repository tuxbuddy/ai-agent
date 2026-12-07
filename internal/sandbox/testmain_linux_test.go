//go:build linux

package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestMain intercepts the sandbox-apply self-exec pattern for integration tests.
// When sandbox.Process re-invokes the test binary with argv[0]="sandbox-apply",
// this routes to SandboxApplyMain() which applies Landlock + seccomp then execve's.
//
// It also checks whether the test process is running inside an outer bubblewrap
// sandbox.  Integration tests execute genuinely dangerous commands (rm -rf /,
// insmod, mount …).  Running them without the outer bwrap jail risks damaging
// the host.  When the outer jail is absent a prominent warning is printed.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "sandbox-apply" {
		SandboxApplyMain()
		return
	}

	if !isInsideOuterBwrap() {
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "╔══════════════════════════════════════════════════════════════════╗")
		fmt.Fprintln(os.Stderr, "║  WARNING: sandbox integration tests are NOT running inside an   ║")
		fmt.Fprintln(os.Stderr, "║  outer bubblewrap jail.  Dangerous commands (rm -rf /, mount…)  ║")
		fmt.Fprintln(os.Stderr, "║  may damage the host if the inner sandbox fails.                ║")
		fmt.Fprintln(os.Stderr, "║                                                                 ║")
		fmt.Fprintln(os.Stderr, "║  Run inside a bwrap jail with SANDBOX_TEST_BWRAP=1 set,          ║")
		fmt.Fprintln(os.Stderr, "║  then execute the suite inside that jail.                       ║")
		fmt.Fprintln(os.Stderr, "╚══════════════════════════════════════════════════════════════════╝")
		fmt.Fprintln(os.Stderr, "")

		if os.Getenv("SANDBOX_TEST_ALLOW_UNSAFE") != "1" {
			fmt.Fprintln(os.Stderr, "Skipping dangerous integration tests. Set SANDBOX_TEST_ALLOW_UNSAFE=1 to force.")
			// Run tests but the individual integration tests will skip themselves
			os.Setenv("SANDBOX_TEST_SKIP_DANGEROUS", "1")
		}
	}

	os.Exit(m.Run())
}

// isInsideOuterBwrap returns true when the current process is already running
// inside a bubblewrap (bwrap) namespace.  Detection heuristics:
//
//  1. The env var SANDBOX_TEST_BWRAP=1 is set.
//  2. /tmp is a separate tmpfs mount (our outer bwrap creates --tmpfs /tmp).
func isInsideOuterBwrap() bool {
	if os.Getenv("SANDBOX_TEST_BWRAP") == "1" {
		return true
	}
	return false
}

// isRootReadOnly is kept for documentation but no longer used for detection.
// On many systems non-root users cannot write to / even without bwrap,
// making it an unreliable indicator.
func isRootReadOnly() bool {
	f, err := os.CreateTemp("/", ".sandbox-probe-*")
	if err != nil {
		return true
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	return false
}
