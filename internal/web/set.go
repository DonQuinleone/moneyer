package web

import (
	"cmp"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"moneyer/internal/fields"
	"moneyer/internal/store"
)

// template is a set that people often have, so that only what differs has to be typed.
type setTemplate struct {
	Key, Label string
	Shared     map[string]string
	Pieces     []map[string]string
}

// Kind is what a set made from the template is called when it is given no name.
func (t setTemplate) Kind() string {
	if t.Pieces == nil {
		return ""
	}
	kind, _, _ := strings.Cut(t.Label, " (")
	return kind
}

func piece(title, value, unit, diameter string) map[string]string {
	return map[string]string{"title": title, "value": value, "unit": unit, "diameter": diameter}
}

var setTemplates = []setTemplate{
	{"maundy", "Maundy set (4d, 3d, 2d, 1d)", map[string]string{"material": "Silver", "series": "Maundy", "type": "Circulating coin"}, []map[string]string{
		piece("Fourpence", "4", "Pence", ""), piece("Threepence", "3", "Pence", ""), piece("Twopence", "2", "Pence", ""), piece("Penny", "1", "Penny", "")}},
	{"predecimal", "British pre-decimal (farthing to half-crown)", map[string]string{"country": "United Kingdom"}, []map[string]string{
		piece("Half-crown", "2.5", "Shillings", "32"), piece("Florin", "2", "Shillings", "28.5"), piece("Shilling", "1", "Shilling", "24"), piece("Sixpence", "6", "Pence", "19"),
		piece("Threepence", "3", "Pence", "21"), piece("Penny", "1", "Penny", "31"), piece("Halfpenny", "0.5", "Penny", "25.5"), piece("Farthing", "0.25", "Penny", "20")}},
	{"decimal", "British decimal (1p to £2)", map[string]string{"country": "United Kingdom"}, []map[string]string{
		piece("Two pounds", "2", "Pounds", "28.4"), piece("One pound", "1", "Pound", "23.43"), piece("Fifty pence", "50", "New pence", "27.3"), piece("Twenty pence", "20", "New pence", "21.4"),
		piece("Ten pence", "10", "New pence", "24.5"), piece("Five pence", "5", "New pence", "18"), piece("Two pence", "2", "New pence", "25.9"), piece("One penny", "1", "New pence", "20.3")}},
	{"euro", "Euro (1 cent to 2 euro)", nil, []map[string]string{
		piece("2 euro", "2", "Euro", "25.75"), piece("1 euro", "1", "Euro", "23.25"), piece("50 cent", "50", "Cent", "24.25"), piece("20 cent", "20", "Cent", "22.25"),
		piece("10 cent", "10", "Cent", "19.75"), piece("5 cent", "5", "Cent", "21.25"), piece("2 cent", "2", "Cent", "18.75"), piece("1 cent", "1", "Cent", "16.25")}},
	{"us", "United States (cent to half dollar)", map[string]string{"country": "United States"}, []map[string]string{
		piece("Half dollar", "50", "Cents", "30.61"), piece("Quarter", "25", "Cents", "24.26"), piece("Dime", "10", "Cents", "17.91"), piece("Nickel", "5", "Cents", "21.21"), piece("Cent", "1", "Cent", "19.05")}},
	{"empty", "Empty", nil, nil},
}

// pieceFields are the ones shown for each piece; the rest are on the coin's own page.
var pieceFields = []string{"title", "value", "unit", "grade", "status", "weight", "diameter", "numista"}

type pieceForm struct {
	Index  int
	Coin   store.Coin
	Inputs []input
	// Carry is what a look-up filled in that has no box of its own.
	Carry []input
}

type setPage struct {
	Set       store.Set
	New       bool
	Templates []setTemplate
	Sets      []store.Set
	From      string
	Shared    []input
	More      []input
	Own       []input
	Pieces    []pieceForm
	Blank     pieceForm
	Trades    []store.Trade
	Error     string
	Action    string
	Back      string
	Numista   bool
	Currency  string
}

var sharedFirst = []string{"country", "ruler", "year", "material", "mint", "series"}

func (s *Server) setForm(q *req, x store.Set, typed, wrong map[string]string, pieces []pieceForm) setPage {
	p := setPage{Set: x, New: x.ID == "", Templates: setTemplates, Numista: s.numistaKey(q) != "", Trades: append(slices.Clone(x.Trades), store.Trade{Action: "buy"}), Pieces: pieces}
	in := func(f fields.Field) input {
		i := input{Field: f, Name: f.Key, Value: f.Input(x.V(f.Key)), Error: wrong[f.Key]}
		if i.Error != "" {
			i.Value = typed[f.Key]
		}
		return i
	}
	for _, k := range sharedFirst {
		f, _ := fields.Get(k)
		p.Shared = append(p.Shared, in(f))
	}
	for _, f := range fields.Shared {
		if f.Key != "storage" && !slices.Contains(sharedFirst, f.Key) {
			p.More = append(p.More, in(f))
		}
	}
	storage, _ := fields.Get("storage")
	if q.view.Sees(storage) {
		p.Own = append(p.Own, in(storage))
	}
	for _, f := range fields.SetOwn[1:] {
		p.Own = append(p.Own, in(f))
	}
	p.Blank = s.pieceForm(0, store.Coin{Own: map[string]string{"status": "owned"}}, nil, nil)
	return p
}

