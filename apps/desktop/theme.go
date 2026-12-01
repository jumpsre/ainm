package main

import (
	"github.com/egoist/mygo/ui"

	"github.com/jumpsre/ainm/packages/design-tokens/tokens"
)

// themeMode is the user's choice of appearance; the values are the indexes
// of the segmented control.
const (
	themeSystem = iota
	themeLight
	themeDark
)

func col(c tokens.Color) ui.Color { return ui.RGB(c.R, c.G, c.B) }

// palette builds the window's theme from the shared design tokens.
func palette(p tokens.Palette, dark bool) *ui.Theme {
	t := ui.LightTheme()
	if dark {
		t = ui.DarkTheme()
	}
	t = t.WithAccent(col(p.Primary))
	t.Background = col(p.Bg)
	t.Surface = col(p.Surface)
	t.Border = col(p.Border)
	t.Text = col(p.Fg)
	t.TextMuted = col(p.FgMuted)
	t.Success = col(p.Success)
	t.Warning = col(p.Warning)
	t.Danger = col(p.Danger)
	return t
}

func lightPalette() *ui.Theme { return palette(tokens.Light, false) }
func darkPalette() *ui.Theme  { return palette(tokens.Dark, true) }

// stateColor is the semantic color of a connection state.
func stateColor(p tokens.Palette, s connState) ui.Color {
	switch s {
	case stateConnected:
		return col(p.Success)
	case stateConnecting:
		return col(p.Primary)
	default:
		return col(p.Neutral)
	}
}
