//go:build linux

package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/tuxbuddy/tuxai-agent/internal/sandbox"
)

// TestMain intercepts the sandbox-apply self-exec pattern.
//
// When sandbox.Process re-invokes the test binary with argv[0]="sandbox-apply",
// this TestMain detects it and routes to sandbox.SandboxApplyMain(), which
// applies Landlock + seccomp and then execve's the actual command.
//
// Without this, the test binary would try to parse "-policy-fd" as a test flag
// and fail with "flag provided but not defined".
//
// It also checks whether the test process is running inside an outer bubblewrap
// sandbox to prevent dangerous e2e tests from damaging the host.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "sandbox-apply" {
		sandbox.SandboxApplyMain()
		// SandboxApplyMain calls os.Exit or syscall.Exec; never returns.
		return
	}

	if !isInsideOuterBwrap() {
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "╔══════════════════════════════════════════════════════════════════╗")
		fmt.Fprintln(os.Stderr, "║  WARNING: e2e sandbox tests are NOT running inside an outer     ║")
		fmt.Fprintln(os.Stderr, "║  bubblewrap jail.  Dangerous commands may damage the host if    ║")
		fmt.Fprintln(os.Stderr, "║  the sandbox under test fails.                                  ║")
		fmt.Fprintln(os.Stderr, "║                                                                 ║")
		fmt.Fprintln(os.Stderr, "║  Run inside a bwrap jail with SANDBOX_TEST_BWRAP=1 set,          ║")
		fmt.Fprintln(os.Stderr, "║  then execute the suite inside that jail.                       ║")
		fmt.Fprintln(os.Stderr, "╚══════════════════════════════════════════════════════════════════╝")
		fmt.Fprintln(os.Stderr, "")

		if os.Getenv("SANDBOX_TEST_ALLOW_UNSAFE") != "1" {
			fmt.Fprintln(os.Stderr, "Skipping dangerous e2e tests. Set SANDBOX_TEST_ALLOW_UNSAFE=1 to force.")
			os.Setenv("SANDBOX_TEST_SKIP_DANGEROUS", "1")
		}
	}

	os.Exit(m.Run())
}

// isInsideOuterBwrap returns true when the current process is already running
// inside a bubblewrap (bwrap) namespace.
func isInsideOuterBwrap() bool {
	if os.Getenv("SANDBOX_TEST_BWRAP") == "1" {
		return true
	}
	return false
}

// isRootReadOnly is kept for documentation but no longer used for detection.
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
