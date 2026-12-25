package store

import (
	"context"
	"database/sql"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"moneyer/internal/fields"
)

type Trade struct {
	ID, Action, Date                   string
	Quantity, Price, Total, Shipping   int64
	Currency, Party, Place, Lot, Grade string
	URL, Note                          string
}

// Paid is what changed hands: the total if it is recorded, otherwise price and postage.
func (t Trade) Paid() int64 {
	if t.Total != 0 {
		return t.Total
	}
	return t.Price + t.Shipping
}

type Photo struct {
	ID, CoinID, SetID, Kind, Hash, Mime string
	Width, Height                       int
	Caption, Author, Licence, Source    string
}

type Coin struct {
	ID, CollectionID, SetID, SetTitle, SourceKey string
	SetPosition                                  int
	// Values are what the coin shows, including what it inherits from its set.
	Values map[string]string
	// Own are the values recorded on the coin itself.
	Own              map[string]string
	Tags             []string
	Trades           []Trade
	Photos           []Photo
	Created, Updated int64
	Deleted          int64
}

func (c Coin) V(key string) string { return c.Values[key] }

// Name is the coin's title, or one made from its value, year and mint mark.
func (c Coin) Name() string {
	if t := c.Values["title"]; t != "" {
		return t
	}
	parts := []string{}
	if v := c.Values["value"]; v != "" {
		parts = append(parts, fields.FormatNumber(v))
	}
	for _, k := range []string{"unit", "year", "mint_mark", "subject"} {
		if v := c.Values[k]; v != "" {
			parts = append(parts, v)
		}
	}
	if len(parts) == 0 {
		return "Untitled coin"
	}
	return strings.Join(parts, " ")
}

// Face is what stands in for a photograph: the value as briefly as it can be written.
func (c Coin) Face() string {
	v, unit := fields.FormatNumber(c.Values["value"]), strings.ToLower(c.Values["unit"])
	if v == "" {
		return ""
	}
	switch unit {
	case "penny", "pence", "d":
		return v + "d"
	case "new pence", "p":
		return v + "p"
	case "shilling", "shillings", "s":
		return v + "s"
	case "cent", "cents":
		return v + "c"
	case "euro", "euros":
		return "€" + v
	case "pound", "pounds":
		return "£" + v
	case "dollar", "dollars":
		return "$" + v
	}
	return v
}

// Picture is the photograph that stands for the coin.
func (c Coin) Picture(prefer string) *Photo {
	for _, kind := range []string{prefer, "obverse", "reverse"} {
		for i := range c.Photos {
			if c.Photos[i].Kind == kind {
				return &c.Photos[i]
			}
		}
	}
	if len(c.Photos) > 0 {
		return &c.Photos[0]
	}
	return nil
}

type Set struct {
	ID, CollectionID, SourceKey string
	Values                      map[string]string
	Pieces                      []Coin
	Trades                      []Trade
	Photos                      []Photo
	Created, Updated, Deleted   int64
}

func (s Set) V(key string) string { return s.Values[key] }
func (s Set) Name() string {
	if t := s.Values["title"]; t != "" {
		return t
	}
	return "Untitled set"
}

// Have counts the pieces in hand.
func (s Set) Have() int {
	n := 0
	for _, c := range s.Pieces {
		if c.held() {
			n++
		}
	}
	return n
}

func keys(list []fields.Field) []string {
	out := make([]string, len(list))
	for i, f := range list {
		out[i] = f.Key
	}
	return out
}

var allKeys = keys(fields.All)

// viewKeys are the columns of coin_view: what a coin shows, then what it records itself.
var viewKeys = func() []string {
	out := slices.Clone(allKeys)
	for _, f := range fields.Shared {
		out = append(out, "own_"+f.Key)
	}
	return out
}()

func scanValues(rows *sql.Rows, cols []string, head ...any) (map[string]string, error) {
	vals := make([]sql.NullString, len(cols))
	dst := slices.Clone(head)
	for i := range vals {
		dst = append(dst, &vals[i])
	}
	if err := rows.Scan(dst...); err != nil {
		return nil, err
	}
	m := map[string]string{}
	for i, v := range vals {
		if !v.Valid || v.String == "" {
			continue
		}
		m[cols[i]] = v.String
		if f, ok := fields.Get(cols[i]); ok && f.Kind == fields.Num {
			if n, err := strconv.ParseFloat(v.String, 64); err == nil {
				m[cols[i]] = strconv.FormatFloat(n, 'f', -1, 64)
			}
		}
	}
	return m, nil
}

