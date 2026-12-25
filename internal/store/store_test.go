package store

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"moneyer/internal/fields"
)

// each runs a test on SQLite, and on every server named in MONEYER_TEST_DATABASES.
func each(t *testing.T, fn func(*testing.T, *Store)) {
	urls := []string{"sqlite:" + filepath.Join(t.TempDir(), "a b", "moneyer.db")}
	urls = append(urls, strings.Fields(os.Getenv("MONEYER_TEST_DATABASES"))...)
	for _, dsn := range urls {
		scheme, _, _ := strings.Cut(dsn, ":")
		t.Run(scheme, func(t *testing.T) {
			if scheme != "sqlite" {
				dsn = fresh(t, dsn)
			}
			s, err := Open(t.Context(), dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			fn(t, s)
		})
	}
}

// fresh makes an empty database on a server for one test.
func fresh(t *testing.T, dsn string) string {
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	driver, addr := "pgx", dsn
	if strings.HasPrefix(dsn, "m") {
		cfg, err := mariaConfig(dsn)
		if err != nil {
			t.Fatal(err)
		}
		driver, addr = "mysql", cfg.FormatDSN()
	}
	db, err := sql.Open(driver, addr)
	if err != nil {
		t.Fatal(err)
	}
	name := "t" + strings.ReplaceAll(newID(), "-", "")
	if _, err := db.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec("DROP DATABASE " + name); db.Close() })
	u.Path = "/" + name
	return u.String()
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func person(t *testing.T, s *Store, name string) (User, Viewer) {
	t.Helper()
	u := must[User](t)(s.CreateUser(t.Context(), User{Username: name, Active: true, Source: "local"}))
	c := must[[]Collection](t)(s.Collections(t.Context(), u.ID))
	return u, must[Viewer](t)(s.View(t.Context(), u.ID, c[0].ID))
}

func maundy() Set {
	x := Set{Values: map[string]string{"title": "1671 Maundy set", "country": "England", "year": "1671", "ruler": "Charles II", "material": "Silver", "storage": "Cabinet 2"}}
	for _, p := range [][2]string{{"4", "Fourpence"}, {"3", "Threepence"}, {"2", "Twopence"}, {"1", "Penny"}} {
		x.Pieces = append(x.Pieces, Coin{Own: map[string]string{"title": p[1], "value": p[0], "unit": "Penny", "status": "owned"}})
	}
	x.Trades = []Trade{{Action: "buy", Date: "2024-03-01", Total: 42500, Currency: "GBP", Party: "Example Coins"}}
	return x
}

func TestSets(t *testing.T) {
	each(t, func(t *testing.T, s *Store) {
		ctx := t.Context()
		_, v := person(t, s, "Alex")
		x := maundy()
		x.Pieces[3].Own["material"] = "Billon"
		if err := s.SaveSet(ctx, v, &x); err != nil {
			t.Fatal(err)
		}
		got := must[Set](t)(s.Set(ctx, v, x.ID))
		if len(got.Pieces) != 4 || got.Have() != 4 || got.Trades[0].Total != 42500 {
			t.Fatalf("set came back as %+v", got)
		}
		for i, want := range []string{"Silver", "Silver", "Silver", "Billon"} {
			if p := got.Pieces[i]; p.V("material") != want || p.V("year") != "1671" || p.V("ruler") != "Charles II" {
				t.Errorf("piece %d shows %v", i, p.Values)
			}
		}
		penny := must[Coin](t)(s.Coin(ctx, v, got.Pieces[3].ID))
		if penny.Own["year"] != "" || penny.Own["material"] != "Billon" || penny.SetTitle != "1671 Maundy set" {
			t.Errorf("penny's own values are %v", penny.Own)
		}
		// Filters see what a piece inherits, and the set takes one place in the list.
		l := must[Listing](t)(s.List(ctx, v, Filter{Facets: map[string][]string{"material": {"Silver"}}}, Order{}, true, 0, 10))
		if l.Total != 1 || l.Coins != 3 || l.Items[0].Set == nil || l.Items[0].Matches != 3 {
			t.Errorf("silver listing is %+v", l)
		}
		if err := s.Ungroup(ctx, v, x.ID); err != nil {
			t.Fatal(err)
		}
		penny = must[Coin](t)(s.Coin(ctx, v, penny.ID))
		if penny.SetID != "" || penny.Own["year"] != "1671" || penny.Own["storage"] != "Cabinet 2" {
			t.Errorf("after ungrouping the penny holds %v", penny.Own)
		}
		var ids []string
		for _, p := range got.Pieces {
			ids = append(ids, p.ID)
		}
		id := must[string](t)(s.GroupCoins(ctx, v, "Again", ids))
		again := must[Set](t)(s.Set(ctx, v, id))
		if again.V("year") != "1671" || again.V("material") != "" || again.Pieces[0].V("material") != "Silver" || len(again.Pieces) != 4 {
			t.Errorf("regrouped set is %v", again.Values)
		}
		if p := must[Coin](t)(s.Coin(ctx, v, ids[0])); p.Own["year"] != "" || p.V("year") != "1671" {
			t.Errorf("regrouped piece holds %v", p.Own)
		}
		// Removing a set removes its pieces from sight, and restoring brings them back.
		if err := s.Remove(ctx, v, nil, []string{id}); err != nil {
			t.Fatal(err)
		}
		if l := must[Listing](t)(s.List(ctx, v, Filter{}, Order{}, true, 0, 10)); l.Total != 0 {
			t.Errorf("a removed set is still listed: %+v", l)
		}
		if l := must[Listing](t)(s.List(ctx, v, Filter{Deleted: true}, Order{}, true, 0, 10)); l.Total != 1 {
			t.Errorf("the bin lists %d", l.Total)
		}
		if err := s.Restore(ctx, v, nil, []string{id}); err != nil {
			t.Fatal(err)
		}
		if l := must[Listing](t)(s.List(ctx, v, Filter{}, Order{}, false, 0, 10)); l.Total != 4 {
			t.Errorf("restored %d of 4", l.Total)
		}
		must[any](t)(nil, s.Remove(ctx, v, nil, []string{id}))
		must[any](t)(nil, s.Purge(ctx, now()+1))
		if _, err := s.Set(ctx, v, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("purged set: %v", err)
		}
		if _, err := s.Coin(ctx, v, ids[0]); !errors.Is(err, ErrNotFound) {
			t.Errorf("purged piece: %v", err)
		}
	})
}

