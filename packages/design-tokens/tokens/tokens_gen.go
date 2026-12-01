// Code generated from tokens.json by cmd/gen; DO NOT EDIT.

// Package tokens holds the design tokens shared by the desktop client and
// the admin web.
package tokens

// Color is an opaque sRGB color.
type Color struct{ R, G, B uint8 }

// Palette is the semantic colors of one theme.
type Palette struct {
	// Bg: page background.
	Bg Color
	// Surface: cards and panels.
	Surface Color
	// Surface2: secondary panels, table headers.
	Surface2 Color
	// Border: dividers and outlines.
	Border Color
	// Fg: body text.
	Fg Color
	// FgMuted: secondary text.
	FgMuted Color
	// Primary: primary action, in progress.
	Primary Color
	// Success: connected, passed.
	Success Color
	// Warning: warning, reconnecting, config invalid.
	Warning Color
	// Danger: failed, blocked.
	Danger Color
	// Neutral: disconnected, not tested, unsupported.
	Neutral Color
}

// Light is the light theme.
var Light = Palette{
	Bg:       Color{0xF7, 0xF8, 0xFA},
	Surface:  Color{0xFF, 0xFF, 0xFF},
	Surface2: Color{0xF0, 0xF2, 0xF5},
	Border:   Color{0xE2, 0xE5, 0xEA},
	Fg:       Color{0x14, 0x18, 0x1F},
	FgMuted:  Color{0x5B, 0x64, 0x72},
	Primary:  Color{0x25, 0x63, 0xEB},
	Success:  Color{0x15, 0x80, 0x3D},
	Warning:  Color{0xB4, 0x53, 0x09},
	Danger:   Color{0xC6, 0x28, 0x28},
	Neutral:  Color{0x6B, 0x72, 0x80},
}

// Dark is the dark theme.
var Dark = Palette{
	Bg:       Color{0x0F, 0x12, 0x16},
	Surface:  Color{0x17, 0x1B, 0x21},
	Surface2: Color{0x1F, 0x24, 0x2C},
	Border:   Color{0x2A, 0x31, 0x3B},
	Fg:       Color{0xE8, 0xEB, 0xF0},
	FgMuted:  Color{0x98, 0xA2, 0xB3},
	Primary:  Color{0x5B, 0x8D, 0xEF},
	Success:  Color{0x34, 0xC7, 0x7B},
	Warning:  Color{0xF0, 0xA9, 0x3B},
	Danger:   Color{0xF2, 0x6D, 0x6D},
	Neutral:  Color{0x87, 0x92, 0xA2},
}

// Font sizes, in device-independent pixels.
const (
	FontSizeXs   = 12
	FontSizeSm   = 13
	FontSizeBase = 14
	FontSizeMd   = 16
	FontSizeLg   = 20
	FontSizeXl   = 28
)

// Spacing steps, in device-independent pixels.
const (
	Space1 = 4
	Space2 = 8
	Space3 = 12
	Space4 = 16
	Space6 = 24
	Space8 = 32
)

// Corner radii, in device-independent pixels.
const (
	RadiusSm   = 4
	RadiusMd   = 8
	RadiusLg   = 12
	RadiusFull = 9999
)