// coins reads whole coins from the view, with their tags, trades and photographs.
func (s *Store) coins(ctx context.Context, v Viewer, where string, args ...any) ([]Coin, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT id, set_id, set_title, set_position, source_key, created, updated, deleted, `+strings.Join(viewKeys, ", ")+
		` FROM coin_view WHERE collection_id=? AND `+where), append([]any{v.CollectionID}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Coin
	for rows.Next() {
		c := Coin{CollectionID: v.CollectionID}
		var set, title, src sql.NullString
		var del sql.NullInt64
		c.Values, err = scanValues(rows, viewKeys, &c.ID, &set, &title, &c.SetPosition, &src, &c.Created, &c.Updated, &del)
		if err != nil {
			return nil, err
		}
		c.SetID, c.SetTitle, c.SourceKey, c.Deleted = set.String, title.String, src.String, del.Int64
		c.Own = maps.Clone(c.Values)
		for _, f := range fields.All {
			if f.Shared {
				own := c.Values["own_"+f.Key]
				delete(c.Values, "own_"+f.Key)
				delete(c.Own, "own_"+f.Key)
				if c.Own[f.Key] = own; own == "" {
					delete(c.Own, f.Key)
				}
			}
			if !v.Sees(f) {
				delete(c.Values, f.Key)
				delete(c.Own, f.Key)
			}
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	return out, s.attach(ctx, v, out)
}

// inChunks runs a query over a list of IDs a few hundred at a time.
func inChunks(ids []string, fn func(marks string, args []any) error) error {
	for chunk := range slices.Chunk(ids, 400) {
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		if err := fn(strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ","), args); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) attach(ctx context.Context, v Viewer, coins []Coin) error {
	index := map[string]*Coin{}
	ids := make([]string, len(coins))
	for i := range coins {
		index[coins[i].ID], ids[i] = &coins[i], coins[i].ID
	}
	return inChunks(ids, func(marks string, args []any) error {
		rows, err := s.db.QueryContext(ctx, s.q(`SELECT coin_id, tag FROM tags WHERE coin_id IN (`+marks+`) ORDER BY tag`), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, tag string
			if err := rows.Scan(&id, &tag); err != nil {
				return err
			}
			index[id].Tags = append(index[id].Tags, tag)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		photos, err := s.photos(ctx, "coin_id IN ("+marks+")", args...)
		if err != nil {
			return err
		}
		for _, p := range photos {
			index[p.CoinID].Photos = append(index[p.CoinID].Photos, p)
		}
		if !v.Private {
			return nil
		}
		trades, err := s.trades(ctx, "coin_id", marks, args)
		if err != nil {
			return err
		}
		for id, t := range trades {
			index[id].Trades = t
		}
		return nil
	})
}

func (s *Store) trades(ctx context.Context, col, marks string, args []any) (map[string][]Trade, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT `+col+`, id, action, traded, quantity, price, total, shipping, currency, party, place, lot, grade, url, note
		FROM trades WHERE `+col+` IN (`+marks+`) ORDER BY position`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Trade{}
	for rows.Next() {
		var t Trade
		var parent string
		var date, cur, party, place, lot, grade, url, note sql.NullString
		var qty, price, total, ship sql.NullInt64
		if err := rows.Scan(&parent, &t.ID, &t.Action, &date, &qty, &price, &total, &ship, &cur, &party, &place, &lot, &grade, &url, &note); err != nil {
			return nil, err
		}
		t.Date, t.Currency, t.Party, t.Place, t.Lot, t.Grade, t.URL, t.Note = date.String, cur.String, party.String, place.String, lot.String, grade.String, url.String, note.String
		t.Quantity, t.Price, t.Total, t.Shipping = qty.Int64, price.Int64, total.Int64, ship.Int64
		out[parent] = append(out[parent], t)
	}
	return out, rows.Err()
}

// Coin reads one coin.
func (s *Store) Coin(ctx context.Context, v Viewer, id string) (Coin, error) {
	list, err := s.coins(ctx, v, "id=?", id)
	if err != nil {
		return Coin{}, err
	}
	if len(list) == 0 {
		return Coin{}, ErrNotFound
	}
	return list[0], nil
}

