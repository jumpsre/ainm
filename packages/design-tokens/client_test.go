package designtokens_test

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jumpsre/ainm/packages/design-tokens/internal/gen"
	"github.com/jumpsre/ainm/packages/design-tokens/tokens"
)

// specPath is the design specification the client group must follow.
const specPath = "../../docs/design/10-ui-ux.md"

// clientSpec reads section 2.2.1 of the specification: the color table
// (rows may list several tokens separated by " / "; "同" means the dark
// value equals the light one) and the client's own scales.
func clientSpec(t *testing.T) (colors []gen.ColorToken, scales map[string][]int) {
	t.Helper()
	data, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	start, end := strings.Index(doc, "### 2.2.1"), strings.Index(doc, "### 2.3 ")
	if start < 0 || end < start {
		t.Fatal("section 2.2.1 not found in the specification")
	}
	section := doc[start:end]
	row := regexp.MustCompile("^\\| (`[^|]+) \\| ([^|]+) \\| ([^|]+) \\| [^|]+ \\|$")
	code := regexp.MustCompile("`([^`]+)`")
	values := func(cell string) []string {
		var out []string
		for _, m := range code.FindAllStringSubmatch(cell, -1) {
			out = append(out, m[1])
		}
		return out
	}
	for _, line := range strings.Split(section, "\n") {
		m := row.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		names, light := values(m[1]), values(m[2])
		dark := light
		if strings.TrimSpace(m[3]) != "同" {
			dark = values(m[3])
		}
		if len(names) != len(light) || len(names) != len(dark) {
			t.Fatalf("specification row does not pair names and values: %s", line)
		}
		for i := range names {
			colors = append(colors, gen.ColorToken{Name: names[i], Light: light[i], Dark: dark[i]})
		}
	}
	scales = map[string][]int{}
	for key, label := range map[string]string{"radius": "圆角", "fontSize": "字号", "space": "间距"} {
		m := regexp.MustCompile("(?m)^- " + label + " ([0-9 /]+)").FindStringSubmatch(section)
		if m == nil {
			t.Fatalf("specification lists no %s scale", label)
		}
		for _, f := range strings.Split(m[1], "/") {
			if strings.TrimSpace(f) == "" { // "… / 16 / 全圆": the full step is checked on its own
				continue
			}
			v, err := strconv.Atoi(strings.TrimSpace(f))
			if err != nil {
				t.Fatalf("%s scale: %v", label, err)
			}
			scales[key] = append(scales[key], v)
		}
	}
	if len(colors) == 0 {
		t.Fatal("no client colors found in the specification")
	}
	return colors, scales
}

// The client group is the specification's table, token by token, in order.
func TestClientTokensMatchSpec(t *testing.T) {
	tk := load(t)
	if tk.Client == nil {
		t.Fatal("tokens.json has no client group")
	}
	want, scales := clientSpec(t)
	got := tk.Client.Color
	if len(got) != len(want) {
		t.Errorf("client has %d colors, the specification %d", len(got), len(want))
	}
	for i := 0; i < len(got) && i < len(want); i++ {
		g, w := got[i], want[i]
		if g.Name != w.Name || g.Light != w.Light || g.Dark != w.Dark {
			t.Errorf("client color %d is %s %s/%s, the specification says %s %s/%s", i, g.Name, g.Light, g.Dark, w.Name, w.Light, w.Dark)
		}
	}
	steps := func(s []gen.ScaleToken) (out []int) {
		for _, x := range s {
			if x.Name != "full" {
				out = append(out, x.Value)
			}
		}
		return out
	}
	for key, have := range map[string][]int{"radius": steps(tk.Client.Radius), "fontSize": steps(tk.Client.FontSize), "space": steps(tk.Client.Space)} {
		if fmt.Sprint(have) != fmt.Sprint(scales[key]) {
			t.Errorf("client %s scale is %v, the specification says %v", key, have, scales[key])
		}
	}
	full := false
	for _, r := range tk.Client.Radius {
		full = full || r.Name == "full" && r.Value == 9999
	}
	if !full {
		t.Error("client radius has no full step")
	}
}

// A pair the specification requires: fg drawn on bg, at least min:1.
type pair struct {
	fg, bg string
	min    float64
}

