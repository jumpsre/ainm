package shell

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"

	"github.com/egoist/mygo"
	"golang.org/x/image/vector"

	"github.com/jumpsre/ainm/apps/desktop/internal/ui"
	"github.com/jumpsre/ainm/apps/desktop/internal/view"
	"github.com/jumpsre/ainm/packages/design-tokens/tokens"
)

// tray is the tray icon and its menu (10-ui-ux 3.9), rebuilt from the view
// model whenever the core's state changes.
type tray struct {
	p    *program
	t    *mygo.Tray
	icon view.TrayIcon
	dark bool
}

// newTray creates the tray icon; nil where the desktop has none (closing
// the window then minimizes it).
func newTray(p *program) *tray {
	tr := &tray{p: p}
	model := p.app.Tray()
	png := trayPNG(model.Icon, false, 32)
	t, err := mygo.NewTray(mygo.TrayOptions{ID: "main", Icon: png, ToolTip: p.app.T(model.Tooltip), Menu: tr.menu(model)})
	if err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			log.Print("no system tray: ", err)
		} else {
			log.Print("system tray: ", err)
		}
		return nil
	}
	tr.t, tr.icon = t, model.Icon
	tr.dark = t.Dark()
	_ = t.SetIcon(trayPNG(model.Icon, tr.dark, 32), false)
	t.OnAppearanceChange(func() {
		tr.dark = t.Dark()
		_ = t.SetIcon(trayPNG(tr.icon, tr.dark, 32), false)
	})
	return tr
}

func (tr *tray) update(app *ui.App) {
	if tr == nil || tr.t == nil {
		return
	}
	model := app.Tray()
	if model.Icon != tr.icon {
		tr.icon = model.Icon
		_ = tr.t.SetIcon(trayPNG(model.Icon, tr.dark, 32), false)
	}
	tr.t.SetToolTip(app.T(model.Tooltip))
	tr.t.SetMenu(tr.menu(model))
}

func (tr *tray) destroy() {
	if tr != nil && tr.t != nil {
		tr.t.Destroy()
	}
}

// menu turns the view's tray model into a native menu.
func (tr *tray) menu(m view.Tray) *mygo.Menu {
	p := tr.p
	var items []*mygo.MenuItem
	for _, it := range m.Items {
		items = append(items, tr.item(it))
	}
	_ = p
	return mygo.NewMenu(items)
}

func (tr *tray) item(it view.TrayItem) *mygo.MenuItem {
	p := tr.p
	label := p.app.T(it.Label)
	switch it.Kind {
	case view.TraySeparator:
		return mygo.Separator()
	case view.TrayStatus:
		return &mygo.MenuItem{Label: label, Disabled: true}
	case view.TrayOpen:
		return &mygo.MenuItem{Label: label, Click: func(*mygo.MenuItem, *mygo.Window) { p.showWindow() }}
	case view.TrayQuit:
		return &mygo.MenuItem{Label: label, Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }}
	case view.TraySwitchMenu:
		sub := &mygo.MenuItem{Label: label, Type: mygo.MenuItemSubmenu, Disabled: !it.Enabled}
		for _, s := range it.Sub {
			sub.Submenu = append(sub.Submenu, tr.item(s))
		}
		return sub
	}
	act := it.Action
	return &mygo.MenuItem{Label: label, Disabled: !it.Enabled, Checked: it.Checked, Type: menuType(it), Click: func(*mygo.MenuItem, *mygo.Window) {
		p.win.Update(func() { p.perform(act) })
	}}
}

// perform does a tray item's action, as the window's controls do
// (view.ActionKind documents the core calls).
func (p *program) perform(act view.Action) {
	call := func(fn func(context.Context) error) {
		go func() {
			if err := fn(context.Background()); err != nil {
				log.Print("tray: ", err)
			}
		}()
	}
	switch act.Kind {
	case view.ActConnect, view.ActRetry:
		call(func(ctx context.Context) error { return p.core.Connect(ctx, act.Allocation) })
	case view.ActDisconnect:
		call(p.core.Disconnect)
	case view.ActRefreshConfig:
		call(p.core.RefreshConfig)
	case view.ActRequestSwitch:
		p.app.RequestSwitch(act.Allocation)
		p.showWindow()
	case view.ActOpenSelector:
		p.app.OpenSelector()
		p.showWindow()
	}
}

