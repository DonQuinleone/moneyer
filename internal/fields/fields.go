// Package fields is the single list of what Moneyer records about a coin.
// The schema, forms, filters, import and export are all derived from it.
package fields

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

type Kind int

const (
	Text Kind = iota
	Long
	Int
	Num
	Money
	Date
	Status
)

type Field struct {
	Key   string
	Label string
	Group string
	Kind  Kind
	// Shared fields can be set once on a set; a piece that leaves one blank inherits it.
	Shared bool
	// Private fields are hidden from people a collection is shared with, unless allowed.
	Private bool
	Facet   bool
	Unit    string
	// ON is the column in an OpenNumismat file.
	ON string
}

type Group struct{ Key, Label string }

var Groups = []Group{
	{"main", "Coin"},
	{"state", "Condition and storage"},
	{"technical", "Technical"},
	{"catalogue", "Catalogue and value"},
	{"design", "Design"},
	{"variety", "Varieties"},
	{"provenance", "Provenance"},
	{"notes", "Notes"},
}

var All = []Field{
	{Key: "title", Label: "Name", Group: "main", ON: "title"},
	{Key: "country", Label: "Country", Group: "main", Shared: true, Facet: true, ON: "country"},
	{Key: "value", Label: "Value", Group: "main", Kind: Num, ON: "value"},
	{Key: "unit", Label: "Unit", Group: "main", Facet: true, ON: "unit"},
	{Key: "year", Label: "Year", Group: "main", Kind: Int, Shared: true, ON: "year"},
	{Key: "year_on_coin", Label: "Year on coin", Group: "main", ON: "native_year"},
	{Key: "ruler", Label: "Ruler", Group: "main", Shared: true, Facet: true, ON: "ruler"},
	{Key: "mint", Label: "Mint", Group: "main", Shared: true, Facet: true, ON: "mint"},
	{Key: "mint_mark", Label: "Mint mark", Group: "main", ON: "mintmark"},
	{Key: "series", Label: "Series", Group: "main", Shared: true, Facet: true, ON: "series"},
	{Key: "subject", Label: "Subject", Group: "main", ON: "subjectshort"},
	{Key: "type", Label: "Type", Group: "main", Shared: true, Facet: true, ON: "type"},
	{Key: "category", Label: "Category", Group: "main", Shared: true, Facet: true, ON: "category"},
	{Key: "region", Label: "Region", Group: "main", Shared: true, Facet: true, ON: "region"},
	{Key: "period", Label: "Period", Group: "main", Shared: true, Facet: true, ON: "period"},
	{Key: "authority", Label: "Issuing authority", Group: "main", Shared: true, ON: "emitent"},

	{Key: "status", Label: "Status", Group: "state", Kind: Status, Facet: true, ON: "status"},
	{Key: "quantity", Label: "Quantity", Group: "state", Kind: Int, ON: "quantity"},
	{Key: "grade", Label: "Grade", Group: "state", Facet: true, ON: "grade"},
	{Key: "grader", Label: "Graded by", Group: "state", Facet: true, ON: "grader"},
	{Key: "certificate", Label: "Certificate number", Group: "state"},
	{Key: "quality", Label: "Strike", Group: "state", Facet: true, ON: "quality"},
	{Key: "surface", Label: "Surface", Group: "state", ON: "condition"},
	{Key: "defect", Label: "Defects", Group: "state", ON: "defect"},
	{Key: "rating", Label: "Rating", Group: "state", ON: "rating"},
	{Key: "storage", Label: "Storage", Group: "state", Shared: true, Private: true, Facet: true, ON: "storage"},
	{Key: "barcode", Label: "Barcode", Group: "state", ON: "barcode"},

	{Key: "material", Label: "Material", Group: "technical", Shared: true, Facet: true, ON: "material"},
	{Key: "fineness", Label: "Fineness", Group: "technical", Kind: Num, Shared: true, Unit: "‰", ON: "fineness"},
	{Key: "material2", Label: "Second material", Group: "technical", ON: "material2"},
	{Key: "composition", Label: "Composition", Group: "technical", ON: "composition"},
	{Key: "weight", Label: "Weight", Group: "technical", Kind: Num, Unit: "g", ON: "weight"},
	{Key: "diameter", Label: "Diameter", Group: "technical", Kind: Num, Unit: "mm", ON: "diameter"},
	{Key: "thickness", Label: "Thickness", Group: "technical", Kind: Num, Unit: "mm", ON: "thickness"},
	{Key: "actual_weight", Label: "Measured weight", Group: "technical", Kind: Num, Unit: "g", ON: "real_weight"},
	{Key: "actual_diameter", Label: "Measured diameter", Group: "technical", Kind: Num, Unit: "mm", ON: "real_diameter"},
	{Key: "width", Label: "Width", Group: "technical", Kind: Num, Unit: "mm", ON: "width"},
	{Key: "height", Label: "Height", Group: "technical", Kind: Num, Unit: "mm", ON: "height"},
	{Key: "shape", Label: "Shape", Group: "technical", ON: "shape"},
	{Key: "edge", Label: "Edge", Group: "technical", ON: "edge"},
	{Key: "edge_label", Label: "Edge lettering", Group: "technical", ON: "edgelabel"},
	{Key: "alignment", Label: "Alignment", Group: "technical", ON: "obvrev"},
	{Key: "axis", Label: "Die axis", Group: "technical", Kind: Int, Unit: "°", ON: "axis"},
	{Key: "technique", Label: "Technique", Group: "technical", ON: "technique"},
	{Key: "format", Label: "Format", Group: "technical", ON: "format"},

	{Key: "numista", Label: "Numista N#", Group: "catalogue", Kind: Int},
	{Key: "catalogue1", Label: "KM#", Group: "catalogue", ON: "catalognum1"},
	{Key: "catalogue2", Label: "Spink", Group: "catalogue", ON: "catalognum2"},
	{Key: "catalogue3", Label: "Third catalogue", Group: "catalogue", ON: "catalognum3"},
	{Key: "catalogue4", Label: "Fourth catalogue", Group: "catalogue", ON: "catalognum4"},
	{Key: "rarity", Label: "Rarity", Group: "catalogue", Facet: true, ON: "rarity"},
	{Key: "mintage", Label: "Mintage", Group: "catalogue", Kind: Int, ON: "mintage"},
	{Key: "issue_date", Label: "Issued", Group: "catalogue", Kind: Date, ON: "issuedate"},
	{Key: "issue_period", Label: "Years issued", Group: "catalogue", ON: "dateemis"},
	{Key: "value_f", Label: "Value in fine", Group: "catalogue", Kind: Money, Private: true, ON: "price1"},
	{Key: "value_vf", Label: "Value in very fine", Group: "catalogue", Kind: Money, Private: true, ON: "price2"},
	{Key: "value_xf", Label: "Value in extremely fine", Group: "catalogue", Kind: Money, Private: true, ON: "price3"},
	{Key: "value_unc", Label: "Value uncirculated", Group: "catalogue", Kind: Money, Private: true, ON: "price4"},

	{Key: "obverse_design", Label: "Obverse", Group: "design", Kind: Long, ON: "obversedesign"},
	{Key: "obverse_legend", Label: "Obverse legend", Group: "design", Kind: Long},
	{Key: "obverse_designer", Label: "Obverse designer", Group: "design", ON: "obversedesigner"},
	{Key: "obverse_engraver", Label: "Obverse engraver", Group: "design", ON: "obverseengraver"},
	{Key: "obverse_colour", Label: "Obverse colour", Group: "design", ON: "obversecolor"},
	{Key: "reverse_design", Label: "Reverse", Group: "design", Kind: Long, ON: "reversedesign"},
	{Key: "reverse_legend", Label: "Reverse legend", Group: "design", Kind: Long},
	{Key: "reverse_designer", Label: "Reverse designer", Group: "design", ON: "reversedesigner"},
	{Key: "reverse_engraver", Label: "Reverse engraver", Group: "design", ON: "reverseengraver"},
	{Key: "reverse_colour", Label: "Reverse colour", Group: "design", ON: "reversecolor"},
	{Key: "commemorates", Label: "Commemorates", Group: "design", Kind: Long, ON: "subject"},
	{Key: "signature", Label: "Signature", Group: "design", ON: "signature"},
	{Key: "signature_type", Label: "Signature type", Group: "design", ON: "signaturetype"},

	{Key: "variety", Label: "Variety", Group: "variety", ON: "variety"},
	{Key: "variety_note", Label: "Variety description", Group: "variety", Kind: Long, ON: "varietydesc"},
	{Key: "obverse_die", Label: "Obverse die", Group: "variety", ON: "obversevar"},
	{Key: "reverse_die", Label: "Reverse die", Group: "variety", ON: "reversevar"},
	{Key: "edge_variety", Label: "Edge variety", Group: "variety", ON: "edgevar"},
	{Key: "modification", Label: "Modification", Group: "variety", ON: "modification"},

	{Key: "provenance", Label: "Previous owners", Group: "provenance", Kind: Long, Private: true},
	{Key: "found_at", Label: "Found at", Group: "provenance", Private: true, ON: "address"},
	{Key: "latitude", Label: "Latitude", Group: "provenance", Kind: Num, Private: true, ON: "latitude"},
	{Key: "longitude", Label: "Longitude", Group: "provenance", Kind: Num, Private: true, ON: "longitude"},
	{Key: "seat", Label: "Seat", Group: "provenance", ON: "seat"},

	{Key: "features", Label: "Features", Group: "notes", Kind: Long, ON: "features"},
	{Key: "note", Label: "Note", Group: "notes", Kind: Long, ON: "note"},
	{Key: "url", Label: "Web address", Group: "notes", ON: "url"},
}

