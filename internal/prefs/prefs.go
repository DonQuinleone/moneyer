// Package prefs holds what each person can change about how Moneyer looks and works.
package prefs

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"moneyer/internal/fields"
	s "moneyer/internal/settings"
)

func opts(pairs ...string) []s.Option {
	var out []s.Option
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, s.Option{Value: pairs[i], Label: pairs[i+1]})
	}
	return out
}

func fieldOptions(keep func(fields.Field) bool, extra ...string) []s.Option {
	out := opts(extra...)
	for _, f := range fields.All {
		if keep(f) {
			out = append(out, s.Option{Value: f.Key, Label: f.Label})
		}
	}
	return out
}

func groupOptions() []s.Option {
	var out []s.Option
	for _, g := range fields.Groups {
		out = append(out, s.Option{Value: g.Key, Label: g.Label})
	}
	return append(out, s.Option{Value: "trades", Label: "Buying and selling"})
}

func colours(key, label string) s.Group {
	return s.Group{Key: key, Label: label, Settings: []s.Setting{
		{Key: key + ".page", Label: "Background", Kind: s.Colour},
		{Key: key + ".surface", Label: "Panels", Kind: s.Colour},
		{Key: key + ".ink", Label: "Text", Kind: s.Colour},
		{Key: key + ".accent", Label: "Accent", Kind: s.Colour},
		{Key: key + ".felt", Label: "Felt", Kind: s.Colour},
	}}
}

var short = func(f fields.Field) bool { return f.Kind != fields.Long }

