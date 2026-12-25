package web

import (
	"cmp"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"moneyer/internal/fields"
	"moneyer/internal/settings"
	"moneyer/internal/store"
)

func (s *Server) start(q *req) error {
	list, err := s.db.Collections(q.ctx(), q.user.ID)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		id, err := s.db.CreateCollection(q.ctx(), q.user.ID, "My collection")
		if err != nil {
			return err
		}
		return q.redirect("/c/" + id)
	}
	id := list[0].ID
	if c, err := q.r.Cookie("collection"); err == nil && slices.ContainsFunc(list, func(x store.Collection) bool { return x.ID == c.Value }) {
		id = c.Value
	}
	return q.redirect("/c/" + id)
}

func (s *Server) newCollection(q *req) error {
	name := q.form("name")
	if name == "" {
		return say("give the collection a name")
	}
	id, err := s.db.CreateCollection(q.ctx(), q.user.ID, name)
	if err != nil {
		return err
	}
	return q.redirect("/c/" + id)
}

// query is what the address of a list says: the filter, the order and the way it is shown.
type query struct {
	Filter store.Filter
	Order  store.Order
	View   string
	Group  bool
	Page   int
}

func (q *req) query() query {
	v := q.r.URL.Query()
	out := query{Filter: store.Filter{Text: strings.TrimSpace(v.Get("q")), Tags: v["tag"], YearFrom: v.Get("from"), YearTo: v.Get("to"), Sets: v.Get("sets"), Photos: v.Get("photos"), Facets: map[string][]string{}},
		Order: store.Order{Key: cmp.Or(v.Get("sort"), q.prefs.Get("collection.sort")), Desc: q.prefs.Bool("collection.descending")},
		View:  cmp.Or(v.Get("view"), q.prefs.Get("collection.view")), Group: q.prefs.Bool("collection.group_sets"), Page: 1}
	for k, list := range v {
		if f, ok := fields.Get(k); ok && f.Facet {
			out.Filter.Facets[k] = list
		}
	}
	switch v.Get("order") {
	case "up":
		out.Order.Desc = false
	case "down":
		out.Order.Desc = true
	}
	if n, err := strconv.Atoi(v.Get("page")); err == nil && n > 1 {
		out.Page = n
	}
	return out
}

// with is the address of this list with some things changed; an empty value removes one.
func (q *req) with(pairs ...string) string {
	v := q.r.URL.Query()
	v.Del("page")
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] == "" {
			v.Del(pairs[i])
		} else {
			v.Set(pairs[i], pairs[i+1])
		}
	}
	if len(v) == 0 {
		return q.r.URL.Path
	}
	return q.r.URL.Path + "?" + v.Encode()
}

type facet struct {
	Key, Label string
	Open       bool
	Options    []facetOption
	More       []facetOption
}

type facetOption struct {
	Value, Label string
	N            int
	On           bool
}

func (s *Server) facets(q *req, f store.Filter) ([]facet, error) {
	var out []facet
	for i, key := range q.prefs.List("collection.filters") {
		label := "Tags"
		if x, ok := fields.Get(key); ok {
			label = x.Label
			if !q.view.Sees(x) {
				continue
			}
		}
		counts, err := s.db.Facet(q.ctx(), q.view, f, key)
		if err != nil {
			return nil, err
		}
		chosen := f.Facets[key]
		if key == "tag" {
			chosen = f.Tags
		}
		x := facet{Key: key, Label: label, Open: i < 3 || len(chosen) > 0}
		add := func(o facetOption) {
			if len(x.Options) < 8 || o.On {
				x.Options = append(x.Options, o)
			} else {
				x.More = append(x.More, o)
			}
		}
		for _, v := range chosen {
			if !slices.ContainsFunc(counts, func(c store.Count) bool { return c.Value == v }) {
				counts = append(counts, store.Count{Value: v})
			}
		}
		if len(counts) == 1 && counts[0].Value == "" && len(chosen) == 0 {
			continue
		}
		for _, c := range counts {
			name := c.Value
			if key == "status" {
				name = fields.StatusLabel(name)
			}
			add(facetOption{Value: c.Value, Label: cmp.Or(name, "Not recorded"), N: c.N, On: slices.Contains(chosen, c.Value)})
		}
		if len(x.Options) > 0 {
			out = append(out, x)
		}
	}
	return out, nil
}

