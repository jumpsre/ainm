//go:build !desktop && !e2e && !stack

// These tests read the sources and call the Go toolchain, which only the
// development machine and CI have (docs/plan/M3d-plan.md section 6.1).

package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The interface creates no core and touches neither the credential store,
// the network nor the application loop (the shell does).
func TestNoPlatformAccess(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	bad := regexp.MustCompile(`mygo\.Secrets|"net/http"|App\.Run|clientcore`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if m := bad.Find(data); m != nil {
			t.Errorf("%s uses %s", f, m)
		}
	}
}

// Without tests the package depends on no testing package and no module
// under tests/, so the recorder never reaches the program.
func TestReleaseDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range strings.Fields(string(out)) {
		if p == "testing" || strings.Contains(p, "/tests/") || strings.HasPrefix(p, "testing/") {
			t.Errorf("depends on %s", p)
		}
	}
}

// Every key this package passes to tr, trf or view.T is in both catalogs.
func TestUsedKeysInCatalogs(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	use := regexp.MustCompile(`(?:a\.trf?|view\.TA?|h\.tr)\("([a-z0-9_.]+)"`)
	for _, f := range files {
		if strings.HasPrefix(f, "i18n_") {
			continue
		}
		data, _ := os.ReadFile(f)
		for _, m := range use.FindAllSubmatch(data, -1) {
			k := string(m[1])
			if strings.HasSuffix(k, ".") {
				continue
			}
			for lang, cat := range catalogs {
				if _, ok := cat[k]; !ok {
					t.Errorf("%s: %s uses %q, which %s lacks", f, f, k, lang)
				}
			}
		}
	}
}
