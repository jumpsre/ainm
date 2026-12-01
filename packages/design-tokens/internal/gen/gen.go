// Package gen turns tokens.json, the single source of the design tokens,
// into the Go constants the desktop client uses and the CSS variables the
// admin web uses.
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
	for group, scale := range map[string][]ScaleToken{"fontSize": t.FontSize, "space": t.Space, "radius": t.Radius} {
		seen := map[string]bool{}
		for _, s := range scale {
			if !validName(s.Name) || seen[s.Name] || s.Value <= 0 {
				return nil, fmt.Errorf("tokens: invalid %s step %q", group, s.Name)
			}
			seen[s.Name] = true
		}
	}
	return &t, nil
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
	b.WriteString("}\n\n@media (prefers-color-scheme: dark) {\n  :root:not([data-theme=\"light\"]) {\n")
	colors("    ", true)
	b.WriteString("  }\n}\n\n:root[data-theme=\"dark\"] {\n")
	colors("  ", true)
	b.WriteString("}\n")
	return b.Bytes()
}
