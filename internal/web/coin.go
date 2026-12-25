package web

import (
	"context"
	"fmt"
	"maps"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"moneyer/internal/fields"
	"moneyer/internal/photo"
	"moneyer/internal/store"
)

type section struct {
	fields.Group
	Rows []row
}

type row struct {
	Field     fields.Field
	Value     string
	Inherited bool
}

// sections are the recorded details, in their groups, that this person may see.
func sections(q *req, list []fields.Field, v func(string) string, own map[string]string) []section {
	var out []section
	for _, g := range fields.Groups {
		s := section{Group: g}
		for _, f := range list {
			if f.Group == g.Key && v(f.Key) != "" && q.view.Sees(f) {
				s.Rows = append(s.Rows, row{f, v(f.Key), own != nil && own[f.Key] == ""})
			}
		}
		if len(s.Rows) > 0 {
			out = append(out, s)
		}
	}
	return out
}

func (s *Server) coin(q *req) error {
	c, err := s.db.Coin(q.ctx(), q.view, q.path("id"))
	if err != nil {
		return err
	}
	currency, err := s.currency(q)
	if err != nil {
		return err
	}
	// Next and previous follow the list the person came from.
	list, _ := url.ParseQuery(q.r.URL.Query().Get("list"))
	from := *q
	from.r = q.r.Clone(q.ctx())
	from.r.URL = &url.URL{Path: q.home(), RawQuery: list.Encode()}
	query := from.query()
	prev, next, err := s.db.Neighbours(q.ctx(), q.view, query.Filter, query.Order, c.ID)
	if err != nil {
		return err
	}
	d := map[string]any{"Coin": c, "Sections": sections(q, fields.All, c.V, c.Own), "Currency": currency, "Prev": prev, "Next": next, "List": list.Encode(), "Deleted": c.Deleted != 0}
	if n, ok := c.Worth(); ok && q.view.Private {
		d["Worth"] = n
	}
	return s.render(q, "coin", c.Name(), d)
}

type groupForm struct {
	fields.Group
	Open   bool
	Inputs []input
}

type input struct {
	fields.Field
	Name, Value, Hint, Error string
	Options                  []fields.Option
}

type coinPage struct {
	Coin       store.Coin
	New        bool
	Groups     []groupForm
	Trades     []store.Trade
	TradesOpen bool
	Tags       string
	Error      string
	Errors     []input
	Duplicates []store.Coin
	Capture    string
	Unsure     bool
	Catalogue  *catalogue
	Pictures   bool
	Action     string
	Back       string
	Numista    bool
	Query      string
	Currency   string
}

func (s *Server) coinForm(q *req, c store.Coin, typed map[string]string, wrong map[string]string) coinPage {
	p := coinPage{Coin: c, New: c.ID == "", Tags: strings.Join(c.Tags, ", "), Trades: append(slices.Clone(c.Trades), store.Trade{Action: "buy"}), Numista: s.numistaKey(q) != ""}
	open := q.prefs.List("form.groups")
	p.TradesOpen = slices.Contains(open, "trades") || len(c.Trades) > 0
	for _, g := range fields.Groups {
		x := groupForm{Group: g, Open: slices.Contains(open, g.Key)}
		for _, f := range fields.All {
			if f.Group != g.Key || !q.view.Sees(f) {
				continue
			}
			in := input{Field: f, Name: f.Key, Value: f.Input(c.Own[f.Key]), Error: wrong[f.Key]}
			if v, ok := typed[f.Key]; ok && in.Error != "" {
				in.Value = v
			}
			if c.SetID != "" && c.Own[f.Key] == "" {
				in.Hint = f.Input(c.V(f.Key))
			}
			if f.Kind == fields.Status {
				in.Options = fields.Statuses
			}
			if in.Error != "" {
				x.Open = true
				p.Errors = append(p.Errors, in)
			}
			x.Inputs = append(x.Inputs, in)
		}
		p.Groups = append(p.Groups, x)
	}
	return p
}

// readValues takes what was typed in a form over what was there. Fields that the form did
// not have are left alone.
func readValues(form url.Values, prefix string, list []fields.Field, own map[string]string) (typed, wrong map[string]string) {
	typed, wrong = map[string]string{}, map[string]string{}
	for _, f := range list {
		v, ok := form[prefix+f.Key]
		if !ok {
			continue
		}
		typed[f.Key] = v[0]
		n, err := f.Normalise(v[0])
		if err != nil {
			wrong[f.Key] = strings.TrimSuffix(sentence(err), ".")
			continue
		}
		if n == "" {
			delete(own, f.Key)
		} else {
			own[f.Key] = n
		}
	}
	return
}

