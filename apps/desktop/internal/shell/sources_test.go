//go:build !desktop && !e2e && !stack

// These tests read files outside the module and call the Go toolchain,
// which only the development machine and CI have (docs/plan/M3d-plan.md
// section 6.1).

package shell

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// The pinned kernel hashes are those of docs/plan/M3d-plan.md section 4.1,
// for all six targets.
func TestKernelHashes(t *testing.T) {
	plan, err := os.ReadFile("../../../../docs/plan/M3d-plan.md")
	if err != nil {
		t.Fatal(err)
	}
	row := regexp.MustCompile("\\| ([a-z]+/[a-z0-9]+) \\| `mihomo[^|]*\\| `([0-9a-f]{64})` \\|")
	want := map[string]string{}
	for _, m := range row.FindAllStringSubmatch(string(plan), -1) {
		want[m[1]] = m[2]
	}
	if len(want) != 6 || len(KernelHashes()) != 6 {
		t.Fatalf("%d hashes in the plan, %d here", len(want), len(KernelHashes()))
	}
	for k, v := range want {
		if KernelHashes()[k] != v {
			t.Errorf("%s: %s, the plan says %s", k, KernelHashes()[k], v)
		}
	}
	if KernelHash() == "" {
		t.Error("no hash for this target")
	}
}

// The release build's server is that of docs/plan/M3e-plan.md section 2.1.
func TestReleaseServer(t *testing.T) {
	plan, err := os.ReadFile("../../../../docs/plan/M3e-plan.md")
	if err != nil {
		t.Fatal(err)
	}
	row := func(name string) string {
		m := regexp.MustCompile("\\| " + regexp.QuoteMeta(name) + " \\| `([^`]+)` \\|").FindStringSubmatch(string(plan))
		if m == nil {
			t.Fatalf("no %s in the plan", name)
		}
		return m[1]
	}
	want := port.ServerDefaults{BaseURL: row("地址"), Keys: []port.ServerKey{{KID: row("KID"), PublicKey: row("公钥"), Fingerprint: row("指纹（公钥 SHA-256）")}}}
	if !reflect.DeepEqual(releaseServer, want) || !reflect.DeepEqual(BuiltinServer, want) {
		t.Errorf("built in %+v, the plan says %+v", BuiltinServer, want)
	}
}

// Release builds have none of the test builds' variables (4.2) and no
// automation plugin; e2e builds have the plugin.
func TestReleaseBuild(t *testing.T) {
	files, err := exec.Command("go", "list", "-f", "{{.GoFiles}}", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(files), "overrides_off.go") || strings.Contains(string(files), "overrides_on.go") {
		t.Errorf("release files: %s", files)
	}
	bin := filepath.Join(t.TempDir(), "desktop")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Dir = "../.."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	data, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"AINM_DATA_DIR", "AINM_SECRET_SERVICE", "AINM_KERNEL", "AINM_EXPORT_PATH", "MYGO_AUTOMATION", "ainm.invalid", "placeholder-2026-12"} {
		if bytes.Contains(data, []byte(v)) {
			t.Errorf("the release program contains %s", v)
		}
	}
	for _, v := range []string{releaseServer.BaseURL, releaseServer.Keys[0].KID, releaseServer.Keys[0].PublicKey} {
		if !bytes.Contains(data, []byte(v)) {
			t.Errorf("the release program does not contain %s", v)
		}
	}
	deps := func(tags ...string) string {
		args := append([]string{"list", "-deps"}, tags...)
		cmd := exec.Command("go", append(args, ".")...)
		cmd.Dir = "../.."
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	plugin := "github.com/egoist/mygo/plugins/automation"
	if d := deps(); strings.Contains(d, plugin) || strings.Contains(d, "\ntesting\n") || strings.Contains(d, "/tests/") {
		t.Error("the release program depends on the automation plugin, testing or a test module")
	}
	if !strings.Contains(deps("-tags", "e2e"), plugin) {
		t.Error("the e2e build lacks the automation plugin")
	}
	if strings.Contains(deps(), "internal/shell/demo") {
		t.Error("demo code")
	}
	for _, f := range []string{"demo.go", "netstat.go", "netstat_linux.go"} {
		if _, err := os.Stat(filepath.Join("../..", f)); err == nil {
			t.Errorf("%s still exists", f)
		}
	}
}

