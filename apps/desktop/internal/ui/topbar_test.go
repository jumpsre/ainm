package ui

import (
	"bytes"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// topBar is the rows of pixels the top bar takes and its user menu, which
// sits in the middle of the 55 above the line under the bar's 56.
func (h *harness) topBar() (top, bottom int, menu mui.Rect) {
	h.t.Helper()
	a, ok := h.tt.AccessByRole(mui.RoleButton, "示例用户")
	if !ok {
		h.t.Fatal("no user menu in the top bar")
	}
	top = max(int(a.Bounds.Y+a.Bounds.H/2-27), 0)
	return top, top + 56, a.Bounds
}

// rows copies the rows of pixels from top to bottom of the last frame.
func (h *harness) rows(top, bottom int) []byte {
	img := h.tt.Image()
	return bytes.Clone(img.Pix[img.PixOffset(0, top):img.PixOffset(0, bottom)])
}

// The top bar is opaque in every theme, and the settings scroll under it
// without showing through it, in a window of 960×690, where the general
// section does not fit (10-ui-ux 3.1, M4b-plan section 6 UIfix).
func TestTopBarOpaque(t *testing.T) {
	for _, th := range []struct {
		choice     string
		systemDark bool
	}{{"dark", false}, {"light", true}, {"system", true}, {"system", false}} {
		name := th.choice
		if th.choice == "system" {
			name += map[bool]string{true: "-dark", false: "-light"}[th.systemDark]
		}
		h := newHarness(t, idle(port.HelperNotInstalled, port.ModeSystemProxy), "zh")
		h.rec.prefs[prefTheme] = th.choice
		h.tt.SetDark(th.systemDark)
		h.tt.SetSize(960, 690)
		bg := col(palette(h.app.Dark(th.systemDark)).Bg)
		near := func(a, b uint8) bool { return a-b <= 1 || b-a <= 1 }

		// The bar's background is the window's, with neither the glow nor
		// the grid behind it, on every page.
		for _, pg := range navPages {
			h.app.Navigate(pg)
			h.tt.Frame()
			h.tt.Advance(2 * time.Second)
			top, bottom, menu := h.topBar()
			img := h.tt.Image()
			x := int(menu.X) - 20 // in the free space left of the user menu
			for y := top + 4; y < bottom-4; y++ {
				if c := img.RGBAAt(x, y); !near(c.R, bg.R) || !near(c.G, bg.G) || !near(c.B, bg.B) || c.A != 0xFF {
					t.Fatalf("%s, %s: the top bar is %v at (%d, %d), not %v", name, pg, c, x, y, bg)
				}
			}
		}

		// Scrolled as far as would bring the first card's title to where the
		// bar is, the title is cut off under the bar (Find returns what
		// shows of it), and the bar looks as it did.
		h.app.Navigate(PageSettings)
		h.tt.Frame()
		h.tt.Advance(2 * time.Second)
		top, bottom, _ := h.topBar()
		title := h.tr("settings.general.appearance")
		before, ok := h.tt.Find(title)
		if !ok || before.Y < float32(bottom) {
			t.Fatalf("%s: the first card's title is at %v, not under the top bar (%d to %d)", name, before, top, bottom)
		}
		bar := h.rows(top, bottom)
		h.tt.Scroll(before.X+10, before.Y+10, 0, before.Y-float32(top)-18)
		h.tt.Frame()
		after, ok := h.tt.Find(title)
		if !ok || after.H >= before.H || after.Y < float32(bottom) {
			t.Fatalf("%s: scrolled, the first card's title is at %v (it was at %v), not cut off under the top bar (%d to %d)", name, after, before, top, bottom)
		}
		if !bytes.Equal(bar, h.rows(top, bottom)) {
			t.Errorf("%s: the settings show through the top bar when scrolled", name)
		}
	}
}
