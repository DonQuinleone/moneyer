package transfer

import (
	"bytes"
	"context"
	"database/sql"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"moneyer/internal/fields"
	"moneyer/internal/photo"
	"moneyer/internal/store"
)

type fixture struct {
	db  *store.Store
	dir photo.Dir
	v   store.Viewer
	tmp string
}

func setup(t *testing.T) fixture {
	t.Helper()
	tmp := t.TempDir()
	db, err := store.Open(t.Context(), "sqlite:"+filepath.Join(tmp, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	u, err := db.CreateUser(t.Context(), store.User{Username: "alex", Active: true, Source: "local"})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := db.Collections(t.Context(), u.ID)
	v, err := db.View(t.Context(), u.ID, c[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	return fixture{db, photo.Open(tmp), v, tmp}
}

func (f fixture) load(t *testing.T, path string, group bool) (Result, *Source) {
	t.Helper()
	src, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { src.Close() })
	var g []Suggestion
	if group {
		g = src.Suggest()
	}
	res, err := Run(t.Context(), f.db, f.dir, f.v, src, g, func(int, int) {})
	if err != nil {
		t.Fatal(err)
	}
	return res, src
}

func (f fixture) all(t *testing.T) ([]store.Coin, []store.Set) {
	t.Helper()
	coins, err := f.db.Coins(t.Context(), f.v, store.Filter{}, store.Order{Key: "title"})
	if err != nil {
		t.Fatal(err)
	}
	for i := range coins {
		if coins[i], err = f.db.Coin(context.Background(), f.v, coins[i].ID); err != nil {
			t.Fatal(err)
		}
	}
	sets, err := f.db.Sets(t.Context(), f.v)
	if err != nil {
		t.Fatal(err)
	}
	return coins, sets
}

func picture(shade uint8) []byte {
	m := image.NewGray(image.Rect(0, 0, 30, 30))
	for i := range m.Pix {
		m.Pix[i] = shade
	}
	var b bytes.Buffer
	png.Encode(&b, m)
	return b.Bytes()
}

// madeUp writes a version 11 file: a Maundy set kept together with a tag, and a sold coin.
func madeUp(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteURL(path, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	run := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	run(`CREATE TABLE coins (id INTEGER PRIMARY KEY, title TEXT, value NUMERIC, unit TEXT, country TEXT, year INTEGER, native_year TEXT, status TEXT, ruler TEXT, material TEXT,
		issuedate TEXT, price2 NUMERIC, diameter NUMERIC, storage TEXT, obverseimg INTEGER, reverseimg INTEGER, photo1 INTEGER, createdat TEXT, mintage INTEGER)`)
	run(`CREATE TABLE photos (id INTEGER PRIMARY KEY, title TEXT, image BLOB, author TEXT, license TEXT, source TEXT, phash INTEGER)`)
	run(`CREATE TABLE tags (id INTEGER PRIMARY KEY, tag TEXT, parent_id INTEGER)`)
	run(`CREATE TABLE coins_tags (coin_id INTEGER, tag_id INTEGER)`)
	run(`CREATE TABLE prices (id INTEGER PRIMARY KEY, coin_id INTEGER, action TEXT, date TEXT, quantity INTEGER, price NUMERIC, currency TEXT, total_price NUMERIC, shipping NUMERIC,
		grade TEXT, url TEXT, place TEXT, number TEXT, counterparty TEXT, info TEXT, start_bid NUMERIC, position INTEGER)`)
	run(`INSERT INTO tags VALUES (1, 'Maundy 1671', NULL), (2, 'Silver', NULL)`)
	for i, unit := range []string{"Fourpence", "Threepence", "Twopence", "Penny"} {
		run(`INSERT INTO photos VALUES (?, NULL, ?, 'A. Example', 'CC0', NULL, 5)`, i+1, picture(uint8(40*i+20)))
		run(`INSERT INTO coins (id, title, value, unit, country, year, status, ruler, material, price2, storage, obverseimg, createdat) VALUES (?,?,?,?,'England',1671,'owned','Charles II','Silver',45.55,'Cabinet 2',?,'2023-05-01T10:00:00')`,
			i+1, "1671 "+unit, 4-i, "Pence", i+1)
		run(`INSERT INTO coins_tags VALUES (?, 1), (?, 2)`, i+1, i+1)
	}
	run(`INSERT INTO photos VALUES (9, 'broken', ?, NULL, NULL, NULL, NULL)`, []byte("not a picture"))
	run(`INSERT INTO coins (id, title, value, unit, country, year, status, material, photo1, createdat, mintage) VALUES (7, 'Écu', 1, 'Écu', 'France', 1784, 'sold', 'Silver', 9, '2023-06-01T10:00:00', 'unknown')`)
	run(`INSERT INTO coins_tags VALUES (7, 2)`)
	run(`INSERT INTO prices VALUES (1, 1, 'buy', '2023-04-30', 1, 100.10, '£', 112.35, 3.5, 'VF', NULL, 'London', '55', 'Example Auctions', 'Room bid', 80, 1),
		(2, 7, 'buy', '2020-01-02', 1, 50, 'EUR', NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, 1), (3, 7, 'sell', '2024-01-02', 1, 75, 'EUR', NULL, NULL, NULL, NULL, NULL, NULL, 'B. Buyer', NULL, NULL, 2)`)
}

func TestOpenNumismat(t *testing.T) {
	f := setup(t)
	path := filepath.Join(f.tmp, "made up #1.db")
	madeUp(t, path)
	res, src := f.load(t, path, true)
	if res.Coins != 5 || res.Photos != 4 || res.Sets != 1 || len(res.Problems) != 2 {
		t.Fatalf("imported %+v", res)
	}
	if g := src.Suggest(); len(g) != 1 || g[0].Name != "Maundy 1671" || len(g[0].Keys) != 4 {
		t.Errorf("suggested sets: %+v", g)
	}
	coins, sets := f.all(t)
	if len(sets) != 1 || len(sets[0].Pieces) != 4 || sets[0].V("ruler") != "Charles II" || sets[0].V("storage") != "Cabinet 2" {
		t.Errorf("the set is %+v", sets)
	}
	var ecu, four store.Coin
	for _, c := range coins {
		switch c.V("title") {
		case "Écu":
			ecu = c
		case "1671 Fourpence":
			four = c
		}
	}
	if len(ecu.Trades) != 2 || ecu.Trades[1].Action != "sell" || ecu.Trades[1].Price != 7500 || !strings.Contains(ecu.V("note"), "Mintage: unknown") {
		t.Errorf("the écu is %+v", ecu)
	}
	want := store.Trade{Action: "buy", Date: "2023-04-30", Quantity: 1, Price: 10010, Total: 11235, Shipping: 350, Currency: "GBP", Party: "Example Auctions", Place: "London", Lot: "55", Grade: "VF", Note: "Room bid\nStarting bid: 80"}
	got := four.Trades[0]
	got.ID = ""
	if got != want || four.V("value_vf") != "4555" || four.Photos[0].Author != "A. Example" || four.Own["year"] != "" || four.V("year") != "1671" {
		t.Errorf("the fourpence is %+v", four)
	}
	if again, _ := f.load(t, path, true); again.Coins != 0 || again.Skipped != 5 || again.Sets != 0 {
		t.Errorf("a second import gave %+v", again)
	}

	// Out to OpenNumismat's older format, and back into an empty collection.
	out := filepath.Join(f.tmp, "out.db")
	if err := WriteOpenNumismat(out, coins, sets, f.dir); err != nil {
		t.Fatal(err)
	}
	g := setup(t)
	if res, _ := g.load(t, out, true); res.Coins != 5 || res.Photos != 4 || res.Sets != 1 || len(res.Problems) != 0 {
		t.Errorf("round trip gave %+v", res)
	}
	back, _ := g.all(t)
	for i := range back {
		for _, k := range []string{"title", "year", "value", "value_vf", "storage", "status"} {
			if back[i].V(k) != coins[i].V(k) {
				t.Errorf("%s: %s came back as %q", coins[i].Name(), k, back[i].V(k))
			}
		}
		if len(back[i].Trades) != len(coins[i].Trades) || (len(back[i].Trades) > 0 && back[i].Trades[0].Total != coins[i].Trades[0].Total) {
			t.Errorf("%s: trades came back as %+v", coins[i].Name(), back[i].Trades)
		}
	}
}

func TestBackup(t *testing.T) {
	f := setup(t)
	path := filepath.Join(f.tmp, "in.db")
	madeUp(t, path)
	f.load(t, path, true)
	coins, sets := f.all(t)
	var b bytes.Buffer
	if err := WriteBackup(&b, "Mine", coins, sets, f.dir, []byte("[coins]\nscale = 120\n")); err != nil {
		t.Fatal(err)
	}
	zip := filepath.Join(f.tmp, "backup.zip")
	os.WriteFile(zip, b.Bytes(), 0o600)
	g := setup(t)
	if res, _ := g.load(t, zip, false); res.Coins != 5 || res.Sets != 1 || res.Photos != 4 || len(res.Problems) != 0 {
		t.Fatalf("restored %+v", res)
	}
	back, backSets := g.all(t)
	if len(backSets) != 1 || backSets[0].V("ruler") != "Charles II" {
		t.Errorf("sets came back as %+v", backSets)
	}
	for i := range back {
		if len(back[i].Own) != len(coins[i].Own) || len(back[i].Tags) != len(coins[i].Tags) || len(back[i].Photos) != len(coins[i].Photos) || back[i].Created != coins[i].Created {
			t.Errorf("%s came back as %+v", coins[i].Name(), back[i])
		}
	}
	if res, _ := f.load(t, zip, false); res.Coins != 0 {
		t.Errorf("restoring over the original added %d coins", res.Coins)
	}
}

func TestCSV(t *testing.T) {
	f := setup(t)
	path := filepath.Join(f.tmp, "in.db")
	madeUp(t, path)
	f.load(t, path, true)
	coins, _ := f.all(t)
	coins[0].Values["note"] = "=HYPERLINK(1)"
	var b bytes.Buffer
	if err := WriteCSV(&b, coins, fields.All, true); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), ",=HYPER") {
		t.Error("a note can be a formula")
	}
	out := filepath.Join(f.tmp, "out.csv")
	os.WriteFile(out, append([]byte("\ufeff"), b.Bytes()...), 0o600)
	g := setup(t)
	if res, _ := g.load(t, out, false); res.Coins != 5 || res.Sets != 1 {
		t.Errorf("a spreadsheet gave %+v", res)
	}
	os.WriteFile(out, []byte("Country;Year;value;Colour\nFrance;1784;0,5;green\n"), 0o600)
	src, err := Open(out)
	if err != nil {
		t.Fatal(err)
	}
	if o := src.Coins[0].Own; o["value"] != "0.5" || o["year"] != "1784" || o["note"] != "Colour: green" {
		t.Errorf("a line became %v", o)
	}
	for _, bad := range []string{"", "a,b\n1,2\n", "PK\x03\x04junk", "SQLite format 3\x00junk"} {
		os.WriteFile(out, []byte(bad), 0o600)
		if _, err := Open(out); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

// Set MONEYER_TEST_OPENNUMISMAT to one or more real collections to check them too.
func TestRealCollections(t *testing.T) {
	for _, path := range filepath.SplitList(os.Getenv("MONEYER_TEST_OPENNUMISMAT")) {
		f := setup(t)
		res, src := f.load(t, path, true)
		t.Logf("%s: %+v, suggested %+v", filepath.Base(path), res, src.Suggest())
		if res.Coins != src.Count() || res.Coins == 0 || res.Photos != src.Photos() {
			t.Errorf("%s: %d of %d coins and %d of %d photographs", path, res.Coins, src.Count(), res.Photos, src.Photos())
		}
	}
}
