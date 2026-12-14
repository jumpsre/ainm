package shell

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"

	"github.com/jumpsre/ainm/apps/desktop/internal/ui"
	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/clientcore"
)

// SmokeFlag starts the DevKit startup self-check.
const SmokeFlag = "--devkit-smoke-test"

// smokeTimeout bounds the self-check: without a first frame by then, it
// has failed.
const smokeTimeout = 60 * time.Second

func isSmokeTest(args []string) bool {
	for _, a := range args[1:] {
		if a == SmokeFlag {
			return true
		}
	}
	return false
}

func osName() string { return runtime.GOOS + "/" + runtime.GOARCH }

// smokeTarget reads where the readiness marker goes and the token it must
// carry; the runner gives a fresh pair for every run.
func smokeTarget(getenv func(string) string) (token, path string, err error) {
	token, path = getenv("DEVKIT_SMOKE_TOKEN"), getenv("DEVKIT_SMOKE_READY")
	if token == "" || path == "" {
		return "", "", errors.New("smoke test: DEVKIT_SMOKE_TOKEN and DEVKIT_SMOKE_READY must be set")
	}
	return token, path, nil
}

func writeSmokeReady(token, path string) error {
	b, err := json.Marshal(map[string]string{"token": token, "status": "ready"})
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// minimalKernelConfig is what `mihomo -t` checks: a configuration with no
// node and no network access.
const minimalKernelConfig = "mixed-port: 0\nmode: direct\nlog-level: silent\nipv6: false\nproxies: []\nrules:\n  - MATCH,DIRECT\n"

// checkKernel checks the kernel's hash against the pinned one and has it
// check a minimal configuration in dir (-d keeps it out of ~/.config).
func checkKernel(ctx context.Context, kernel, dir string) error {
	want := KernelHash()
	if want == "" {
		return errNoKernelHash
	}
	f, err := os.Open(kernel)
	if err != nil {
		return fmt.Errorf("kernel: %w", err)
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	f.Close()
	if err != nil {
		return fmt.Errorf("kernel: %w", err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("kernel: SHA-256 %s, want the pinned %s", got, want)
	}
	cfg := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfg, []byte(minimalKernelConfig), 0o600); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, kernel, "-t", "-d", dir, "-f", cfg).CombinedOutput()
	if err != nil {
		return fmt.Errorf("kernel: mihomo -t: %w: %s", err, out)
	}
	return nil
}

// runSmoke is the startup self-check (docs/plan/M3d-plan.md section 2.1):
// the real core in a temporary directory (its SQLite migrations run), the
// pinned kernel and `mihomo -t`, the real interface's first frame in the
// real window, and a tray icon. It writes the marker only when all passed.
// It uses no credential store, manages no system proxy, asks nothing of the
// helper, takes no single-instance lock, remembers no window, and makes no
// network request.
func runSmoke(assets Assets) int {
	token, marker, err := smokeTarget(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	tmp, err := os.MkdirTemp("", "ainm-smoke-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "smoke test:", err)
		return 1
	}
	defer os.RemoveAll(tmp)
	mygo.App.SetPath(mygo.PathUserData, filepath.Join(tmp, "user"))
	mygo.App.SetPath(mygo.PathCache, filepath.Join(tmp, "cache"))
	mygo.App.SetPath(mygo.PathLogs, filepath.Join(tmp, "logs"))

	resources, err := mygo.App.Path(mygo.PathResources)
	if err != nil {
		fmt.Fprintln(os.Stderr, "smoke test:", err)
		return 1
	}
	kernel := kernelPath(resources)
	kdir := filepath.Join(tmp, "kernel")
	if err := os.Mkdir(kdir, 0o700); err != nil {
		fmt.Fprintln(os.Stderr, "smoke test:", err)
		return 1
	}
	if err := checkKernel(context.Background(), kernel, kdir); err != nil {
		fmt.Fprintln(os.Stderr, "smoke test:", err)
		return 1
	}
	fmt.Fprintln(os.Stderr, "smoke test: kernel hash and mihomo -t passed")
	core, err := clientcore.New(coreOptions(filepath.Join(tmp, "core"), kernel, nil, false, port.Helper{}))
	if err != nil {
		fmt.Fprintln(os.Stderr, "smoke test: core:", err)
		return 1
	}
	fmt.Fprintln(os.Stderr, "smoke test: core started, its database migrated")
	// App.Exit ends the process at once: close and clean up first.
	finish := func(code int) {
		if err := core.Close(); err != nil {
			fmt.Fprintln(os.Stderr, "smoke test: close:", err)
			code = 1
		}
		os.RemoveAll(tmp)
		mygo.App.Exit(code)
	}

	code := 1
	mygo.App.WhenReady(func() {
		var win *mygo.Window
		app := ui.New(ui.Deps{Core: core, ClientVersion: Version, KernelVersion: KernelVersion, BuiltinServer: BuiltinServer.BaseURL,
			Licenses: licenseList(), LicenseText: func() string { return licenseText(assets) },
			SystemLang: mygo.App.Locale(), Post: func(fn func()) { win.Update(fn) }})
		win = mygo.NewWindow(mygo.WindowOptions{Title: AppName, Width: 1200, Height: 760, MinWidth: 960, MinHeight: 640,
			Hidden: true, Content: mui.View(app.View)})
		win.OnReadyToShow(func() {
			switch terr := smokeTray(); {
			case terr == nil:
				fmt.Fprintln(os.Stderr, "smoke test: system tray created")
			case errors.Is(terr, errors.ErrUnsupported):
				fmt.Fprintln(os.Stderr, "smoke test: no system tray on this machine:", terr)
			default:
				fmt.Fprintln(os.Stderr, "smoke test: system tray could not be created:", terr)
			}
			if err := writeSmokeReady(token, marker); err != nil {
				fmt.Fprintln(os.Stderr, "smoke test:", err)
			} else {
				code = 0
			}
			finish(code)
		})
		time.AfterFunc(smokeTimeout, func() {
			fmt.Fprintln(os.Stderr, "smoke test: the main window drew no frame in time")
			win.Update(func() { finish(1) })
		})
	})
	if err := mygo.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "smoke test:", err)
	}
	core.Close()
	return code
}

func smokeTray() error {
	t, err := mygo.NewTray(mygo.TrayOptions{ID: "smoke", Icon: trayPNG("off", false, 32), Menu: mygo.NewMenu([]*mygo.MenuItem{{Label: "Quit"}})})
	if err == nil {
		t.Destroy()
	}
	return err
}