func menuType(it view.TrayItem) mygo.MenuItemType {
	if it.Checked {
		return mygo.MenuItemCheckbox
	}
	return mygo.MenuItemNormal
}

// trayPNG draws the tray icon: a shield outline in the menu bar's text
// color and a dot in the state's color (tray-* tokens), size pixels square.
func trayPNG(state view.TrayIcon, dark bool, size int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	line := color.RGBA{0x16, 0x18, 0x1D, 0xFF}
	if dark {
		line = color.RGBA{0xEE, 0xF1, 0xF8, 0xFF}
	}
	s := float32(size)
	shield := func(inset float32) *vector.Rasterizer {
		r := vector.NewRasterizer(size, size)
		x0, x1 := s*0.16+inset, s*0.84-inset
		top, mid, bottom := s*0.08+inset, s*0.50, s*0.94-inset*1.4
		r.MoveTo(s*0.5, top)
		r.LineTo(x1, top+s*0.12)
		r.LineTo(x1, mid)
		r.CubeTo(x1, mid+s*0.22, s*0.66, bottom-s*0.08, s*0.5, bottom)
		r.CubeTo(s*0.34, bottom-s*0.08, x0, mid+s*0.22, x0, mid)
		r.LineTo(x0, top+s*0.12)
		r.ClosePath()
		return r
	}
	shield(0).Draw(img, img.Bounds(), image.NewUniform(line), image.Point{})
	shield(s*0.09).Draw(img, img.Bounds(), image.NewUniform(color.RGBA{}), image.Point{})
	// The inner shape was drawn over, not cut: clear what it covers.
	inner := image.NewAlpha(img.Bounds())
	shield(s*0.09).Draw(inner, inner.Bounds(), image.Opaque, image.Point{})
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if a := inner.AlphaAt(x, y).A; a > 0 {
				c := img.RGBAAt(x, y)
				k := uint32(255 - a)
				img.SetRGBA(x, y, color.RGBA{uint8(uint32(c.R) * k / 255), uint8(uint32(c.G) * k / 255), uint8(uint32(c.B) * k / 255), uint8(uint32(c.A) * k / 255)})
			}
		}
	}
	dot := trayColor(state)
	cx, cy, rad := s*0.74, s*0.74, s*0.2
	r := vector.NewRasterizer(size, size)
	circle(r, cx, cy, rad+s*0.05)
	clear := image.NewAlpha(img.Bounds())
	r.Draw(clear, clear.Bounds(), image.Opaque, image.Point{})
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if clear.AlphaAt(x, y).A > 0 {
				img.SetRGBA(x, y, color.RGBA{})
			}
		}
	}
	r = vector.NewRasterizer(size, size)
	circle(r, cx, cy, rad)
	r.Draw(img, img.Bounds(), image.NewUniform(dot), image.Point{})
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func circle(r *vector.Rasterizer, cx, cy, rad float32) {
	const k = 0.5523
	r.MoveTo(cx+rad, cy)
	r.CubeTo(cx+rad, cy+rad*k, cx+rad*k, cy+rad, cx, cy+rad)
	r.CubeTo(cx-rad*k, cy+rad, cx-rad, cy+rad*k, cx-rad, cy)
	r.CubeTo(cx-rad, cy-rad*k, cx-rad*k, cy-rad, cx, cy-rad)
	r.CubeTo(cx+rad*k, cy-rad, cx+rad, cy-rad*k, cx+rad, cy)
	r.ClosePath()
}

func trayColor(state view.TrayIcon) color.RGBA {
	c := tokens.ClientDark.TrayOff
	switch state {
	case view.TrayOn:
		c = tokens.ClientDark.TrayOn
	case view.TrayBusy:
		c = tokens.ClientDark.TrayBusy
	case view.TrayDanger:
		c = tokens.ClientDark.TrayDanger
	}
	return color.RGBA{c.R, c.G, c.B, 0xFF}
}

var _ draw.Image = (*image.RGBA)(nil)
