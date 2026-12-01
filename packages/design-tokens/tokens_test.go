package designtokens_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/jumpsre/ainm/packages/design-tokens/internal/gen"
	"github.com/jumpsre/ainm/packages/design-tokens/tokens"
)

func load(t *testing.T) *gen.Tokens {
	t.Helper()
	data, err := os.ReadFile("tokens.json")
	if err != nil {
		t.Fatal(err)
	}
	tk, err := gen.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

// The committed generated files must be exactly what the generator
// produces from tokens.json.
func TestGeneratedFilesAreCurrent(t *testing.T) {
	tk := load(t)
	goSrc, err := gen.RenderGo(tk)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string][]byte{
		"tokens/tokens_gen.go": goSrc,
		"css/tokens.css":       gen.RenderCSS(tk),
	} {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s is stale; run `go run ./cmd/gen`", path)
		}
	}
}

// The semantic tokens the design specification lists must all exist.
func TestRequiredTokens(t *testing.T) {
	tk := load(t)
	has := func(name string) bool {
		for _, c := range tk.Color {
			if c.Name == name {
				return true
			}
		}
		return false
	}
	for _, name := range []string{"bg", "surface", "surface-2", "border", "fg", "fg-muted", "primary", "success", "warning", "danger", "neutral"} {
		if !has(name) {
			t.Errorf("color %q is missing", name)
		}
	}
	sizes := map[int]bool{}
	for _, s := range tk.FontSize {
		sizes[s.Value] = true
	}
	for _, v := range []int{12, 13, 14, 16, 20, 28} {
		if !sizes[v] {
			t.Errorf("font size %d is missing", v)
		}
	}
	for _, s := range tk.Space {
		if s.Value%4 != 0 {
			t.Errorf("space %q = %d is not a multiple of 4", s.Name, s.Value)
		}
	}
}

// Text must reach 4.5:1 and status colors 3:1 against every background
// they are drawn on, in both themes (WCAG 2).
func TestContrast(t *testing.T) {
	tk := load(t)
	backgrounds := []string{"bg", "surface", "surface-2"}
	text := []string{"fg", "fg-muted"}
	status := []string{"primary", "success", "warning", "danger", "neutral"}
	color := func(name string, dark bool) gen.RGB {
		for _, c := range tk.Color {
			if c.Name == name {
				hex := c.Light
				if dark {
					hex = c.Dark
				}
				rgb, err := gen.ParseHex(hex)
				if err != nil {
					t.Fatal(err)
				}
				return rgb
			}
		}
		t.Fatalf("color %q is missing", name)
		return gen.RGB{}
	}
	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		check := func(names []string, min float64) {
			for _, fg := range names {
				for _, bg := range backgrounds {
					if r := gen.Contrast(color(fg, dark), color(bg, dark)); r < min {
						t.Errorf("%s: %s on %s is %.2f:1, below %.1f:1", theme, fg, bg, r, min)
					}
				}
			}
		}
		check(text, 4.5)
		check(status, 3)
	}
}

func TestContrastFormula(t *testing.T) {
	black, white := gen.RGB{}, gen.RGB{R: 255, G: 255, B: 255}
	if r := gen.Contrast(black, white); r < 20.99 || r > 21.01 {
		t.Errorf("black on white is %.3f, want 21", r)
	}
	if r := gen.Contrast(white, white); r != 1 {
		t.Errorf("white on white is %.3f, want 1", r)
	}
	// #767676 on white is the well-known 4.54:1 boundary gray.
	if r := gen.Contrast(gen.RGB{R: 0x76, G: 0x76, B: 0x76}, white); r < 4.53 || r > 4.55 {
		t.Errorf("#767676 on white is %.3f, want 4.54", r)
	}
}

func TestParseRejectsBadInput(t *testing.T) {
	for name, in := range map[string]string{
		"unknown field": `{"color":[],"fontSize":[],"space":[],"radius":[],"extra":1}`,
		"bad hex":       `{"color":[{"name":"bg","light":"#GGGGGG","dark":"#000000"}],"fontSize":[{"name":"a","value":1}],"space":[{"name":"a","value":4}],"radius":[{"name":"a","value":1}]}`,
		"duplicate":     `{"color":[{"name":"bg","light":"#000000","dark":"#000000"},{"name":"bg","light":"#000000","dark":"#000000"}],"fontSize":[{"name":"a","value":1}],"space":[{"name":"a","value":4}],"radius":[{"name":"a","value":1}]}`,
		"empty":         `{}`,
	} {
		if _, err := gen.Parse([]byte(in)); err == nil {
			t.Errorf("%s: Parse accepted invalid input", name)
		}
	}
}

// The generated package is importable and carries the source's values.
func TestGeneratedPackage(t *testing.T) {
	if tokens.Light.Bg != (tokens.Color{R: 0xF7, G: 0xF8, B: 0xFA}) {
		t.Errorf("Light.Bg = %v", tokens.Light.Bg)
	}
	if tokens.FontSizeBase != 14 || tokens.Space4 != 16 || tokens.RadiusMd != 8 {
		t.Errorf("scale constants do not match tokens.json")
	}
	if tokens.Light.Fg == tokens.Dark.Fg {
		t.Errorf("light and dark text colors are the same")
	}
}