type collectionPage struct {
	query
	Listing     store.Listing
	Sets        int
	Collections []store.Collection
	Facets      []facet
	Searches    []settings.Option
	Sorts       []settings.Option
	Columns     []settings.Option
	Captions    []string
	Face        string
	Currency    string
	Pages       int
	Prev, Next  string
	Tray, Table string
	Query       string
	Export      string
	Bin         int
	Active      bool
	Empty       bool
	Bulk        []fields.Field
}

func (s *Server) collection(q *req) error {
	s.setCookie(q.w, "collection", q.view.CollectionID, 365*24*time.Hour)
	p := collectionPage{query: q.query(), Sorts: sortsFor(q.view), Captions: q.prefs.List("coins.captions"), Face: q.prefs.Get("coins.face"), Searches: q.prefs.Free("searches"), Query: q.r.URL.RawQuery}
	per := q.prefs.Int("collection.page_size")
	var err error
	if p.Listing, err = s.db.List(q.ctx(), q.view, p.Filter, p.Order, p.Group, (p.Page-1)*per, per); err != nil {
		return err
	}
	if p.Facets, err = s.facets(q, p.Filter); err != nil {
		return err
	}
	if p.Collections, err = s.db.Collections(q.ctx(), q.user.ID); err != nil {
		return err
	}
	if p.Currency, err = s.currency(q); err != nil {
		return err
	}
	for _, it := range p.Listing.Items {
		if it.Set != nil {
			p.Sets++
		}
	}
	p.Active = p.Filter.Active()
	p.Empty = p.Listing.Total == 0 && !p.Active
	p.Pages = max(1, (p.Listing.Total+per-1)/per)
	if p.Page > 1 {
		p.Prev = q.with("page", strconv.Itoa(p.Page-1))
	}
	if p.Page < p.Pages {
		p.Next = q.with("page", strconv.Itoa(p.Page+1))
	}
	p.Tray, p.Table = q.with("view", "tray"), q.with("view", "table")
	for _, key := range q.prefs.List("collection.columns") {
		label := map[string]string{"tags": "Tags", "set": "Set", "paid": "Paid"}[key]
		if f, ok := fields.Get(key); ok {
			label = f.Label
			if !q.view.Sees(f) {
				continue
			}
		}
		if key == "paid" && !q.view.Private {
			continue
		}
		p.Columns = append(p.Columns, settings.Option{Value: key, Label: label})
	}
	for _, f := range fields.All {
		if (f.Facet || f.Key == "year") && q.view.Sees(f) {
			p.Bulk = append(p.Bulk, f)
		}
	}
	return s.render(q, "collection", q.view.Collection, p)
}

func sortsFor(v store.Viewer) []settings.Option {
	out := []settings.Option{{Value: "created", Label: "Added"}, {Value: "updated", Label: "Changed"}}
	for _, k := range []string{"title", "year", "country", "ruler", "value", "status", "grade", "material", "weight", "diameter", "mint", "series", "storage", "numista", "rarity", "mintage"} {
		if f, _ := fields.Get(k); v.Sees(f) {
			out = append(out, settings.Option{Value: k, Label: f.Label})
		}
	}
	return out
}

// currency is what a collection's values are in: its owner decides.
func (s *Server) currency(q *req) (string, error) {
	if q.view.Owner {
		return q.prefs.Get("collection.currency"), nil
	}
	owner, err := s.db.User(q.ctx(), q.view.OwnerID)
	if err != nil {
		return "", err
	}
	return s.prefs.Of(owner.Username).Get("collection.currency"), nil
}

// chosen reads which coins and sets were ticked, or all those the list matches.
func (s *Server) chosen(q *req) (coins, sets []string, err error) {
	if err := q.r.ParseForm(); err != nil {
		return nil, nil, say("the form could not be read")
	}
	coins, sets = q.r.PostForm["coin"], q.r.PostForm["set"]
	if q.form("everything") != "" {
		back := *q
		r := q.r.Clone(q.ctx())
		r.URL = &url.URL{Path: q.home(), RawQuery: q.form("query")}
		back.r = r
		query := back.query()
		l, err := s.db.List(q.ctx(), q.view, query.Filter, store.Order{}, query.Group, 0, 0)
		if err != nil {
			return nil, nil, err
		}
		coins, sets = nil, nil
		for _, it := range l.Items {
			if it.Set != nil {
				sets = append(sets, it.Set.ID)
			} else {
				coins = append(coins, it.Coin.ID)
			}
		}
	}
	if len(coins)+len(sets) == 0 {
		return nil, nil, say("choose at least one coin first")
	}
	return coins, sets, nil
}

