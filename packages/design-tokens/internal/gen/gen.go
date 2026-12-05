// Package gen turns tokens.json, the single source of the design tokens,
// into the Go constants the desktop client uses and the CSS variables the
// admin web uses (and, for the client group, --client-* variables for
// design review).
package gen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/format"
	"math"
	"strconv"
	"strings"
	"unicode"
)

// ColorToken is a semantic color with a value per theme.
type ColorToken struct {
	Name  string `json:"name"`
	Light string `json:"light"`
	Dark  string `json:"dark"`
	Usage string `json:"usage"`
}

// ScaleToken is a named step of a numeric scale, in device-independent pixels.
type ScaleToken struct {
	Name  string `json:"name"`
	Value int    `json:"value"`
}

// Tokens is the content of tokens.json. The slices keep the file's order,
// so the generated output is stable.
type Tokens struct {
	Color    []ColorToken `json:"color"`
	FontSize []ScaleToken `json:"fontSize"`
	Space    []ScaleToken `json:"space"`
	Radius   []ScaleToken `json:"radius"`
	// Client is the desktop client's own group (docs/design/10-ui-ux.md
	// section 2.2.1). The shared tokens above do not depend on it.
	Client *ClientTokens `json:"client"`
}

// ClientTokens are the desktop client's colors, which may be translucent
// ("rgba(r,g,b,a)"), and its own scales.
type ClientTokens struct {
	Color    []ColorToken `json:"color"`
	FontSize []ScaleToken `json:"fontSize"`
	Space    []ScaleToken `json:"space"`
	Radius   []ScaleToken `json:"radius"`
}

// Parse reads and validates tokens.json.
func Parse(data []byte) (*Tokens, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var t Tokens
	if err := dec.Decode(&t); err != nil {
		return nil, fmt.Errorf("tokens: %w", err)
	}
	if len(t.Color) == 0 || len(t.FontSize) == 0 || len(t.Space) == 0 || len(t.Radius) == 0 {
		return nil, fmt.Errorf("tokens: color, fontSize, space and radius must all be present")
	}
	seen := map[string]bool{}
	for _, c := range t.Color {
		if !validName(c.Name) {
			return nil, fmt.Errorf("tokens: invalid color name %q", c.Name)
		}
		if seen[c.Name] {
			return nil, fmt.Errorf("tokens: duplicate color %q", c.Name)
		}
		seen[c.Name] = true
		for _, hex := range []string{c.Light, c.Dark} {
			if _, err := ParseHex(hex); err != nil {
				return nil, fmt.Errorf("tokens: color %q: %w", c.Name, err)
			}
		}
	}
	if err := checkScales("", t.FontSize, t.Space, t.Radius); err != nil {
		return nil, err
	}
	if c := t.Client; c != nil {
		if len(c.Color) == 0 || len(c.FontSize) == 0 || len(c.Space) == 0 || len(c.Radius) == 0 {
			return nil, fmt.Errorf("tokens: client: color, fontSize, space and radius must all be present")
		}
		seen := map[string]bool{}
		for _, col := range c.Color {
			if !validName(col.Name) {
				return nil, fmt.Errorf("tokens: client: invalid color name %q", col.Name)
			}
			if seen[col.Name] {
				return nil, fmt.Errorf("tokens: client: duplicate color %q", col.Name)
			}
			seen[col.Name] = true
			for _, v := range []string{col.Light, col.Dark} {
				if _, err := ParseColor(v); err != nil {
					return nil, fmt.Errorf("tokens: client: color %q: %w", col.Name, err)
				}
			}
		}
		if err := checkScales("client ", c.FontSize, c.Space, c.Radius); err != nil {
			return nil, err
		}
	}
	return &t, nil
}

func checkScales(prefix string, fontSize, space, radius []ScaleToken) error {
	for group, scale := range map[string][]ScaleToken{"fontSize": fontSize, "space": space, "radius": radius} {
		seen := map[string]bool{}
		for _, s := range scale {
			if !validName(s.Name) || seen[s.Name] || s.Value <= 0 {
				return fmt.Errorf("tokens: invalid %s%s step %q", prefix, group, s.Name)
			}
			seen[s.Name] = true
		}
	}
	return nil
}

func validName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// RGB is an opaque sRGB color.
type RGB struct{ R, G, B uint8 }

