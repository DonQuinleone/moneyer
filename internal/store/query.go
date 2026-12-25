package store

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"strconv"
	"strings"

	"moneyer/internal/fields"
)

// Filter narrows a collection. The zero value matches everything that is not in the bin.
type Filter struct {
	Text string
	// Facets holds the wanted values of each field; an empty value means nothing recorded.
	Facets             map[string][]string
	Tags               []string
	SetID              string
	Sets               string // "in" or "out" of a set
	Photos             string // "with" or "without"
	YearFrom, YearTo   string
	AddedFrom, AddedTo int64
	Deleted            bool
	IDs                []string
}

// Active says whether the filter leaves anything out.
func (f Filter) Active() bool {
	return f.Text != "" || len(f.Facets) > 0 || len(f.Tags) > 0 || f.SetID != "" || f.Sets != "" || f.Photos != "" ||
		f.YearFrom != "" || f.YearTo != "" || f.AddedFrom != 0 || f.AddedTo != 0 || len(f.IDs) > 0
}

type clause struct {
	sql  []string
	args []any
}

func (c *clause) add(q string, args ...any) {
	c.sql = append(c.sql, q)
	c.args = append(c.args, args...)
}

func like(s string) string {
	return "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.ToLower(s)) + "%"
}

// where builds the conditions for a filter. A viewer who may not see a field cannot learn
// anything about it by searching or filtering on it either.
func (f Filter) where(v Viewer, except string) clause {
	c := clause{}
	c.add("collection_id=?", v.CollectionID)
	if f.Deleted {
		c.add("deleted IS NOT NULL")
	} else {
		c.add("deleted IS NULL")
	}
	for _, word := range strings.Fields(f.Text) {
		var or []string
		var args []any
		p := like(word)
		for _, x := range fields.All {
			if (x.Kind == fields.Text || x.Kind == fields.Long) && v.Sees(x) {
				or, args = append(or, "LOWER("+x.Key+") LIKE ? ESCAPE '!'"), append(args, p)
			}
		}
		or = append(or, "LOWER(set_title) LIKE ? ESCAPE '!'", "id IN (SELECT coin_id FROM tags WHERE LOWER(tag) LIKE ? ESCAPE '!')")
		args = append(args, p, p)
		if n, err := strconv.ParseInt(word, 10, 64); err == nil {
			or, args = append(or, "year=?", "numista=?"), append(args, n, n)
		}
		c.add("("+strings.Join(or, " OR ")+")", args...)
	}
	for _, x := range fields.All {
		want, ok := f.Facets[x.Key]
		if !ok || len(want) == 0 || x.Key == except || !v.Sees(x) {
			continue
		}
		var or []string
		var args []any
		for _, w := range want {
			if w == "" {
				or = append(or, x.Key+" IS NULL")
			} else if t := typed(x, w); t != nil {
				or, args = append(or, x.Key+"=?"), append(args, t)
			}
		}
		if len(or) == 0 {
			or = []string{"1=0"}
		}
		c.add("("+strings.Join(or, " OR ")+")", args...)
	}
	if except != "tag" {
		for _, t := range f.Tags {
			c.add("id IN (SELECT coin_id FROM tags WHERE tag=?)", t)
		}
	}
	if f.SetID != "" {
		c.add("set_id=?", f.SetID)
	}
	switch f.Sets {
	case "in":
		c.add("set_id IS NOT NULL")
	case "out":
		c.add("set_id IS NULL")
	}
	switch f.Photos {
	case "with":
		c.add("id IN (SELECT coin_id FROM photos WHERE coin_id IS NOT NULL)")
	case "without":
		c.add("id NOT IN (SELECT coin_id FROM photos WHERE coin_id IS NOT NULL)")
	}
	if n, err := strconv.ParseInt(f.YearFrom, 10, 64); err == nil {
		c.add("year>=?", n)
	}
	if n, err := strconv.ParseInt(f.YearTo, 10, 64); err == nil {
		c.add("year<=?", n)
	}
	if f.AddedFrom != 0 {
		c.add("created>=?", f.AddedFrom)
	}
	if f.AddedTo != 0 {
		c.add("created<?", f.AddedTo)
	}
	if len(f.IDs) > 0 {
		args := make([]any, len(f.IDs))
		for i, id := range f.IDs {
			args[i] = id
		}
		c.add("id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")+")", args...)
	}
	return c
}