func (s *Server) pieceForm(i int, c store.Coin, typed, wrong map[string]string) pieceForm {
	p := pieceForm{Index: i, Coin: c}
	if p.Coin.Values == nil {
		p.Coin.Values = maps.Clone(c.Own)
	}
	prefix := "p" + strconv.Itoa(i) + "."
	for _, k := range pieceFields {
		f, _ := fields.Get(k)
		in := input{Field: f, Name: prefix + k, Value: f.Input(c.Own[k]), Error: wrong[k]}
		if in.Error != "" {
			in.Value = typed[k]
		}
		if f.Kind == fields.Status {
			in.Options = fields.Statuses
		}
		p.Inputs = append(p.Inputs, in)
	}
	for k, v := range typed {
		if f, ok := fields.Get(k); ok && !slices.Contains(pieceFields, k) {
			p.Carry = append(p.Carry, input{Field: f, Name: prefix + k, Value: v})
		}
	}
	return p
}

func (s *Server) set(q *req) error {
	x, err := s.db.Set(q.ctx(), q.view, q.path("id"))
	if err != nil {
		return err
	}
	currency, err := s.currency(q)
	if err != nil {
		return err
	}
	var worth int64
	valued := 0
	for _, c := range x.Pieces {
		if n, ok := c.Worth(); ok {
			worth, valued = worth+n, valued+1
		}
	}
	var missing []store.Coin
	for _, c := range x.Pieces {
		if !fields.Held(c.V("status")) {
			missing = append(missing, c)
		}
	}
	d := map[string]any{"Set": x, "Shared": sections(q, fields.Shared, x.V, nil), "Currency": currency, "Missing": missing, "Face": q.prefs.Get("coins.face"), "Deleted": x.Deleted != 0}
	if valued > 0 && q.view.Private {
		d["Worth"], d["Valued"] = worth, valued
	}
	return s.render(q, "set", x.Name(), d)
}

func (s *Server) newSet(q *req) error {
	x := store.Set{Values: map[string]string{}}
	if q.r.Method == "POST" {
		return s.saveSet(q, x)
	}
	var pieces []pieceForm
	from := q.form("from")
	if from == "" {
		from = setTemplates[0].Key
	}
	add := func(own map[string]string) {
		own["status"] = "owned"
		pieces = append(pieces, s.pieceForm(len(pieces), store.Coin{Own: own}, nil, nil))
	}
	if i := slices.IndexFunc(setTemplates, func(t setTemplate) bool { return t.Key == from }); i >= 0 {
		maps.Copy(x.Values, setTemplates[i].Shared)
		for _, p := range setTemplates[i].Pieces {
			add(maps.Clone(p))
		}
	} else {
		old, err := s.db.Set(q.ctx(), q.view, strings.TrimPrefix(from, "set:"))
		if err != nil {
			return err
		}
		x.Values = maps.Clone(old.Values)
		for _, k := range []string{"title", "year", "certificate", "note", "case_note"} {
			delete(x.Values, k)
		}
		for _, c := range old.Pieces {
			own := map[string]string{}
			for _, k := range []string{"title", "value", "unit", "weight", "diameter", "material", "fineness", "shape", "edge"} {
				if v := c.Own[k]; v != "" {
					own[k] = v
				}
			}
			add(own)
		}
	}
	if y := q.form("year"); y != "" {
		x.Values["year"] = y
	}
	p := s.setForm(q, x, nil, nil, pieces)
	p.From = from
	return s.showSetForm(q, p)
}

func (s *Server) showSetForm(q *req, p setPage) error {
	var err error
	if p.Currency, err = s.currency(q); err != nil {
		return err
	}
	title := "New set"
	p.Action, p.Back = q.home()+"/sets/new", q.home()
	if p.New {
		if p.Sets, err = s.db.Sets(q.ctx(), q.view); err != nil {
			return err
		}
	} else {
		title = "Edit " + p.Set.Name()
		p.Action, p.Back = "/set/"+p.Set.ID+"/edit", "/set/"+p.Set.ID
	}
	return s.render(q, "set-form", title, p)
}

