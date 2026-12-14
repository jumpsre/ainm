package shell

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/egoist/mygo"

	"github.com/jumpsre/ainm/apps/desktop/internal/view"
	"github.com/jumpsre/ainm/apps/desktop/port"
)

func TestSmokeArguments(t *testing.T) {
	if !isSmokeTest([]string{"app", SmokeFlag}) || !isSmokeTest([]string{"app", "-x", SmokeFlag}) || isSmokeTest([]string{"app"}) || isSmokeTest([]string{SmokeFlag}) {
		t.Error("isSmokeTest")
	}
	env := map[string]string{}
	get := func(k string) string { return env[k] }
	if _, _, err := smokeTarget(get); err == nil {
		t.Error("a target without the runner's variables")
	}
	env["DEVKIT_SMOKE_TOKEN"], env["DEVKIT_SMOKE_READY"] = "abc", filepath.Join(t.TempDir(), "ready.json")
	tok, path, err := smokeTarget(get)
	if err != nil || tok != "abc" {
		t.Fatal(err)
	}
	if err := writeSmokeReady(tok, path); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	var m map[string]string
	if json.Unmarshal(data, &m) != nil || m["token"] != "abc" || m["status"] != "ready" || len(m) != 2 {
		t.Errorf("marker %s", data)
	}
}

// The kernel is bin/mihomo of the resources, or a test build's AINM_KERNEL.
// The kernel's hash: on macOS the signed kernel's, written at build time,
// else the official one; elsewhere always the official one.
func TestKernelHashFor(t *testing.T) {
	signed := strings.Repeat("ab", 32)
	for _, target := range []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64"} {
		goos, goarch, _ := strings.Cut(target, "/")
		official := kernelHashes[target]
		if official == "" {
			t.Fatalf("%s: no official hash", target)
		}
		if got := kernelHashFor(goos, goarch, ""); got != official {
			t.Errorf("%s without a written hash: %q, want the official %q", target, got, official)
		}
		want := official
		if goos == "darwin" {
			want = signed
		}
		if got := kernelHashFor(goos, goarch, signed); got != want {
			t.Errorf("%s with a written hash: %q, want %q", target, got, want)
		}
		for _, bad := range []string{"xyz", strings.Repeat("AB", 32), strings.Repeat("a", 63), strings.Repeat("a", 65), " " + signed[1:]} {
			want := official
			if goos == "darwin" {
				want = "" // refused: the kernel does not start
			}
			if got := kernelHashFor(goos, goarch, bad); got != want {
				t.Errorf("%s with the written value %q: %q, want %q", target, bad, got, want)
			}
		}
	}
	// A build that writes nothing checks the official hash, as before.
	if signedKernelHash == "" && KernelHash() != KernelHashes()[osName()] {
		t.Errorf("KernelHash() = %q, want the official %q", KernelHash(), KernelHashes()[osName()])
	}
}

func TestKernelPath(t *testing.T) {
	want := filepath.Join("/opt/ainm", "bin", kernelName())
	if k := overrides.kernel(); k != "" {
		want = k // a test build's AINM_KERNEL (on the test machine)
	}
	if p := kernelPath("/opt/ainm"); p != want {
		t.Errorf("kernel at %s", p)
	}
}

