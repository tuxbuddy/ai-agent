package config

import (
	"runtime"
	"strings"
	"testing"
)

func TestGetEnvironmentInfo(t *testing.T) {
	env := GetEnvironmentInfo()

	t.Run("BasicFields", func(t *testing.T) {
		if env.OS == "" {
			t.Error("OS should not be empty")
		}
		if env.OS != runtime.GOOS {
			t.Errorf("OS = %s, expected %s", env.OS, runtime.GOOS)
		}

		if env.Architecture == "" {
			t.Error("Architecture should not be empty")
		}
		if env.Architecture != runtime.GOARCH {
			t.Errorf("Architecture = %s, expected %s", env.Architecture, runtime.GOARCH)
		}

		t.Logf("OS: %s", env.OS)
		t.Logf("OS Version: %s", env.OSVersion)
		t.Logf("Architecture: %s", env.Architecture)
	})

	t.Run("KernelVersion", func(t *testing.T) {
		if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
			if env.KernelVersion == "" {
				t.Error("KernelVersion should not be empty on Linux/macOS")
			}
		}
		t.Logf("Kernel Version: %s", env.KernelVersion)
	})

	t.Run("Shell", func(t *testing.T) {
		if env.Shell == "" {
			t.Error("Shell should not be empty")
		}
		t.Logf("Shell: %s", env.Shell)
	})

	t.Run("Directories", func(t *testing.T) {
		if env.HomeDir == "" {
			t.Error("HomeDir should not be empty")
		}
		if env.WorkingDir == "" {
			t.Error("WorkingDir should not be empty")
		}
		t.Logf("Home Directory: %s", env.HomeDir)
		t.Logf("Working Directory: %s", env.WorkingDir)
	})

	t.Run("UserAndHost", func(t *testing.T) {
		if env.User == "" {
			t.Log("Warning: User is empty")
		} else {
			t.Logf("User: %s", env.User)
		}

		if env.Hostname == "" {
			t.Log("Warning: Hostname is empty")
		} else {
			t.Logf("Hostname: %s", env.Hostname)
		}
	})

	t.Run("CPUInfo", func(t *testing.T) {
		if env.CPUInfo == nil {
			t.Error("CPUInfo should not be nil")
		} else {
			if env.CPUInfo.Cores <= 0 {
				t.Error("CPU cores should be greater than 0")
			}
			if env.CPUInfo.Threads <= 0 {
				t.Error("CPU threads should be greater than 0")
			}
			t.Logf("CPU Model: %s", env.CPUInfo.Model)
			t.Logf("CPU Cores: %d", env.CPUInfo.Cores)
			t.Logf("CPU Threads: %d", env.CPUInfo.Threads)
		}
	})

	t.Run("MemoryInfo", func(t *testing.T) {
		if env.MemoryInfo == nil {
			t.Error("MemoryInfo should not be nil")
		} else {
			if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
				if env.MemoryInfo.TotalMB <= 0 {
					t.Error("Total memory should be greater than 0")
				}
			}
			t.Logf("Total Memory: %d MB", env.MemoryInfo.TotalMB)
			t.Logf("Free Memory: %d MB", env.MemoryInfo.FreeMB)
		}
	})

	t.Run("InstalledTools", func(t *testing.T) {
		if env.InstalledTools == nil {
			t.Error("InstalledTools should not be nil")
		}
		t.Logf("Installed Tools: %v", env.InstalledTools)
	})
}

func TestFormatEnvironmentPrompt(t *testing.T) {
	env := GetEnvironmentInfo()
	prompt := env.FormatEnvironmentPrompt()

	if prompt == "" {
		t.Fatal("Formatted prompt should not be empty")
	}

	// Check for key sections
	if !strings.Contains(prompt, "Environment Information") {
		t.Error("Prompt should contain 'Environment Information' header")
	}

	if !strings.Contains(prompt, "Operating System") {
		t.Error("Prompt should contain 'Operating System' information")
	}

	if !strings.Contains(prompt, "Response Guidelines") {
		t.Error("Prompt should contain 'Response Guidelines'")
	}

	t.Logf("Generated prompt:\n%s", prompt)
}

func TestGetOSType(t *testing.T) {
	testCases := []struct {
		goos     string
		expected string
	}{
		{"linux", "linux"},
		{"darwin", "macos"},
		{"windows", "windows"},
		{"freebsd", "freebsd"},
	}

	for _, tc := range testCases {
		t.Run(tc.goos, func(t *testing.T) {
			env := &EnvironmentInfo{OS: tc.goos}
			osType := env.GetOSType()
			if osType != tc.expected {
				t.Errorf("GetOSType() = %s, expected %s", osType, tc.expected)
			}
		})
	}
}

func TestDetectOSVersion(t *testing.T) {
	version := detectOSVersion()
	if version == "" {
		t.Error("OS version should not be empty")
	}
	t.Logf("Detected OS version: %s", version)
}