// CollectionOf finds which collection a coin, set or photograph is in, before access is checked.
func (s *Store) CollectionOf(ctx context.Context, table, id string) (string, error) {
	q := map[string]string{
		"coin":  `SELECT collection_id FROM coins WHERE id=?`,
		"set":   `SELECT collection_id FROM coin_sets WHERE id=?`,
		"photo": `SELECT COALESCE((SELECT collection_id FROM coins WHERE id=p.coin_id), (SELECT collection_id FROM coin_sets WHERE id=p.set_id)) FROM photos p WHERE p.id=?`,
	}[table]
	var c sql.NullString
	if err := s.db.QueryRowContext(ctx, s.q(q), id).Scan(&c); err != nil || !c.Valid {
		return "", ErrNotFound
	}
	return c.String, nil
}

func typed(f fields.Field, v string) any {
	switch {
	case v == "":
		return nil
	case f.Kind == fields.Int || f.Kind == fields.Money:
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return nil
		}
		return n
	case f.Kind == fields.Num:
		n, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil
		}
		return n
	}
	return v
}

// SaveCoin creates or updates a coin from its Own values, tags and trades. The values must
// already be normalised. Photographs are saved separately.
func (s *Store) SaveCoin(ctx context.Context, v Viewer, c *Coin) error {
	if !v.Edit {
		return ErrDenied
	}
	return s.tx(ctx, func(tx querier) error { return s.saveCoin(ctx, tx, v, c) })
}

func (s *Store) saveCoin(ctx context.Context, tx querier, v Viewer, c *Coin) error {
	if c.SetID != "" {
		var n int
		if err := tx.QueryRowContext(ctx, s.q(`SELECT COUNT(*) FROM coin_sets WHERE id=? AND collection_id=?`), c.SetID, v.CollectionID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
	}
	args := []any{null(c.SetID), c.SetPosition, now()}
	for _, f := range fields.All {
		args = append(args, typed(f, c.Own[f.Key]))
	}
	if c.ID == "" {
		c.ID = newID()
		if c.Created == 0 {
			c.Created = now()
		}
		args = append(args, c.ID, v.CollectionID, null(c.SourceKey), c.Created)
		if _, err := s.exec(ctx, tx, `INSERT INTO coins (set_id, set_position, updated, `+strings.Join(allKeys, ", ")+`, id, collection_id, source_key, created) VALUES (`+
			strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")+`)`, args...); err != nil {
			return err
		}
	} else {
		n, err := s.exec(ctx, tx, `UPDATE coins SET set_id=?, set_position=?, updated=?, `+strings.Join(allKeys, "=?, ")+`=? WHERE id=? AND collection_id=?`, append(args, c.ID, v.CollectionID)...)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
	}
	if err := s.saveTags(ctx, tx, c.ID, c.Tags); err != nil {
		return err
	}
	return s.saveTrades(ctx, tx, "coin_id", c.ID, c.Trades)
}

func (s *Store) saveTags(ctx context.Context, tx querier, coinID string, tags []string) error {
	if _, err := s.exec(ctx, tx, `DELETE FROM tags WHERE coin_id=?`, coinID); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if k := strings.ToLower(t); t == "" || seen[k] || len(t) > 180 {
			continue
		} else {
			seen[k] = true
		}
		if _, err := s.exec(ctx, tx, `INSERT INTO tags (coin_id, tag) VALUES (?,?)`, coinID, t); err != nil {
			return err
		}
	}
	return nil
}

func zero(n int64) any {
	if n == 0 {
		return nil
	}
	return n
}