// clientPairs are the combinations listed under "对比度检查" in 2.2.1.
var clientPairs = func() []pair {
	var ps []pair
	add := func(min float64, fgs, bgs []string) {
		for _, f := range fgs {
			for _, b := range bgs {
				ps = append(ps, pair{f, b, min})
			}
		}
	}
	add(4.5, []string{"fg", "muted", "accent", "accent-2", "success", "warning-fg", "danger"}, []string{"bg", "panel"})
	add(4.5, []string{"fg", "card-muted", "danger"}, []string{"card"})
	add(4.5, []string{"fg"}, []string{"menu", "field", "info-bg"})
	add(4.5, []string{"accent", "success", "warning-fg"}, []string{"card"})
	add(4.5, []string{"fg", "muted"}, []string{"nav"})
	add(4.5, []string{"muted"}, []string{"panel-strong", "field", "warning-bg", "danger-bg", "neutral-bg"})
	add(4.5, []string{"warning-fg", "accent", "fg"}, []string{"warning-bg"})
	add(4.5, []string{"success"}, []string{"ok-bg"})
	add(4.5, []string{"danger", "accent"}, []string{"danger-bg"})
	add(4.5, []string{"action-ink"}, []string{"action", "action-2", "action-3"})
	add(3, []string{"success-dot", "warning", "neutral", "danger"}, []string{"bg"})
	add(3, []string{"badge-glyph"}, []string{"success-dot", "warning", "danger", "neutral"})
	add(3, []string{"focus"}, []string{"bg", "panel", "menu"})
	return ps
}()

// contrastFailures checks every pair in one theme. Translucent colors are
// composited over bg first, as the specification says.
func contrastFailures(colors map[string]gen.RGBA, pairs []pair) []string {
	bg := colors["bg"]
	opaque := func(c gen.RGBA) gen.RGB { return c.Over(gen.RGB{R: bg.R, G: bg.G, B: bg.B}) }
	var out []string
	for _, p := range pairs {
		f, okf := colors[p.fg]
		b, okb := colors[p.bg]
		if !okf || !okb {
			out = append(out, fmt.Sprintf("%s on %s: token missing", p.fg, p.bg))
			continue
		}
		back := opaque(b)
		front := f.Over(back)
		if r := gen.Contrast(front, back); r < p.min {
			out = append(out, fmt.Sprintf("%s on %s is %.2f:1, below %.1f:1", p.fg, p.bg, r, p.min))
		}
	}
	return out
}

func clientTheme(t *testing.T, tk *gen.Tokens, dark bool) map[string]gen.RGBA {
	t.Helper()
	m := map[string]gen.RGBA{}
	for _, c := range tk.Client.Color {
		v := c.Light
		if dark {
			v = c.Dark
		}
		rgba, err := gen.ParseColor(v)
		if err != nil {
			t.Fatal(err)
		}
		m[c.Name] = rgba
	}
	return m
}

func TestClientContrast(t *testing.T) {
	tk := load(t)
	for _, dark := range []bool{false, true} {
		for _, f := range contrastFailures(clientTheme(t, tk, dark), clientPairs) {
			t.Errorf("dark=%v: %s", dark, f)
		}
	}
}

// Each pair is really checked: making its foreground equal to its
// background must make the check fail for that pair.
func TestClientContrastCatchesEveryPair(t *testing.T) {
	tk := load(t)
	for _, dark := range []bool{false, true} {
		for _, p := range clientPairs {
			colors := clientTheme(t, tk, dark)
			colors[p.fg] = colors[p.bg]
			if p.bg == "bg" {
				colors[p.fg] = gen.RGBA{R: colors["bg"].R, G: colors["bg"].G, B: colors["bg"].B, A: 255}
			}
			found := false
			for _, f := range contrastFailures(colors, []pair{p}) {
				found = found || strings.HasPrefix(f, p.fg+" on "+p.bg)
			}
			if !found {
				t.Errorf("dark=%v: %s on %s made unreadable is not reported", dark, p.fg, p.bg)
			}
		}
	}
}