func (s *Server) bulk(q *req) error {
	coins, sets, err := s.chosen(q)
	if err != nil {
		return err
	}
	back := q.home()
	if v, err := url.ParseQuery(q.form("query")); err == nil && len(v) > 0 {
		back += "?" + v.Encode()
	}
	n := len(coins) + len(sets)
	// A change to a set reaches each of its pieces.
	pieces := slices.Clone(coins)
	if a := q.form("action"); a == "change" || a == "tag" {
		for _, id := range sets {
			x, err := s.db.Set(q.ctx(), q.view, id)
			if err != nil {
				return err
			}
			for _, c := range x.Pieces {
				pieces = append(pieces, c.ID)
			}
		}
	}
	switch q.form("action") {
	case "group":
		if len(sets) > 0 {
			return say("choose single coins to make a set from, not sets")
		}
		name := q.form("name")
		if name == "" {
			return say("give the set a name")
		}
		id, err := s.db.GroupCoins(q.ctx(), q.view, name, coins)
		if err != nil {
			return err
		}
		q.flash("Made a set of %d", n)
		return q.redirect("/set/" + id)
	case "change":
		f, ok := fields.Get(q.form("field"))
		if !ok {
			return say("choose what to change")
		}
		v, err := f.Normalise(q.form("value"))
		if err != nil {
			return problem{err}
		}
		if err := s.db.Change(q.ctx(), q.view, pieces, f, v); err != nil {
			return err
		}
		q.flash("Changed %s", plural(len(pieces), "coin", "coins"))
	case "tag":
		tag := q.form("tag")
		if tag == "" {
			return say("give the tag a name")
		}
		if err := s.db.AddTag(q.ctx(), q.view, pieces, tag); err != nil {
			return err
		}
		q.flash("Tagged %s", plural(len(pieces), "coin", "coins"))
	case "remove":
		if err := s.db.Remove(q.ctx(), q.view, coins, sets); err != nil {
			return err
		}
		q.flash("Moved %d to the bin", n)
	case "labels":
		return q.redirect(q.home() + "/print?labels=1&" + url.Values{"coin": coins, "set": sets}.Encode())
	default:
		return say("choose what to do")
	}
	return q.redirect(back)
}

func (s *Server) bin(q *req) error {
	if q.r.Method == "POST" {
		q.r.ParseForm()
		if q.form("action") == "empty" {
			if err := s.db.PurgeCollection(q.ctx(), q.view); err != nil {
				return err
			}
			q.flash("The bin is empty")
			return q.redirect(q.home())
		}
		if err := s.db.Restore(q.ctx(), q.view, q.r.PostForm["coin"], q.r.PostForm["set"]); err != nil {
			return err
		}
		q.flash("Restored")
		return q.redirect(q.home() + "/bin")
	}
	l, err := s.db.List(q.ctx(), q.view, store.Filter{Deleted: true}, store.Order{Key: "updated", Desc: true}, true, 0, 500)
	if err != nil {
		return err
	}
	return s.render(q, "bin", "Bin", map[string]any{"Items": l.Items, "Days": s.cfg.Int("limits.bin_days"), "Face": q.prefs.Get("coins.face")})
}

func (s *Server) known(q *req) error {
	list, err := s.db.Known(q.ctx(), q.view, q.form("field"), q.form("q"), 12)
	if err != nil {
		return err
	}
	if list == nil {
		list = []string{}
	}
	writeJSON(q.w, 200, list)
	return nil
}

func (s *Server) print(q *req) error {
	query := q.query()
	v := q.r.URL.Query()
	coins, err := s.db.Coins(q.ctx(), q.view, query.Filter, store.Order{Key: "title"})
	if err != nil {
		return err
	}
	if ids, sets := v["coin"], v["set"]; len(ids)+len(sets) > 0 {
		coins = slices.DeleteFunc(coins, func(c store.Coin) bool {
			return !slices.Contains(ids, c.ID) && (c.SetID == "" || !slices.Contains(sets, c.SetID))
		})
	}
	currency, err := s.currency(q)
	if err != nil {
		return err
	}
	return s.render(q, "print", q.view.Collection, map[string]any{"Coins": coins, "Labels": v.Get("labels") != "", "Face": q.prefs.Get("coins.face"), "Currency": currency})
}