// ParseHex parses "#RRGGBB".
func ParseHex(s string) (RGB, error) {
	if len(s) != 7 || s[0] != '#' {
		return RGB{}, fmt.Errorf("color %q is not #RRGGBB", s)
	}
	v, err := strconv.ParseUint(s[1:], 16, 32)
	if err != nil {
		return RGB{}, fmt.Errorf("color %q is not #RRGGBB", s)
	}
	return RGB{uint8(v >> 16), uint8(v >> 8), uint8(v)}, nil
}

// RGBA is an sRGB color with an alpha from 0 (transparent) to 255 (opaque).
type RGBA struct{ R, G, B, A uint8 }

// ParseColor parses "#RRGGBB" (opaque) or "rgba(r,g,b,a)" with r, g, b
// from 0 to 255 and a from 0 to 1.
func ParseColor(s string) (RGBA, error) {
	if strings.HasPrefix(s, "#") {
		c, err := ParseHex(s)
		return RGBA{c.R, c.G, c.B, 255}, err
	}
	bad := fmt.Errorf("color %q is neither #RRGGBB nor rgba(r,g,b,a)", s)
	if !strings.HasPrefix(s, "rgba(") || !strings.HasSuffix(s, ")") {
		return RGBA{}, bad
	}
	parts := strings.Split(s[len("rgba("):len(s)-1], ",")
	if len(parts) != 4 {
		return RGBA{}, bad
	}
	var ch [3]uint8
	for i := range ch {
		v, err := strconv.ParseUint(parts[i], 10, 8)
		if err != nil {
			return RGBA{}, bad
		}
		ch[i] = uint8(v)
	}
	a, err := strconv.ParseFloat(parts[3], 64)
	if err != nil || a < 0 || a > 1 {
		return RGBA{}, bad
	}
	return RGBA{ch[0], ch[1], ch[2], uint8(math.Round(a * 255))}, nil
}

// Over composites c over an opaque background, as a screen shows it.
func (c RGBA) Over(bg RGB) RGB {
	a := float64(c.A) / 255
	mix := func(f, b uint8) uint8 { return uint8(math.Round(float64(f)*a + float64(b)*(1-a))) }
	return RGB{mix(c.R, bg.R), mix(c.G, bg.G), mix(c.B, bg.B)}
}