func (c clause) String() string { return strings.Join(c.sql, " AND ") }

// Item is one place in the list: a single coin, or a whole set.
type Item struct {
	Coin *Coin
	Set  *Set
	// Matches counts the pieces of a set that the filter matched.
	Matches int
}

type Listing struct {
	Items        []Item
	Total, Coins int
}

type Order struct {
	Key  string
	Desc bool
}

func (s *Store) orderBy(v Viewer, o Order, grouped bool) string {
	col := "created"
	switch f, ok := fields.Get(o.Key); {
	case o.Key == "updated":
		col = "updated"
	case ok && v.Sees(f) && f.Key == "title" && grouped:
		col = "LOWER(COALESCE(set_title, title))"
	case ok && v.Sees(f) && (f.Kind == fields.Text || f.Kind == fields.Long || f.Kind == fields.Status || f.Kind == fields.Date):
		col = "LOWER(" + f.Key + ")"
	case ok && v.Sees(f):
		col = f.Key
	}
	dir := " ASC"
	if o.Desc {
		dir = " DESC"
	}
	return "CASE WHEN " + col + " IS NULL THEN 1 ELSE 0 END, " + col + dir + ", set_id, set_position, year, value, id"
}

// List finds coins. When grouped, a set takes one place, where its first matching piece is.
// A limit of 0 means no limit.
func (s *Store) List(ctx context.Context, v Viewer, f Filter, o Order, grouped bool, offset, limit int) (Listing, error) {
	c := f.where(v, "")
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT id, set_id FROM coin_view WHERE `+c.String()+` ORDER BY `+s.orderBy(v, o, grouped)), c.args...)
	if err != nil {
		return Listing{}, err
	}
	defer rows.Close()
	type place struct {
		coin, set string
		matches   int
	}
	var places []*place
	bySet := map[string]*place{}
	var out Listing
	for rows.Next() {
		var id string
		var set sql.NullString
		if err := rows.Scan(&id, &set); err != nil {
			return out, err
		}
		out.Coins++
		if !grouped || !set.Valid {
			places = append(places, &place{coin: id})
		} else if p := bySet[set.String]; p != nil {
			p.matches++
		} else {
			p = &place{set: set.String, matches: 1}
			bySet[set.String] = p
			places = append(places, p)
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	rows.Close()
	if grouped && !f.Active() {
		// Sets with no pieces yet, which no coin leads to.
		cond := "deleted IS NULL"
		if f.Deleted {
			cond = "deleted IS NOT NULL"
		}
		empty, err := s.sets(ctx, v, cond+" AND id NOT IN (SELECT set_id FROM coins WHERE set_id IS NOT NULL)")
		if err != nil {
			return out, err
		}
		for _, x := range empty {
			places = append(places, &place{set: x.ID})
		}
	}
	out.Total = len(places)
	places = places[min(max(offset, 0), len(places)):]
	if limit > 0 && len(places) > limit {
		places = places[:limit]
	}
	var coinIDs, setIDs []string
	for _, p := range places {
		if p.set != "" {
			setIDs = append(setIDs, p.set)
		} else {
			coinIDs = append(coinIDs, p.coin)
		}
	}
	coins, sets := map[string]*Coin{}, map[string]*Set{}
	if err := inChunks(coinIDs, func(marks string, args []any) error {
		list, err := s.coins(ctx, v, "id IN ("+marks+")", args...)
		for i := range list {
			coins[list[i].ID] = &list[i]
		}
		return err
	}); err != nil {
		return out, err
	}
	if err := inChunks(setIDs, func(marks string, args []any) error {
		list, err := s.sets(ctx, v, "id IN ("+marks+")", args...)
		for i := range list {
			sets[list[i].ID] = &list[i]
		}
		return err
	}); err != nil {
		return out, err
	}
	for _, p := range places {
		if x := sets[p.set]; x != nil {
			out.Items = append(out.Items, Item{Set: x, Matches: p.matches})
		} else if x := coins[p.coin]; x != nil {
			out.Items = append(out.Items, Item{Coin: x})
		}
	}
	return out, nil
}

// Coins finds whole coins, for exports and statistics.
func (s *Store) Coins(ctx context.Context, v Viewer, f Filter, o Order) ([]Coin, error) {
	l, err := s.List(ctx, v, f, o, false, 0, 0)
	out := make([]Coin, len(l.Items))
	for i, it := range l.Items {
		out[i] = *it.Coin
	}
	return out, err
}

// Neighbours finds the coins either side of one in a list, for moving between them.
func (s *Store) Neighbours(ctx context.Context, v Viewer, f Filter, o Order, id string) (prev, next string, err error) {
	c := f.where(v, "")
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT id FROM coin_view WHERE `+c.String()+` ORDER BY `+s.orderBy(v, o, false)), c.args...)
	if err != nil {
		return "", "", err
	}
	defer rows.Close()
	last, found := "", false
	for rows.Next() {
		var x string
		if err := rows.Scan(&x); err != nil {
			return "", "", err
		}
		if found {
			return prev, x, nil
		}
		if x == id {
			prev, found = last, true
		}
		last = x
	}
	return prev, "", rows.Err()
}

