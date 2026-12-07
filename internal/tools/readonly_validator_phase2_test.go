package tools

import "testing"

// Phase 2: additional whitelist entries — go/python/node/npm/docker/kubectl/gh
// read-only subcommands, plus the new pure-text filters.
func TestIsReadOnlyCommand_Phase2Whitelist(t *testing.T) {
	readOnly := []string{
		// Language / runtime version probes
		"go version",
		"go env",
		"go env GOPATH",
		"go list ./...",
		"go vet ./...",
		"python --version",
		"python -V",
		"python3 --version",
		"node -v",
		"node --version",

		// npm / yarn / pnpm — list/info/view/version flavors
		"npm --version",
		"npm -v",
		"npm ls",
		"npm list",
		"npm config get prefix",
		"yarn --version",
		"yarn info lodash",
		"pnpm list",
		"pnpm why react",

		// docker — list & inspect only
		"docker ps",
		"docker ps -a",
		"docker images",
		"docker inspect foo",
		"docker logs mycontainer",
		"docker network ls",
		"docker volume ls",

		// kubectl — get / describe / config view
		"kubectl get pods",
		"kubectl get pods -n kube-system",
		"kubectl describe pod foo",
		"kubectl config view",
		"kubectl config get-contexts",
		"kubectl auth can-i get pods",
		"kubectl version",

		// helm
		"helm list",
		"helm status myrel",

		// gh
		"gh --version",
		"gh pr list",
		"gh issue view 42",
		"gh auth status",

		// Pure text filters
		"nl /etc/hosts",
		"tac /etc/hosts",
		"rev",
		"fmt /etc/hosts",
		"fold -w 80",
		"column -t",
		"expand /etc/hosts",
		"tr a-z A-Z",
		"od -c /etc/hostname",
		"hexdump -C /bin/ls",
		"strings /bin/ls",
		"b2sum /etc/hosts",
		"cksum /etc/hosts",
	}
	for _, cmd := range readOnly {
		t.Run("ro/"+cmd, func(t *testing.T) {
			res := IsReadOnlyCommand(cmd)
			if !res.IsReadOnly {
				t.Errorf("expected %q to be read-only; reason: %s", cmd, res.Reason)
			}
		})
	}
}

// Phase 2: additions to the *non*-read-only side — write-verbs that we must
// still reject even for the newly-added commands.
func TestIsReadOnlyCommand_Phase2Writes(t *testing.T) {
	writes := []struct {
		cmd    string
		reason string
	}{
		{"go fmt ./...", "go fmt"},
		{"go env -w GOPROXY=off", "go env -w"},
		{"npm install", "is not read-only"},
		{"npm config set prefix /tmp", "npm config set"},
		{"docker run ubuntu", "is not read-only"},
		{"docker network create mynet", "write operation"},
		{"docker volume rm myvol", "write operation"},
		{"kubectl apply -f x.yaml", "is not read-only"},
		{"kubectl config set-cluster foo", "mutates kubeconfig"},
		{"kubectl auth reconcile", "may be a write"},
		{"gh pr merge 42", "not a known read-only verb"},
		{"gh auth login", "may modify credentials"},
		{"gh api -X POST /repos/foo/bar", "explicit method"},
		{"xxd -r hex.txt", "reverse"},
	}
	for _, tc := range writes {
		t.Run("write/"+tc.cmd, func(t *testing.T) {
			res := IsReadOnlyCommand(tc.cmd)
			if res.IsReadOnly {
				t.Errorf("expected %q to be rejected; was allowed", tc.cmd)
				return
			}
			if tc.reason != "" && !containsCI(res.Reason, tc.reason) {
				t.Errorf("expected reason for %q to contain %q, got: %s", tc.cmd, tc.reason, res.Reason)
			}
		})
	}
}

// Minor test helper: case-insensitive substring check so we don't get tripped
// up by capitalization differences in rejection reasons.
func containsCI(haystack, needle string) bool {
	return len(haystack) >= len(needle) && indexFold(haystack, needle) >= 0
}

func indexFold(s, substr string) int {
	// Tiny ASCII-only case-fold search; sufficient for test-only usage.
	if substr == "" {
		return 0
	}
	for i := 0; i+len(substr) <= len(s); i++ {
		match := true
		for j := 0; j < len(substr); j++ {
			a := s[i+j]
			b := substr[j]
			if 'A' <= a && a <= 'Z' {
				a += 32
			}
			if 'A' <= b && b <= 'Z' {
				b += 32
			}
			if a != b {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}