// SetOwn are the fields a set has besides the shared ones.
var SetOwn = []Field{
	{Key: "title", Label: "Name", Group: "main"},
	{Key: "case_note", Label: "Case", Group: "state"},
	{Key: "certificate", Label: "Certificate number", Group: "state"},
	{Key: "note", Label: "Note", Group: "notes", Kind: Long},
}

var byKey = map[string]Field{}
var Shared []Field

func init() {
	for _, f := range All {
		byKey[f.Key] = f
		if f.Shared {
			Shared = append(Shared, f)
		}
	}
}

func Get(key string) (Field, bool) { f, ok := byKey[key]; return f, ok }

// ForSet lists every field a set can hold.
func ForSet() []Field { return append(append([]Field{}, SetOwn...), Shared...) }

// Option is a stored value and the words shown for it.
type Option struct{ Value, Label string }

// Statuses keeps OpenNumismat's codes, so that import and export lose nothing.
var Statuses = []Option{
	{"owned", "Owned"}, {"wish", "Wanted"}, {"ordered", "Ordered"}, {"bidding", "Bidding"},
	{"missing", "Missing"}, {"sale", "For sale"}, {"sold", "Sold"}, {"duplicate", "Duplicate"},
	{"replacement", "To replace"}, {"pass", "Passed"}, {"demo", "Example"},
}

