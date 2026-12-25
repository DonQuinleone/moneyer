package prefs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"moneyer/internal/settings"
)

func TestReadable(t *testing.T) {
	for _, palette := range Schema[0].Settings[1].Options {
		for _, dark := range []bool{false, true} {
			for _, strong := range []bool{false, true} {
				f := settings.Open("", Schema).With(map[string]string{"appearance.palette": palette.Value, "light.page": "#c0c4d0"})
				p := PaletteFor(f, dark, strong)
				want := 4.5
				if strong {
					want = 7
				}
				for name, pair := range map[string][2]rgb{
					"ink on page": {p.Ink, p.Page}, "ink on surface": {p.Ink, p.Surface}, "ink on tint": {p.Ink, p.Tint}, "muted on page": {p.Muted, p.Page}, "muted on surface": {p.Muted, p.Surface},
					"accent on surface": {p.Accent, p.Surface}, "accent on page": {p.Accent, p.Page}, "button": {p.AccentInk, p.Accent}, "felt": {p.FeltInk, p.Felt},
					"felt muted": {p.FeltMuted, p.Felt}, "good": {p.Good, p.Surface}, "bad": {p.Bad, p.Surface},
				} {
					if c := contrast(pair[0], pair[1]); c < want {
						t.Errorf("%s dark=%v strong=%v: %s is %.2f", palette.Value, dark, strong, name, c)
					}
				}
				if c := contrast(p.Edge, p.Surface); c < 3 {
					t.Errorf("%s dark=%v: control edges are %.2f", palette.Value, dark, c)
				}
			}
		}
	}
}

func TestFile(t *testing.T) {
	dir := t.TempDir()
	p := New(dir)
	f := p.Of("../Sam.x")
	if err := f.Set(map[string]string{"appearance.text_size": "200", "coins.captions": "none", "searches.Silver, old": "material=Silver"}); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "config", "users", "*"))
	if len(files) != 1 {
		t.Fatalf("the settings file is not where it should be: %v", files)
	}
	os.WriteFile(files[0], []byte("[appearance]\ntext_size = 150\ncolour = 'x'\n[coins]\ncaptions = ['year', 'mint']\n"), 0o600)
	f = p.Of("../Sam.x")
	if f.Int("appearance.text_size") != 150 || strings.Join(f.List("coins.captions"), " ") != "year mint" {
		t.Error("an edit outside the app is not picked up")
	}
	if err := f.Refresh(); err == nil || !strings.Contains(err.Error(), "appearance.colour") {
		t.Errorf("a misspelt setting gives %v", err)
	}
	if err := f.Set(map[string]string{"coins.scale": "120"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(files[0] + ".broken"); err != nil {
		t.Error("the file with a mistake in it was lost")
	}
	if err := f.Replace([]byte("[appearance]\nfont_name = 'x\";}body{'\n")); err == nil {
		t.Error("a typeface name can carry CSS")
	}
	for k, v := range map[string]string{"appearance.text_size": "20", "light.page": "red", "collection.filters": "nope", "keyboard.add": "ab"} {
		if err := f.Set(map[string]string{k: v}); err == nil {
			t.Errorf("%s accepts %q", k, v)
		}
	}
	if out := Theme(f); !strings.Contains(out, "font-size:150%") {
		t.Error("the theme does not follow the settings")
	}
}