var Schema = s.Schema{
	{Key: "appearance", Label: "Appearance", Settings: []s.Setting{
		{Key: "appearance.scheme", Label: "Theme", Kind: s.Choice, Default: "system", Options: opts("system", "Follow my device", "light", "Light", "dark", "Dark", "contrast-light", "High contrast, light", "contrast-dark", "High contrast, dark")},
		{Key: "appearance.palette", Label: "Felt", Kind: s.Choice, Default: "oxblood", Options: opts("oxblood", "Oxblood", "baize", "Baize", "navy", "Navy", "slate", "Slate", "walnut", "Walnut", "plum", "Plum", "ink", "Black")},
		{Key: "appearance.text_size", Label: "Text size", Kind: s.Number, Unit: "%", Min: 75, Max: 400, Step: 5, Default: "100"},
		{Key: "appearance.font", Label: "Typeface", Kind: s.Choice, Default: "atkinson", Options: opts("atkinson", "Atkinson Hyperlegible", "system", "My device's own", "serif", "Serif", "mono", "Monospaced", "custom", "Another on this device")},
		{Key: "appearance.font_name", Label: "Name of the other typeface", Check: fontName},
		{Key: "appearance.line_spacing", Label: "Line spacing", Kind: s.Number, Unit: "%", Min: 80, Max: 200, Step: 10, Default: "100"},
		{Key: "appearance.letter_spacing", Label: "Letter spacing", Kind: s.Number, Unit: "%", Min: 0, Max: 20, Step: 1, Default: "0"},
		{Key: "appearance.density", Label: "Spacing", Kind: s.Choice, Default: "comfortable", Options: opts("compact", "Compact", "comfortable", "Comfortable", "spacious", "Spacious")},
		{Key: "appearance.corners", Label: "Corners", Kind: s.Choice, Default: "soft", Options: opts("square", "Square", "soft", "Soft", "round", "Round")},
		{Key: "appearance.width", Label: "Page width", Kind: s.Choice, Default: "wide", Options: opts("narrow", "Narrow", "wide", "Wide", "full", "Full")},
		{Key: "appearance.motion", Label: "Movement", Kind: s.Choice, Default: "system", Options: opts("system", "Follow my device", "full", "On", "none", "Off")},
		{Key: "appearance.underline", Label: "Underline every link", Kind: s.Bool, Default: "false"},
	}},
	colours("light", "Colours in light themes"),
	colours("dark", "Colours in dark themes"),
	{Key: "coins", Label: "Coins", Settings: []s.Setting{
		{Key: "coins.face", Label: "Show first", Kind: s.Choice, Default: "obverse", Options: opts("obverse", "Obverse", "reverse", "Reverse")},
		{Key: "coins.sizing", Label: "Size in the tray", Kind: s.Choice, Default: "relative", Options: opts("relative", "To scale with each other", "actual", "Actual size", "same", "All the same")},
		{Key: "coins.scale", Label: "Enlarge", Kind: s.Number, Unit: "%", Min: 50, Max: 400, Step: 10, Default: "100"},
		{Key: "coins.pixels_per_cm", Label: "Screen calibration", Unit: "pixels to 1 cm", Kind: s.Number, Min: 20, Max: 120, Default: "38"},
		{Key: "coins.captions", Label: "Under each coin", Kind: s.List, Default: "year,grade", Options: fieldOptions(short)},
		{Key: "coins.shadow", Label: "Shadows", Kind: s.Bool, Default: "true"},
	}},
	{Key: "collection", Label: "Collection", Settings: []s.Setting{
		{Key: "collection.view", Label: "Open as", Kind: s.Choice, Default: "tray", Options: opts("tray", "Tray", "table", "Table")},
		{Key: "collection.sort", Label: "Sort by", Kind: s.Choice, Default: "created", Options: SortOptions},
		{Key: "collection.descending", Label: "Last first", Kind: s.Bool, Default: "true"},
		{Key: "collection.group_sets", Label: "Show each set as one", Kind: s.Bool, Default: "true"},
		{Key: "collection.page_size", Label: "Coins on a page", Kind: s.Number, Min: 12, Max: 1000, Step: 12, Default: "96"},
		{Key: "collection.filters", Label: "Filters", Kind: s.List, Default: "status,country,ruler,material,unit,grade,storage", Options: fieldOptions(func(f fields.Field) bool { return f.Facet }, "tag", "Tags")},
		{Key: "collection.columns", Label: "Table columns", Kind: s.List, Default: "country,value,unit,year,ruler,material,grade,status", Options: fieldOptions(short, "tags", "Tags", "set", "Set", "paid", "Paid")},
		{Key: "collection.currency", Label: "Currency", Default: "GBP", Check: currency},
	}},
	{Key: "form", Label: "Adding coins", Settings: []s.Setting{
		{Key: "form.groups", Label: "Sections open at the start", Kind: s.List, Default: "main,state,trades", Options: groupOptions()},
		{Key: "form.country", Label: "Usual country"},
		{Key: "form.storage", Label: "Usual storage"},
	}},
	{Key: "camera", Label: "Camera", Settings: []s.Setting{
		{Key: "camera.speak", Label: "Speak", Kind: s.Bool, Default: "true"},
		{Key: "camera.speed", Label: "Speaking speed", Kind: s.Number, Unit: "%", Min: 50, Max: 300, Step: 10, Default: "100"},
		{Key: "camera.sounds", Label: "Sounds", Kind: s.Bool, Default: "true"},
		{Key: "camera.auto", Label: "Capture automatically", Kind: s.Bool, Default: "true"},
		{Key: "camera.steady", Label: "Hold still for", Unit: "tenths of a second", Kind: s.Number, Min: 3, Max: 50, Default: "8"},
		{Key: "camera.mirror", Label: "Mirror the picture", Kind: s.Bool, Default: "true"},
		{Key: "camera.cut_out", Label: "Cut the coin out of the background", Kind: s.Bool, Default: "true"},
	}},
	{Key: "keyboard", Label: "Keyboard", Settings: []s.Setting{
		{Key: "keyboard.on", Label: "Single-key shortcuts", Kind: s.Bool, Default: "true"},
		{Key: "keyboard.search", Label: "Search", Kind: s.Key, Default: "/", Check: oneKey},
		{Key: "keyboard.collection", Label: "Collection", Kind: s.Key, Default: "g", Check: oneKey},
		{Key: "keyboard.add", Label: "Add a coin", Kind: s.Key, Default: "a", Check: oneKey},
		{Key: "keyboard.set", Label: "New set", Kind: s.Key, Default: "s", Check: oneKey},
		{Key: "keyboard.camera", Label: "Camera", Kind: s.Key, Default: "c", Check: oneKey},
		{Key: "keyboard.edit", Label: "Edit", Kind: s.Key, Default: "e", Check: oneKey},
		{Key: "keyboard.next", Label: "Next coin", Kind: s.Key, Default: "j", Check: oneKey},
		{Key: "keyboard.previous", Label: "Previous coin", Kind: s.Key, Default: "k", Check: oneKey},
		{Key: "keyboard.view", Label: "Tray or table", Kind: s.Key, Default: "v", Check: oneKey},
		{Key: "keyboard.help", Label: "List of shortcuts", Kind: s.Key, Default: "?", Check: oneKey},
	}},
	{Key: "searches", Label: "Saved searches", Free: true},
	{Key: "advanced", Label: "Advanced", Settings: []s.Setting{
		{Key: "advanced.css", Label: "Extra CSS", Kind: s.Long, Check: noMarkup},
	}},
}

var SortOptions = append(opts("created", "Added", "updated", "Changed"), fieldOptions(short)...)

// Store opens each person's settings file.
type Store struct {
	dir string
	mu  sync.Mutex
	all map[string]*s.File
}

func New(data string) *Store {
	return &Store{dir: filepath.Join(data, "config", "users"), all: map[string]*s.File{}}
}

func (p *Store) path(username string) string {
	return filepath.Join(p.dir, strings.ReplaceAll(url.PathEscape(username), ".", "%2E")+".toml")
}

// Of returns a person's settings, as they are in the file now.
func (p *Store) Of(username string) *s.File {
	p.mu.Lock()
	f := p.all[username]
	if f == nil {
		f = s.Open(p.path(username), Schema)
		p.all[username] = f
	}
	p.mu.Unlock()
	f.Refresh()
	return f
}

// Rename moves a person's settings file when their username changes.
func (p *Store) Rename(from, to string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.all, from)
	delete(p.all, to)
	os.Rename(p.path(from), p.path(to))
}

// Remove deletes a person's settings, so that a later account of the same name starts afresh.
func (p *Store) Remove(username string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.all, username)
	os.Remove(p.path(username))
}
