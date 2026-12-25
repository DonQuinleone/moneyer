package transfer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"moneyer/internal/fields"
	"moneyer/internal/photo"
	"moneyer/internal/store"

	"modernc.org/sqlite"
)

func sqliteURL(path, query string) string {
	return "file:" + (&url.URL{Path: path}).EscapedPath() + query
}

var photoColumns = []struct{ column, kind string }{
	{"obverseimg", "obverse"}, {"reverseimg", "reverse"}, {"edgeimg", "edge"}, {"varietyimg", "variety"}, {"signatureimg", "signature"},
	{"photo1", "other"}, {"photo2", "other"}, {"photo3", "other"}, {"photo4", "other"}, {"photo5", "other"}, {"photo6", "other"},
}

type row map[string]any

func (r row) str(k string) string {
	switch v := r[k].(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(v)
	case []byte:
		return strings.TrimSpace(string(v))
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case time.Time:
		return v.Format(time.DateOnly)
	default:
		return fmt.Sprint(v)
	}
}

func (r row) money(k string) int64 {
	n, err := strconv.ParseFloat(r.str(k), 64)
	if err != nil || math.Abs(n) > 1e13 {
		return 0
	}
	return int64(math.Round(n * 100))
}

func (r row) int(k string) int64 { n, _ := strconv.ParseInt(r.str(k), 10, 64); return n }

func width(vals []any) (n int) {
	for _, v := range vals {
		switch v := v.(type) {
		case string:
			n += len(v)
		case []byte:
			n += len(v)
		}
	}
	return n
}

// rows reads a table by whatever columns it has, since they differ between versions.
func rows(db *sql.DB, query string, fn func(row) error) error {
	rs, err := db.Query(query)
	if err != nil {
		return err
	}
	defer rs.Close()
	cols, err := rs.Columns()
	if err != nil {
		return err
	}
	size := 0
	for rs.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rs.Scan(ptrs...); err != nil {
			return err
		}
		if size += width(vals); size > 4*maxText {
			return ErrBig
		}
		r := row{}
		for i, c := range cols {
			r[strings.ToLower(c)] = vals[i]
		}
		if err := fn(r); err != nil {
			return err
		}
	}
	return rs.Err()
}

// limit keeps one value under 200 MB, on the one connection there is.
func limit(db *sql.DB) error {
	db.SetMaxOpenConns(1)
	c, err := db.Conn(context.Background())
	if err != nil {
		return err
	}
	defer c.Close()
	const length = 0 // SQLITE_LIMIT_LENGTH
	_, err = sqlite.Limit(c, length, 200<<20)
	return err
}

