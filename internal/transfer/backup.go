package transfer

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"moneyer/internal/fields"
	"moneyer/internal/photo"
	"moneyer/internal/store"
)

const version = 1

type backup struct {
	Moneyer    int    `json:"moneyer"`
	Collection string `json:"collection"`
	Sets       []item `json:"sets,omitempty"`
	Coins      []item `json:"coins,omitempty"`
}

type item struct {
	ID      string            `json:"id"`
	Created int64             `json:"created,omitempty"`
	Values  map[string]string `json:"values,omitempty"`
	Tags    []string          `json:"tags,omitempty"`
	Trades  []trade           `json:"trades,omitempty"`
	Photos  []pictureRef      `json:"photos,omitempty"`
	Pieces  []item            `json:"pieces,omitempty"`
}

type trade struct {
	Action   string `json:"action"`
	Date     string `json:"date,omitempty"`
	Quantity int64  `json:"quantity,omitempty"`
	Price    int64  `json:"price,omitempty"`
	Total    int64  `json:"total,omitempty"`
	Shipping int64  `json:"shipping,omitempty"`
	Currency string `json:"currency,omitempty"`
	Party    string `json:"party,omitempty"`
	Place    string `json:"place,omitempty"`
	Lot      string `json:"lot,omitempty"`
	Grade    string `json:"grade,omitempty"`
	URL      string `json:"url,omitempty"`
	Note     string `json:"note,omitempty"`
}

type pictureRef struct {
	Kind    string `json:"kind"`
	File    string `json:"file"`
	Caption string `json:"caption,omitempty"`
	Author  string `json:"author,omitempty"`
	Licence string `json:"licence,omitempty"`
	Source  string `json:"source,omitempty"`
}

func key(id, source string) string {
	if source != "" {
		return source
	}
	return "moneyer:" + id
}

func pack(id, source string, created int64, values map[string]string, tags []string, trades []store.Trade, photos []store.Photo) item {
	x := item{ID: key(id, source), Created: created, Values: values, Tags: tags}
	for _, t := range trades {
		x.Trades = append(x.Trades, trade{t.Action, t.Date, t.Quantity, t.Price, t.Total, t.Shipping, t.Currency, t.Party, t.Place, t.Lot, t.Grade, t.URL, t.Note})
	}
	for _, p := range photos {
		x.Photos = append(x.Photos, pictureRef{p.Kind, "photos/" + p.Hash + "." + strings.TrimPrefix(p.Mime, "image/"), p.Caption, p.Author, p.Licence, p.Source})
	}
	return x
}

// WriteBackup writes a ZIP of everything: a JSON file, the photographs as files, and the
// person's settings. The coins must carry their own values, not those of their set.
func WriteBackup(w io.Writer, collection string, coins []store.Coin, sets []store.Set, dir photo.Dir, settings []byte) error {
	b := backup{Moneyer: version, Collection: collection}
	bySet := map[string]int{}
	hashes := map[string]string{}
	remember := func(list []store.Photo) {
		for _, p := range list {
			hashes[p.Hash] = strings.TrimPrefix(p.Mime, "image/")
		}
	}
	for _, x := range sets {
		bySet[x.ID] = len(b.Sets)
		remember(x.Photos)
		b.Sets = append(b.Sets, pack(x.ID, x.SourceKey, x.Created, x.Values, nil, x.Trades, x.Photos))
	}
	for _, c := range coins {
		remember(c.Photos)
		x := pack(c.ID, c.SourceKey, c.Created, c.Own, c.Tags, c.Trades, c.Photos)
		if i, ok := bySet[c.SetID]; ok {
			b.Sets[i].Pieces = append(b.Sets[i].Pieces, x)
		} else {
			b.Coins = append(b.Coins, x)
		}
	}
	z := zip.NewWriter(w)
	f, err := z.Create("collection.json")
	if err != nil {
		return err
	}
	e := json.NewEncoder(f)
	e.SetIndent("", " ")
	if err := e.Encode(b); err != nil {
		return err
	}
	if len(settings) > 0 {
		if f, err = z.Create("settings.toml"); err != nil {
			return err
		}
		if _, err := f.Write(settings); err != nil {
			return err
		}
	}
	for hash, ext := range hashes {
		raw, err := dir.Read(hash)
		if err != nil {
			return err
		}
		f, err := z.CreateHeader(&zip.FileHeader{Name: "photos/" + hash + "." + ext, Method: zip.Store})
		if err != nil {
			return err
		}
		if _, err := f.Write(raw); err != nil {
			return err
		}
	}
	return z.Close()
}

