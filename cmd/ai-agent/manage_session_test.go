package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestPersonalTokenFromStream(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"personal.example.signature\r\n", "personal.example.signature"},
		{"abc", "abc"}, {"", ""}, {"\n", ""}, {"one\ntwo\n", ""}, {"msk_example", ""}, {"Bearer secret", ""},
		{"a\x00b", ""}, {strings.Repeat("x", maxManageToken+1), ""},
	} {
		f, err := os.CreateTemp(t.TempDir(), "stdin")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.WriteString(tc.raw); err != nil {
			t.Fatal(err)
		}
		if _, err = f.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		got, err := readPersonalToken(f, &output)
		f.Close()
		if got != tc.want || (err != nil) != (tc.want == "") || output.Len() != 0 {
			t.Error("unexpected credential handling")
		}
	}
}

func TestPersonalSessionRequiresTLSAndNoEmbeddedCredentials(t *testing.T) {
	for s, want := range map[string]bool{
		"https://manage.example:443": true, "https://gateway.example/manage": true,
		"http://manage.example": false, "https://": false, "https://user:secret@manage.example": false,
		"https://manage.example?token=secret": false, "https://manage.example#token": false,
	} {
		if sessionEndpoint(s) != want {
			t.Errorf("unexpected session URL validation for %q", s)
		}
	}
}

func TestSessionRefusesPresetToken(t *testing.T) {
	t.Setenv("AI_AGENT_MODE", "hybrid")
	t.Setenv("MANAGE_SERVICE_BASE_URL", "https://manage.example")
	t.Setenv("MANAGE_SERVICE_TOKEN", "preset-example")
	file, err := os.CreateTemp(t.TempDir(), "cfg-*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	file.WriteString("mode:\n  name: hybrid\n  manage:\n    base_url: https://manage.example\n")
	file.Close()
	var out bytes.Buffer
	_, err = startManageSession(file.Name(), nil, &out)
	if err == nil || !strings.Contains(err.Error(), "预置") || out.Len() > 0 {
		t.Errorf("expected rejection before token input, got %v", err)
	}
}
