//go:build !linux

package sandbox

// DetectLandlock returns 0 on non-Linux platforms.
func DetectLandlock() int { return 0 }

// DetectBwrap returns empty on non-Linux platforms.
func DetectBwrap() (string, bool) { return "", false }

// BwrapFeatures describes which optional features the installed bwrap supports.
type BwrapFeatures struct {
	ClearEnv bool
}

// DetectBwrapFeatures returns empty features on non-Linux platforms.
func DetectBwrapFeatures(bwrapPath string) BwrapFeatures { return BwrapFeatures{} }

// DetectUserNamespace returns false on non-Linux platforms.
func DetectUserNamespace() bool { return false }

// DetectSeccomp returns false on non-Linux platforms.
func DetectSeccomp() bool { return false }

// DetectSystemCapabilities returns empty capabilities on non-Linux.
func DetectSystemCapabilities() *SystemCapabilities {
	return &SystemCapabilities{
		ActiveBackend: BackendNone,
	}
}
