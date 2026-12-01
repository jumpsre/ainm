// Command desktop is the AI Network Manager desktop client. This is the
// M0 feasibility build: a window, a tray, themes, two languages and the
// machine's real interface throughput. Its connection state is a local
// demonstration and is labelled as one.
package main

import (
	_ "embed"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans" // MyGo's own widget strings
	"github.com/egoist/mygo/ui"
)

//go:embed resources/icon.png
var iconPNG []byte

// smokeTimeout bounds the startup self-check: without a first frame by
// then, the check has failed.
const smokeTimeout = 60 * time.Second

type program struct {
	app      *app
	win      *mygo.Window
	tray     *mygo.Tray
	quitting bool
	smoke    bool

	showItem, toggleItem, quitItem *mygo.MenuItem
}

func main() {
	p := &program{app: &app{}, smoke: isSmokeTest(os.Args)}
	if !p.smoke && !mygo.App.RequestSingleInstanceLock() {
		return
	}
	mygo.App.SetLanguages(langEN, langZH)
	mygo.App.WhenReady(p.ready)
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func (p *program) ready() {
	a := p.app
	a.onThemeMode = func(mode int) {
		mygo.Theme.SetSource([...]mygo.ThemeSource{mygo.ThemeSystem, mygo.ThemeLight, mygo.ThemeDark}[mode])
	}
	a.onLanguage = func(tag string) {
		if !p.smoke { // the choice is persisted, which a self-check must not do
			mygo.App.SetLocale(tag)
		}
		p.retitle()
	}
	a.onState = func(_ connState, pending time.Duration) {
		p.retitle()
		if pending > 0 {
			// The view completes timed transitions while it draws. This
			// timer completes them when the window is hidden to the tray.
			time.AfterFunc(pending, func() {
				p.win.Update(func() { a.step(time.Now()) })
			})
		}
	}

	opts := mygo.WindowOptions{
		Title:     tr(p.lang(), "app.title"),
		Width:     1200,
		Height:    760,
		MinWidth:  960,
		MinHeight: 640,
		Hidden:    true, // shown once the first frame is drawn
		Content:   ui.View(a.view),
	}
	if !p.smoke {
		opts.StateKey = "main" // remembers its place; a self-check saves nothing
	}
	p.win = mygo.NewWindow(opts)

	if p.smoke {
		p.runSmoke()
		return
	}

	p.win.OnReadyToShow(func() { p.win.Show() })
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { p.quitting = true })
	mygo.App.OnQuitCanceled(func() { p.quitting = false })
	mygo.App.OnSecondInstance(func([]string, string) { p.win.Show(); p.win.Focus() })
	mygo.App.OnLocaleChanged(func(string) { p.retitle() })

	p.startTray()
	// Closing the window keeps the app running: hidden to the tray, or
	// minimized where there is no tray to bring it back from.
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

	go p.sample()
}

// runSmoke is the DevKit startup self-check: the marker is written only
// after the real main window has drawn its first frame and the self-check
// has passed. It also tries to create a system tray icon and reports how
// that went. It makes no network connection, and saves neither a language
// choice nor a window position.
func (p *program) runSmoke() {
	p.win.OnReadyToShow(func() {
		mygo.App.Exit(finishSmoke(os.Getenv, readCounters, func() error {
			tray, err := mygo.NewTray(mygo.TrayOptions{
				ID:   "smoke",
				Icon: iconPNG,
				Menu: mygo.NewMenu([]*mygo.MenuItem{{Label: tr(langEN, "tray.quit")}}),
			})
			if err == nil {
				tray.Destroy()
			}
			return err
		}))
	})
	time.AfterFunc(smokeTimeout, func() {
		log.Print("smoke test: the main window drew no frame in time")
		mygo.App.Exit(1)
	})
}

func (p *program) startTray() {
	p.showItem = &mygo.MenuItem{Click: func(*mygo.MenuItem, *mygo.Window) { p.win.Show(); p.win.Focus() }}
	p.toggleItem = &mygo.MenuItem{Click: func(*mygo.MenuItem, *mygo.Window) {
		p.win.Update(func() { p.app.press(time.Now()) })
	}}
	p.quitItem = &mygo.MenuItem{Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }}
	menu := mygo.NewMenu([]*mygo.MenuItem{p.showItem, p.toggleItem, mygo.Separator(), p.quitItem})
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "main",
		Icon:    iconPNG,
		ToolTip: tr(p.lang(), "tray.tooltip"),
		Menu:    menu,
	})
	if err != nil {
		// Linux without an AppIndicator library has no tray. The app
		// still works; closing the window then minimizes it.
		if errors.Is(err, errors.ErrUnsupported) {
			log.Print("no system tray: ", err)
		} else {
			log.Print("system tray: ", err)
		}
		return
	}
	p.tray = tray
	p.retitle()
}

// lang is the language chosen in the window, or the system's.
func (p *program) lang() string {
	switch p.app.langChoice {
	case langChoiceEN:
		return langEN
	case langChoiceZH:
		return langZH
	}
	return resolveLang(mygo.App.Locale())
}

// retitle sets what a frame does not rebuild: the window's title and the
// tray's tooltip and menu labels, for the current language and connection
// state. The tray's connect item says that it drives a demonstration.
func (p *program) retitle() {
	lang := p.lang()
	p.win.SetTitle(tr(lang, "app.title"))
	if p.tray == nil {
		return
	}
	p.tray.SetToolTip(tr(lang, "tray.tooltip"))
	p.showItem.SetLabel(tr(lang, "tray.show"))
	p.toggleItem.SetLabel(fmt.Sprintf(tr(lang, "tray.demo"), tr(lang, p.app.conn.state.actionKey())))
	p.toggleItem.SetEnabled(p.app.conn.state != stateDisconnecting)
	p.quitItem.SetLabel(tr(lang, "tray.quit"))
}

// sample reads the interface counters once a second and publishes them to
// the window. Reading is off the main thread; the state changes on it.
func (p *program) sample() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		c, err := readCounters()
		at := time.Now()
		p.win.Update(func() {
			if err != nil {
				p.app.rates.fail(err)
			} else {
				p.app.rates.add(c, at)
			}
		})
		if errors.Is(err, errCountersUnsupported) {
			return // it will not start working; say so once
		}
		<-tick.C
	}
}