func (s *Server) saveSearch(q *req) error {
	name := strings.ReplaceAll(q.form("name"), "\n", " ")
	if q.form("remove") != "" {
		if err := q.prefs.Set(map[string]string{"searches." + q.form("remove"): ""}); err != nil {
			return problem{err}
		}
		q.flash("Search removed")
		return q.redirect(q.home())
	}
	v, err := url.ParseQuery(q.form("query"))
	if err != nil || len(v) == 0 {
		return say("search or filter first, then save it")
	}
	if name == "" {
		return say("give the search a name")
	}
	if err := q.prefs.Set(map[string]string{"searches." + name: v.Encode()}); err != nil {
		return problem{err}
	}
	q.flash("Search saved")
	return q.redirect(q.home() + "?" + v.Encode())
}

func (s *Server) statistics(q *req) error {
	query := q.query()
	coins, err := s.db.Coins(q.ctx(), q.view, query.Filter, store.Order{})
	if err != nil {
		return err
	}
	var sets []store.Set
	if !query.Filter.Active() {
		if sets, err = s.db.Sets(q.ctx(), q.view); err != nil {
			return err
		}
	}
	keys := []string{"country", "ruler", "material", "unit", "grade", "status", "period", "mint"}
	st := store.Summarise(coins, sets, keys)
	currency, err := s.currency(q)
	if err != nil {
		return err
	}
	type table struct {
		Key, Label string
		Rows       []store.Count
		Most, Rest int
	}
	var tables []table
	for _, k := range keys {
		f, _ := fields.Get(k)
		rows := st.Breakdown[k]
		if len(rows) == 0 || (len(rows) == 1 && rows[0].Value == "") {
			continue
		}
		t := table{Key: k, Label: f.Label, Rows: rows, Most: rows[0].N}
		if len(rows) > 12 {
			for _, r := range rows[12:] {
				t.Rest += r.N
			}
			t.Rows = rows[:12]
		}
		tables = append(tables, t)
	}
	most := 0
	for _, c := range st.Centuries {
		most = max(most, c.N)
	}
	mostSpent := map[string]int64{}
	for _, y := range st.SpentYear {
		mostSpent[y.Currency] = max(mostSpent[y.Currency], y.Amount)
	}
	return s.render(q, "statistics", "Statistics", map[string]any{"S": st, "Tables": tables, "MostCentury": most, "MostSpent": mostSpent, "Currency": currency, "Query": q.r.URL.RawQuery})
}

func (s *Server) collectionSettings(q *req) error {
	if !q.view.Owner {
		return s.render(q, "message", q.view.Collection, map[string]string{"Text": q.view.OwnerName + " shares this collection with you."})
	}
	if q.r.Method == "POST" {
		var err error
		done := ""
		switch q.form("action") {
		case "rename":
			if q.form("name") == "" {
				return say("give the collection a name")
			}
			err, done = s.db.RenameCollection(q.ctx(), q.view, q.form("name")), "Renamed"
		case "share":
			h := store.Share{Edit: q.form("level") == "edit", Private: q.form("private") != ""}
			kind, id, _ := strings.Cut(q.form("with"), ":")
			if kind == "group" {
				h.GroupID = id
			} else {
				h.UserID = id
			}
			if id == "" {
				return say("choose who to share it with")
			}
			err, done = s.db.SetShare(q.ctx(), q.view, h), "Shared"
		case "unshare":
			err, done = s.db.DeleteShare(q.ctx(), q.view, q.form("id")), "No longer shared"
		case "delete":
			if q.form("confirm") != q.view.Collection {
				return say("type the collection's name exactly to delete it")
			}
			if err := s.db.DeleteCollection(q.ctx(), q.view); err != nil {
				return err
			}
			q.flash("Deleted %s", q.view.Collection)
			return q.redirect("/")
		}
		if err != nil {
			return err
		}
		q.flash("%s", done)
		return q.redirect(q.home() + "/settings")
	}
	shares, err1 := s.db.Shares(q.ctx(), q.view)
	users, err2 := s.db.Users(q.ctx())
	groups, err3 := s.db.Groups(q.ctx())
	if err := errors.Join(err1, err2, err3); err != nil {
		return err
	}
	users = slices.DeleteFunc(users, func(u store.User) bool { return u.ID == q.user.ID || !u.Active })
	return s.render(q, "collection-settings", "Share and rename", map[string]any{"Shares": shares, "Users": users, "Groups": groups})
}
