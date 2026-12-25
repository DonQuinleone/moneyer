package recognise

import (
	"context"
	"testing"

	"moneyer/internal/numista"
)

func result(id int, title, country string, from, to int) numista.Result {
	r := numista.Result{ID: id, Title: title, MinYear: from, MaxYear: to}
	r.Issuer.Name = country
	return r
}

func TestCandidates(t *testing.T) {
	r, err := Parse(`{"is_coin":true,"country":"England","year":1671,"year_on_coin":"1671","value":"4","unit":"Pence","guesses":[
		{"title":"3 Pence - Charles II","country":"England","search":"3 pence charles","confidence":30},
		{"title":"4 Pence - Charles II","country":"England","search":"4 pence charles","confidence":80}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if v := r.Values(); v["value"] != "4" || v["year"] != "1671" || v["year_on_coin"] != "" || len(v) != 4 {
		t.Errorf("values are %v", v)
	}
	search := func(_ context.Context, words, year string, _ int) ([]numista.Result, int, error) {
		if words == "3 pence charles" {
			return []numista.Result{result(3, "3 Pence", "England (United Kingdom)", 1670, 1684)}, 1, nil
		}
		return []numista.Result{result(9, "4 Pence", "Ireland", 1670, 1684), result(4, "4 Pence", "England (United Kingdom)", 1670, 1684), result(5, "4 Pence", "England (United Kingdom)", 1762, 1770)}, 3, nil
	}
	c, err := r.Candidates(t.Context(), search)
	if err != nil {
		t.Fatal(err)
	}
	if c[0].ID != 4 || c[0].Match != Best || c[len(c)-1].Match == Best {
		t.Errorf("ranked %+v", c)
	}
	// With the date unread, two types that fit equally well are both only possible.
	r.Year = 0
	r.Guesses = r.Guesses[:1]
	r.Guesses[0].Confidence = 60
	if c, _ = r.Candidates(t.Context(), search); c[0].Match != Possible || c[1].Match != Possible {
		t.Errorf("an unclear coin gives %+v", c)
	}
	// A failed search still offers what was read.
	c, err = r.Candidates(t.Context(), func(context.Context, string, string, int) ([]numista.Result, int, error) {
		return nil, 0, numista.ErrQuota
	})
	if err == nil || len(c) != 1 || c[0].ID != 0 || c[0].Title != "4 Pence - Charles II" {
		t.Errorf("without a catalogue: %+v %v", c, err)
	}
}