// The shared tokens (section 2.2) and their scales stay as they were: the
// admin web and the M0 client use them.
func TestSharedTokensUnchanged(t *testing.T) {
	tk := load(t)
	want := []string{
		"bg #F7F8FA #0F1216", "surface #FFFFFF #171B21", "surface-2 #F0F2F5 #1F242C", "border #E2E5EA #2A313B",
		"fg #14181F #E8EBF0", "fg-muted #5B6472 #98A2B3", "primary #2563EB #5B8DEF", "success #15803D #34C77B",
		"warning #B45309 #F0A93B", "danger #C62828 #F26D6D", "neutral #6B7280 #8792A2",
	}
	var got []string
	for _, c := range tk.Color {
		got = append(got, c.Name+" "+c.Light+" "+c.Dark)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("shared colors changed:\n got %v\nwant %v", got, want)
	}
	scale := func(s []gen.ScaleToken) (out []string) {
		for _, x := range s {
			out = append(out, fmt.Sprintf("%s=%d", x.Name, x.Value))
		}
		return out
	}
	for name, pair := range map[string][2]string{
		"fontSize": {fmt.Sprint(scale(tk.FontSize)), "[xs=12 sm=13 base=14 md=16 lg=20 xl=28]"},
		"space":    {fmt.Sprint(scale(tk.Space)), "[1=4 2=8 3=12 4=16 6=24 8=32]"},
		"radius":   {fmt.Sprint(scale(tk.Radius)), "[sm=4 md=8 lg=12 full=9999]"},
	} {
		if pair[0] != pair[1] {
			t.Errorf("shared %s changed: %s, want %s", name, pair[0], pair[1])
		}
	}
}

func TestParseColor(t *testing.T) {
	for in, want := range map[string]gen.RGBA{
		"#0C6E89":                {R: 0x0C, G: 0x6E, B: 0x89, A: 255},
		"rgba(148,163,255,0.06)": {R: 148, G: 163, B: 255, A: 15},
		"rgba(3,6,18,0.66)":      {R: 3, G: 6, B: 18, A: 168},
		"rgba(0,0,0,1)":          {A: 255},
	} {
		got, err := gen.ParseColor(in)
		if err != nil || got != want {
			t.Errorf("ParseColor(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"rgba(1,2,3)", "rgba(256,0,0,0.5)", "rgba(0,0,0,1.5)", "rgb(0,0,0)", "#12345", "rgba(0, 0,0,x)"} {
		if _, err := gen.ParseColor(in); err == nil {
			t.Errorf("ParseColor(%q) accepted invalid input", in)
		}
	}
	// 50% white over black is mid gray.
	if got := (gen.RGBA{R: 255, G: 255, B: 255, A: 128}).Over(gen.RGB{}); got != (gen.RGB{R: 128, G: 128, B: 128}) {
		t.Errorf("Over = %v", got)
	}
}

func TestParseRejectsBadClient(t *testing.T) {
	shared := `"color":[{"name":"bg","light":"#000000","dark":"#000000"}],"fontSize":[{"name":"a","value":1}],"space":[{"name":"a","value":4}],"radius":[{"name":"a","value":1}]`
	for name, client := range map[string]string{
		"empty":     `{}`,
		"bad color": `{"color":[{"name":"bg","light":"rgba(1,2,3)","dark":"#000000"}],"fontSize":[{"name":"a","value":1}],"space":[{"name":"a","value":4}],"radius":[{"name":"a","value":1}]}`,
		"duplicate": `{"color":[{"name":"bg","light":"#000000","dark":"#000000"},{"name":"bg","light":"#000000","dark":"#000000"}],"fontSize":[{"name":"a","value":1}],"space":[{"name":"a","value":4}],"radius":[{"name":"a","value":1}]}`,
		"bad step":  `{"color":[{"name":"bg","light":"#000000","dark":"#000000"}],"fontSize":[{"name":"a","value":0}],"space":[{"name":"a","value":4}],"radius":[{"name":"a","value":1}]}`,
	} {
		if _, err := gen.Parse([]byte(`{` + shared + `,"client":` + client + `}`)); err == nil {
			t.Errorf("%s: Parse accepted an invalid client group", name)
		}
	}
}

// The generated package carries the client group.
func TestGeneratedClientPackage(t *testing.T) {
	if tokens.ClientDark.Bg != (tokens.ClientColor{R: 0x07, G: 0x0B, B: 0x1A, A: 0xFF}) {
		t.Errorf("ClientDark.Bg = %v", tokens.ClientDark.Bg)
	}
	if tokens.ClientLight.Panel != (tokens.ClientColor{R: 255, G: 255, B: 255, A: 199}) {
		t.Errorf("ClientLight.Panel = %v", tokens.ClientLight.Panel)
	}
	if tokens.ClientLight.ActionInk != tokens.ClientDark.ActionInk {
		t.Error("action-ink differs between themes")
	}
	if tokens.ClientFontSize42 != 42 || tokens.ClientSpace72 != 72 || tokens.ClientRadiusFull != 9999 {
		t.Error("client scale constants do not match tokens.json")
	}
}