func StatusLabel(code string) string {
	for _, s := range Statuses {
		if s.Value == code {
			return s.Label
		}
	}
	return code
}

// Held says whether a coin with this status is in the owner's hands.
func Held(status string) bool {
	switch status {
	case "owned", "duplicate", "replacement", "sale":
		return true
	}
	return false
}

var ErrInvalid = errors.New("invalid value")

// Normalise checks a value as typed and returns it in stored form. Money is stored in
// hundredths; an empty string means nothing is recorded.
func (f Field) Normalise(s string) (string, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if s == "" {
		return "", nil
	}
	bad := func(want string) error { return fmt.Errorf("%s: %w: %s", f.Label, ErrInvalid, want) }
	switch f.Kind {
	case Int:
		n, err := strconv.ParseInt(strings.ReplaceAll(s, ",", ""), 10, 64)
		if err != nil {
			return "", bad("enter a whole number")
		}
		return strconv.FormatInt(n, 10), nil
	case Num:
		n, err := parseNumber(s)
		if err != nil {
			return "", bad("enter a number")
		}
		return strconv.FormatFloat(n, 'f', -1, 64), nil
	case Money:
		n, err := ParseMoney(s)
		if err != nil {
			return "", bad("enter an amount, such as 12.50")
		}
		return strconv.FormatInt(n, 10), nil
	case Date:
		if _, err := time.Parse(time.DateOnly, s); err != nil {
			return "", bad("enter a date")
		}
	case Status:
		for _, o := range Statuses {
			if o.Value == s {
				return s, nil
			}
		}
		return "", bad("choose a status")
	}
	return s, nil
}

