// Package settings keeps settings in TOML files that people can read, edit and back up.
// The app's own forms are built from the same description of what may be set.
package settings

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
)

type Kind int

const (
	Text Kind = iota
	Long
	Secret
	Bool
	Number
	Choice
	List
	Colour
	Key
)

type Option struct{ Value, Label string }

type Setting struct {
	Key, Label string
	Kind       Kind
	Default    string
	Options    []Option
	Min, Max   int
	Step       int
	Unit       string
	Check      func(string) error
	// Restart settings are read once, when Moneyer starts.
	Restart bool
}

// Name is the part of the key after the group.
func (s Setting) Name() string { _, n, _ := strings.Cut(s.Key, "."); return n }

type Group struct {
	Key, Label string
	Settings   []Setting
	// Free groups hold any names the person chooses.
	Free bool
}

type Schema []Group

func (sc Schema) Find(key string) (Setting, bool) {
	group, name, _ := strings.Cut(key, ".")
	for _, g := range sc {
		if g.Key != group {
			continue
		}
		if g.Free && name != "" && len(name) <= 80 {
			return Setting{Key: key, Label: name}, true
		}
		for _, s := range g.Settings {
			if s.Key == key {
				return s, true
			}
		}
	}
	return Setting{}, false
}

var hexColour = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (s Setting) has(v string) bool {
	return slices.ContainsFunc(s.Options, func(o Option) bool { return o.Value == v })
}

// Valid says what is wrong with a value, if anything. An empty value means the default.
func (s Setting) Valid(v string) error {
	if v == "" {
		return nil
	}
	switch s.Kind {
	case Bool:
		if v != "true" && v != "false" {
			return errors.New("use true or false")
		}
	case Number:
		n, err := strconv.Atoi(v)
		if err != nil || n < s.Min || (s.Max > 0 && n > s.Max) {
			if s.Max > 0 {
				return fmt.Errorf("use a whole number from %d to %d", s.Min, s.Max)
			}
			return fmt.Errorf("use a whole number, %d or more", s.Min)
		}
	case Choice:
		if !s.has(v) {
			return errors.New("that is not one of the choices")
		}
	case List:
		for _, x := range strings.Split(v, ",") {
			if x != "none" && !s.has(x) {
				return fmt.Errorf("%q is not one of the choices", x)
			}
		}
	case Colour:
		if !hexColour.MatchString(v) {
			return errors.New("use a colour such as #6b1226")
		}
	}
	if s.Check != nil {
		return s.Check(v)
	}
	return nil
}

// File is one settings file. It notices when somebody edits it outside the app.
type File struct {
	path   string
	schema Schema
	mu     sync.RWMutex
	values map[string]string
	seen   time.Time
	size   int64
	// problem is why the file, or part of it, could not be used.
	problem error
}

func Open(path string, schema Schema) *File {
	f := &File{path: path, schema: schema, values: map[string]string{}}
	f.Refresh()
	return f
}