func readTrades(form url.Values) ([]store.Trade, error) {
	at := func(k string, i int) string {
		if v := form["trade_"+k]; i < len(v) {
			return strings.TrimSpace(v[i])
		}
		return ""
	}
	date, _ := fields.Get("issue_date")
	var out []store.Trade
	for i := range form["trade_action"] {
		t := store.Trade{ID: at("id", i), Action: at("action", i), Party: at("party", i), Place: at("place", i), Lot: at("lot", i), Grade: at("grade", i), URL: at("url", i), Note: at("note", i), Currency: strings.ToUpper(at("currency", i))}
		var err error
		if t.Date, err = date.Normalise(at("date", i)); err != nil {
			return nil, say("the date %q: %w", at("date", i), err)
		}
		for k, to := range map[string]*int64{"price": &t.Price, "total": &t.Total, "shipping": &t.Shipping} {
			if v := at(k, i); v != "" {
				if *to, err = fields.ParseMoney(v); err != nil {
					return nil, say("the amount %q: %w", v, err)
				}
			}
		}
		if n := at("quantity", i); n != "" {
			if t.Quantity, err = strconv.ParseInt(n, 10, 64); err != nil || t.Quantity < 0 {
				return nil, say("%q is not a number of coins", n)
			}
		}
		empty := t
		empty.ID, empty.Action, empty.Currency, empty.Quantity = "", "", "", 0
		if empty == (store.Trade{}) {
			continue
		}
		switch t.Action {
		case "buy", "sell", "auction":
		default:
			t.Action = "buy"
		}
		if t.Currency != "" && (len(t.Currency) != 3 || strings.Trim(t.Currency, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "") {
			return nil, say("write a currency as three letters, such as GBP")
		}
		out = append(out, t)
	}
	return out, nil
}

// upload reads a form that may carry photographs.
func (s *Server) parseUpload(q *req) error {
	limit := int64(s.cfg.Int("limits.photo_mb")) << 20
	q.r.Body = http.MaxBytesReader(q.w, q.r.Body, 12*limit)
	if err := q.r.ParseMultipartForm(32 << 20); err != nil && err != http.ErrNotMultipart {
		return err
	}
	return nil
}

func (s *Server) read(h *multipart.FileHeader) ([]byte, error) {
	f, err := h.Open()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return photo.ReadAll(f, int64(s.cfg.Int("limits.photo_mb"))<<20)
}

// keep stores a photograph for a coin or a set.
func (s *Server) keep(ctx context.Context, v store.Viewer, raw []byte, p store.Photo) error {
	f, err := s.photos.Save(raw)
	if err != nil {
		return problem{err}
	}
	p.Hash, p.Mime, p.Width, p.Height = f.Hash, f.Mime, f.Width, f.Height
	return s.db.AddPhoto(ctx, v, &p)
}

func (s *Server) savePhotos(q *req, coin, set string) (int, error) {
	if q.r.MultipartForm == nil {
		return 0, nil
	}
	n := 0
	for _, k := range store.PhotoKinds {
		for _, h := range q.r.MultipartForm.File["photo_"+k.Value] {
			raw, err := s.read(h)
			if err == nil {
				err = s.keep(q.ctx(), q.view, raw, store.Photo{CoinID: coin, SetID: set, Kind: k.Value, Caption: q.form("caption")})
			}
			if err != nil {
				return n, problem{fmt.Errorf("%s: %w", h.Filename, err)}
			}
			n++
		}
	}
	return n, nil
}

func (s *Server) newCoin(q *req) error {
	c := store.Coin{Own: map[string]string{}, Values: map[string]string{}}
	form := q.r.URL.Query()
	if q.r.Method == "POST" {
		return s.saveCoin(q, c)
	}
	var page coinPage
	if like := form.Get("like"); like != "" {
		old, err := s.db.Coin(q.ctx(), q.view, like)
		if err != nil {
			return err
		}
		c.Own = maps.Clone(old.Values)
		delete(c.Own, "certificate")
		delete(c.Own, "barcode")
		c.Tags = old.Tags
	}
	if set := form.Get("set"); set != "" {
		x, err := s.db.Set(q.ctx(), q.view, set)
		if err != nil {
			return err
		}
		c.SetID, c.SetTitle, c.SetPosition = x.ID, x.Name(), len(x.Pieces)
		c.Values = maps.Clone(x.Values)
		delete(c.Values, "title")
	}
	if len(c.Own) == 0 && c.SetID == "" {
		for key, pref := range map[string]string{"country": "form.country", "storage": "form.storage"} {
			if v := q.prefs.Get(pref); v != "" {
				c.Own[key] = v
			}
		}
	}
	if len(c.Own) == 0 || c.Own["status"] == "" {
		c.Own["status"] = "owned"
	}
	var cat *catalogue
	unsure := false
	if id := form.Get("capture"); id != "" {
		x, err := s.openCapture(q, id)
		if err != nil {
			return err
		}
		maps.Copy(c.Own, x.Reading.Values())
		unsure = form.Get("numista") == ""
		if i, err := strconv.Atoi(form.Get("pick")); err == nil && i >= 0 && i < len(x.Candidates) && x.Candidates[i].ID == 0 {
			c.Own["title"] = x.Candidates[i].Title
		}
		if x.Reading.Year != 0 && form.Get("issue") == "" {
			form.Set("year", strconv.Itoa(x.Reading.Year))
			form.Set("mint_mark", x.Reading.MintMark)
		}
	}
	if n, _ := strconv.Atoi(form.Get("numista")); n > 0 {
		var err error
		if cat, err = s.look(q, n, form.Get("issue"), form.Get("year"), form.Get("mint_mark")); err != nil {
			return lookupProblem(err)
		}
		values := maps.Clone(cat.Base)
		if cat.Chosen >= 0 {
			values = cat.Issues[cat.Chosen].Values
		}
		maps.Copy(c.Own, values)
	}
	page = s.coinForm(q, c, nil, nil)
	page.Capture, page.Catalogue, page.Pictures, page.Unsure = form.Get("capture"), cat, cat != nil && form.Get("capture") == "", unsure
	form.Del("issue")
	page.Query = form.Encode()
	return s.showCoinForm(q, page)
}

func (s *Server) showCoinForm(q *req, p coinPage) error {
	var err error
	if p.Currency, err = s.currency(q); err != nil {
		return err
	}
	title := "Add a coin"
	p.Action, p.Back = q.home()+"/coins/new", q.home()
	if p.Coin.SetID != "" {
		p.Back = "/set/" + p.Coin.SetID
	}
	if !p.New {
		title = "Edit " + p.Coin.Name()
		p.Action, p.Back = "/coin/"+p.Coin.ID+"/edit", "/coin/"+p.Coin.ID
	}
	return s.render(q, "coin-form", title, p)
}

func (s *Server) editCoin(q *req) error {
	c, err := s.db.Coin(q.ctx(), q.view, q.path("id"))
	if err != nil {
		return err
	}
	if q.r.Method == "POST" {
		return s.saveCoin(q, c)
	}
	return s.showCoinForm(q, s.coinForm(q, c, nil, nil))
}

func splitTags(s string) []string {
	var out []string
	for t := range strings.SplitSeq(s, ",") {
		if t = strings.Join(strings.Fields(t), " "); t != "" && !slices.ContainsFunc(out, func(x string) bool { return strings.EqualFold(x, t) }) {
			out = append(out, t)
		}
	}
	return out
}

func (s *Server) saveCoin(q *req, c store.Coin) error {
	if err := s.parseUpload(q); err != nil {
		return err
	}
	added := c.ID == ""
	form := q.r.PostForm
	if added && form.Get("set") != "" {
		x, err := s.db.Set(q.ctx(), q.view, form.Get("set"))
		if err != nil {
			return err
		}
		c.SetID, c.SetTitle, c.SetPosition, c.Values = x.ID, x.Name(), len(x.Pieces), maps.Clone(x.Values)
	}
	typed, wrong := readValues(form, "", fields.All, c.Own)
	if _, ok := form["tags"]; ok {
		c.Tags = splitTags(form.Get("tags"))
	}
	fail := func(text string, dupes []store.Coin) error {
		p := s.coinForm(q, c, typed, wrong)
		p.Error, p.Duplicates, p.Capture, p.Pictures = text, dupes, form.Get("capture"), form.Get("pictures") != ""
		q.w.WriteHeader(http.StatusUnprocessableEntity)
		return s.showCoinForm(q, p)
	}
	if _, ok := form["trade_action"]; ok && q.view.Private {
		trades, err := readTrades(form)
		if err != nil {
			return fail(sentence(err), nil)
		}
		c.Trades = trades
	}
	if len(wrong) > 0 {
		return fail("Some details need another look.", nil)
	}
	blank := true
	for k, v := range c.Own {
		blank = blank && (v == "" || k == "status" || k == "storage")
	}
	if blank && c.SetID == "" && form.Get("capture") == "" {
		return fail("Say at least what the coin is.", nil)
	}
	if added && form.Get("anyway") == "" {
		x := c
		x.Values = maps.Clone(c.Values)
		if x.Values == nil {
			x.Values = map[string]string{}
		}
		maps.Copy(x.Values, c.Own)
		same, err := s.db.Duplicates(q.ctx(), q.view, x)
		if err != nil {
			return err
		}
		if len(same) > 0 {
			return fail("", same)
		}
	}
	if err := s.db.SaveCoin(q.ctx(), q.view, &c); err != nil {
		return err
	}
	if _, err := s.savePhotos(q, c.ID, ""); err != nil {
		return err
	}
	if id := form.Get("capture"); id != "" && added {
		if err := s.keepCapture(q, id, c.ID); err != nil {
			return err
		}
	}
	if form.Get("pictures") != "" && c.Own["numista"] != "" {
		if err := s.keepPictures(q, c); err != nil {
			s.log.Warn("catalogue photographs", "error", err)
			q.flash("Saved, but Numista's photographs could not be fetched")
			return q.redirect("/coin/" + c.ID)
		}
	}
	saved, err := s.db.Coin(q.ctx(), q.view, c.ID)
	if err != nil {
		return err
	}
	q.flash("Saved %s", saved.Name())
	switch {
	case form.Get("then") == "another" && c.SetID != "":
		return q.redirect(q.home() + "/coins/new?set=" + c.SetID)
	case form.Get("then") == "another":
		return q.redirect(q.home() + "/coins/new")
	case form.Get("then") == "camera":
		return q.redirect(q.home() + "/identify")
	}
	return q.redirect("/coin/" + c.ID)
}

func (s *Server) removeCoin(q *req) error {
	c, err := s.db.Coin(q.ctx(), q.view, q.path("id"))
	if err != nil {
		return err
	}
	if err := s.db.Remove(q.ctx(), q.view, []string{c.ID}, nil); err != nil {
		return err
	}
	q.flash("Moved %s to the bin", c.Name())
	if c.SetID != "" {
		return q.redirect("/set/" + c.SetID)
	}
	return q.redirect(q.home())
}

func (s *Server) addPhotos(q *req) error {
	if err := s.parseUpload(q); err != nil {
		return err
	}
	coin, set, back := "", q.path("id"), "/set/"+q.path("id")
	if strings.HasPrefix(q.r.URL.Path, "/coin/") {
		coin, set, back = q.path("id"), "", "/coin/"+q.path("id")
	}
	n, err := s.savePhotos(q, coin, set)
	if err != nil {
		return err
	}
	if n == 0 {
		return say("choose a photograph first")
	}
	q.flash("Added %s", plural(n, "photograph", "photographs"))
	return q.redirect(back)
}

func (s *Server) photo(q *req) error {
	p, err := s.db.Photo(q.ctx(), q.view, q.path("id"))
	if err != nil {
		return err
	}
	var b []byte
	mime := p.Mime
	if size, _ := strconv.Atoi(q.form("size")); slices.Contains(photo.Sizes, size) {
		b, mime, err = s.photos.Smaller(p.Hash, size)
	} else {
		b, err = s.photos.Read(p.Hash)
	}
	if err != nil {
		return err
	}
	q.w.Header().Set("Content-Type", mime)
	q.w.Header().Set("Cache-Control", "private, max-age=604800")
	if q.form("save") != "" {
		q.w.Header().Set("Content-Disposition", `attachment; filename="`+p.Kind+"."+strings.TrimPrefix(mime, "image/")+`"`)
	}
	_, err = q.w.Write(b)
	return err
}

func (s *Server) viewPhoto(q *req) error {
	p, err := s.db.Photo(q.ctx(), q.view, q.path("id"))
	if err != nil {
		return err
	}
	var all []store.Photo
	name, back := "", ""
	if p.CoinID != "" {
		c, err := s.db.Coin(q.ctx(), q.view, p.CoinID)
		if err != nil {
			return err
		}
		all, name, back = c.Photos, c.Name(), "/coin/"+c.ID
	} else {
		x, err := s.db.Set(q.ctx(), q.view, p.SetID)
		if err != nil {
			return err
		}
		all, name, back = x.Photos, x.Name(), "/set/"+x.ID
	}
	return s.render(q, "photo", name, map[string]any{"Photo": p, "All": all, "Name": name, "Back": back})
}

func (s *Server) removePhoto(q *req) error {
	p, err := s.db.Photo(q.ctx(), q.view, q.path("id"))
	if err != nil {
		return err
	}
	if err := s.db.DeletePhoto(q.ctx(), q.view, p.ID); err != nil {
		return err
	}
	q.flash("Photograph deleted")
	if p.CoinID != "" {
		return q.redirect("/coin/" + p.CoinID)
	}
	return q.redirect("/set/" + p.SetID)
}