func TestSearch(t *testing.T) {
	each(t, func(t *testing.T, s *Store) {
		ctx := t.Context()
		_, v := person(t, s, "alex")
		for _, own := range []map[string]string{
			{"title": "Österreich 5 Kronen", "country": "Austria", "year": "1909", "value": "5", "weight": "24", "grade": "VF", "value_vf": "4500", "status": "owned", "fineness": "900", "material": "Silver"},
			{"title": "100% real_coin", "country": "Austria", "year": "1980", "value": "1000000", "status": "wish"},
			{"title": "Sovereign", "country": "United Kingdom", "year": "1911", "value": "0.5", "status": "sold"},
		} {
			c := Coin{Own: own, Tags: []string{"Tag " + own["year"], "tag " + own["year"]}}
			if err := s.SaveCoin(ctx, v, &c); err != nil {
				t.Fatal(err)
			}
		}
		for text, want := range map[string]int{"österreich": 1, "ÖSTERREICH kronen": 1, "100%": 1, "l_c": 1, "0_r": 0, "1911": 1, "tag": 3, "AUSTRIA": 2, "': --": 0} {
			if l := must[Listing](t)(s.List(ctx, v, Filter{Text: text}, Order{}, false, 0, 0)); l.Total != want {
				t.Errorf("%q found %d, want %d", text, l.Total, want)
			}
		}
		l := must[Listing](t)(s.List(ctx, v, Filter{YearFrom: "1910", YearTo: "1990"}, Order{Key: "year", Desc: true}, false, 0, 1))
		if l.Total != 2 || len(l.Items) != 1 || l.Items[0].Coin.V("year") != "1980" || l.Items[0].Coin.V("value") != "1000000" {
			t.Errorf("years: %+v", l)
		}
		facet := must[[]Count](t)(s.Facet(ctx, v, Filter{Facets: map[string][]string{"country": {"Austria"}}}, "country"))
		if len(facet) != 2 || facet[0] != (Count{"Austria", 2}) {
			t.Errorf("countries: %v", facet)
		}
		if n := must[[]Count](t)(s.Facet(ctx, v, Filter{}, "tag")); len(n) != 3 {
			t.Errorf("tags: %v", n)
		}
		if l := must[Listing](t)(s.List(ctx, v, Filter{Facets: map[string][]string{"material": {""}}}, Order{Key: "material"}, false, 0, 0)); l.Total != 2 {
			t.Errorf("no material: %d", l.Total)
		}
		if k := must[[]string](t)(s.Known(ctx, v, "country", "aus", 5)); !slices.Equal(k, []string{"Austria"}) {
			t.Errorf("suggestions: %v", k)
		}
		all := must[[]Coin](t)(s.Coins(ctx, v, Filter{}, Order{Key: "year"}))
		prev, next, err := s.Neighbours(ctx, v, Filter{}, Order{Key: "year"}, all[1].ID)
		if err != nil || prev != all[0].ID || next != all[2].ID {
			t.Errorf("neighbours: %v %v %v", prev, next, err)
		}
		st := Summarise(all, nil, []string{"country"})
		if st.Coins != 1 || st.Wanted != 1 || st.Estimated != 4500 || st.Bullion[0].Grams != 21.6 || st.Centuries[0] != (Count{"20th century", 1}) {
			t.Errorf("statistics: %+v", st)
		}
		if err := s.Change(ctx, v, []string{all[0].ID, all[1].ID}, mustField("storage"), "Box"); err != nil {
			t.Fatal(err)
		}
		if n := must[[]Count](t)(s.Facet(ctx, v, Filter{}, "storage")); n[0] != (Count{"Box", 2}) {
			t.Errorf("bulk change: %v", n)
		}
	})
}

