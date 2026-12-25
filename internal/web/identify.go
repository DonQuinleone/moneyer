package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"moneyer/internal/auth"
	"moneyer/internal/numista"
	"moneyer/internal/photo"
	"moneyer/internal/recognise"
	"moneyer/internal/store"
)

// apiKey is the person's own key for a service, or else the one for everybody.
func (s *Server) apiKey(q *req, service string) string {
	if v, err := s.db.Secret(q.ctx(), q.user.ID, service); err == nil && v != "" {
		if key, ok := s.box.Open(service+":"+q.user.ID, v); ok {
			return key
		}
	}
	return s.cfg.Get(service + ".key")
}

func (s *Server) numistaKey(q *req) string { return s.apiKey(q, "numista") }

func (s *Server) numista(q *req) *numista.Client {
	return &numista.Client{Address: s.cfg.Get("numista.address"), Key: s.numistaKey(q), Counted: func() {
		s.db.CountCall(context.WithoutCancel(q.ctx()), q.user.ID, "numista")
	}}
}

var errNoKey = errors.New("add a Numista API key in your settings first")

func lookupProblem(err error) error {
	if errors.Is(err, errNoKey) || errors.Is(err, numista.ErrKey) || errors.Is(err, numista.ErrQuota) || errors.Is(err, numista.ErrNotFound) {
		return problem{err}
	}
	return err
}

// catalogue is one Numista entry with the values for each of its issues.
type catalogue struct {
	ID        int               `json:"id"`
	Title     string            `json:"title"`
	URL       string            `json:"url"`
	Years     string            `json:"years"`
	Obverse   string            `json:"obverse"`
	Reverse   string            `json:"reverse"`
	Copyright string            `json:"copyright"`
	Base      map[string]string `json:"values"`
	Issues    []catalogueIssue  `json:"issues"`
	Chosen    int               `json:"chosen"`
}

type catalogueIssue struct {
	ID     int               `json:"id"`
	Label  string            `json:"label"`
	Values map[string]string `json:"values"`
}

// look reads an entry. The issue is chosen only when the year and mint mark leave one.
func (s *Server) look(q *req, id int, issue, year, mark string) (*catalogue, error) {
	n := s.numista(q)
	if n.Key == "" {
		return nil, errNoKey
	}
	t, err := n.Type(q.ctx(), id)
	if err != nil {
		return nil, err
	}
	issues, err := n.Issues(q.ctx(), id)
	if err != nil {
		return nil, err
	}
	c := &catalogue{ID: t.ID, Title: t.Title, URL: t.URL, Years: t.Years(), Obverse: cmp.Or(t.Obverse.Picture, t.Obverse.Thumbnail), Reverse: cmp.Or(t.Reverse.Picture, t.Reverse.Thumbnail),
		Copyright: cmp.Or(t.Obverse.Copyright, t.Reverse.Copyright), Base: t.Values(nil), Chosen: -1, Issues: []catalogueIssue{}}
	var fits, exact []int
	for i, x := range issues {
		c.Issues = append(c.Issues, catalogueIssue{x.ID, x.Label(), t.Values(&issues[i])})
		if strconv.Itoa(x.ID) == issue {
			c.Chosen = i
		}
		if year != "" && (strconv.Itoa(x.GregorianYear) == year || strconv.Itoa(x.Year) == year) {
			fits = append(fits, i)
			if strings.EqualFold(x.MintLetter, mark) {
				exact = append(exact, i)
			}
		}
	}
	switch {
	case c.Chosen >= 0:
	case len(issues) == 1:
		c.Chosen = 0
	case len(fits) == 1:
		c.Chosen = fits[0]
	case len(exact) == 1 && mark != "":
		c.Chosen = exact[0]
	}
	return c, nil
}

type found struct {
	ID      int    `json:"id"`
	Title   string `json:"title"`
	Country string `json:"country"`
	Years   string `json:"years"`
	Kind    string `json:"kind"`
	Obverse string `json:"obverse"`
	Reverse string `json:"reverse"`
}

