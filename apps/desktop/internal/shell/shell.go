package shell

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"

	"github.com/jumpsre/ainm/apps/desktop/internal/ui"
	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/clientcore"
)

// Assets are files the program embeds: the license texts shipped in
// resources/licenses.
type Assets struct {
	Licenses map[string]string // file name → text
}

// Run is the program: the self-check with --devkit-smoke-test, otherwise
// the client. It returns the exit code.
func Run(args []string, assets Assets) int {
	mygo.App.SetName(overrides.instanceName(AppName))
	if isSmokeTest(args) {
		return runSmoke(assets)
	}
	if d := overrides.dataDir(); d != "" {
		mygo.App.SetPath(mygo.PathUserData, d)
	}
	if !mygo.App.RequestSingleInstanceLock() {
		return 0 // the running instance shows its window
	}
	p := &program{assets: assets}
	mygo.App.WhenReady(p.ready)
	err := mygo.App.Run()
	p.closeCore()
	if err != nil {
		log.Print(err)
		return 1
	}
	return p.code
}

type program struct {
	assets Assets
	core   port.Core
	app    *ui.App
	win    *mygo.Window
	tray   *tray
	code   int

	closeOnce sync.Once
	quitting  bool
}

func (p *program) ready() {
	core, err := newCore()
	if err != nil {
		mygo.Dialog.Error(AppName, fmt.Sprintf("The client could not start: %v", err))
		p.code = 1
		mygo.App.Exit(1)
		return
	}
	p.core = core
	resources, _ := mygo.App.Path(mygo.PathResources)
	userData, _ := mygo.App.Path(mygo.PathUserData)
	p.app = ui.New(ui.Deps{
		Core:          core,
		ClientVersion: Version,
		KernelVersion: KernelVersion,
		Licenses:      licenseList(),
		LicenseText:   func() string { return licenseText(p.assets) },
		BuiltinServer: BuiltinServer.BaseURL,
		Save:          p.save,
		OpenPath:      func(path string) { _ = mygo.Shell.OpenPath(path) },
		DataDir:       userData,
		Linux:         isLinux(),
		SystemLang:    mygo.App.Locale(),
		Go:            func(fn func()) { go fn() },
		Post:          func(fn func()) { p.win.Update(fn) },
		Quit:          mygo.App.Quit,
	})
	_ = resources

	opts := mygo.WindowOptions{
		Title: AppName, Width: 1200, Height: 760, MinWidth: 960, MinHeight: 640,
		Hidden: true, StateKey: "main",
		Content: mui.View(p.app.View),
	}
	p.win = mygo.NewWindow(opts)
	p.win.OnReadyToShow(func() { p.win.Show() })

	// The core says when its state changed; the window reads it on its thread.
	changes, _ := core.Subscribe()
	go func() {
		for range changes {
			p.win.Update(func() {
				p.app.Refresh()
				if p.tray != nil {
					p.tray.update(p.app)
				}
			})
		}
	}()

	mygo.App.OnSecondInstance(func([]string, string) { p.showWindow() })
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { p.quitting = true })
	mygo.App.OnQuitCanceled(func() { p.quitting = false })
	// Before the loop stops: disconnect and restore the system proxy (Close
	// does both, and waits). SIGTERM and a logout of the desktop come here
	// too, as MyGo quits on them (10-ui-ux 3.1).
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { p.closeCore() })

	p.tray = newTray(p)
	p.win.OnClose(func(e *mygo.CloseEvent) {
		if p.quitting {
			return
		}
		e.PreventDefault()
		if p.tray != nil {
			p.win.Hide()
		} else {
			p.win.Minimize()
		}
	})
}

func (p *program) showWindow() {
	p.win.Show()
	p.win.Focus()
}

func (p *program) closeCore() {
	p.closeOnce.Do(func() {
		if p.core != nil {
			if err := p.core.Close(); err != nil {
				log.Print("close: ", err)
			}
		}
		if p.tray != nil {
			p.tray.destroy()
		}
	})
}

// save asks where to save a report, or writes it to AINM_EXPORT_PATH in
// test builds.
func (p *program) save(name string, data []byte) (string, error) {
	path := overrides.exportPath()
	if path == "" {
		docs, _ := mygo.App.Path(mygo.PathDocuments)
		var err error
		path, err = mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: p.win, DefaultPath: filepath.Join(docs, name),
			Filters: []mygo.FileFilter{{Name: "JSON", Extensions: []string{"json"}}}})
		if err != nil || path == "" {
			return "", err
		}
	}
	return path, os.WriteFile(path, data, 0o600)
}

// newCore makes the real core (port.Options).
func newCore() (port.Core, error) {
	userData, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return nil, err
	}
	resources, err := mygo.App.Path(mygo.PathResources)
	if err != nil {
		return nil, err
	}
	return clientcore.New(coreOptions(filepath.Join(userData, "core"), kernelPath(resources), openSecrets(), true, helperOptions()))
}

func coreOptions(dataDir, kernel string, secrets port.SecretStore, manageProxy bool, helper port.Helper) port.Options {
	return port.Options{
		DataDir:           dataDir,
		Server:            BuiltinServer,
		Secrets:           secrets,
		Kernel:            port.Kernel{Path: kernel, SHA256: KernelHash()},
		Device:            device(),
		ManageSystemProxy: manageProxy,
		Helper:            helper,
	}
}

func isLinux() bool { return strings.HasPrefix(osName(), "linux") }

var errNoKernelHash = errors.New("no pinned kernel hash for this target")