// Luminance is the WCAG 2 relative luminance.
func (c RGB) Luminance() float64 {
	lin := func(v uint8) float64 {
		f := float64(v) / 255
		if f <= 0.04045 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

// Contrast is the WCAG 2 contrast ratio of two colors, from 1 to 21.
func Contrast(a, b RGB) float64 {
	la, lb := a.Luminance(), b.Luminance()
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// goName turns a token name such as "fg-muted" into "FgMuted".
func goName(s string) string {
	var b strings.Builder
	up := true
	for _, r := range s {
		if r == '-' {
			up = true
			continue
		}
		if up {
			b.WriteRune(unicode.ToUpper(r))
			up = false
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

const header = "generated from tokens.json by cmd/gen; DO NOT EDIT."

// RenderGo returns the source of the generated Go package.
func RenderGo(t *Tokens) ([]byte, error) {
	var b bytes.Buffer
	fmt.Fprintf(&b, "// Code %s\n\n", header)
	b.WriteString("// Package tokens holds the design tokens shared by the desktop client and\n// the admin web.\npackage tokens\n\n")
	b.WriteString("// Color is an opaque sRGB color.\ntype Color struct{ R, G, B uint8 }\n\n")
	b.WriteString("// Palette is the semantic colors of one theme.\ntype Palette struct {\n")
	for _, c := range t.Color {
		fmt.Fprintf(&b, "\t// %s: %s.\n\t%s Color\n", goName(c.Name), c.Usage, goName(c.Name))
	}
	b.WriteString("}\n\n")
	for _, theme := range []string{"Light", "Dark"} {
		fmt.Fprintf(&b, "// %s is the %s theme.\nvar %s = Palette{\n", theme, strings.ToLower(theme), theme)
		for _, c := range t.Color {
			hex := c.Light
			if theme == "Dark" {
				hex = c.Dark
			}
			rgb, err := ParseHex(hex)
			if err != nil {
				return nil, err
			}
			fmt.Fprintf(&b, "\t%s: Color{0x%02X, 0x%02X, 0x%02X},\n", goName(c.Name), rgb.R, rgb.G, rgb.B)
		}
		b.WriteString("}\n\n")
	}
	scale := func(doc, prefix string, steps []ScaleToken) {
		fmt.Fprintf(&b, "// %s\nconst (\n", doc)
		for _, s := range steps {
			fmt.Fprintf(&b, "\t%s%s = %d\n", prefix, goName(s.Name), s.Value)
		}
		b.WriteString(")\n\n")
	}
	scale("Font sizes, in device-independent pixels.", "FontSize", t.FontSize)
	scale("Spacing steps, in device-independent pixels.", "Space", t.Space)
	scale("Corner radii, in device-independent pixels.", "Radius", t.Radius)
	if c := t.Client; c != nil {
		b.WriteString("// ClientColor is an sRGB color with an alpha from 0 (transparent) to 255\n// (opaque).\ntype ClientColor struct{ R, G, B, A uint8 }\n\n")
		b.WriteString("// ClientPalette is the desktop client's colors of one theme\n// (docs/design/10-ui-ux.md section 2.2.1).\ntype ClientPalette struct {\n")
		for _, col := range c.Color {
			fmt.Fprintf(&b, "\t// %s: %s\n\t%s ClientColor\n", goName(col.Name), col.Usage, goName(col.Name))
		}
		b.WriteString("}\n\n")
		for _, theme := range []string{"Light", "Dark"} {
			fmt.Fprintf(&b, "// Client%s is the desktop client's %s theme.\nvar Client%s = ClientPalette{\n", theme, strings.ToLower(theme), theme)
			for _, col := range c.Color {
				v := col.Light
				if theme == "Dark" {
					v = col.Dark
				}
				rgba, err := ParseColor(v)
				if err != nil {
					return nil, err
				}
				fmt.Fprintf(&b, "\t%s: ClientColor{0x%02X, 0x%02X, 0x%02X, 0x%02X},\n", goName(col.Name), rgba.R, rgba.G, rgba.B, rgba.A)
			}
			b.WriteString("}\n\n")
		}
		scale("The desktop client's font sizes, in device-independent pixels.", "ClientFontSize", c.FontSize)
		scale("The desktop client's spacing steps, in device-independent pixels.", "ClientSpace", c.Space)
		scale("The desktop client's corner radii, in device-independent pixels.", "ClientRadius", c.Radius)
	}
	return format.Source(b.Bytes())
}

// RenderCSS returns the CSS custom properties for both themes. Dark values
// apply with the system preference unless data-theme="light" is set, and
// whenever data-theme="dark" is set.
func RenderCSS(t *Tokens) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "/* %s */\n", header)
	colors := func(indent string, dark bool) {
		for _, c := range t.Color {
			v := c.Light
			if dark {
				v = c.Dark
			}
			fmt.Fprintf(&b, "%s--color-%s: %s;\n", indent, c.Name, v)
		}
		if t.Client == nil {
			return
		}
		for _, c := range t.Client.Color {
			v := c.Light
			if dark {
				v = c.Dark
			}
			fmt.Fprintf(&b, "%s--client-%s: %s;\n", indent, c.Name, v)
		}
	}
	b.WriteString(":root {\n")
	colors("  ", false)
	for _, s := range t.FontSize {
		fmt.Fprintf(&b, "  --font-size-%s: %dpx;\n", s.Name, s.Value)
	}
	for _, s := range t.Space {
		fmt.Fprintf(&b, "  --space-%s: %dpx;\n", s.Name, s.Value)
	}
	for _, s := range t.Radius {
		fmt.Fprintf(&b, "  --radius-%s: %dpx;\n", s.Name, s.Value)
	}
	if c := t.Client; c != nil {
		for _, s := range c.FontSize {
			fmt.Fprintf(&b, "  --client-font-size-%s: %dpx;\n", s.Name, s.Value)
		}
		for _, s := range c.Space {
			fmt.Fprintf(&b, "  --client-space-%s: %dpx;\n", s.Name, s.Value)
		}
		for _, s := range c.Radius {
			fmt.Fprintf(&b, "  --client-radius-%s: %dpx;\n", s.Name, s.Value)
		}
	}
	b.WriteString("}\n\n@media (prefers-color-scheme: dark) {\n  :root:not([data-theme=\"light\"]) {\n")
	colors("    ", true)
	b.WriteString("  }\n}\n\n:root[data-theme=\"dark\"] {\n")
	colors("  ", true)
	b.WriteString("}\n")
	return b.Bytes()
}
