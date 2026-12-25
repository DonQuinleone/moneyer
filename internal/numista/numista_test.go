package numista

import (
	"encoding/json"
	"testing"
)

func TestValues(t *testing.T) {
	var x Type
	if err := json.Unmarshal([]byte(`{"id":99700,"url":"https://en.numista.com/99700","title":"5 Cents - Victoria","issuer":{"code":"canada","name":"Canada"},
		"min_year":1858,"max_year":1901,"value":{"text":"5 Cents","numeric_value":0.05,"currency":{"id":1,"name":"Dollar","full_name":"Dollar (1858-date)"}},
		"ruler":[{"id":1,"name":"Victoria","group":{"id":2,"name":"House of Hanover"}}],"composition":{"text":"Silver (.925) (copper .075)"},"weight":1.16,"size":15.5,
		"orientation":"coin","obverse":{"engravers":["Leonard Charles Wyon"],"description":"Head &amp; <i>date</i>","lettering":"VICTORIA DEI GRATIA REGINA. CANADA"},
		"edge":{"description":"Reeded"},"mints":[{"id":1,"name":"Heaton"},{"id":2,"name":"Royal Mint"}],
		"references":[{"catalogue":{"id":3,"code":"KM"},"number":"2"},{"catalogue":{"id":4,"code":"Schön"},"number":"2"}]}`), &x); err != nil {
		t.Fatal(err)
	}
	v := x.Values(&Issue{Year: 1898, GregorianYear: 1898, MintLetter: "H", Mintage: 580717})
	for k, want := range map[string]string{"country": "Canada", "value": "0.05", "unit": "Cents", "material": "Silver", "fineness": "925", "year": "1898", "mint_mark": "H", "mintage": "580717",
		"catalogue1": "2", "catalogue3": "Schön# 2", "obverse_design": "Head & date", "alignment": "Coin ↑↓", "diameter": "15.5", "mint": "", "numista": "99700", "issue_period": "1858–1901"} {
		if v[k] != want {
			t.Errorf("%s is %q, want %q", k, v[k], want)
		}
	}
}