func (s *Store) saveTrades(ctx context.Context, tx querier, col, id string, trades []Trade) error {
	if _, err := s.exec(ctx, tx, `DELETE FROM trades WHERE `+col+`=?`, id); err != nil {
		return err
	}
	for i, t := range trades {
		if _, err := s.exec(ctx, tx, `INSERT INTO trades (id, `+col+`, position, action, traded, quantity, price, total, shipping, currency, party, place, lot, grade, url, note)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, newID(), id, i, t.Action, null(t.Date), zero(t.Quantity), zero(t.Price), zero(t.Total), zero(t.Shipping),
			null(t.Currency), null(t.Party), null(t.Place), null(t.Lot), null(t.Grade), null(t.URL), null(t.Note)); err != nil {
			return err
		}
	}
	return nil
}

var setKeys = keys(fields.ForSet())

func (s *Store) sets(ctx context.Context, v Viewer, where string, args ...any) ([]Set, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT id, source_key, created, updated, deleted, `+strings.Join(setKeys, ", ")+
		` FROM coin_sets WHERE collection_id=? AND `+where), append([]any{v.CollectionID}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Set
	for rows.Next() {
		x := Set{CollectionID: v.CollectionID}
		var src sql.NullString
		var del sql.NullInt64
		if x.Values, err = scanValues(rows, setKeys, &x.ID, &src, &x.Created, &x.Updated, &del); err != nil {
			return nil, err
		}
		x.SourceKey, x.Deleted = src.String, del.Int64
		for _, f := range fields.Shared {
			if !v.Sees(f) {
				delete(x.Values, f.Key)
			}
		}
		out = append(out, x)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	index := map[string]*Set{}
	ids := make([]string, len(out))
	for i := range out {
		index[out[i].ID], ids[i] = &out[i], out[i].ID
	}
	err = inChunks(ids, func(marks string, args []any) error {
		pieces, err := s.coins(ctx, v, `set_id IN (`+marks+`) ORDER BY set_position, created`, args...)
		if err != nil {
			return err
		}
		for _, c := range pieces {
			index[c.SetID].Pieces = append(index[c.SetID].Pieces, c)
		}
		photos, err := s.photos(ctx, "set_id IN ("+marks+")", args...)
		if err != nil {
			return err
		}
		for _, p := range photos {
			index[p.SetID].Photos = append(index[p.SetID].Photos, p)
		}
		if !v.Private {
			return nil
		}
		trades, err := s.trades(ctx, "set_id", marks, args)
		for id, t := range trades {
			index[id].Trades = t
		}
		return err
	})
	return out, err
}

func (s *Store) Set(ctx context.Context, v Viewer, id string) (Set, error) {
	list, err := s.sets(ctx, v, "id=?", id)
	if err != nil {
		return Set{}, err
	}
	if len(list) == 0 {
		return Set{}, ErrNotFound
	}
	return list[0], nil
}

// Sets lists every set by name.
func (s *Store) Sets(ctx context.Context, v Viewer) ([]Set, error) {
	list, err := s.sets(ctx, v, "deleted IS NULL")
	sort.Slice(list, func(i, j int) bool { return list[i].Name() < list[j].Name() })
	return list, err
}

// SaveSet creates or updates a set and its own details, then each piece it is given. Pieces
// that are already in the set and are not given are left alone.
func (s *Store) SaveSet(ctx context.Context, v Viewer, x *Set) error {
	if !v.Edit {
		return ErrDenied
	}
	return s.tx(ctx, func(tx querier) error { return s.saveSet(ctx, tx, v, x) })
}

func (s *Store) saveSet(ctx context.Context, tx querier, v Viewer, x *Set) error {
	args := []any{now()}
	for _, f := range fields.ForSet() {
		args = append(args, typed(f, x.Values[f.Key]))
	}
	if x.ID == "" {
		x.ID = newID()
		if x.Created == 0 {
			x.Created = now()
		}
		args = append(args, x.ID, v.CollectionID, null(x.SourceKey), x.Created)
		if _, err := s.exec(ctx, tx, `INSERT INTO coin_sets (updated, `+strings.Join(setKeys, ", ")+`, id, collection_id, source_key, created) VALUES (`+
			strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")+`)`, args...); err != nil {
			return err
		}
	} else {
		n, err := s.exec(ctx, tx, `UPDATE coin_sets SET updated=?, `+strings.Join(setKeys, "=?, ")+`=? WHERE id=? AND collection_id=?`, append(args, x.ID, v.CollectionID)...)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
	}
	if err := s.saveTrades(ctx, tx, "set_id", x.ID, x.Trades); err != nil {
		return err
	}
	for i := range x.Pieces {
		x.Pieces[i].SetID = x.ID
		x.Pieces[i].SetPosition = i
		if err := s.saveCoin(ctx, tx, v, &x.Pieces[i]); err != nil {
			return err
		}
	}
	return nil
}

// GroupCoins puts existing coins into a new set. What every one of them has in common moves up
// to the set, and stays on none of them.
func (s *Store) GroupCoins(ctx context.Context, v Viewer, title string, ids []string) (string, error) {
	if !v.Edit || len(ids) == 0 {
		return "", ErrDenied
	}
	x := Set{Values: map[string]string{"title": title}}
	for _, id := range ids {
		c, err := s.Coin(ctx, v, id)
		if err != nil {
			return "", err
		}
		x.Pieces = append(x.Pieces, c)
	}
	for _, f := range fields.Shared {
		common := x.Pieces[0].Values[f.Key]
		for _, c := range x.Pieces {
			if c.Values[f.Key] != common {
				common = ""
			}
		}
		if common == "" {
			// A piece leaving another set keeps what it was inheriting.
			for i := range x.Pieces {
				x.Pieces[i].Own[f.Key] = x.Pieces[i].Values[f.Key]
			}
			continue
		}
		x.Values[f.Key] = common
		for i := range x.Pieces {
			delete(x.Pieces[i].Own, f.Key)
		}
	}
	err := s.SaveSet(ctx, v, &x)
	return x.ID, err
}

// Ungroup removes a set and leaves its pieces as single coins that keep every detail.
func (s *Store) Ungroup(ctx context.Context, v Viewer, id string) error {
	x, err := s.Set(ctx, v, id)
	if err != nil {
		return err
	}
	if !v.Edit {
		return ErrDenied
	}
	return s.tx(ctx, func(tx querier) error {
		for _, c := range x.Pieces {
			c.Own = c.Values
			c.SetID, c.SetPosition = "", 0
			if err := s.saveCoin(ctx, tx, v, &c); err != nil {
				return err
			}
		}
		_, err := s.exec(ctx, tx, `DELETE FROM coin_sets WHERE id=?`, id)
		return err
	})
}

// Remove puts coins and sets in the bin; Restore takes them out; Purge empties it.
func (s *Store) Remove(ctx context.Context, v Viewer, coins, sets []string) error {
	return s.mark(ctx, v, coins, sets, now())
}

func (s *Store) Restore(ctx context.Context, v Viewer, coins, sets []string) error {
	return s.mark(ctx, v, coins, sets, nil)
}

func (s *Store) mark(ctx context.Context, v Viewer, coins, sets []string, value any) error {
	if !v.Edit {
		return ErrDenied
	}
	return s.tx(ctx, func(tx querier) error {
		for table, ids := range map[string][]string{"coins": coins, "coin_sets": sets} {
			if err := inChunks(ids, func(marks string, args []any) error {
				_, err := s.exec(ctx, tx, `UPDATE `+table+` SET deleted=? WHERE collection_id=? AND id IN (`+marks+`)`, append([]any{value, v.CollectionID}, args...)...)
				return err
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

// Purge deletes for good what has been in the bin since before a time.
func (s *Store) Purge(ctx context.Context, before int64) error {
	return s.tx(ctx, func(tx querier) error {
		for _, q := range []string{
			`DELETE FROM coins WHERE deleted<? OR set_id IN (SELECT id FROM coin_sets WHERE deleted<?)`,
			`DELETE FROM coin_sets WHERE deleted<? AND deleted<?`,
		} {
			if _, err := s.exec(ctx, tx, q, before, before); err != nil {
				return err
			}
		}
		return nil
	})
}

// PurgeCollection empties one collection's bin now.
func (s *Store) PurgeCollection(ctx context.Context, v Viewer) error {
	if !v.Owner {
		return ErrDenied
	}
	return s.tx(ctx, func(tx querier) error {
		for _, q := range []string{
			`DELETE FROM coins WHERE collection_id=? AND (deleted IS NOT NULL OR set_id IN (SELECT id FROM coin_sets WHERE deleted IS NOT NULL))`,
			`DELETE FROM coin_sets WHERE collection_id=? AND deleted IS NOT NULL`,
		} {
			if _, err := s.exec(ctx, tx, q, v.CollectionID); err != nil {
				return err
			}
		}
		return nil
	})
}

// Change sets one field on many coins at once.
func (s *Store) Change(ctx context.Context, v Viewer, ids []string, f fields.Field, value string) error {
	if !v.Edit {
		return ErrDenied
	}
	return s.tx(ctx, func(tx querier) error {
		return inChunks(ids, func(marks string, args []any) error {
			_, err := s.exec(ctx, tx, `UPDATE coins SET `+f.Key+`=?, updated=? WHERE collection_id=? AND id IN (`+marks+`)`,
				append([]any{typed(f, value), now(), v.CollectionID}, args...)...)
			return err
		})
	})
}

func (s *Store) AddTag(ctx context.Context, v Viewer, ids []string, tag string) error {
	if !v.Edit {
		return ErrDenied
	}
	for _, id := range ids {
		c, err := s.Coin(ctx, v, id)
		if err != nil {
			return err
		}
		if err := s.tx(ctx, func(tx querier) error { return s.saveTags(ctx, tx, id, append(c.Tags, tag)) }); err != nil {
			return err
		}
	}
	return nil
}

// Imported lists the source keys already in the collection, so nothing is imported twice.
func (s *Store) Imported(ctx context.Context, v Viewer) (map[string]bool, error) {
	out := map[string]bool{}
	for _, table := range []string{"coins", "coin_sets"} {
		rows, err := s.db.QueryContext(ctx, s.q(`SELECT source_key FROM `+table+` WHERE collection_id=? AND source_key IS NOT NULL`), v.CollectionID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var k string
			if err := rows.Scan(&k); err != nil {
				rows.Close()
				return nil, err
			}
			out[k] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) photos(ctx context.Context, where string, args ...any) ([]Photo, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT id, COALESCE(coin_id, ''), COALESCE(set_id, ''), kind, hash, mime, width, height,
		COALESCE(caption, ''), COALESCE(author, ''), COALESCE(licence, ''), COALESCE(source, '') FROM photos WHERE `+where+` ORDER BY position, id`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Photo
	for rows.Next() {
		var p Photo
		if err := rows.Scan(&p.ID, &p.CoinID, &p.SetID, &p.Kind, &p.Hash, &p.Mime, &p.Width, &p.Height, &p.Caption, &p.Author, &p.Licence, &p.Source); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) Photo(ctx context.Context, v Viewer, id string) (Photo, error) {
	list, err := s.photos(ctx, "id=?", id)
	if err != nil {
		return Photo{}, err
	}
	if len(list) == 0 {
		return Photo{}, ErrNotFound
	}
	if c, err := s.CollectionOf(ctx, "photo", id); err != nil || c != v.CollectionID {
		return Photo{}, ErrNotFound
	}
	return list[0], nil
}

// Kinds of photograph. A coin has at most one of each of the first three.
var PhotoKinds = []fields.Option{{Value: "obverse", Label: "Obverse"}, {Value: "reverse", Label: "Reverse"}, {Value: "edge", Label: "Edge"},
	{Value: "variety", Label: "Variety"}, {Value: "signature", Label: "Signature"}, {Value: "set", Label: "Whole set"}, {Value: "other", Label: "Other"}}

// AddPhoto records a photograph whose file is already stored. A new obverse, reverse or edge
// replaces the one before it.
func (s *Store) AddPhoto(ctx context.Context, v Viewer, p *Photo) error {
	if !v.Edit {
		return ErrDenied
	}
	table, col, parent := "coin", "coin_id", p.CoinID
	if p.SetID != "" {
		table, col, parent = "set", "set_id", p.SetID
	}
	if c, err := s.CollectionOf(ctx, table, parent); err != nil || c != v.CollectionID {
		return ErrNotFound
	}
	p.ID = newID()
	return s.tx(ctx, func(tx querier) error {
		switch p.Kind {
		case "obverse", "reverse", "edge":
			if _, err := s.exec(ctx, tx, `DELETE FROM photos WHERE `+col+`=? AND kind=?`, parent, p.Kind); err != nil {
				return err
			}
		}
		var pos int
		if err := tx.QueryRowContext(ctx, s.q(`SELECT COALESCE(MAX(position), 0) + 1 FROM photos WHERE `+col+`=?`), parent).Scan(&pos); err != nil {
			return err
		}
		_, err := s.exec(ctx, tx, `INSERT INTO photos (id, coin_id, set_id, kind, position, hash, mime, width, height, caption, author, licence, source) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			p.ID, null(p.CoinID), null(p.SetID), p.Kind, pos, p.Hash, p.Mime, p.Width, p.Height, null(p.Caption), null(p.Author), null(p.Licence), null(p.Source))
		return err
	})
}

func (s *Store) DeletePhoto(ctx context.Context, v Viewer, id string) error {
	if !v.Edit {
		return ErrDenied
	}
	if _, err := s.Photo(ctx, v, id); err != nil {
		return err
	}
	_, err := s.exec(ctx, s.db, `DELETE FROM photos WHERE id=?`, id)
	return err
}

// PhotoHashes lists every photograph file still in use.
func (s *Store) PhotoHashes(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT hash FROM photos`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		out[strings.TrimSpace(h)] = true
	}
	return out, rows.Err()
}