func (s *Server) lookUp(q *req) error {
	asJSON := strings.Contains(q.r.Header.Get("Accept"), "application/json")
	if id, _ := strconv.Atoi(q.form("id")); id > 0 && asJSON {
		c, err := s.look(q, id, "", q.form("year"), q.form("mint_mark"))
		if err != nil {
			return lookupProblem(err)
		}
		writeJSON(q.w, 200, c)
		return nil
	}
	words, year := q.form("q"), q.form("year")
	results := []found{}
	total := 0
	if words != "" {
		n := s.numista(q)
		if n.Key == "" {
			return problem{errNoKey}
		}
		list, count, err := n.Search(q.ctx(), words, year, 24)
		if err != nil {
			return lookupProblem(err)
		}
		total = count
		for _, r := range list {
			results = append(results, found{r.ID, r.Title, r.Issuer.Name, r.Years(), r.ObjectType.Name, r.Obverse, r.Reverse})
		}
	}
	if asJSON {
		writeJSON(q.w, 200, map[string]any{"results": results, "total": total})
		return nil
	}
	return s.render(q, "look-up", "Look a coin up", map[string]any{"Words": words, "Year": year, "Results": results, "Total": total, "Key": s.numistaKey(q) != ""})
}

// catalogPicture passes a catalogue photograph on, so that browsing tells Numista nothing.
func (s *Server) catalogPicture(q *req) error {
	b, err := s.numista(q).Picture(q.ctx(), q.form("of"))
	if err != nil {
		return store.ErrNotFound
	}
	small, err := photo.Shrink(b, 640)
	if err != nil {
		return store.ErrNotFound
	}
	q.w.Header().Set("Content-Type", http.DetectContentType(small))
	q.w.Header().Set("Cache-Control", "private, max-age=604800")
	_, err = q.w.Write(small)
	return err
}

func (s *Server) keepPictures(q *req, c store.Coin) error {
	id, _ := strconv.Atoi(c.Own["numista"])
	n := s.numista(q)
	if n.Key == "" || id == 0 {
		return errNoKey
	}
	t, err := n.Type(q.ctx(), id)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, p := range c.Photos {
		have[p.Kind] = true
	}
	for kind, side := range map[string]numista.Side{"obverse": t.Obverse, "reverse": t.Reverse} {
		if side.Picture == "" || have[kind] {
			continue
		}
		b, err := n.Picture(q.ctx(), side.Picture)
		if err != nil {
			return err
		}
		if err := s.keep(q.ctx(), q.view, b, store.Photo{CoinID: c.ID, Kind: kind, Caption: "Catalogue photograph", Author: side.Copyright, Licence: side.Licence, Source: cmp.Or(t.URL, "Numista")}); err != nil {
			return err
		}
	}
	return nil
}

// capture is a pair of photographs being identified. It is not part of the collection, and
// is deleted after a day.
type capture struct {
	ID         string                `json:"-"`
	UserID     string                `json:"user"`
	Reading    recognise.Reading     `json:"reading"`
	Candidates []recognise.Candidate `json:"candidates"`
	Reverse    bool                  `json:"reverse"`
	Error      string                `json:"error,omitempty"`
	LookedUp   bool                  `json:"looked_up"`
}

var captureName = regexp.MustCompile(`^[A-Z0-9]{20,40}$`)

func (s *Server) captureDir(id string) string { return filepath.Join(s.cfg.Data, "captures", id) }

func (s *Server) openCapture(q *req, id string) (capture, error) {
	if !captureName.MatchString(id) {
		return capture{}, store.ErrNotFound
	}
	b, err := os.ReadFile(filepath.Join(s.captureDir(id), "reading.json"))
	if err != nil {
		return capture{}, store.ErrNotFound
	}
	var c capture
	if err := json.Unmarshal(b, &c); err != nil || c.UserID != q.user.ID {
		return capture{}, store.ErrNotFound
	}
	c.ID = id
	return c, nil
}

func (s *Server) keepCapture(q *req, id, coin string) error {
	c, err := s.openCapture(q, id)
	if errors.Is(err, store.ErrNotFound) {
		return say("the coin is saved, but its photographs were already cleared away")
	}
	if err != nil {
		return err
	}
	for _, face := range []string{"obverse", "reverse"} {
		b, err := os.ReadFile(filepath.Join(s.captureDir(c.ID), face))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if err := s.keep(q.ctx(), q.view, b, store.Photo{CoinID: coin, Kind: face}); err != nil {
			return err
		}
	}
	return os.RemoveAll(s.captureDir(c.ID))
}

func (s *Server) camera(q *req) error {
	return s.render(q, "identify", "Identify a coin", map[string]any{"Key": s.apiKey(q, "claude") != ""})
}

