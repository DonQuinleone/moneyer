package store

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"

	"moneyer/internal/fields"
)

// Money is an amount in hundredths of one currency.
type Money struct {
	Currency string
	Amount   int64
}

type Statistics struct {
	Coins, Pieces, Types, Sets, CompleteSets, Countries, Wanted int
	OldestYear, NewestYear                                      int
	Spent, Earned                                               []Money
	// Estimated is what the coins in hand are worth at their recorded grade, and Valued how
	// many of them it covers.
	Estimated int64
	Valued    int
	Breakdown map[string][]Count
	Centuries []Count
	SpentYear []Spend
	Bullion   []Bullion
}

type Spend struct {
	Year string
	Money
	N int
}

// Bullion is the fine weight held in one metal, in grams.
type Bullion struct {
	Metal string
	Grams float64
	Coins int
}

// Worth is the recorded value nearest to the coin's grade.
func (c Coin) Worth() (int64, bool) {
	g := strings.ToUpper(strings.TrimSpace(c.V("grade")))
	col := ""
	for _, r := range []struct{ prefix, col string }{
		{"UNC", "value_unc"}, {"UNZ", "value_unc"}, {"BU", "value_unc"}, {"MS", "value_unc"}, {"PR", "value_unc"}, {"PF", "value_unc"}, {"FDC", "value_unc"},
		{"AU", "value_xf"}, {"AUNC", "value_xf"}, {"XF", "value_xf"}, {"EF", "value_xf"}, {"GEF", "value_xf"},
		{"VF", "value_vf"}, {"GVF", "value_vf"}, {"NEF", "value_vf"}, {"F", "value_f"}, {"GF", "value_f"}, {"NVF", "value_f"},
	} {
		if strings.HasPrefix(g, r.prefix) {
			col = r.col
			break
		}
	}
	n, err := strconv.ParseInt(c.V(col), 10, 64)
	return n, err == nil
}

func (c Coin) count() int {
	if n, err := strconv.Atoi(c.V("quantity")); err == nil && n > 0 {
		return n
	}
	return 1
}

func (c Coin) held() bool { st := c.V("status"); return st == "" || fields.Held(st) }

func sorted(m map[string]int) []Count {
	out := make([]Count, 0, len(m))
	for v, n := range m {
		out = append(out, Count{v, n})
	}
	slices.SortFunc(out, func(a, b Count) int { return cmp.Or(cmp.Compare(b.N, a.N), strings.Compare(a.Value, b.Value)) })
	return out
}

func amounts(m map[string]int64) []Money {
	var out []Money
	for _, c := range slices.Sorted(maps.Keys(m)) {
		out = append(out, Money{c, m[c]})
	}
	return out
}

// Summarise works out statistics for coins and sets that have already been read.
func Summarise(coins []Coin, sets []Set, breakdown []string) Statistics {
	st := Statistics{Sets: len(sets), Breakdown: map[string][]Count{}}
	by := map[string]map[string]int{}
	for _, k := range breakdown {
		by[k] = map[string]int{}
	}
	types, countries, centuries := map[string]bool{}, map[string]bool{}, map[int]int{}
	spent, earned := map[string]int64{}, map[string]int64{}
	years := map[[2]string]*Spend{}
	bullion := map[string]*Bullion{}
	trade := func(list []Trade) {
		for _, t := range list {
			paid := t.Paid()
			if paid == 0 {
				continue
			}
			if t.Action == "sell" {
				earned[t.Currency] += paid
				continue
			}
			if t.Action != "buy" {
				continue
			}
			spent[t.Currency] += paid
			if len(t.Date) >= 4 {
				k := [2]string{t.Date[:4], t.Currency}
				if years[k] == nil {
					years[k] = &Spend{Year: t.Date[:4], Money: Money{Currency: t.Currency}}
				}
				years[k].Amount += paid
				years[k].N++
			}
		}
	}
	for _, c := range coins {
		trade(c.Trades)
		if s := c.V("status"); s == "wish" || s == "missing" {
			st.Wanted++
		}
		for k := range by {
			if k == "status" {
				by[k][c.V(k)]++
			}
		}
		if !c.held() {
			continue
		}
		n := c.count()
		st.Coins++
		st.Pieces += n
		types[strings.ToLower(strings.Join([]string{c.V("numista"), c.V("country"), c.V("value"), c.V("unit"), c.V("series"), c.V("type")}, "|"))] = true
		if v := c.V("country"); v != "" {
			countries[strings.ToLower(v)] = true
		}
		for k := range by {
			if k != "status" {
				by[k][c.V(k)]++
			}
		}
		if y, err := strconv.Atoi(c.V("year")); err == nil && y != 0 {
			if st.OldestYear == 0 || y < st.OldestYear {
				st.OldestYear = y
			}
			if st.NewestYear == 0 || y > st.NewestYear {
				st.NewestYear = y
			}
			centuries[century(y)]++
		}
		if w, ok := c.Worth(); ok {
			st.Estimated += w * int64(n)
			st.Valued++
		}
		metal := strings.ToLower(c.V("material"))
		weight, err1 := strconv.ParseFloat(cmp.Or(c.V("actual_weight"), c.V("weight")), 64)
		fine, err2 := strconv.ParseFloat(c.V("fineness"), 64)
		if err1 == nil && err2 == nil && fine > 0 {
			if fine > 1 {
				fine /= 1000
			}
			for _, m := range []string{"Gold", "Silver", "Platinum", "Palladium"} {
				if strings.Contains(metal, strings.ToLower(m)) {
					if bullion[m] == nil {
						bullion[m] = &Bullion{Metal: m}
					}
					bullion[m].Grams += weight * fine * float64(n)
					bullion[m].Coins += n
					break
				}
			}
		}
	}
	for _, x := range sets {
		trade(x.Trades)
		if len(x.Pieces) > 0 && x.Have() == len(x.Pieces) {
			st.CompleteSets++
		}
	}
	st.Types, st.Countries = len(types), len(countries)
	st.Spent, st.Earned = amounts(spent), amounts(earned)
	for k, m := range by {
		st.Breakdown[k] = sorted(m)
	}
	for _, c := range slices.Sorted(maps.Keys(centuries)) {
		st.Centuries = append(st.Centuries, Count{centuryName(c), centuries[c]})
	}
	for _, y := range years {
		st.SpentYear = append(st.SpentYear, *y)
	}
	slices.SortFunc(st.SpentYear, func(a, b Spend) int {
		return cmp.Or(strings.Compare(a.Year, b.Year), strings.Compare(a.Currency, b.Currency))
	})
	for _, m := range []string{"Gold", "Silver", "Platinum", "Palladium"} {
		if b := bullion[m]; b != nil {
			st.Bullion = append(st.Bullion, *b)
		}
	}
	return st
}

// century numbers centuries from 1 for AD 1 to 100, and from -1 for 1 to 100 BC.
func century(y int) int {
	if y > 0 {
		return (y-1)/100 + 1
	}
	return (y+1)/100 - 1
}

func centuryName(c int) string {
	n, suffix := c, ""
	if c < 0 {
		n, suffix = -c, " BC"
	}
	ord := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			ord = "st"
		case 2:
			ord = "nd"
		case 3:
			ord = "rd"
		}
	}
	return strconv.Itoa(n) + ord + " century" + suffix
}