var fractions = map[float64]string{0.5: "½", 0.25: "¼", 0.75: "¾", 0.125: "⅛"}

func parseNumber(s string) (float64, error) {
	for v, g := range fractions {
		if rest, ok := strings.CutSuffix(s, g); ok {
			if rest == "" {
				return v, nil
			}
			whole, err := strconv.ParseFloat(strings.TrimSpace(rest), 64)
			return whole + v, err
		}
	}
	whole := 0.0
	if a, b, ok := strings.Cut(s, " "); ok && strings.Contains(b, "/") {
		w, err := strconv.ParseFloat(a, 64)
		if err != nil {
			return 0, err
		}
		whole, s = w, b
	}
	if a, b, ok := strings.Cut(s, "/"); ok {
		x, err1 := strconv.ParseFloat(strings.TrimSpace(a), 64)
		y, err2 := strconv.ParseFloat(strings.TrimSpace(b), 64)
		if err1 != nil || err2 != nil || y == 0 {
			return 0, ErrInvalid
		}
		return whole + x/y, nil
	}
	if strings.Count(s, ",") == 1 && !strings.Contains(s, ".") && len(s)-strings.Index(s, ",") != 4 {
		s = strings.Replace(s, ",", ".", 1)
	}
	n, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", ""), 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, ErrInvalid
	}
	return n, nil
}

// ParseMoney reads an amount, with or without a currency sign, into hundredths.
func ParseMoney(s string) (int64, error) {
	s = strings.TrimSpace(strings.Trim(strings.TrimSpace(s), "£$€¥"))
	n, err := parseNumber(s)
	if err != nil || math.Abs(n) > 1e13 {
		return 0, ErrInvalid
	}
	return int64(math.Round(n * 100)), nil
}

// FormatMoney writes hundredths without a currency sign, as an input shows it.
func FormatMoney(n int64) string {
	sign := ""
	if n < 0 {
		sign, n = "-", -n
	}
	return fmt.Sprintf("%s%d.%02d", sign, n/100, n%100)
}

// Input is how a stored value appears in a form.
func (f Field) Input(v string) string {
	if v == "" {
		return ""
	}
	switch f.Kind {
	case Money:
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return v
		}
		return FormatMoney(n)
	case Num:
		return FormatNumber(v)
	}
	return v
}

// FormatNumber drops trailing zeros and writes common fractions as such.
func FormatNumber(v string) string {
	n, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return v
	}
	whole, frac := math.Modf(n)
	if g, ok := fractions[frac]; ok && n > 0 && whole < 100 {
		if whole == 0 {
			return g
		}
		if frac == 0.5 && whole > 9 {
			return strconv.FormatFloat(n, 'f', -1, 64)
		}
	}
	return strconv.FormatFloat(math.Round(n*10000)/10000, 'f', -1, 64)
}
