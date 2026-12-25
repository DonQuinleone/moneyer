// Package transfer moves collections in and out: Moneyer's own backups, OpenNumismat files
// and spreadsheets.
package transfer

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"moneyer/internal/photo"
	"moneyer/internal/store"
)

var (
	ErrFormat = errors.New("this is not a Moneyer backup, an OpenNumismat collection or a CSV file")
	ErrBig    = errors.New("there is more in this file than Moneyer can import at once")
)

// A file somebody uploads is read into memory, apart from its photographs.
const (
	maxText  = 64 << 20
	maxCoins = 200_000
)

// Source is a collection read from a file. The Hash of each photograph is whatever Photo
// needs to find it.
type Source struct {
	Kind, Name string
	Sets       []store.Set
	Coins      []store.Coin
	Problems   []string
	Photo      func(ref string) ([]byte, error)
	close      func() error
}

func (s *Source) Close() error {
	if s.close != nil {
		return s.close()
	}
	return nil
}

// Count is the number of coins, in sets and out of them.
func (s *Source) Count() int {
	n := len(s.Coins)
	for _, x := range s.Sets {
		n += len(x.Pieces)
	}
	return n
}

func (s *Source) Photos() int {
	n := 0
	count := func(c store.Coin) { n += len(c.Photos) }
	for _, c := range s.Coins {
		count(c)
	}
	for _, x := range s.Sets {
		n += len(x.Photos)
		for _, c := range x.Pieces {
			count(c)
		}
	}
	return n
}

// Open reads a file of any kind that Moneyer can import.
func Open(path string) (*Source, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	head := make([]byte, 16)
	n, _ := io.ReadFull(f, head)
	f.Close()
	switch head = head[:n]; {
	case bytes.HasPrefix(head, []byte("SQLite format 3")):
		return openNumismat(path)
	case bytes.HasPrefix(head, []byte("PK\x03\x04")):
		return openBackup(path)
	case bytes.IndexByte(head, 0) < 0 && len(head) > 0:
		return openCSV(path)
	}
	return nil, ErrFormat
}

// Suggestion is a group of coins that look like a set in a file that cannot say so.
type Suggestion struct {
	Name string
	Keys []string
}

// Suggest finds coins that share a tag or a series as well as a country and a year.
func (s *Source) Suggest() []Suggestion {
	groups := map[string][]store.Coin{}
	for _, c := range s.Coins {
		for _, t := range c.Tags {
			groups[t] = append(groups[t], c)
		}
		if series := c.Own["series"]; series != "" && c.Own["year"] != "" {
			name := series
			if !strings.Contains(series, c.Own["year"]) {
				name = c.Own["year"] + " " + series
			}
			groups[name] = append(groups[name], c)
		}
	}
	var out []Suggestion
	for name, coins := range groups {
		if len(coins) < 2 || len(coins) > 40 {
			continue
		}
		same, kinds := true, map[string]bool{}
		g := Suggestion{Name: name}
		for _, c := range coins {
			same = same && c.Own["country"] == coins[0].Own["country"] && c.Own["year"] == coins[0].Own["year"]
			kinds[c.Own["value"]+" "+c.Own["unit"]] = true
			g.Keys = append(g.Keys, c.SourceKey)
		}
		// A set holds one of each coin; a tag such as "Silver" does not.
		if same && len(kinds) == len(coins) {
			slices.Sort(g.Keys)
			out = append(out, g)
		}
	}
	slices.SortFunc(out, func(a, b Suggestion) int { return strings.Compare(a.Name, b.Name) })
	return slices.CompactFunc(out, func(a, b Suggestion) bool { return slices.Equal(a.Keys, b.Keys) })
}

type Result struct {
	Coins, Sets, Photos, Skipped int
	Problems                     []string
}

// Run copies everything into a collection. Coins that came from the same file before are
// left as they are, so an import can be repeated, or carried on after it was interrupted.
func Run(ctx context.Context, db *store.Store, dir photo.Dir, v store.Viewer, src *Source, group []Suggestion, progress func(done, total int)) (Result, error) {
	res := Result{Problems: slices.Clone(src.Problems)}
	have, err := db.Imported(ctx, v)
	if err != nil {
		return res, err
	}
	total, done := src.Count(), 0
	photos := func(list []store.Photo, coin, set, name string) error {
		for _, p := range list {
			raw, err := src.Photo(p.Hash)
			var f photo.File
			if err == nil {
				f, err = dir.Save(raw)
			}
			if err != nil {
				res.Problems = append(res.Problems, fmt.Sprintf("%s: the %s photograph was left out: %v", name, p.Kind, err))
				continue
			}
			p.CoinID, p.SetID = coin, set
			p.Hash, p.Mime, p.Width, p.Height = f.Hash, f.Mime, f.Width, f.Height
			if err := db.AddPhoto(ctx, v, &p); err != nil {
				return err
			}
			res.Photos++
		}
		return nil
	}
	ids := map[string]string{}
	coin := func(c store.Coin) error {
		done++
		progress(done, total)
		if c.SourceKey != "" && have[c.SourceKey] {
			res.Skipped++
			return nil
		}
		list := c.Photos
		c.ID = ""
		if err := db.SaveCoin(ctx, v, &c); err != nil {
			return fmt.Errorf("%s: %w", name(c), err)
		}
		ids[c.SourceKey] = c.ID
		res.Coins++
		return photos(list, c.ID, "", name(c))
	}
	for _, c := range src.Coins {
		if err := coin(c); err != nil {
			return res, err
		}
	}
	for _, x := range src.Sets {
		if x.SourceKey != "" && have[x.SourceKey] {
			res.Skipped += len(x.Pieces)
			done += len(x.Pieces)
			continue
		}
		pieces, pics := x.Pieces, x.Photos
		x.ID, x.Pieces = "", nil
		if err := db.SaveSet(ctx, v, &x); err != nil {
			return res, err
		}
		res.Sets++
		for i, c := range pieces {
			c.SetID, c.SetPosition = x.ID, i
			if err := coin(c); err != nil {
				return res, err
			}
		}
		if err := photos(pics, "", x.ID, x.Name()); err != nil {
			return res, err
		}
	}
	for _, g := range group {
		var members []string
		for _, k := range g.Keys {
			if id := ids[k]; id != "" {
				members = append(members, id)
			}
		}
		if len(members) < 2 {
			continue
		}
		if _, err := db.GroupCoins(ctx, v, g.Name, members); err != nil {
			return res, err
		}
		res.Sets++
	}
	return res, nil
}

func name(c store.Coin) string {
	return store.Coin{Values: c.Own}.Name()
}

func first[T comparable](v ...T) T { return cmp.Or(v...) }