// Refresh reads the file again if it has changed, and returns what is wrong with it.
func (f *File) Refresh() error {
	info, err := os.Stat(f.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		f.mu.Lock()
		f.values, f.problem, f.seen = map[string]string{}, err, time.Time{}
		f.mu.Unlock()
		return err
	}
	f.mu.RLock()
	same := info.ModTime().Equal(f.seen) && info.Size() == f.size
	problem := f.problem
	f.mu.RUnlock()
	if same {
		return problem
	}
	b, err := os.ReadFile(f.path)
	var values map[string]string
	if err == nil {
		values, err = f.schema.Decode(b)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.values, f.seen, f.size = values, info.ModTime(), info.Size()
	f.problem = nil
	if err != nil {
		f.problem = fmt.Errorf("%s: %w", filepath.Base(f.path), err)
	}
	return f.problem
}

// Decode reads settings. Those it cannot use are left out and named in the error.
func (sc Schema) Decode(b []byte) (map[string]string, error) {
	out := map[string]string{}
	raw := map[string]any{}
	if _, err := toml.Decode(string(b), &raw); err != nil {
		return out, err
	}
	var problems []error
	for _, group := range slices.Sorted(maps.Keys(raw)) {
		table, ok := raw[group].(map[string]any)
		if !ok {
			problems = append(problems, fmt.Errorf("%s belongs in a section", group))
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(table)) {
			key := group + "." + name
			s, ok := sc.Find(key)
			if !ok {
				problems = append(problems, fmt.Errorf("there is no setting called %s", key))
				continue
			}
			v := ""
			if list, ok := table[name].([]any); ok {
				parts := []string{}
				for _, x := range list {
					parts = append(parts, fmt.Sprint(x))
				}
				if v = strings.Join(parts, ","); v == "" {
					v = "none"
				}
			} else {
				v = fmt.Sprint(table[name])
			}
			if err := s.Valid(v); err != nil {
				problems = append(problems, fmt.Errorf("%s: %w", key, err))
				continue
			}
			out[key] = v
		}
	}
	return out, errors.Join(problems...)
}

// Encode writes settings as TOML, leaving out those at their default.
func (sc Schema) Encode(values map[string]string) ([]byte, error) {
	out := map[string]map[string]any{}
	for key, v := range values {
		s, ok := sc.Find(key)
		if !ok || v == "" || v == s.Default {
			continue
		}
		group, name, _ := strings.Cut(key, ".")
		if out[group] == nil {
			out[group] = map[string]any{}
		}
		switch s.Kind {
		case Bool:
			out[group][name] = v == "true"
		case Number:
			n, _ := strconv.Atoi(v)
			out[group][name] = n
		case List:
			list := []string{}
			if v != "none" {
				list = strings.Split(v, ",")
			}
			out[group][name] = list
		default:
			out[group][name] = v
		}
	}
	var b bytes.Buffer
	e := toml.NewEncoder(&b)
	e.Indent = ""
	err := e.Encode(out)
	return b.Bytes(), err
}

func (f *File) Get(key string) string {
	s, ok := f.schema.Find(key)
	if !ok {
		panic("no setting called " + key)
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	if v := f.values[key]; v != "" {
		return v
	}
	return s.Default
}

func (f *File) Bool(key string) bool { return f.Get(key) == "true" }
func (f *File) Int(key string) int   { n, _ := strconv.Atoi(f.Get(key)); return n }

func (f *File) List(key string) []string {
	v := f.Get(key)
	if v == "" || v == "none" {
		return nil
	}
	return strings.Split(v, ",")
}

// Free lists the names and values in a group people name themselves.
func (f *File) Free(group string) []Option {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var out []Option
	for _, k := range slices.Sorted(maps.Keys(f.values)) {
		if name, ok := strings.CutPrefix(k, group+"."); ok {
			out = append(out, Option{Value: f.values[k], Label: name})
		}
	}
	return out
}

// With is a copy with some values changed, for a preview. Values that are not valid are ignored.
func (f *File) With(values map[string]string) *File {
	f.mu.RLock()
	defer f.mu.RUnlock()
	next := maps.Clone(f.values)
	if next == nil {
		next = map[string]string{}
	}
	for k, v := range values {
		if s, ok := f.schema.Find(k); ok && s.Valid(v) == nil {
			next[k] = v
		}
	}
	return &File{schema: f.schema, values: next}
}

// Set changes values and writes the file. An empty value goes back to the default. A file
// that could not be read is kept beside the new one.
func (f *File) Set(values map[string]string) error {
	if err := f.Refresh(); err != nil {
		if old, err := os.ReadFile(f.path); err == nil {
			if err := WriteFile(f.path+".broken", old); err != nil {
				return err
			}
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	next := maps.Clone(f.values)
	if next == nil {
		next = map[string]string{}
	}
	for key, v := range values {
		s, ok := f.schema.Find(key)
		if !ok {
			return fmt.Errorf("there is no setting called %s", key)
		}
		v = strings.TrimSpace(v)
		if err := s.Valid(v); err != nil {
			return fmt.Errorf("%s: %w", s.Label, err)
		}
		if v == "" || v == s.Default {
			delete(next, key)
		} else {
			next[key] = v
		}
	}
	return f.write(next)
}

func (f *File) write(next map[string]string) error {
	b, err := f.schema.Encode(next)
	if err != nil {
		return err
	}
	if err := WriteFile(f.path, b); err != nil {
		return err
	}
	f.values, f.problem = next, nil
	if info, err := os.Stat(f.path); err == nil {
		f.seen, f.size = info.ModTime(), info.Size()
	}
	return nil
}

// Replace takes a whole settings file, if all of it is valid.
func (f *File) Replace(b []byte) error {
	values, err := f.schema.Decode(b)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.write(values)
}

// Export is the file as TOML.
func (f *File) Export() ([]byte, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.schema.Encode(f.values)
}

// WriteFile replaces a file whole, so that a crash never leaves half of one.
func WriteFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
