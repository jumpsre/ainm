package ui

import (
	mui "github.com/egoist/mygo/ui"

	"github.com/jumpsre/ainm/apps/desktop/internal/view"
	"github.com/jumpsre/ainm/packages/design-tokens/tokens"
)

// pal is one theme of the client tokens (docs/design/10-ui-ux.md 2.2.1) as
// MyGo colors.
type pal struct {
	dark bool
	tokens.ClientPalette
}

func col(c tokens.ClientColor) mui.Color { return mui.Color{R: c.R, G: c.G, B: c.B, A: c.A} }

func palette(dark bool) pal {
	if dark {
		return pal{true, tokens.ClientDark}
	}
	return pal{false, tokens.ClientLight}
}

// tone is a view tone's color.
func (p pal) tone(t view.Tone) mui.Color {
	switch t {
	case view.ToneAccent:
		return col(p.Accent)
	case view.ToneSuccess:
		return col(p.Success)
	case view.ToneWarning:
		return col(p.WarningFg)
	case view.ToneDanger:
		return col(p.Danger)
	case view.ToneNeutral, view.ToneMuted:
		return col(p.Muted)
	}
	return col(p.Fg)
}

// toneBg is a tone's tinted background (banners, badges).
func (p pal) toneBg(t view.Tone) mui.Color {
	switch t {
	case view.ToneSuccess:
		return col(p.OkBg)
	case view.ToneWarning:
		return col(p.WarningBg)
	case view.ToneDanger:
		return col(p.DangerBg)
	case view.ToneAccent:
		return col(p.InfoBg)
	}
	return col(p.NeutralBg)
}

// toneLine is a tone's border.
func (p pal) toneLine(t view.Tone) mui.Color {
	switch t {
	case view.ToneSuccess:
		return col(p.SuccessDot)
	case view.ToneWarning:
		return col(p.Warning)
	case view.ToneDanger:
		return col(p.Danger)
	case view.ToneAccent:
		return col(p.Accent)
	}
	return col(p.Line)
}

// ring is the connect ring's two colors and glow for a tone.
func (p pal) ring(t view.Tone) (from, to, glow mui.Color) {
	switch t {
	case view.ToneAccent:
		return col(p.Accent), col(p.Accent2), col(p.GlowBusy)
	case view.ToneSuccess:
		return col(p.Success), col(p.Success2), col(p.GlowOn)
	case view.ToneWarning:
		return col(p.Warning), col(p.Warning2), col(p.GlowWarn)
	case view.ToneDanger:
		return col(p.Danger), col(p.Danger2), col(p.GlowDanger)
	}
	return col(p.Neutral), col(p.Neutral2), mui.Color{}
}

// theme is MyGo's theme for the widgets, in the client's colors.
func (p pal) theme(base *mui.Theme) *mui.Theme {
	t := *base
	t.Dark = p.dark
	t.Background = col(p.Bg)
	t.Surface = col(p.Field)
	t.SurfaceHover = col(p.PanelStrong)
	t.SurfacePressed = col(p.PanelStrong)
	t.Border = col(p.Line)
	t.Text = col(p.Fg)
	t.TextMuted = col(p.Muted)
	t.Accent = col(p.Accent)
	t.Danger = col(p.Danger)
	t.Warning = col(p.WarningFg)
	t.Success = col(p.Success)
	t.Focus = col(p.Focus)
	t.FocusRingWidth = 2
	t.Radius = tokens.ClientRadius10
	t.FontSize = tokens.ClientFontSize14
	return &t
}

// action is the main buttons' gradient.
func (p pal) action() []mui.GradientStop {
	return []mui.GradientStop{{Color: col(p.Action), At: 0}, {Color: col(p.Action2), At: 0.55}, {Color: col(p.Action3), At: 1}}
}