func TestFormatEnvironmentPrompt_Ubuntu(t *testing.T) {
	env := &EnvironmentInfo{
		OS:           "linux",
		OSVersion:    "Ubuntu 20.04.3 LTS",
		Architecture: "amd64",
		Shell:        "bash",
		WorkingDir:   "/home/user/project",
	}

	prompt := env.FormatEnvironmentPrompt()

	// Should contain Ubuntu-specific guidance
	if !strings.Contains(prompt, "apt") {
		t.Error("Prompt should mention apt for package management")
	}

	if !strings.Contains(prompt, "systemctl") {
		t.Error("Prompt should mention systemctl for service management")
	}

	t.Logf("Ubuntu prompt:\n%s", prompt)
}

func TestFormatEnvironmentPrompt_macOS(t *testing.T) {
	env := &EnvironmentInfo{
		OS:           "darwin",
		OSVersion:    "macOS 13.0",
		Architecture: "arm64",
		Shell:        "zsh",
		WorkingDir:   "/Users/user/project",
	}

	prompt := env.FormatEnvironmentPrompt()

	// Should contain macOS-specific guidance based on env.OS
	if !strings.Contains(prompt, "brew") {
		t.Error("Prompt should mention brew for package management")
	}

	if !strings.Contains(prompt, "launchctl") {
		t.Error("Prompt should mention launchctl for service management")
	}

	t.Logf("macOS prompt:\n%s", prompt)
}

func TestAgentConfig_GetEnvironmentInfo(t *testing.T) {
	config := DefaultConfig()

	env1 := config.GetEnvironmentInfo()
	if env1 == nil {
		t.Fatal("Environment info should not be nil")
	}

	// Should return the same instance on subsequent calls
	env2 := config.GetEnvironmentInfo()
	if env1 != env2 {
		t.Error("GetEnvironmentInfo should return the same instance")
	}
}

func TestLoadConfig_PopulatesEnvironmentInfo(t *testing.T) {
	// Create temp config file
	tmpDir := t.TempDir()
	configPath := tmpDir + "/config.json"

	config := DefaultConfig()
	if err := config.SaveConfig(configPath); err != nil {
		t.Fatalf("Failed to save config: %v", err)
	}

	// Load config
	loadedConfig, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}

	// Environment info should be populated
	env := loadedConfig.GetEnvironmentInfo()
	if env == nil {
		t.Error("Environment info should be populated after loading config")
	}
	if env != nil && env.OS == "" {
		t.Error("Environment OS should not be empty")
	}
}

func TestDetectKernelVersion(t *testing.T) {
	version := detectKernelVersion()
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		if version == "" {
			t.Error("Kernel version should not be empty on Linux/macOS")
		}
	}
	t.Logf("Detected kernel version: %s", version)
}

func TestFormatEnvironmentPrompt_WithExtendedInfo(t *testing.T) {
	env := &EnvironmentInfo{
		OS:            "linux",
		OSVersion:     "Ubuntu 22.04.1 LTS",
		Architecture:  "amd64",
		KernelVersion: "5.15.0-56-generic",
		Shell:         "bash",
		User:          "developer",
		Hostname:      "dev-machine",
		WorkingDir:    "/home/developer/project",
		CPUInfo: &CPUInfo{
			Model:   "Intel(R) Core(TM) i7-10700 CPU @ 2.90GHz",
			Cores:   8,
			Threads: 16,
		},
		MemoryInfo: &MemoryInfo{
			TotalMB: 32768,
			FreeMB:  16384,
		},
		InstalledTools: map[string]string{
			"git":     "2.34.1",
			"docker":  "20.10.12",
			"python3": "3.10.6",
			"node":    "18.12.0",
			"go":      "1.19.3",
		},
	}

	prompt := env.FormatEnvironmentPrompt()

	// Check for kernel version
	if !strings.Contains(prompt, "5.15.0-56-generic") {
		t.Error("Prompt should contain kernel version")
	}

	// Check for CPU info
	if !strings.Contains(prompt, "Intel") {
		t.Error("Prompt should contain CPU model")
	}
	if !strings.Contains(prompt, "8 cores") {
		t.Error("Prompt should contain CPU cores")
	}

	// Check for memory info
	if !strings.Contains(prompt, "32") {
		t.Error("Prompt should contain total memory")
	}

	// Check for installed tools
	if !strings.Contains(prompt, "Installed Tools") {
		t.Error("Prompt should contain 'Installed Tools' section")
	}
	if !strings.Contains(prompt, "git: 2.34.1") {
		t.Error("Prompt should contain git version")
	}
	if !strings.Contains(prompt, "docker: 20.10.12") {
		t.Error("Prompt should contain docker version")
	}

	t.Logf("Extended prompt:\n%s", prompt)
}
