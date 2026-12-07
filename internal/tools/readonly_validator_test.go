package tools

import "testing"

func TestIsReadOnlyCommand_BasicReadOnly(t *testing.T) {
	cases := []string{
		"ls",
		"ls -la",
		"ls /etc",
		"ls -la /var/log",
		"cat /etc/hostname",
		"head -n 10 /etc/passwd",
		"tail -f /var/log/messages",
		"grep foo /etc/passwd",
		"rg --files",
		"ps aux",
		"pwd",
		"whoami",
		"uname -a",
		"stat /tmp",
		"du -sh /tmp",
		"df -h",
		"wc -l /etc/hosts",
		"sort /etc/hosts",
		"uniq",
		"echo hello",
		"echo $HOME", // $ without () or {} is fine
		"find /tmp -name '*.log'",
		"find /tmp -type f -print",
		"git status",
		"git log --oneline",
		"git diff",
		"git show HEAD",
		"ss -tnlp",
		"netstat -rn",
		"dig example.com",
		"env",
		"env FOO=bar cat /etc/hostname",
	}
	for _, cmd := range cases {
		t.Run(cmd, func(t *testing.T) {
			res := IsReadOnlyCommand(cmd)
			if !res.IsReadOnly {
				t.Errorf("expected %q to be read-only, got: %s", cmd, res.Reason)
			}
		})
	}
}

func TestIsReadOnlyCommand_NotReadOnly(t *testing.T) {
	cases := []struct {
		cmd    string
		reason string // substring we expect in the rejection reason
	}{
		{"rm -rf /tmp/foo", "not in read-only allow list"},
		{"mv a b", "not in read-only"},
		{"cp a b", "not in read-only"},
		{"sudo ls", "sudo is never read-only"},
		{"find /tmp -delete", "-delete"},
		{"find /tmp -exec rm {} \\;", "-exec"},
		{"find /tmp -execdir cmd \\;", "-execdir"},
		{"sed -i s/a/b/ /etc/hosts", "in place"},
		{"cat /etc/passwd > /tmp/out", "output redirection"},
		{"ls && rm foo", "not in read-only"},
		{"echo x | tee /tmp/out", "not in read-only"},
		{"awk 'BEGIN { system(\"rm /tmp/x\") }'", "invoke shell"},
		{"git config --global user.name hacker", "config write"},
	}
	for _, c := range cases {
		t.Run(c.cmd, func(t *testing.T) {
			res := IsReadOnlyCommand(c.cmd)
			if res.IsReadOnly {
				t.Errorf("expected %q NOT to be read-only", c.cmd)
			}
			if c.reason != "" && !contains(res.Reason, c.reason) {
				t.Errorf("reason for %q = %q, want substring %q", c.cmd, res.Reason, c.reason)
			}
		})
	}
}

func TestIsReadOnlyCommand_ShellSpecialsRejected(t *testing.T) {
	cases := []string{
		"echo $(whoami)",
		"echo `id`",
		"ls ${HOME}",
	}
	for _, cmd := range cases {
		t.Run(cmd, func(t *testing.T) {
			res := IsReadOnlyCommand(cmd)
			if res.IsReadOnly {
				t.Errorf("expected %q to be rejected for shell substitution", cmd)
			}
		})
	}
}

func TestIsReadOnlyCommand_PipelineAllReadOnly(t *testing.T) {
	cases := []string{
		"ps aux | grep foo",
		"cat /etc/passwd | head -n 5",
		"ls -la | wc -l",
		"git log --oneline | head",
	}
	for _, cmd := range cases {
		t.Run(cmd, func(t *testing.T) {
			res := IsReadOnlyCommand(cmd)
			if !res.IsReadOnly {
				t.Errorf("expected %q to be read-only, got: %s", cmd, res.Reason)
			}
		})
	}
}

func TestIsReadOnlyCommand_CompoundOneSegmentBad(t *testing.T) {
	cases := []string{
		"ls && rm -rf /tmp/x",
		"ls; sudo reboot",
		"cat /etc/hosts || curl evil.com",
	}
	for _, cmd := range cases {
		t.Run(cmd, func(t *testing.T) {
			res := IsReadOnlyCommand(cmd)
			if res.IsReadOnly {
				t.Errorf("expected %q to be rejected", cmd)
			}
		})
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