type Count struct {
	Value string
	N     int
}

// Facet counts the values of a field, or of tags, among what the rest of the filter matches.
func (s *Store) Facet(ctx context.Context, v Viewer, f Filter, key string) ([]Count, error) {
	c := f.where(v, key)
	query := `SELECT ` + key + `, COUNT(*) FROM coin_view WHERE ` + c.String() + ` GROUP BY ` + key
	if key == "tag" {
		query = `SELECT tag, COUNT(*) FROM tags WHERE coin_id IN (SELECT id FROM coin_view WHERE ` + c.String() + `) GROUP BY tag`
	} else if x, ok := fields.Get(key); !ok || !v.Sees(x) {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, s.q(query), c.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Count
	for rows.Next() {
		var val sql.NullString
		var n int
		if err := rows.Scan(&val, &n); err != nil {
			return nil, err
		}
		out = append(out, Count{val.String, n})
	}
	slices.SortStableFunc(out, func(a, b Count) int {
		return cmp.Or(cmp.Compare(bit(a.Value == ""), bit(b.Value == "")), cmp.Compare(b.N, a.N), strings.Compare(a.Value, b.Value))
	})
	return out, rows.Err()
}

// Known lists the values already used in a text field, for suggestions while typing.
func (s *Store) Known(ctx context.Context, v Viewer, key, prefix string, limit int) ([]string, error) {
	x, ok := fields.Get(key)
	if key != "tag" && (!ok || !v.Sees(x) || x.Kind != fields.Text) {
		return nil, ErrNotFound
	}
	query := `SELECT ` + key + ` FROM coin_view WHERE collection_id=? AND deleted IS NULL AND LOWER(` + key + `) LIKE ? ESCAPE '!' GROUP BY ` + key
	if key == "tag" {
		query = `SELECT tag FROM tags WHERE coin_id IN (SELECT id FROM coins WHERE collection_id=?) AND LOWER(tag) LIKE ? ESCAPE '!' GROUP BY tag`
	}
	rows, err := s.db.QueryContext(ctx, s.q(query+` ORDER BY COUNT(*) DESC LIMIT `+strconv.Itoa(limit)), v.CollectionID, strings.TrimPrefix(like(prefix), "%"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Duplicates finds coins already recorded that look like this one.
func (s *Store) Duplicates(ctx context.Context, v Viewer, c Coin) ([]Coin, error) {
	if c.V("numista") != "" {
		q, args := "numista=?", []any{typed(fields.Field{Kind: fields.Int}, c.V("numista"))}
		if y := c.V("year"); y != "" {
			q, args = q+" AND year=?", append(args, typed(fields.Field{Kind: fields.Int}, y))
		}
		return s.coins(ctx, v, q+" AND deleted IS NULL AND id<>?", append(args, c.ID)...)
	}
	if c.V("country") == "" || c.V("value") == "" || c.V("unit") == "" || c.V("year") == "" {
		return nil, nil
	}
	return s.coins(ctx, v, "LOWER(country)=? AND value=? AND LOWER(unit)=? AND year=? AND deleted IS NULL AND id<>?",
		strings.ToLower(c.V("country")), typed(fields.Field{Kind: fields.Num}, c.V("value")), strings.ToLower(c.V("unit")),
		typed(fields.Field{Kind: fields.Int}, c.V("year")), c.ID)
}