func openNumismat(path string) (*Source, error) {
	db, err := sql.Open("sqlite", sqliteURL(path, "?mode=ro&_pragma=query_only(1)&_pragma=trusted_schema(0)"))
	if err != nil {
		return nil, err
	}
	if err := limit(db); err != nil {
		db.Close()
		return nil, ErrFormat
	}
	src := &Source{Kind: "OpenNumismat", close: db.Close}
	fail := func(err error) (*Source, error) { db.Close(); return nil, err }

	tables := map[string]bool{}
	if err := rows(db, `SELECT name FROM sqlite_master WHERE type='table'`, func(r row) error { tables[r.str("name")] = true; return nil }); err != nil {
		return fail(ErrFormat)
	}
	if !tables["coins"] || !tables["photos"] {
		return fail(errors.New("this is not a collection from OpenNumismat 1.9 or later: open it once in the newest OpenNumismat, then try again"))
	}
	has := map[string]bool{}
	if err := rows(db, `SELECT name FROM pragma_table_info('coins')`, func(r row) error { has[r.str("name")] = true; return nil }); err != nil {
		return fail(err)
	}
	if !has["obverseimg"] || !has["title"] || !has["native_year"] {
		return fail(errors.New("this collection is from an old OpenNumismat: open it once in the newest one, then try again"))
	}
	for _, t := range []string{"coins", "photos", "prices", "tags", "coins_tags"} {
		// Computed columns can make a small file give any amount of text.
		if err := rows(db, `SELECT name FROM pragma_table_xinfo('`+t+`') WHERE hidden<>0`, func(row) error { return ErrFormat }); err != nil {
			return fail(ErrFormat)
		}
	}
	old := has["paydate"]

	tagNames, coinTags := map[string]string{}, map[string][]string{}
	if tables["tags"] && tables["coins_tags"] {
		if err := rows(db, `SELECT id, tag FROM tags`, func(r row) error { tagNames[r.str("id")] = r.str("tag"); return nil }); err != nil {
			return fail(err)
		}
		if err := rows(db, `SELECT coin_id, tag_id FROM coins_tags`, func(r row) error {
			if t := tagNames[r.str("tag_id")]; t != "" {
				coinTags[r.str("coin_id")] = append(coinTags[r.str("coin_id")], t)
			}
			return nil
		}); err != nil {
			return fail(err)
		}
	}
	type pic struct{ title, author, licence, source string }
	pics := map[string]pic{}
	cols := "id, title"
	rows(db, `SELECT name FROM pragma_table_info('photos')`, func(r row) error {
		switch n := r.str("name"); n {
		case "author", "license", "source":
			cols += ", " + n
		}
		return nil
	})
	if err := rows(db, `SELECT `+cols+` FROM photos`, func(r row) error {
		pics[r.str("id")] = pic{r.str("title"), r.str("author"), r.str("license"), r.str("source")}
		return nil
	}); err != nil {
		return fail(err)
	}
	trades := map[string][]store.Trade{}
	if tables["prices"] {
		if err := rows(db, `SELECT * FROM prices ORDER BY coin_id, id`, func(r row) error {
			t := store.Trade{Action: r.str("action"), Date: day(date(r.str("date"), old)), Quantity: r.int("quantity"), Price: r.money("price"), Total: r.money("total_price"),
				Shipping: r.money("shipping"), Currency: currency(r.str("currency")), Party: r.str("counterparty"), Place: r.str("place"), Lot: r.str("number"),
				Grade: r.str("grade"), URL: r.str("url"), Note: r.str("info")}
			if c := r.str("currency"); t.Currency == "" && c != "" {
				t.Note = strings.TrimSpace(t.Note + "\nCurrency: " + c)
			}
			if b := r.str("start_bid"); b != "" && b != "0" {
				t.Note = strings.TrimSpace(t.Note + "\nStarting bid: " + b)
			}
			trades[r.str("coin_id")] = append(trades[r.str("coin_id")], t)
			return nil
		}); err != nil {
			return fail(err)
		}
	}

	if err := rows(db, `SELECT * FROM coins ORDER BY id`, func(r row) error {
		id := r.str("id")
		c := store.Coin{Own: map[string]string{}, Tags: coinTags[id], SourceKey: "opennumismat:" + id + ":" + r.str("createdat")}
		var spare []string
		for _, f := range fields.All {
			if f.ON == "" {
				continue
			}
			v := r.str(f.ON)
			if f.Kind == fields.Money {
				if v = ""; r.money(f.ON) != 0 {
					v = fields.FormatMoney(r.money(f.ON))
				}
			}
			if f.Kind == fields.Date {
				v = date(v, old)
			}
			n, err := f.Normalise(v)
			if err != nil {
				spare = append(spare, f.Label+": "+v)
				continue
			}
			if n != "" {
				c.Own[f.Key] = n
			}
		}
		if len(spare) > 0 {
			c.Own["note"] = strings.TrimSpace(c.Own["note"] + "\n\n" + strings.Join(spare, "\n"))
			src.Problems = append(src.Problems, fmt.Sprintf("%s: moved to the note: %s", name(c), strings.Join(spare, "; ")))
		}
		if old {
			c.Trades = oldTrades(r)
		}
		c.Trades = append(c.Trades, trades[id]...)
		for _, p := range photoColumns {
			ref := r.str(p.column)
			if ref == "" || ref == "0" {
				continue
			}
			x, ok := pics[ref]
			if !ok {
				src.Problems = append(src.Problems, fmt.Sprintf("%s: the %s photograph is missing from the file", name(c), p.kind))
				continue
			}
			c.Photos = append(c.Photos, store.Photo{Kind: p.kind, Hash: ref, Caption: x.title, Author: x.author, Licence: x.licence, Source: x.source})
		}
		if t, err := time.Parse("2006-01-02T15:04:05", r.str("createdat")); err == nil && t.Year() > 2000 {
			c.Created = t.Unix()
		}
		if src.Coins = append(src.Coins, c); len(src.Coins) > maxCoins {
			return ErrBig
		}
		return nil
	}); err != nil {
		return fail(err)
	}
	src.Photo = func(ref string) ([]byte, error) {
		var b []byte
		err := db.QueryRow(`SELECT image FROM photos WHERE id=?`, ref).Scan(&b)
		return b, err
	}
	return src, nil
}

// date drops the placeholder that older versions stored when no date was set.
func date(s string, old bool) string {
	s, _, _ = strings.Cut(s, "T")
	if old && s == "2000-01-01" {
		return ""
	}
	return s
}

// day is a date as Moneyer keeps it, or nothing.
func day(s string) string {
	if _, err := time.Parse(time.DateOnly, s); err != nil {
		return ""
	}
	return s
}

