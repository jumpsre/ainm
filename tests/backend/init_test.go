package backend_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitPreflight(t *testing.T) {
	script, err := filepath.Abs("../../deploy/compose/init.sh")
	check(t, err)
	for _, tc := range []struct{ name, diagnostic string }{
		{"relative", "SECRETS_DIR must be an absolute path"},
		{"missing-openssl", "openssl"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			target := "secrets"
			if tc.name == "missing-openssl" {
				target = filepath.Join(dir, target)
			}
			cmd := exec.CommandContext(t.Context(), "/bin/sh", script)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "SECRETS_DIR="+target)
			if tc.name == "missing-openssl" {
				cmd.Env = append(cmd.Env, "PATH="+dir)
			}
			out, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), tc.diagnostic) {
				t.Fatalf("unexpected init result %v: %s", err, out)
			}
			entries, err := os.ReadDir(dir)
			check(t, err)
			if len(entries) != 0 {
				t.Fatalf("init left %v", entries)
			}
		})
	}
}
