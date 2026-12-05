//go:build !desktop && !e2e && !stack

// These tests call the Go toolchain, which the client test machine does
// not have (docs/plan/M3d-plan.md section 6.1).

package view

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode"
)

// The package depends on port and the standard library only.
func TestDependsOnPortAndStdlibOnly(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range strings.Fields(string(out)) {
		if p != "github.com/jumpsre/ainm/apps/desktop/internal/view" && p != "github.com/jumpsre/ainm/apps/desktop/port" {
			t.Errorf("depends on %s", p)
		}
	}
}

// No wording and no color values in the code: texts are keys and colors
// are token names (the comments may say what a key stands for).
func TestNoWordingOrColors(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	hexColor := regexp.MustCompile(`"#[0-9A-Fa-f]{6}"|rgba\(`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			code := line
			if j := strings.Index(code, "//"); j >= 0 {
				code = code[:j]
			}
			if hexColor.MatchString(code) {
				t.Errorf("%s:%d: a color value: %s", f, i+1, strings.TrimSpace(line))
			}
			for _, r := range code {
				if unicode.Is(unicode.Han, r) {
					t.Errorf("%s:%d: wording in code: %s", f, i+1, strings.TrimSpace(line))
					break
				}
			}
		}
	}
}
