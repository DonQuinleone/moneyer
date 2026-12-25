package transfer

import (
	"bufio"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"moneyer/internal/fields"
	"moneyer/internal/store"
)

// WriteCSV writes one row for each coin, with the columns named as they are in the app.
func WriteCSV(w io.Writer, coins []store.Coin, list []fields.Field, trades bool) error {
	out := csv.NewWriter(w)
	head := []string{}
	for _, f := range list {
		head = append(head, f.Label)
	}
	head = append(head, "Set", "Tags")
	if trades {
		head = append(head, "Bought", "Paid", "Currency", "Bought from")
	}
	if err := out.Write(head); err != nil {
		return err
	}
	for _, c := range coins {
		line := []string{}
		for _, f := range list {
			v := c.V(f.Key)
			switch f.Kind {
			case fields.Num:
			case fields.Status:
				v = fields.StatusLabel(v)
			case fields.Text, fields.Long:
				v = safe(v)
			default:
				v = f.Input(v)
			}
			line = append(line, v)
		}
		line = append(line, safe(c.SetTitle), safe(strings.Join(c.Tags, "; ")))
		if trades {
			var t store.Trade
			for _, x := range c.Trades {
				if x.Action == "buy" {
					t = x
					break
				}
			}
			paid := ""
			if t.Paid() != 0 {
				paid = fields.FormatMoney(t.Paid())
			}
			line = append(line, safe(t.Date), paid, t.Currency, safe(t.Party))
		}
		if err := out.Write(line); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}

// safe stops a spreadsheet from taking text for a formula.
func safe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func openCSV(path string) (*Source, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || info.Size() > maxText {
		return nil, ErrBig
	}
	in := bufio.NewReader(f)
	if r, _, _ := in.ReadRune(); r != '\ufeff' {
		in.UnreadRune()
	}
	first, _ := in.Peek(4096)
	line, _, _ := strings.Cut(string(first), "\n")
	r := csv.NewReader(in)
	r.FieldsPerRecord, r.LazyQuotes = -1, true
	for _, sep := range []rune{';', '\t'} {
		if strings.Count(line, string(sep)) > strings.Count(line, string(r.Comma)) {
			r.Comma = sep
		}
	}
	head, err := r.Read()
	if err != nil {
		return nil, ErrFormat
	}
	columns := make([]string, len(head))
	known := 0
	for i, h := range head {
		h = strings.TrimSpace(h)
		columns[i] = "?" + h
		for _, f := range fields.All {
			if strings.EqualFold(h, f.Label) || strings.EqualFold(h, f.Key) {
				columns[i] = f.Key
			}
		}
		if k := map[string]string{"set": "+set", "tags": "+tags", "bought": "+date", "paid": "+paid", "currency": "+currency", "bought from": "+party"}[strings.ToLower(h)]; k != "" {
			columns[i] = k
		}
		if columns[i][0] != '?' {
			known++
		}
	}
	if known == 0 {
		return nil, errors.New("no column in this file has a name that Moneyer knows, such as Country, Year or Value")
	}
	src := &Source{Kind: "CSV", Photo: func(string) ([]byte, error) { return nil, os.ErrNotExist }}
	sets := map[string]int{}
	seen := map[string]int{}
	for n := 2; ; n++ {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		if n > maxCoins {
			return nil, ErrBig
		}
		c := store.Coin{Own: map[string]string{}}
		var t store.Trade
		var set string
		var spare []string
		for i, v := range rec {
			v = strings.TrimSpace(v)
			if i >= len(columns) || v == "" {
				continue
			}
			if len(v) > 1 && v[0] == '\'' && strings.ContainsRune("=+-@", rune(v[1])) {
				v = v[1:]
			}
			switch k := columns[i]; k {
			case "+set":
				set = v
			case "+tags":
				c.Tags = strings.Split(v, ";")
			case "+date":
				if t.Date = day(v); t.Date == "" {
					t.Note = "Date: " + v
				}
			case "+paid":
				t.Total, _ = fields.ParseMoney(v)
			case "+currency":
				t.Currency = currency(v)
			case "+party":
				t.Party = v
			default:
				f, ok := fields.Get(k)
				if ok && f.Kind == fields.Status {
					for _, o := range fields.Statuses {
						if strings.EqualFold(o.Label, v) {
							v = o.Value
						}
					}
				}
				n, err := f.Normalise(v)
				if !ok || err != nil {
					spare = append(spare, strings.TrimSpace(head[i])+": "+v)
					continue
				}
				c.Own[k] = n
			}
		}
		if len(c.Own) == 0 {
			continue
		}
		if len(spare) > 0 {
			c.Own["note"] = strings.TrimSpace(c.Own["note"] + "\n" + strings.Join(spare, "\n"))
		}
		if t != (store.Trade{}) {
			t.Action = "buy"
			c.Trades = []store.Trade{t}
		}
		// The same line twice is two coins, but the same file twice is not.
		sum := sha256.Sum256([]byte(strings.Join(rec, "\x1f")))
		id := hex.EncodeToString(sum[:12])
		seen[id]++
		c.SourceKey = fmt.Sprintf("csv:%s:%d", id, seen[id])
		if set == "" {
			src.Coins = append(src.Coins, c)
			continue
		}
		i, ok := sets[set]
		if !ok {
			i = len(src.Sets)
			sets[set] = i
			src.Sets = append(src.Sets, store.Set{Values: map[string]string{"title": set}, SourceKey: "csv-set:" + set})
		}
		src.Sets[i].Pieces = append(src.Sets[i].Pieces, c)
	}
	return src, nil
}