func currency(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	if v := map[string]string{"£": "GBP", "€": "EUR", "$": "USD", "₽": "RUB", "¥": "JPY"}[s]; v != "" {
		return v
	}
	if len(s) == 3 && strings.Trim(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") == "" {
		return s
	}
	return ""
}

// oldTrades reads the purchase and sale that versions before 1.11 kept on the coin itself.
func oldTrades(r row) []store.Trade {
	var out []store.Trade
	buy := store.Trade{Action: "buy", Date: day(date(r.str("paydate"), true)), Price: r.money("payprice"), Total: r.money("totalpayprice"),
		Party: r.str("saller"), Place: r.str("payplace"), Note: r.str("payinfo"), URL: r.str("buying_invoice")}
	if buy != (store.Trade{Action: "buy"}) {
		out = append(out, buy)
	}
	sell := store.Trade{Action: "sell", Date: day(date(r.str("saledate"), true)), Price: r.money("saleprice"), Total: r.money("totalsaleprice"),
		Party: r.str("buyer"), Place: r.str("saleplace"), Note: r.str("saleinfo"), URL: r.str("sale_invoice")}
	if r.str("status") == "pass" {
		sell.Action = "auction"
	}
	if sell != (store.Trade{Action: sell.Action}) {
		out = append(out, sell)
	}
	return out
}

var onTypes = map[fields.Kind]string{fields.Int: "INTEGER", fields.Num: "NUMERIC", fields.Money: "NUMERIC"}

var oldColumns = []string{"paydate TEXT", "payprice NUMERIC", "totalpayprice NUMERIC", "saller TEXT", "payplace TEXT", "payinfo TEXT", "saledate TEXT", "saleprice NUMERIC",
	"totalsaleprice NUMERIC", "buyer TEXT", "saleplace TEXT", "saleinfo TEXT", "buying_invoice TEXT", "sale_invoice TEXT", "image INTEGER", "createdat TEXT", "updatedat TEXT", "sort_id INTEGER"}

