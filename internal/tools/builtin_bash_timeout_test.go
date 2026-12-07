package tools

import (
	"testing"
)

// Phase-6 unit tests for the bash-command timeout configuration.
//
// These tests exercise the pure getBashDefaultTimeoutSec / getBashMaxTimeoutSec
// helpers. They deliberately avoid running real commands so they complete in
// microseconds and are safe for -short.

func TestBashTimeout_DefaultsWithoutEnv(t *testing.T) {
	t.Setenv("TUXAI_BASH_DEFAULT_TIMEOUT_SEC", "")
	t.Setenv("TUXAI_BASH_MAX_TIMEOUT_SEC", "")

	if got := getBashDefaultTimeoutSec(); got != defaultBashTimeoutSec {
		t.Errorf("default = %d, want %d", got, defaultBashTimeoutSec)
	}
	if got := getBashMaxTimeoutSec(); got != maxBashTimeoutSec {
		t.Errorf("max = %d, want %d", got, maxBashTimeoutSec)
	}
}

func TestBashTimeout_EnvOverrideDefault(t *testing.T) {
	t.Setenv("TUXAI_BASH_DEFAULT_TIMEOUT_SEC", "45")
	t.Setenv("TUXAI_BASH_MAX_TIMEOUT_SEC", "")

	if got := getBashDefaultTimeoutSec(); got != 45 {
		t.Errorf("default = %d, want 45", got)
	}
	// Built-in max (600) > overridden default (45), so max stays at 600.
	if got := getBashMaxTimeoutSec(); got != maxBashTimeoutSec {
		t.Errorf("max = %d, want %d", got, maxBashTimeoutSec)
	}
}

func TestBashTimeout_EnvOverrideMax(t *testing.T) {
	t.Setenv("TUXAI_BASH_DEFAULT_TIMEOUT_SEC", "")
	t.Setenv("TUXAI_BASH_MAX_TIMEOUT_SEC", "1800") // 30 minutes

	if got := getBashMaxTimeoutSec(); got != 1800 {
		t.Errorf("max = %d, want 1800", got)
	}
	if got := getBashDefaultTimeoutSec(); got != defaultBashTimeoutSec {
		t.Errorf("default = %d, want %d", got, defaultBashTimeoutSec)
	}
}

// If an operator mis-configures a cap lower than the default, the cap must
// silently bump up to at least the default — i.e.
// max(defaultTimeout, maxTimeout) behaviour.
func TestBashTimeout_MaxClampedToAtLeastDefault(t *testing.T) {
	t.Setenv("TUXAI_BASH_DEFAULT_TIMEOUT_SEC", "120")
	t.Setenv("TUXAI_BASH_MAX_TIMEOUT_SEC", "30") // absurdly low

	if got := getBashMaxTimeoutSec(); got != 120 {
		t.Errorf("max = %d, want 120 (bumped to default)", got)
	}
}

// Garbage / non-numeric env values must be ignored silently.
func TestBashTimeout_InvalidEnvIgnored(t *testing.T) {
	cases := []struct {
		name string
		val  string
	}{
		{"empty", ""},
		{"non-numeric", "abc"},
		{"zero", "0"},
		{"negative", "-10"},
	}
	for _, tc := range cases {
		t.Run("default/"+tc.name, func(t *testing.T) {
			t.Setenv("TUXAI_BASH_DEFAULT_TIMEOUT_SEC", tc.val)
			if got := getBashDefaultTimeoutSec(); got != defaultBashTimeoutSec {
				t.Errorf("default = %d, want %d for env=%q", got, defaultBashTimeoutSec, tc.val)
			}
		})
		t.Run("max/"+tc.name, func(t *testing.T) {
			t.Setenv("TUXAI_BASH_DEFAULT_TIMEOUT_SEC", "")
			t.Setenv("TUXAI_BASH_MAX_TIMEOUT_SEC", tc.val)
			if got := getBashMaxTimeoutSec(); got != maxBashTimeoutSec {
				t.Errorf("max = %d, want %d for env=%q", got, maxBashTimeoutSec, tc.val)
			}
		})
	}
}