func (s *Server) editSet(q *req) error {
	x, err := s.db.Set(q.ctx(), q.view, q.path("id"))
	if err != nil {
		return err
	}
	if q.r.Method == "POST" {
		return s.saveSet(q, x)
	}
	var pieces []pieceForm
	for i, c := range x.Pieces {
		pieces = append(pieces, s.pieceForm(i, c, nil, nil))
	}
	return s.showSetForm(q, s.setForm(q, x, nil, nil, pieces))
}

func (s *Server) saveSet(q *req, x store.Set) error {
	if err := s.parseUpload(q); err != nil {
		return err
	}
	form := q.r.PostForm
	added := x.ID == ""
	typed, wrong := readValues(form, "", fields.ForSet(), x.Values)
	old := map[string]store.Coin{}
	for _, c := range x.Pieces {
		old[c.ID] = c
	}
	bad := len(wrong) > 0
	var pieces []store.Coin
	var forms []pieceForm
	var names []string
	for _, n := range form["piece"] {
		if _, err := strconv.Atoi(n); err != nil {
			continue
		}
		prefix := "p" + n + "."
		c := store.Coin{Own: map[string]string{}}
		if id := form.Get(prefix + "id"); id != "" {
			o, ok := old[id]
			if !ok {
				return store.ErrNotFound
			}
			c = o
		}
		if form.Get(prefix+"remove") != "" {
			continue
		}
		pieceTyped, pieceWrong := readValues(form, prefix, fields.All, c.Own)
		blank := true
		for k, v := range c.Own {
			blank = blank && (k == "status" || v == "")
		}
		if blank && c.ID == "" {
			continue
		}
		// A detail that is the same as the set's is the set's.
		for _, f := range fields.Shared {
			if c.Own[f.Key] != "" && c.Own[f.Key] == x.Values[f.Key] {
				delete(c.Own, f.Key)
			}
		}
		c.SetPosition = len(pieces)
		pieces = append(pieces, c)
		forms = append(forms, s.pieceForm(len(forms), c, pieceTyped, pieceWrong))
		bad = bad || len(pieceWrong) > 0
		names = append(names, n)
	}
	fail := func(text string) error {
		q.w.WriteHeader(http.StatusUnprocessableEntity)
		p := s.setForm(q, x, typed, wrong, forms)
		p.Error = text
		return s.showSetForm(q, p)
	}
	if _, ok := form["trade_action"]; ok && q.view.Private {
		trades, err := readTrades(form)
		if err != nil {
			return fail(sentence(err))
		}
		x.Trades = trades
	}
	if bad {
		return fail("Some details need another look.")
	}
	if len(pieces) == 0 {
		return fail("Add at least one piece.")
	}
	if x.Values["title"] == "" {
		x.Values["title"] = strings.TrimSpace(cmp.Or(form.Get("kind"), x.Values["series"]) + " " + x.Values["year"])
		if x.Values["title"] == "" {
			return fail("Give the set a name.")
		}
	}
	var gone []string
	for id := range old {
		if !slices.ContainsFunc(pieces, func(c store.Coin) bool { return c.ID == id }) {
			gone = append(gone, id)
		}
	}
	x.Pieces = pieces
	if err := s.db.SaveSet(q.ctx(), q.view, &x); err != nil {
		return err
	}
	if len(gone) > 0 {
		if err := s.db.Remove(q.ctx(), q.view, gone, nil); err != nil {
			return err
		}
	}
	if _, err := s.savePhotos(q, "", x.ID); err != nil {
		return err
	}
	if form.Get("pictures") != "" {
		saved, err := s.db.Set(q.ctx(), q.view, x.ID)
		if err != nil {
			return err
		}
		for i, c := range saved.Pieces {
			if i < len(names) && c.Own["numista"] != "" && len(c.Photos) == 0 {
				if err := s.keepPictures(q, c); err != nil {
					s.log.Warn("catalogue photographs", "error", err)
					q.flash("Saved, but some of Numista's photographs could not be fetched")
					return q.redirect("/set/" + x.ID)
				}
			}
		}
	}
	if added {
		q.flash("Saved %s, %s", x.Name(), plural(len(pieces), "piece", "pieces"))
	} else {
		q.flash("Saved %s", x.Name())
	}
	return q.redirect("/set/" + x.ID)
}

func (s *Server) removeSet(q *req) error {
	x, err := s.db.Set(q.ctx(), q.view, q.path("id"))
	if err != nil {
		return err
	}
	if err := s.db.Remove(q.ctx(), q.view, nil, []string{x.ID}); err != nil {
		return err
	}
	q.flash("Moved %s to the bin", x.Name())
	return q.redirect(q.home())
}

func (s *Server) ungroup(q *req) error {
	if err := s.db.Ungroup(q.ctx(), q.view, q.path("id")); err != nil {
		return err
	}
	q.flash("The pieces are single coins now")
	return q.redirect(q.home() + "?" + url.Values{"sets": {"out"}}.Encode())
}