func mustField(k string) fields.Field { f, _ := fields.Get(k); return f }

func TestSharing(t *testing.T) {
	each(t, func(t *testing.T, s *Store) {
		ctx := t.Context()
		_, owner := person(t, s, "owner")
		bob, bobs := person(t, s, "bob")
		x := maundy()
		x.Pieces[0].Own["provenance"] = "Secret sale"
		if err := s.SaveSet(ctx, owner, &x); err != nil {
			t.Fatal(err)
		}
		piece := x.Pieces[0].ID
		if _, err := s.View(ctx, bob.ID, owner.CollectionID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("bob sees an unshared collection: %v", err)
		}
		if _, err := s.Coin(ctx, bobs, piece); !errors.Is(err, ErrNotFound) {
			t.Errorf("bob reads a coin through their own collection: %v", err)
		}
		if err := s.SaveCoin(ctx, bobs, &Coin{ID: piece, Own: map[string]string{"title": "Mine"}}); !errors.Is(err, ErrNotFound) {
			t.Errorf("bob writes a coin through their own collection: %v", err)
		}
		if err := s.SaveCoin(ctx, bobs, &Coin{SetID: x.ID, Own: map[string]string{"title": "Mine"}}); !errors.Is(err, ErrNotFound) {
			t.Errorf("bob puts a coin in another's set: %v", err)
		}
		g := must[Group](t)(s.SaveGroup(ctx, Group{Name: "Friends"}, []string{bob.ID, bob.ID, "nobody"}))
		if len(g.Members) != 1 {
			t.Fatalf("members: %v", g.Members)
		}
		if err := s.SetShare(ctx, owner, Share{GroupID: g.ID}); err != nil {
			t.Fatal(err)
		}
		guest := must[Viewer](t)(s.View(ctx, bob.ID, owner.CollectionID))
		if guest.Edit || guest.Private || guest.Owner {
			t.Fatalf("a viewing share gives %+v", guest)
		}
		seen := must[Set](t)(s.Set(ctx, guest, x.ID))
		if seen.V("storage") != "" || seen.Trades != nil || seen.Pieces[0].V("storage") != "" || seen.Pieces[0].V("provenance") != "" || seen.Pieces[0].V("ruler") != "Charles II" {
			t.Errorf("a guest sees %+v", seen)
		}
		if c := must[Coin](t)(s.Coin(ctx, guest, piece)); c.Own["provenance"] != "" {
			t.Errorf("a guest sees the coin's own provenance")
		}
		for name, f := range map[string]Filter{"text": {Text: "cabinet"}, "own text": {Text: "secret"}} {
			if l := must[Listing](t)(s.List(ctx, guest, f, Order{}, false, 0, 0)); l.Total != 0 {
				t.Errorf("%s search reveals a hidden field", name)
			}
		}
		if n := must[[]Count](t)(s.Facet(ctx, guest, Filter{}, "storage")); n != nil {
			t.Errorf("a guest can list storage: %v", n)
		}
		if _, err := s.Known(ctx, guest, "storage", "", 5); err == nil {
			t.Error("a guest is offered storage names")
		}
		for name, err := range map[string]error{
			"save": s.SaveCoin(ctx, guest, &Coin{ID: piece}), "set": s.SaveSet(ctx, guest, &x), "remove": s.Remove(ctx, guest, []string{piece}, nil),
			"photo": s.AddPhoto(ctx, guest, &Photo{CoinID: piece, Kind: "obverse"}), "ungroup": s.Ungroup(ctx, guest, x.ID),
			"share": s.SetShare(ctx, guest, Share{UserID: bob.ID, Edit: true}), "change": s.Change(ctx, guest, []string{piece}, mustField("title"), "x"),
			"delete": s.DeleteCollection(ctx, guest), "tag": s.AddTag(ctx, guest, []string{piece}, "x"), "purge": s.PurgeCollection(ctx, guest),
		} {
			if !errors.Is(err, ErrDenied) {
				t.Errorf("a guest's %s gave %v", name, err)
			}
		}
		if err := s.SetShare(ctx, owner, Share{UserID: bob.ID, Edit: true}); err != nil {
			t.Fatal(err)
		}
		if v := must[Viewer](t)(s.View(ctx, bob.ID, owner.CollectionID)); !v.Edit || !v.Private || v.Owner {
			t.Errorf("an editing share gives %+v", v)
		}
		if c := must[[]Collection](t)(s.Collections(ctx, bob.ID)); len(c) != 2 || !c[0].Owner || c[1].Coins != 4 {
			t.Errorf("bob's collections: %+v", c)
		}
		for _, h := range must[[]Share](t)(s.Shares(ctx, owner)) {
			if err := s.DeleteShare(ctx, owner, h.ID); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.View(ctx, bob.ID, owner.CollectionID); !errors.Is(err, ErrNotFound) {
			t.Errorf("access outlives the share: %v", err)
		}
	})
}

func TestAccounts(t *testing.T) {
	each(t, func(t *testing.T, s *Store) {
		ctx := context.Background()
		u, _ := person(t, s, "Sam")
		if _, err := s.CreateUser(ctx, User{Username: " SAM ", Source: "local"}); !errors.Is(err, ErrConflict) {
			t.Errorf("a second sam: %v", err)
		}
		if got, err := s.UserByName(ctx, "s\u00e1m"); !errors.Is(err, ErrNotFound) {
			t.Errorf("an accent matched %v: %v", got, err)
		}
		if err := s.LinkIdentity(ctx, u.ID, "https://auth.example.com/", "Jose"); err != nil {
			t.Fatal(err)
		}
		for _, other := range []string{"jose", "Jos\u00e9", "Jose "} {
			if _, err := s.UserByIdentity(ctx, "https://auth.example.com/", other); !errors.Is(err, ErrNotFound) {
				t.Errorf("%q signed in as Jose", other)
			}
		}
		token := must[string](t)(s.StartSession(ctx, u.ID, "test", 1e12))
		if got := must[User](t)(s.SessionUser(ctx, token)); got.ID != u.ID {
			t.Error("the session is someone else's")
		}
		u.Active = false
		if err := s.UpdateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
		if _, err := s.SessionUser(ctx, token); !errors.Is(err, ErrNotFound) {
			t.Errorf("a deactivated person's session: %v", err)
		}
		u.Active = true
		s.UpdateUser(ctx, u)
		if _, err := s.SessionUser(ctx, token); !errors.Is(err, ErrNotFound) {
			t.Errorf("an old session came back with the account: %v", err)
		}
		expired := must[string](t)(s.StartSession(ctx, u.ID, "", -1e9))
		if _, err := s.SessionUser(ctx, expired); !errors.Is(err, ErrNotFound) {
			t.Errorf("expired session: %v", err)
		}
		tok := must[string](t)(s.CreateToken(ctx, "Authentik"))
		if ok := must[bool](t)(s.UseToken(ctx, tok)); !ok {
			t.Error("a new token is refused")
		}
		if ok := must[bool](t)(s.UseToken(ctx, tok+"x")); ok {
			t.Error("a wrong token is accepted")
		}
		for range 2 {
			if err := s.CountCall(ctx, u.ID, "numista"); err != nil {
				t.Fatal(err)
			}
		}
		if n := must[int](t)(s.Calls(ctx, u.ID, "numista")); n != 2 {
			t.Errorf("counted %d calls", n)
		}
		must[any](t)(nil, s.SetSecret(ctx, u.ID, "numista", "sealed"))
		must[any](t)(nil, s.SetSecret(ctx, u.ID, "numista", "again"))
		if v := must[string](t)(s.Secret(ctx, u.ID, "numista")); v != "again" {
			t.Errorf("secret is %q", v)
		}
		if err := s.DeleteUser(ctx, u.ID); err != nil {
			t.Fatal(err)
		}
		if c := must[[]Collection](t)(s.Collections(ctx, u.ID)); len(c) != 0 {
			t.Errorf("collections outlive their owner: %v", c)
		}
	})
}