// mygo.json carries the same name, identifier and version.
func TestManifest(t *testing.T) {
	data, err := os.ReadFile("../../mygo.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct{ Name, Identifier, Version string }
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if m.Name != AppName || m.Identifier != Identifier || m.Version != Version {
		t.Errorf("mygo.json %+v", m)
	}
}

// Release builds have the real server, test builds the placeholder
// (docs/plan/M3e-plan.md section 2.2); each key's fingerprint is the SHA-256
// of its raw public key.
func TestBuiltinServer(t *testing.T) {
	release := overrides.server(port.ServerDefaults{}).BaseURL == ""
	switch {
	case release && !reflect.DeepEqual(BuiltinServer, releaseServer):
		t.Errorf("release build: %+v", BuiltinServer)
	case !release && (BuiltinServer.BaseURL != "https://ainm.invalid" || len(BuiltinServer.Keys) != 1 || BuiltinServer.Keys[0].KID != "placeholder-2026-12"):
		t.Errorf("test build: %+v", BuiltinServer)
	}
	if releaseServer.BaseURL != "https://ainm-client-api.aihubfun.com" || len(releaseServer.Keys) != 1 {
		t.Errorf("%+v", releaseServer)
	}
	for _, s := range []port.ServerDefaults{releaseServer, BuiltinServer} {
		for _, k := range s.Keys {
			raw, err := base64.RawURLEncoding.Strict().DecodeString(k.PublicKey)
			sum := sha256.Sum256(raw)
			if err != nil || len(raw) != 32 || hex.EncodeToString(sum[:]) != k.Fingerprint {
				t.Errorf("%s: %v, %d bytes, fingerprint %s", k.KID, err, len(raw), k.Fingerprint)
			}
		}
	}
	o := coreOptions(t.TempDir(), "/k", nil, true, port.Helper{})
	if !o.ManageSystemProxy || o.Device.Name == "" || o.Device.ClientVersion != Version || o.Kernel.SHA256 != KernelHash() {
		t.Errorf("%+v", o)
	}
}

func isZeroHelper(h port.Helper) bool {
	return h.Path == "" && h.SHA256 == "" && h.Version == "" && h.Socket == "" && h.Elevate == nil
}

// A build that writes no helper variables (a development build, and the
// packages of platforms without a helper) gives the core no helper:
// Options.Helper is the zero value.
func TestHelperDevelopmentBuild(t *testing.T) {
	if h := helperFor("", "", "", "/opt/ai-network-manager/ai-network-manager"); !isZeroHelper(h) {
		t.Errorf("without build variables: %+v", h)
	}
	if helperFile != "" || helperHash != "" || helperVersion != "" {
		return // a test binary linked with the variables (TestLinkerWritesHelper)
	}
	if h := helperOptions(); !isZeroHelper(h) {
		t.Errorf("helperOptions() in a build without the variables: %+v", h)
	}
	if o := coreOptions(t.TempDir(), "/k", nil, true, helperOptions()); !isZeroHelper(o.Helper) {
		t.Errorf("Options.Helper in a build without the variables: %+v", o.Helper)
	}
}

// With the variables written, the helper is the named file in the program's
// own directory, wherever the package was installed: the same program
// serves the Debian package and the archive.
func TestHelperBesideExecutable(t *testing.T) {
	hash := strings.Repeat("ab", 32)
	home := t.TempDir()
	for _, dir := range []string{
		filepath.Join(string(filepath.Separator), "opt", "ai-network-manager"), // the Debian package
		filepath.Join(home, ".local", "ai-network-manager.app"),                // install.sh of the archive
	} {
		h := helperFor("ainm-helper", hash, "0.1.1", filepath.Join(dir, "ai-network-manager"))
		if h.Path != filepath.Join(dir, "ainm-helper") || h.SHA256 != hash || h.Version != "0.1.1" || h.Socket != "" || h.Elevate != nil {
			t.Errorf("in %s: %+v", dir, h)
		}
		o := coreOptions(t.TempDir(), "/k", nil, true, h)
		if o.Helper.Path != h.Path || o.Helper.SHA256 != hash || o.Helper.Version != "0.1.1" {
			t.Errorf("Options.Helper in %s: %+v", dir, o.Helper)
		}
	}
	// The path follows the running program, not the working directory.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	if h := helperFor("ainm-helper", hash, "0.1.1", exe); h.Path != filepath.Join(filepath.Dir(exe), "ainm-helper") || !filepath.IsAbs(h.Path) {
		t.Errorf("beside %s: %s", exe, h.Path)
	}
	// Incomplete or malformed values mean no helper, never a half-set one.
	for name, v := range map[string][3]string{
		"no file":           {"", hash, "0.1.1"},
		"no hash":           {"ainm-helper", "", "0.1.1"},
		"no version":        {"ainm-helper", hash, ""},
		"a path":            {"bin/ainm-helper", hash, "0.1.1"},
		"an absolute path":  {"/usr/lib/ainm/ainm-helper", hash, "0.1.1"},
		"a parent":          {"..", hash, "0.1.1"},
		"a backslash path":  {`..\ainm-helper`, hash, "0.1.1"},
		"an uppercase hash": {"ainm-helper", strings.Repeat("AB", 32), "0.1.1"},
		"a short hash":      {"ainm-helper", hash[:63], "0.1.1"},
	} {
		if h := helperFor(v[0], v[1], v[2], "/opt/app/app"); !isZeroHelper(h) {
			t.Errorf("%s: %+v", name, h)
		}
	}
	if h := helperFor("ainm-helper", hash, "0.1.1", ""); !isZeroHelper(h) {
		t.Errorf("without the program's path: %+v", h)
	}
}

