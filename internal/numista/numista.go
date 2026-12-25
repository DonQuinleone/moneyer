// Package numista looks coins up in the Numista catalogue.
package numista

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"moneyer/internal/fields"
)

const Address = "https://api.numista.com/v3"

var (
	ErrKey      = errors.New("Numista does not accept that API key")
	ErrQuota    = errors.New("this month's Numista requests are used up, or too many were made at once")
	ErrNotFound = errors.New("Numista has no such coin")
)

// Client makes requests with one person's key.
type Client struct {
	Address, Key string
	// Counted is called once for each request, so that people can see what is left.
	Counted func()
}

// slots keeps Moneyer under Numista's limit of ten requests at once.
var slots = make(chan struct{}, 6)

var web = &http.Client{Timeout: 20 * time.Second}

func (c *Client) get(ctx context.Context, path string, q url.Values, to any) error {
	slots <- struct{}{}
	defer func() { <-slots }()
	if q == nil {
		q = url.Values{}
	}
	q.Set("lang", "en")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(c.Address, "/")+path+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Numista-API-Key", c.Key)
	req.Header.Set("User-Agent", "Moneyer")
	if c.Counted != nil {
		c.Counted()
	}
	res, err := web.Do(req)
	if err != nil {
		return fmt.Errorf("Numista cannot be reached: %w", errors.Unwrap(err))
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrKey
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusTooManyRequests:
		return ErrQuota
	default:
		return fmt.Errorf("Numista answered %s", res.Status)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(to); err != nil {
		return fmt.Errorf("Numista's answer could not be read: %w", err)
	}
	return nil
}

type named struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type Result struct {
	ID     int    `json:"id"`
	Title  string `json:"title"`
	Issuer struct {
		Code, Name string
	} `json:"issuer"`
	ObjectType named  `json:"object_type"`
	MinYear    int    `json:"min_year"`
	MaxYear    int    `json:"max_year"`
	Obverse    string `json:"obverse_thumbnail"`
	Reverse    string `json:"reverse_thumbnail"`
}

// Years is when the coin was struck, such as 1670–1684.
func (r Result) Years() string { return years(r.MinYear, r.MaxYear) }

func years(a, b int) string {
	switch {
	case a == 0 && b == 0:
		return ""
	case a == b || b == 0:
		return strconv.Itoa(a)
	case a == 0:
		return strconv.Itoa(b)
	}
	return fmt.Sprintf("%d–%d", a, b)
}

// Search finds coins by words, and by year if one is given.
func (c *Client) Search(ctx context.Context, words, year string, count int) ([]Result, int, error) {
	q := url.Values{"q": {words}, "category": {"coin"}, "order": {"relevance"}, "count": {strconv.Itoa(count)}}
	if year != "" {
		q.Set("year", year)
	}
	var out struct {
		Count int      `json:"count"`
		Types []Result `json:"types"`
	}
	err := c.get(ctx, "/types", q, &out)
	return out.Types, out.Count, err
}

type Side struct {
	Engravers    []string `json:"engravers"`
	Designers    []string `json:"designers"`
	Description  string   `json:"description"`
	Lettering    string   `json:"lettering"`
	Picture      string   `json:"picture"`
	Thumbnail    string   `json:"thumbnail"`
	Copyright    string   `json:"picture_copyright"`
	CopyrightURL string   `json:"picture_copyright_url"`
	Licence      string   `json:"picture_license_name"`
}

type Type struct {
	ID     int    `json:"id"`
	URL    string `json:"url"`
	Title  string `json:"title"`
	Issuer struct {
		Name string `json:"name"`
	} `json:"issuer"`
	Entity     named `json:"issuing_entity"`
	ObjectType named `json:"object_type"`
	MinYear    int   `json:"min_year"`
	MaxYear    int   `json:"max_year"`
	Value      struct {
		Text     string  `json:"text"`
		Number   float64 `json:"numeric_value"`
		Currency struct {
			Name string `json:"name"`
		} `json:"currency"`
	} `json:"value"`
	Ruler []struct {
		Name  string `json:"name"`
		Group named  `json:"group"`
	} `json:"ruler"`
	Shape       string `json:"shape"`
	Composition struct {
		Text string `json:"text"`
	} `json:"composition"`
	Technique struct {
		Text string `json:"text"`
	} `json:"technique"`
	Weight       float64 `json:"weight"`
	Size         float64 `json:"size"`
	Size2        float64 `json:"size2"`
	Thickness    float64 `json:"thickness"`
	Orientation  string  `json:"orientation"`
	Obverse      Side    `json:"obverse"`
	Reverse      Side    `json:"reverse"`
	Edge         Side    `json:"edge"`
	Mints        []named `json:"mints"`
	Series       string  `json:"series"`
	Commemorates string  `json:"commemorated_topic"`
	References   []struct {
		Catalogue struct {
			Code string `json:"code"`
		} `json:"catalogue"`
		Number string `json:"number"`
	} `json:"references"`
}

func (t Type) Years() string { return years(t.MinYear, t.MaxYear) }

func (c *Client) Type(ctx context.Context, id int) (Type, error) {
	var t Type
	err := c.get(ctx, "/types/"+strconv.Itoa(id), nil, &t)
	return t, err
}

type Issue struct {
	ID            int    `json:"id"`
	Dated         bool   `json:"is_dated"`
	Year          int    `json:"year"`
	GregorianYear int    `json:"gregorian_year"`
	MinYear       int    `json:"min_year"`
	MaxYear       int    `json:"max_year"`
	MintLetter    string `json:"mint_letter"`
	Mintage       int64  `json:"mintage"`
	Comment       string `json:"comment"`
}

func (i Issue) Label() string {
	y := years(i.MinYear, i.MaxYear)
	if g := i.GregorianYear; g != 0 {
		y = strconv.Itoa(g)
	} else if i.Year != 0 {
		y = strconv.Itoa(i.Year)
	}
	if y == "" {
		y = "No date"
	}
	if i.MintLetter != "" {
		y += " " + i.MintLetter
	}
	if i.Comment != "" {
		y += ", " + plain(i.Comment)
	}
	return y
}

func (c *Client) Issues(ctx context.Context, id int) ([]Issue, error) {
	var out []Issue
	err := c.get(ctx, "/types/"+strconv.Itoa(id)+"/issues", nil, &out)
	if errors.Is(err, ErrNotFound) {
		err = nil
	}
	return out, err
}

// Prices reads what one issue is worth, in the fields Moneyer keeps values in.
func (c *Client) Prices(ctx context.Context, id, issue int, currency string) (map[string]string, error) {
	var in struct {
		Prices []struct {
			Grade string  `json:"grade"`
			Price float64 `json:"price"`
		} `json:"prices"`
	}
	err := c.get(ctx, fmt.Sprintf("/types/%d/issues/%d/prices", id, issue), url.Values{"currency": {currency}}, &in)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	out := map[string]string{}
	for _, p := range in.Prices {
		if key := map[string]string{"f": "value_f", "vf": "value_vf", "xf": "value_xf", "unc": "value_unc"}[p.Grade]; key != "" && p.Price > 0 {
			out[key] = strconv.FormatInt(int64(p.Price*100+0.5), 10)
		}
	}
	return out, err
}

var tags = regexp.MustCompile(`<[^>]*>`)

func plain(s string) string {
	return strings.TrimSpace(html.UnescapeString(tags.ReplaceAllString(s, "")))
}

var (
	fineness = regexp.MustCompile(`[.(\s](\d{3})(?:\.\d)?\b`)
	leading  = regexp.MustCompile(`^[\d\s.,/½¼¾⅓⅔⅛⁄]+`)
)

// Values turns a catalogue entry, and the issue chosen from it, into Moneyer's fields.
func (t Type) Values(issue *Issue) map[string]string {
	v := map[string]string{}
	set := func(key, s string) {
		if s = plain(s); s != "" {
			v[key] = s
		}
	}
	num := func(key string, n float64) {
		if n != 0 {
			v[key] = strconv.FormatFloat(n, 'f', -1, 64)
		}
	}
	set("title", t.Title)
	set("country", t.Issuer.Name)
	num("value", t.Value.Number)
	unit := strings.TrimSpace(leading.ReplaceAllString(t.Value.Text, ""))
	if i := strings.Index(unit, "("); i > 0 {
		unit = strings.TrimSpace(unit[:i])
	}
	if unit == "" {
		unit = t.Value.Currency.Name
	}
	set("unit", unit)
	var rulers []string
	for _, r := range t.Ruler {
		rulers = append(rulers, r.Name)
	}
	set("ruler", strings.Join(rulers, ", "))
	if len(t.Ruler) > 0 {
		set("period", t.Ruler[0].Group.Name)
	}
	if len(t.Mints) == 1 {
		set("mint", t.Mints[0].Name)
	}
	set("series", t.Series)
	set("type", t.ObjectType.Name)
	set("authority", t.Entity.Name)
	set("commemorates", t.Commemorates)
	comp := t.Composition.Text
	material, _, _ := strings.Cut(comp, "(")
	set("material", strings.TrimRight(strings.TrimSpace(leading.ReplaceAllString(material, "")), " .,"))
	if m := fineness.FindStringSubmatch(comp); m != nil {
		v["fineness"] = strings.TrimLeft(m[1], "0")
	}
	set("composition", comp)
	num("weight", t.Weight)
	if t.Size2 != 0 {
		num("width", t.Size)
		num("height", t.Size2)
	}
	num("diameter", t.Size)
	num("thickness", t.Thickness)
	set("shape", t.Shape)
	set("technique", t.Technique.Text)
	set("alignment", map[string]string{"coin": "Coin ↑↓", "medal": "Medal ↑↑", "variable": "Variable", "three": "Three o'clock ↑→", "nine": "Nine o'clock ↑←"}[t.Orientation])
	set("edge", t.Edge.Description)
	set("edge_label", t.Edge.Lettering)
	for side, x := range map[string]Side{"obverse": t.Obverse, "reverse": t.Reverse} {
		set(side+"_design", x.Description)
		set(side+"_legend", x.Lettering)
		set(side+"_designer", strings.Join(x.Designers, ", "))
		set(side+"_engraver", strings.Join(x.Engravers, ", "))
	}
	free := []string{"catalogue3", "catalogue4"}
	for _, r := range t.References {
		switch code := strings.ToUpper(r.Catalogue.Code); {
		case code == "KM" && v["catalogue1"] == "":
			set("catalogue1", r.Number)
		case (code == "SP" || code == "S" || code == "SPINK") && v["catalogue2"] == "":
			set("catalogue2", r.Number)
		case len(free) > 0:
			set(free[0], r.Catalogue.Code+"# "+r.Number)
			free = free[1:]
		}
	}
	v["numista"] = strconv.Itoa(t.ID)
	set("issue_period", t.Years())
	set("url", t.URL)
	if t.MinYear == t.MaxYear && t.MinYear != 0 {
		v["year"] = strconv.Itoa(t.MinYear)
	}
	if issue != nil {
		if y := issue.GregorianYear; y != 0 {
			v["year"] = strconv.Itoa(y)
		} else if issue.Year != 0 {
			v["year"] = strconv.Itoa(issue.Year)
		}
		if issue.Year != 0 && issue.GregorianYear != 0 && issue.Year != issue.GregorianYear {
			v["year_on_coin"] = strconv.Itoa(issue.Year)
		}
		set("mint_mark", issue.MintLetter)
		if issue.Mintage > 0 {
			v["mintage"] = strconv.FormatInt(issue.Mintage, 10)
		}
	}
	for k := range v {
		f, ok := fields.Get(k)
		if ok {
			if n, err := f.Normalise(v[k]); err == nil {
				v[k] = n
				continue
			}
		}
		delete(v, k)
	}
	return v
}

// Picture fetches a catalogue photograph. Only addresses on Numista are followed.
func (c *Client) Picture(ctx context.Context, address string) ([]byte, error) {
	u, err := url.Parse(address)
	if err != nil {
		return nil, ErrNotFound
	}
	base, _ := url.Parse(c.Address)
	ours := base != nil && c.Address != Address && u.Host == base.Host
	if !ours && (u.Scheme != "https" || (u.Host != "numista.com" && !strings.HasSuffix(u.Host, ".numista.com"))) {
		return nil, ErrNotFound
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Moneyer")
	client := *web
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, ErrNotFound
	}
	return io.ReadAll(io.LimitReader(res.Body, 16<<20))
}