func openBackup(file string) (*Source, error) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return nil, ErrFormat
	}
	fail := func(err error) (*Source, error) { z.Close(); return nil, err }
	f, err := z.Open("collection.json")
	if err != nil {
		return fail(ErrFormat)
	}
	defer f.Close()
	var b backup
	raw, err := photo.ReadAll(f, maxText)
	// Nested lists of nothing take far more memory than they do in the file.
	if err != nil || bytes.Count(raw, []byte{','})+bytes.Count(raw, []byte{'{'}) > 2_000_000 {
		return fail(ErrBig)
	}
	if err := json.Unmarshal(raw, &b); err != nil || b.Moneyer == 0 {
		return fail(ErrFormat)
	}
	if b.Moneyer > version {
		return fail(errors.New("this backup was made by a newer Moneyer"))
	}
	src := &Source{Kind: "Moneyer", Name: b.Collection, close: z.Close}
	coin := func(x item) store.Coin {
		c := store.Coin{SourceKey: x.ID, Created: x.Created, Tags: x.Tags, Own: src.clean(x.Values, fields.All)}
		c.Trades, c.Photos = unpack(x)
		return c
	}
	for _, x := range b.Coins {
		src.Coins = append(src.Coins, coin(x))
	}
	for _, x := range b.Sets {
		s := store.Set{SourceKey: x.ID, Created: x.Created, Values: src.clean(x.Values, fields.ForSet())}
		s.Trades, s.Photos = unpack(x)
		for _, p := range x.Pieces {
			s.Pieces = append(s.Pieces, coin(p))
		}
		src.Sets = append(src.Sets, s)
	}
	src.Photo = func(ref string) ([]byte, error) {
		if path.Dir(ref) != "photos" {
			return nil, os.ErrNotExist
		}
		f, err := z.Open(ref)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return photo.ReadAll(f, 200<<20)
	}
	return src, nil
}

func unpack(x item) (trades []store.Trade, photos []store.Photo) {
	for _, t := range x.Trades {
		trades = append(trades, store.Trade{Action: action(t.Action), Date: day(t.Date), Quantity: t.Quantity, Price: t.Price, Total: t.Total, Shipping: t.Shipping, Currency: currency(t.Currency),
			Party: t.Party, Place: t.Place, Lot: t.Lot, Grade: t.Grade, URL: t.URL, Note: t.Note})
	}
	for _, p := range x.Photos {
		kind := "other"
		for _, k := range store.PhotoKinds {
			if k.Value == p.Kind {
				kind = p.Kind
			}
		}
		photos = append(photos, store.Photo{Kind: kind, Hash: p.File, Caption: p.Caption, Author: p.Author, Licence: p.Licence, Source: p.Source})
	}
	return
}

func action(s string) string {
	switch s {
	case "sell", "auction":
		return s
	}
	return "buy"
}

// clean keeps the values that are valid for the fields there are. Stored values come back
// as they are: money is already in hundredths.
func (s *Source) clean(values map[string]string, list []fields.Field) map[string]string {
	out := map[string]string{}
	for _, f := range list {
		v := values[f.Key]
		if v == "" {
			continue
		}
		check := f
		if f.Kind == fields.Money {
			check.Kind = fields.Int
		}
		n, err := check.Normalise(v)
		if err != nil {
			s.Problems = append(s.Problems, fmt.Sprintf("%s: left out %q", f.Label, v))
			continue
		}
		out[f.Key] = n
	}
	return out
}
