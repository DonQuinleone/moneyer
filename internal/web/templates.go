package web

import (
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"moneyer/internal/config"
	"moneyer/internal/fields"
	"moneyer/internal/prefs"
	"moneyer/internal/settings"
	"moneyer/internal/store"
	assets "moneyer/web"
)

func (s *Server) parse() error {
	funcs := template.FuncMap{
		"asset":    func(name string) string { return "/static/" + name + "?v=" + s.stamp },
		"field":    func(key string) fields.Field { f, _ := fields.Get(key); return f },
		"groups":   func() []fields.Group { return fields.Groups },
		"statuses": func() []fields.Option { return fields.Statuses },
		"kinds":    func() []fields.Option { return store.PhotoKinds },
		"kind": func(v string) string {
			for _, k := range store.PhotoKinds {
				if k.Value == v {
					return k.Label
				}
			}
			return v
		},
		"show": show, "date": date, "day": day, "money": money, "coinsize": size, "dict": dict, "list": func(v ...any) []any { return v },
		"plural":   plural,
		"join":     strings.Join,
		"contains": strings.Contains,
		"lower":    strings.ToLower,
		"has": func(list []string, v string) bool {
			for _, x := range list {
				if x == v {
					return true
				}
			}
			return false
		},
		"add": func(a, b int) int { return a + b },
		"seq": func(n int) []int {
			out := make([]int, n)
			for i := range out {
				out[i] = i
			}
			return out
		},
		"shortcuts": func() []settings.Setting {
			for _, g := range prefs.Schema {
				if g.Key == "keyboard" {
					return g.Settings
				}
			}
			return nil
		},
		"link": func(s string) template.URL {
			if u, err := url.Parse(s); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" {
				return template.URL(u.String())
			}
			return ""
		},
		"bar": func(n, most int) string {
			if most == 0 {
				return "0"
			}
			return strconv.FormatFloat(math.Max(0.6, 100*float64(n)/float64(most)), 'f', 1, 64)
		},
		"barmoney": func(n, most int64) string {
			if most == 0 {
				return "0"
			}
			return strconv.FormatFloat(math.Max(0.6, 100*float64(n)/float64(most)), 'f', 1, 64)
		},
		"hidden": func(query string) []fields.Option {
			var out []fields.Option
			v, _ := url.ParseQuery(query)
			for k, list := range v {
				for _, x := range list {
					out = append(out, fields.Option{Value: x, Label: k})
				}
			}
			return out
		},
		"year":  func(n int) string { return show("year", strconv.Itoa(n), "") },
		"env":   config.Env,
		"worth": func(c store.Coin) int64 { n, _ := c.Worth(); return n },
		"grams": func(g float64) string { return strconv.FormatFloat(g, 'f', 1, 64) + " g" },
		"percent": func(a, b int) int {
			if b == 0 {
				return 0
			}
			return a * 100 / b
		},
	}
	root := template.New("").Funcs(funcs)
	partials, err := fs.Glob(assets.Templates, "templates/_*.html")
	if err != nil {
		return err
	}
	if root, err = root.ParseFS(assets.Templates, partials...); err != nil {
		return err
	}
	files, err := fs.Glob(assets.Templates, "templates/[a-z]*.html")
	if err != nil {
		return err
	}
	s.pages = map[string]*template.Template{}
	for _, f := range files {
		t, err := root.Clone()
		if err != nil {
			return err
		}
		if t, err = t.ParseFS(assets.Templates, f); err != nil {
			return err
		}
		s.pages[strings.TrimSuffix(path.Base(f), ".html")] = t
	}
	return nil
}

func dict(v ...any) map[string]any {
	m := map[string]any{}
	for i := 0; i+1 < len(v); i += 2 {
		m[fmt.Sprint(v[i])] = v[i+1]
	}
	return m
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return commas(int64(n)) + " " + many
}

func commas(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// show writes a stored value as people read it.
func show(key, v, currency string) string {
	f, _ := fields.Get(key)
	if v == "" {
		return ""
	}
	switch f.Kind {
	case fields.Status:
		return fields.StatusLabel(v)
	case fields.Money:
		n, _ := strconv.ParseInt(v, 10, 64)
		return money(n, currency)
	case fields.Date:
		return date(v)
	case fields.Num:
		v = fields.FormatNumber(v)
	case fields.Int:
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			if key == "year" && n < 0 {
				return strconv.FormatInt(-n, 10) + " BC"
			}
			if key == "mintage" || key == "quantity" {
				v = commas(n)
			}
		}
	}
	switch f.Unit {
	case "":
		return v
	case "‰", "°":
		return v + f.Unit
	}
	return v + " " + f.Unit
}

func money(n int64, currency string) string {
	sign := map[string]string{"GBP": "£", "EUR": "€", "USD": "$", "JPY": "¥"}[currency]
	s := fields.FormatMoney(n)
	whole, rest, _ := strings.Cut(s, ".")
	if w, err := strconv.ParseInt(whole, 10, 64); err == nil && w != 0 {
		whole = commas(w)
	}
	s = whole + "." + rest
	if sign == "" && currency != "" {
		return s + " " + currency
	}
	if rest, ok := strings.CutPrefix(s, "-"); ok {
		return "-" + sign + rest
	}
	return sign + s
}

func date(v string) string {
	if t, err := time.Parse(time.DateOnly, v); err == nil {
		return t.Format("2 January 2006")
	}
	return v
}

func day(unix int64) string { return time.Unix(unix, 0).Format("2 January 2006") }

// size is the class that draws a coin to scale. Without a diameter it is taken to be 22 mm.
func size(c store.Coin) string {
	for _, k := range []string{"actual_diameter", "diameter", "width"} {
		if n, err := strconv.ParseFloat(c.V(k), 64); err == nil && n > 0 {
			return "mm-" + strconv.Itoa(int(math.Round(math.Min(math.Max(n, 5), 100))))
		}
	}
	return "mm-22"
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