// The adapter maps MyGo's "not found" to the port's, and a store without
// a backend counts as none.
func TestSecretStoreMapping(t *testing.T) {
	notFound := func(string) ([]byte, error) { return nil, mygo.ErrSecretNotFound }
	s := secretStore{get: notFound, set: func(string, []byte) error { return nil }, del: func(string) error { return mygo.ErrSecretNotFound }}
	if _, err := s.Get("k"); !errors.Is(err, port.ErrSecretNotFound) {
		t.Errorf("Get: %v", err)
	}
	if err := s.Delete("k"); err != nil {
		t.Errorf("Delete of a missing key: %v", err)
	}
	if !storeAvailable(s) {
		t.Error("a store answering not found is unavailable")
	}
	none := secretStore{get: func(string) ([]byte, error) { return nil, errors.ErrUnsupported }}
	if storeAvailable(none) {
		t.Error("a store without a backend is available")
	}
}

func TestTrayIcons(t *testing.T) {
	seen := map[string]bool{}
	for _, st := range []view.TrayIcon{view.TrayOn, view.TrayBusy, view.TrayDanger, view.TrayOff} {
		for _, dark := range []bool{false, true} {
			for _, size := range []int{16, 22, 32, 44, 64} {
				b := trayPNG(st, dark, size)
				img, err := png.Decode(bytes.NewReader(b))
				if err != nil || img.Bounds().Dx() != size {
					t.Fatalf("%s %v %d: %v", st, dark, size, err)
				}
				if size == 32 {
					seen[string(b)] = true
				}
			}
		}
	}
	if len(seen) != 8 {
		t.Errorf("%d different 32 px icons, want 8 (4 states × 2 themes)", len(seen))
	}
}

// MyGo's Debian package has no maintainer scripts, so nothing removes the
// helper when the package is removed (docs/plan/M4b-plan.md section 4.2):
// the Linux packages ship the removal instructions instead
// (resources/linux, which MyGo merges into Linux packages only).
func TestUninstallNote(t *testing.T) {
	data, err := os.ReadFile("../../resources/linux/UNINSTALL.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"移除服务", "Remove service", "sudo /usr/lib/ainm/ainm-helper uninstall", "sudo /usr/lib/ainm/ainm-helper restore"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("UNINSTALL.txt lacks %q", want)
		}
	}
}

func TestLicenses(t *testing.T) {
	a := Assets{Licenses: map[string]string{"THIRD_PARTY.txt": "z", "GPL-3.0.txt": "g", "mihomo-v1.19.34.txt": "m", "lucide-ISC.txt": "l"}}
	text := licenseText(a)
	if strings.Index(text, "mihomo") > strings.Index(text, "GPL") || strings.Index(text, "GPL") > strings.Index(text, "lucide") || strings.Index(text, "lucide") > strings.Index(text, "THIRD") {
		t.Errorf("order:\n%s", text)
	}
	if l := licenseList(); l[0].Source != MihomoSource || l[0].License != "GPL-3.0" {
		t.Errorf("%+v", l[0])
	}
	for _, f := range []string{"GPL-3.0.txt", "lucide-ISC.txt", "mihomo-v1.19.34.txt", "THIRD_PARTY.txt"} {
		if fi, err := os.Stat(filepath.Join("../../resources/licenses", f)); err != nil || fi.Size() == 0 {
			t.Errorf("resources/licenses/%s: %v", f, err)
		}
	}
}