// WriteOpenNumismat makes a file in the version 10 format, which 1.10 opens as it is and
// later versions bring up to date. A set becomes a tag, since there are no sets there.
func WriteOpenNumismat(path string, coins []store.Coin, sets []store.Set, dir photo.Dir) error {
	db, err := sql.Open("sqlite", sqliteURL(path, ""))
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	columns := []string{"id INTEGER PRIMARY KEY"}
	for _, f := range fields.All {
		if f.ON != "" {
			columns = append(columns, f.ON+" "+first(onTypes[f.Kind], "TEXT"))
		}
	}
	columns = append(columns, oldColumns...)
	for _, p := range photoColumns {
		columns = append(columns, p.column+" INTEGER")
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`CREATE TABLE settings (title CHAR NOT NULL UNIQUE, value CHAR)`,
		`INSERT INTO settings VALUES ('Version', '10'), ('Type', 'OpenNumismat'), ('Password', 'd41d8cd98f00b204e9800998ecf8427e')`,
		`CREATE TABLE coins (` + strings.Join(columns, ", ") + `)`,
		`CREATE TABLE photos (id INTEGER PRIMARY KEY, title TEXT, image BLOB, author TEXT, license TEXT, source TEXT)`,
		`CREATE TABLE images (id INTEGER PRIMARY KEY, image BLOB)`,
		`CREATE TABLE tags (id INTEGER NOT NULL PRIMARY KEY, tag TEXT, parent_id INTEGER, position INTEGER, description TEXT, icon BLOB)`,
		`CREATE TABLE coins_tags (coin_id INTEGER, tag_id INTEGER)`,
		`CREATE TABLE prices (id INTEGER NOT NULL PRIMARY KEY, coin_id INTEGER, action TEXT, date TEXT, quantity INTEGER, price NUMERIC, currency TEXT, commission NUMERIC, shipping NUMERIC, grade TEXT)`,
	} {
		if _, err := tx.Exec(q); err != nil {
			return err
		}
	}
	tagIDs := map[string]int{}
	tag := func(coin int, name string) error {
		id := tagIDs[strings.ToLower(name)]
		if id == 0 {
			id = len(tagIDs) + 1
			tagIDs[strings.ToLower(name)] = id
			if _, err := tx.Exec(`INSERT INTO tags (id, tag, position) VALUES (?,?,?)`, id, name, id); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`INSERT INTO coins_tags VALUES (?,?)`, coin, id)
		return err
	}
	amount := func(n int64) any {
		if n == 0 {
			return nil
		}
		return float64(n) / 100
	}
	text := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	setTrades := map[string][]store.Trade{}
	for _, x := range sets {
		setTrades[x.ID] = x.Trades
	}
	photos := 0
	for i, c := range coins {
		id := i + 1
		cols, args := []string{"id", "createdat", "updatedat", "sort_id"}, []any{id, time.Unix(c.Created, 0).UTC().Format("2006-01-02T15:04:05"), time.Unix(c.Updated, 0).UTC().Format("2006-01-02T15:04:05"), id}
		put := func(col string, v any) { cols, args = append(cols, col), append(args, v) }
		note := c.V("note")
		for _, f := range fields.All {
			v := c.V(f.Key)
			if v == "" || f.Key == "note" {
				continue
			}
			if f.ON == "" {
				note = strings.TrimSpace(note + "\n" + f.Label + ": " + f.Input(v))
				continue
			}
			if f.Kind == fields.Money {
				n, _ := strconv.ParseInt(v, 10, 64)
				put(f.ON, amount(n))
				continue
			}
			put(f.ON, v)
		}
		var bought, sold bool
		for _, t := range c.Trades {
			switch {
			case (t.Action == "buy" || t.Action == "") && !bought:
				bought = true
				put("paydate", text(t.Date))
				put("payprice", amount(t.Price))
				put("totalpayprice", amount(t.Total))
				put("saller", text(t.Party))
				put("payplace", text(t.Place))
				put("payinfo", text(tradeNote(t)))
				put("buying_invoice", text(t.URL))
			case (t.Action == "sell" || t.Action == "auction") && !sold:
				sold = true
				put("saledate", text(t.Date))
				put("saleprice", amount(t.Price))
				put("totalsaleprice", amount(t.Total))
				put("buyer", text(t.Party))
				put("saleplace", text(t.Place))
				put("saleinfo", text(tradeNote(t)))
				put("sale_invoice", text(t.URL))
			default:
				if _, err := tx.Exec(`INSERT INTO prices (coin_id, action, date, quantity, price, currency, shipping, grade) VALUES (?,?,?,?,?,?,?,?)`,
					id, t.Action, text(t.Date), t.Quantity, amount(t.Price), text(t.Currency), amount(t.Shipping), text(t.Grade)); err != nil {
					return err
				}
			}
		}
		for _, t := range setTrades[c.SetID] {
			note = strings.TrimSpace(fmt.Sprintf("%s\nThe whole set: %s %s %s %s %s", note, map[string]string{"buy": "bought", "sell": "sold"}[t.Action], t.Date, fields.FormatMoney(t.Paid()), t.Currency, t.Party))
		}
		put("note", text(note))
		slot := 0
		used := map[string]bool{}
		for _, p := range c.Photos {
			col := ""
			for _, x := range photoColumns[:5] {
				if x.kind == p.Kind && !used[x.column] {
					col = x.column
				}
			}
			if col == "" {
				if slot++; slot > 6 {
					continue
				}
				col = "photo" + strconv.Itoa(slot)
			}
			used[col] = true
			raw, err := dir.Read(p.Hash)
			if err != nil {
				return fmt.Errorf("%s: %w", c.Name(), err)
			}
			photos++
			if _, err := tx.Exec(`INSERT INTO photos VALUES (?,?,?,?,?,?)`, photos, text(p.Caption), raw, text(p.Author), text(p.Licence), text(p.Source)); err != nil {
				return err
			}
			put(col, photos)
			if p.Kind == "obverse" {
				small, _, err := dir.Smaller(p.Hash, 240)
				if err != nil {
					return err
				}
				if _, err := tx.Exec(`INSERT INTO images VALUES (?,?)`, id, small); err != nil {
					return err
				}
				put("image", id)
			}
		}
		if _, err := tx.Exec(`INSERT INTO coins (`+strings.Join(cols, ", ")+`) VALUES (`+strings.TrimSuffix(strings.Repeat("?,", len(cols)), ",")+`)`, args...); err != nil {
			return err
		}
		if c.SetID != "" {
			if err := tag(id, first(c.SetTitle, "Untitled set")); err != nil {
				return err
			}
		}
		for _, t := range c.Tags {
			if c.SetID != "" && strings.EqualFold(t, c.SetTitle) {
				continue
			}
			if err := tag(id, t); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// tradeNote carries what the old format has no column for.
func tradeNote(t store.Trade) string {
	parts := []string{t.Note}
	if t.Currency != "" {
		parts = append(parts, "Currency: "+t.Currency)
	}
	if t.Shipping != 0 {
		parts = append(parts, "Postage: "+fields.FormatMoney(t.Shipping))
	}
	if t.Lot != "" {
		parts = append(parts, "Lot or invoice: "+t.Lot)
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}
