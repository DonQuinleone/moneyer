package prefs

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	s "moneyer/internal/settings"
)

var fontPattern = regexp.MustCompile(`^[\p{L}\p{N} _-]{1,80}$`)

func fontName(v string) error {
	if !fontPattern.MatchString(v) {
		return errors.New("use the typeface's name, such as Verdana")
	}
	return nil
}

var currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)

func currency(v string) error {
	if !currencyPattern.MatchString(v) {
		return errors.New("use three capital letters, such as GBP")
	}
	return nil
}

func oneKey(v string) error {
	if utf8.RuneCountInString(v) != 1 || v == " " {
		return errors.New("use one key")
	}
	return nil
}

func noMarkup(v string) error {
	if len(v) > 100_000 {
		return errors.New("that is too long")
	}
	return nil
}

type rgb [3]float64

func parse(hex string) rgb {
	n, _ := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	return rgb{float64(n >> 16 & 255), float64(n >> 8 & 255), float64(n & 255)}
}

func (c rgb) String() string {
	return fmt.Sprintf("#%02x%02x%02x", int(math.Round(c[0])), int(math.Round(c[1])), int(math.Round(c[2])))
}

func (c rgb) mix(with rgb, t float64) rgb {
	for i := range c {
		c[i] += (with[i] - c[i]) * t
	}
	return c
}

func (c rgb) luminance() float64 {
	lin := func(v float64) float64 {
		if v /= 255; v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c[0]) + 0.7152*lin(c[1]) + 0.0722*lin(c[2])
}

// Contrast is the WCAG contrast ratio of two colours.
func Contrast(a, b string) float64 { return contrast(parse(a), parse(b)) }

func contrast(a, b rgb) float64 {
	x, y := a.luminance(), b.luminance()
	return (math.Max(x, y) + 0.05) / (math.Min(x, y) + 0.05)
}

var black, white = rgb{}, rgb{255, 255, 255}

// readable moves a colour towards black or white until it can be read on every ground.
func readable(c rgb, want float64, grounds ...rgb) rgb {
	towards := black
	if contrast(black, grounds[0]) < contrast(white, grounds[0]) {
		towards = white
	}
	for t := 0.0; t <= 1; t += 0.02 {
		m := c.mix(towards, t)
		ok := true
		for _, g := range grounds {
			ok = ok && contrast(m, g) >= want
		}
		if ok {
			return m
		}
	}
	return towards
}

func inkOn(ground rgb) rgb {
	if contrast(white, ground) >= contrast(black, ground) {
		return white
	}
	return black
}

var felts = map[string][2]string{
	"oxblood": {"#6b1226", "#4f0d1c"}, "baize": {"#12503a", "#0e3c2c"}, "navy": {"#1c2f5c", "#16244a"}, "slate": {"#39424f", "#2a313b"},
	"walnut": {"#54341f", "#3f2717"}, "plum": {"#4a1d4f", "#38163c"}, "ink": {"#1a1b1f", "#08080a"},
}

// Palette is every colour of one theme, worked out from the few that a person can choose.
type Palette struct {
	Page, Surface, Ink, Muted, Line, Edge, Felt, FeltInk, FeltMuted, Accent, AccentInk, Tint, Good, Bad, Focus rgb
	Dark                                                                                                       bool
}

func PaletteFor(f *s.File, dark, strong bool) Palette {
	group, i := "light", 0
	p := Palette{Page: parse("#f1f2f6"), Surface: white, Ink: parse("#14161c")}
	if dark {
		group, i = "dark", 1
		p = Palette{Page: parse("#141519"), Surface: parse("#1f2127"), Ink: parse("#f2f3f7"), Dark: true}
	}
	if strong {
		p.Page, p.Surface, p.Ink = white, white, black
		if dark {
			p.Page, p.Surface, p.Ink = black, black, white
		}
	}
	p.Felt = parse(felts[f.Get("appearance.palette")][i])
	own := func(name string, to *rgb) bool {
		v := f.Get(group + "." + name)
		if v != "" {
			*to = parse(v)
		}
		return v != ""
	}
	own("page", &p.Page)
	own("surface", &p.Surface)
	own("ink", &p.Ink)
	own("felt", &p.Felt)
	text, edge := 4.6, 3.1
	if strong {
		text, edge = 7.1, 7.1
	}
	p.Muted = readable(p.Ink.mix(p.Surface, 0.24), text+0.6, p.Surface, p.Page)
	p.Line = p.Surface.mix(p.Ink, 0.14)
	p.Edge = readable(p.Surface.mix(p.Ink, 0.45), edge, p.Surface, p.Page)
	if strong {
		p.Muted, p.Line = p.Ink, p.Edge
	}
	p.FeltInk = inkOn(p.Felt)
	p.FeltMuted = readable(p.FeltInk.mix(p.Felt, 0.2), text, p.Felt)
	p.Accent = parse(felts[f.Get("appearance.palette")][0])
	if v := f.Get(group + ".felt"); v != "" {
		p.Accent = p.Felt
	}
	if !own("accent", &p.Accent) || strong {
		p.Accent = readable(p.Accent, text, p.Surface, p.Page)
	}
	p.AccentInk = inkOn(p.Accent)
	p.Tint = p.Surface.mix(p.Accent, 0.1)
	p.Good = readable(parse("#1b7f4b"), text, p.Surface, p.Page, p.Tint)
	p.Bad = readable(parse("#c22a1e"), text, p.Surface, p.Page, p.Tint)
	p.Focus = readable(parse("#1a66d6"), 3.1, p.Surface, p.Page, p.Tint)
	return p
}