func (s *Server) identify(q *req) error {
	if err := s.parseUpload(q); err != nil {
		return err
	}
	reader := recognise.Reader{Address: s.cfg.Get("claude.address"), Key: s.apiKey(q, "claude"), Model: s.cfg.Get("claude.model"), Effort: s.cfg.Get("claude.effort")}
	if reader.Key == "" {
		return say("add a Claude API key in your settings first")
	}
	if most := s.cfg.Int("claude.monthly"); most > 0 && reader.Key == s.cfg.Get("claude.key") {
		if n, err := s.db.Calls(q.ctx(), q.user.ID, "claude"); err != nil {
			return err
		} else if n >= most {
			return say("you have read %d coins this month, which is the most with the shared key: add your own Claude API key in your settings", n)
		}
	}
	face := func(name string) ([]byte, error) {
		if q.r.MultipartForm == nil || len(q.r.MultipartForm.File[name]) == 0 {
			return nil, nil
		}
		b, err := s.read(q.r.MultipartForm.File[name][0])
		if err != nil {
			return nil, problem{err}
		}
		if len(b) == 0 {
			return nil, nil
		}
		if err := photo.Check(b); err != nil {
			return nil, problem{err}
		}
		return b, nil
	}
	obverse, err := face("obverse")
	if err != nil {
		return err
	}
	reverse, err := face("reverse")
	if err != nil {
		return err
	}
	if obverse == nil {
		obverse, reverse = reverse, nil
	}
	if obverse == nil {
		return say("photograph at least one face of the coin")
	}
	c := capture{ID: auth.NewCode(), UserID: q.user.ID, Reverse: reverse != nil}
	ctx, stop := context.WithTimeout(q.ctx(), 2*time.Minute)
	defer stop()
	c.Reading, err = reader.Read(ctx, obverse, reverse)
	s.db.CountCall(context.WithoutCancel(q.ctx()), q.user.ID, "claude")
	if err != nil {
		for _, known := range []error{recognise.ErrKey, recognise.ErrBusy, recognise.ErrRefused, recognise.ErrRead} {
			if errors.Is(err, known) {
				s.log.Warn("recognition", "error", err)
				return problem{known}
			}
		}
		if ctx.Err() != nil {
			return say("reading the coin took too long: try again")
		}
		s.log.Error("recognition", "error", err)
		return say("Claude could not be reached: try again")
	}
	if !c.Reading.IsCoin {
		return say("no coin could be seen in that picture")
	}
	var search recognise.Search
	if n := s.numista(q); n.Key != "" {
		search, c.LookedUp = n.Search, true
	}
	if c.Candidates, err = c.Reading.Candidates(ctx, search); err != nil {
		s.log.Warn("looking candidates up", "error", err)
		c.LookedUp, c.Error = false, "Numista could not be searched, so these are Claude's own suggestions."
		if c.Candidates, err = c.Reading.Candidates(ctx, nil); err != nil {
			return err
		}
	}
	dir := s.captureDir(c.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	for name, data := range map[string][]byte{"obverse": obverse, "reverse": reverse, "reading.json": b} {
		if data != nil {
			if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
				return err
			}
		}
	}
	to := q.home() + "/identify/" + c.ID
	if strings.Contains(q.r.Header.Get("Accept"), "application/json") {
		writeJSON(q.w, 200, map[string]string{"next": to})
		return nil
	}
	return q.redirect(to)
}

func (s *Server) identified(q *req) error {
	c, err := s.openCapture(q, q.path("capture"))
	if err != nil {
		return err
	}
	type choice struct {
		recognise.Candidate
		Link string
	}
	var choices []choice
	for i, x := range c.Candidates {
		v := url.Values{"capture": {c.ID}, "pick": {strconv.Itoa(i)}}
		if x.ID != 0 {
			v.Set("numista", strconv.Itoa(x.ID))
		}
		choices = append(choices, choice{x, v.Encode()})
	}
	if pick := q.form("choice"); pick != "" {
		v, err := url.ParseQuery(pick)
		if err != nil {
			return store.ErrNotFound
		}
		return q.redirect(q.home() + "/coins/new?" + v.Encode())
	}
	var problems []string
	for _, p := range c.Reading.Problems {
		if t := recognise.Problems[p]; t != "" {
			problems = append(problems, t)
		}
	}
	return s.render(q, "identified", "Identify a coin", map[string]any{"Capture": c, "Choices": choices, "Problems": problems, "None": url.Values{"capture": {c.ID}}.Encode()})
}

func (s *Server) captured(q *req) error {
	c, err := s.openCapture(q, q.path("capture"))
	if err != nil {
		return err
	}
	face := q.path("face")
	if face != "obverse" && face != "reverse" {
		return store.ErrNotFound
	}
	b, err := os.ReadFile(filepath.Join(s.captureDir(c.ID), face))
	if err != nil {
		return err
	}
	if b, err = photo.Shrink(b, 640); err != nil {
		return err
	}
	q.w.Header().Set("Content-Type", http.DetectContentType(b))
	_, err = q.w.Write(b)
	return err
}