// Every third-party module of the release program, at the version built,
// has its license in resources/licenses/THIRD_PARTY.txt, on each of the six
// targets (macOS and Windows link modules Linux does not). The program is
// built from this module alone, as ci/desktop.py builds it.
func TestThirdPartyLicenses(t *testing.T) {
	text, err := os.ReadFile("../../resources/licenses/THIRD_PARTY.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64"} {
		goos, goarch, _ := strings.Cut(target, "/")
		cmd := exec.Command("go", "list", "-deps", "-f", "{{with .Module}}{{.Path}} {{.Version}}{{end}}", ".")
		cmd.Dir = "../.."
		cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=1", "GOWORK=off")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		for _, line := range strings.Split(string(out), "\n") {
			m, version, _ := strings.Cut(line, " ")
			if m == "" || strings.HasPrefix(m, "github.com/jumpsre/") {
				continue
			}
			if !regexp.MustCompile(`(?m)^==== ` + regexp.QuoteMeta(m+" "+version) + ` ====$`).Match(text) {
				t.Errorf("%s: no license for %s %s", target, m, version)
			}
		}
	}
}

// The variable CI writes on macOS is where -ldflags -X puts it (a wrong
// path would be ignored without an error): a test binary linked with it
// reads the value back.
func TestLinkerWritesSignedHash(t *testing.T) {
	want := strings.Repeat("cd", 32)
	cmd := exec.Command("go", "test", "-count=1", "-run", "^TestSignedHashFromLinker$",
		"-ldflags=-X github.com/jumpsre/ainm/apps/desktop/internal/shell.signedKernelHash="+want, ".")
	cmd.Env = append(os.Environ(), "AINM_WANT_SIGNED_HASH="+want)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestSignedHashFromLinker is the linked binary's side of
// TestLinkerWritesSignedHash; it checks only when that test runs it.
func TestSignedHashFromLinker(t *testing.T) {
	want := os.Getenv("AINM_WANT_SIGNED_HASH")
	if want == "" {
		return
	}
	if signedKernelHash != want {
		t.Fatalf("signedKernelHash is %q, want %q", signedKernelHash, want)
	}
}

// The helper's variables are where -ldflags -X puts them, as packaging
// writes them on Linux: a test binary linked with them finds the helper
// next to itself.
func TestLinkerWritesHelper(t *testing.T) {
	const pkg = "github.com/jumpsre/ainm/apps/desktop/internal/shell."
	hash := strings.Repeat("ef", 32)
	cmd := exec.Command("go", "test", "-count=1", "-run", "^TestHelperFromLinker$",
		"-ldflags=-X "+pkg+"helperFile=ainm-helper -X "+pkg+"helperHash="+hash+" -X "+pkg+"helperVersion=9.8.7", ".")
	cmd.Env = append(os.Environ(), "AINM_WANT_HELPER_HASH="+hash)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestHelperFromLinker is the linked binary's side of
// TestLinkerWritesHelper; it checks only when that test runs it.
func TestHelperFromLinker(t *testing.T) {
	hash := os.Getenv("AINM_WANT_HELPER_HASH")
	if hash == "" {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h := coreOptions(t.TempDir(), "/k", nil, true, helperOptions()).Helper
	if h.Path != filepath.Join(filepath.Dir(exe), "ainm-helper") || h.SHA256 != hash || h.Version != "9.8.7" || h.Socket != "" || h.Elevate != nil {
		t.Fatalf("Options.Helper is %+v, want ainm-helper beside %s", h, exe)
	}
}