// Colour is what one of the colours a person may choose comes out as.
func (p Palette) Colour(name string) string {
	return map[string]rgb{"page": p.Page, "surface": p.Surface, "ink": p.Ink, "accent": p.Accent, "felt": p.Felt}[name].String()
}

func (p Palette) css() string {
	scheme := "light"
	if p.Dark {
		scheme = "dark"
	}
	return fmt.Sprintf("color-scheme:%s;--page:%s;--surface:%s;--ink:%s;--muted:%s;--line:%s;--edge:%s;--felt:%s;--felt-ink:%s;--felt-muted:%s;--accent:%s;--accent-ink:%s;--tint:%s;--good:%s;--bad:%s;--focus:%s",
		scheme, p.Page, p.Surface, p.Ink, p.Muted, p.Line, p.Edge, p.Felt, p.FeltInk, p.FeltMuted, p.Accent, p.AccentInk, p.Tint, p.Good, p.Bad, p.Focus)
}

// Checks lists the contrast of the pairs a person can spoil with their own colours.
func (p Palette) Checks() []s.Option {
	r := func(a, b rgb) string { return strconv.FormatFloat(math.Floor(contrast(a, b)*10)/10, 'f', 1, 64) }
	return []s.Option{{Value: r(p.Ink, p.Page), Label: "Text on the background"}, {Value: r(p.Ink, p.Surface), Label: "Text on panels"}, {Value: r(p.Accent, p.Surface), Label: "Links on panels"}}
}

// Theme writes the stylesheet that carries a person's appearance settings.
func Theme(f *s.File) string {
	var b strings.Builder
	root := func(p Palette) string { return ":root{" + p.css() + "}\n" }
	switch f.Get("appearance.scheme") {
	case "light":
		b.WriteString(root(PaletteFor(f, false, false)))
	case "dark":
		b.WriteString(root(PaletteFor(f, true, false)))
	case "contrast-light":
		b.WriteString(root(PaletteFor(f, false, true)) + ":root{--stroke:2px}\n")
	case "contrast-dark":
		b.WriteString(root(PaletteFor(f, true, true)) + ":root{--stroke:2px}\n")
	default:
		b.WriteString(root(PaletteFor(f, false, false)))
		b.WriteString("@media (prefers-color-scheme:dark){" + root(PaletteFor(f, true, false)) + "}\n")
		b.WriteString("@media (prefers-contrast:more){" + root(PaletteFor(f, false, true)) + ":root{--stroke:2px}}\n")
		b.WriteString("@media (prefers-contrast:more) and (prefers-color-scheme:dark){" + root(PaletteFor(f, true, true)) + "}\n")
	}
	font := map[string]string{
		"atkinson": `"Atkinson Hyperlegible Next",system-ui,sans-serif`, "system": `system-ui,sans-serif`,
		"serif": `ui-serif,Charter,"Iowan Old Style",Georgia,serif`, "mono": `ui-monospace,"SF Mono",Menlo,Consolas,monospace`,
	}[f.Get("appearance.font")]
	if name := f.Get("appearance.font_name"); f.Get("appearance.font") == "custom" {
		font = `system-ui,sans-serif`
		if name != "" {
			font = `"` + name + `",` + font
		}
	}
	gap := map[string]string{"compact": ".7", "comfortable": "1", "spacious": "1.45"}[f.Get("appearance.density")]
	radius := map[string]string{"square": "0", "soft": ".5rem", "round": "1.1rem"}[f.Get("appearance.corners")]
	width := map[string]string{"narrow": "68rem", "wide": "96rem", "full": "none"}[f.Get("appearance.width")]
	mm := 5.1
	if f.Get("coins.sizing") == "actual" {
		mm = float64(f.Int("coins.pixels_per_cm")) / 10
	}
	mm *= float64(f.Int("coins.scale")) / 100
	fmt.Fprintf(&b, ":root{font-size:%d%%;--font:%s;--leading:%.2f;--tracking:%.2fem;--gap:%s;--radius:%s;--width:%s;--mm:%.3fpx;--ppmm:%.2fpx}\n",
		f.Int("appearance.text_size"), font, float64(f.Int("appearance.line_spacing"))/100, float64(f.Int("appearance.letter_spacing"))/100, gap, radius, width, mm, float64(f.Int("coins.pixels_per_cm"))/10)
	if f.Int("appearance.text_size") >= 150 {
		b.WriteString(":root{--save:static}\n")
	}
	for d := 5; d <= 100; d++ {
		if f.Get("coins.sizing") == "same" {
			fmt.Fprintf(&b, ".mm-%d{--d:26}", d)
		} else {
			fmt.Fprintf(&b, ".mm-%d{--d:%d}", d, d)
		}
	}
	b.WriteString("\n")
	if !f.Bool("coins.shadow") {
		b.WriteString(":root{--coin-shadow:none}\n")
	}
	if f.Bool("appearance.underline") {
		b.WriteString("a{text-decoration:underline}\n")
	}
	still := "*,*::before,*::after{animation-duration:.01ms!important;animation-iteration-count:1!important;transition-duration:.01ms!important;scroll-behavior:auto!important}"
	switch f.Get("appearance.motion") {
	case "none":
		b.WriteString(still + "\n")
	case "system":
		b.WriteString("@media (prefers-reduced-motion:reduce){" + still + "}\n")
	}
	b.WriteString(f.Get("advanced.css"))
	return b.String()
}
